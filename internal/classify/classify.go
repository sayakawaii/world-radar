// Package classify turns pending items into events: DeepSeek grades,
// translates, locates and clusters them in batches, under a daily token cap.
package classify

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/geo"
	"github.com/sayakawaii/world-radar/internal/model"
	"github.com/sayakawaii/world-radar/internal/store"
)

type Classifier struct {
	cfg   *config.Config
	store *store.Store
	llm   LLM
	log   *slog.Logger
	wake  chan struct{}
	now   func() time.Time
	// system is the system prompt, built once from the users.
	system string

	// OnEvent is called for every created or updated event.
	OnEvent func(e *model.Event, created bool)
}

func New(cfg *config.Config, st *store.Store, llm LLM, log *slog.Logger) *Classifier {
	if len(cfg.Users) == 0 {
		cfg.Users = []config.User{{ID: "me"}}
	}
	return &Classifier{cfg: cfg, store: st, llm: llm, log: log, wake: make(chan struct{}, 1), now: time.Now,
		system: buildSystemPrompt(cfg.Users)}
}

// rel maps a result's scores onto the configured users.
func (c *Classifier) rel(r Result) map[string]int {
	out := make(map[string]int, len(c.cfg.Users))
	for _, u := range c.cfg.Users {
		v, ok := r.Rel[u.ID]
		if !ok && len(r.Rel) == 0 && u.ID == c.cfg.Users[0].ID {
			v = r.Relevance
		}
		out[u.ID] = int(v)
	}
	return out
}

// Wake asks the classifier to run soon, e.g. after a fetch round.
func (c *Classifier) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Classifier) Run(ctx context.Context) {
	t := time.NewTicker(c.cfg.Classify.Interval)
	defer t.Stop()
	for {
		c.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.wake:
		}
	}
}

// drain processes batches until the backlog is empty, the cap is hit or a
// call fails.
func (c *Classifier) drain(ctx context.Context) {
	minPub := c.now().Add(-c.cfg.Fetch.MaxAge).Unix()
	if n, err := c.store.TrimBacklog(ctx, c.cfg.Classify.MaxBacklog, minPub); err != nil {
		c.log.Error("trim backlog", "err", err)
	} else if n > 0 {
		c.log.Info("backlog trimmed", "skipped", n)
	}
	for ctx.Err() == nil {
		n, err := c.Batch(ctx)
		if err != nil {
			c.log.Warn("classify batch", "err", err)
			return
		}
		if n == 0 {
			return
		}
	}
}

// Batch classifies one batch and reports how many items it consumed.
func (c *Classifier) Batch(ctx context.Context) (int, error) {
	day := c.now().In(config.Beijing).Format("2006-01-02")
	used, err := c.store.Tokens(ctx, day)
	if err != nil {
		return 0, err
	}
	if used >= c.cfg.Classify.DailyTokenCap {
		return 0, nil
	}
	items, err := c.store.PendingItems(ctx, c.cfg.Classify.BatchSize)
	if err != nil || len(items) == 0 {
		return 0, err
	}

	// Structured items (southbound flows) need no model.
	var llmItems []model.Item
	for _, it := range items {
		if it.Flow != nil {
			if err := c.structured(ctx, it); err != nil {
				return 0, err
			}
			continue
		}
		llmItems = append(llmItems, it)
	}
	if len(llmItems) == 0 {
		return len(items), nil
	}
	if c.llm == nil {
		return 0, nil
	}

	open, err := c.store.OpenEvents(ctx, c.now().Add(-c.cfg.Classify.OpenEventWindow).Unix(), 60)
	if err != nil {
		return 0, err
	}
	openByID := make(map[int64]*model.Event, len(open))
	for i := range open {
		openByID[open[i].ID] = &open[i]
	}

	content, tokens, err := c.llm.Complete(ctx, c.system, buildUserPrompt(llmItems, open, c.now()))
	if tokens > 0 {
		if err := c.store.AddTokens(ctx, day, tokens); err != nil {
			c.log.Error("record tokens", "err", err)
		}
	}
	if err != nil {
		return 0, err
	}
	results, err := ParseResults(content, len(llmItems))
	if err != nil {
		return 0, err
	}
	sort.Slice(results, func(i, j int) bool { return results[i].I < results[j].I })
	got := map[int]bool{}
	eventOf := map[int]int64{} // batch index -> event it ended up in
	for _, r := range results {
		got[r.I] = true
		if r.SameAs != nil && r.Event == nil {
			if id, ok := eventOf[int(*r.SameAs)]; ok {
				v := flexInt(id)
				r.Event = &v
			}
		}
		id, err := c.apply(ctx, llmItems[r.I], r, openByID)
		if err != nil {
			return 0, err
		}
		if id != 0 {
			eventOf[r.I] = id
		}
	}
	// Items the model dropped are not retried; one bad item must not wedge
	// the queue.
	for i, it := range llmItems {
		if !got[i] {
			if err := c.store.MarkItem(ctx, it.ID, "skipped", 0); err != nil {
				return 0, err
			}
		}
	}
	c.log.Info("classified", "items", len(llmItems), "tokens", tokens)
	return len(items), nil
}

func (c *Classifier) apply(ctx context.Context, it model.Item, r Result, open map[int64]*model.Event) (int64, error) {
	if r.Skip {
		return 0, c.store.MarkItem(ctx, it.ID, "skipped", 0)
	}
	now := c.now().Unix()
	rel := c.rel(r)
	primary := c.cfg.Users[0].ID
	lat, lon, hasGeo := geo.Resolve(r.Country, float64(r.Lat), float64(r.Lon))
	if it.Lat != nil && it.Lon != nil {
		lat, lon, hasGeo = *it.Lat, *it.Lon, true
	}

	if r.Event != nil {
		if ev, ok := open[int64(*r.Event)]; ok {
			escalated := int(r.Importance) > ev.Importance
			if escalated {
				ev.Title, ev.Summary, ev.Importance = r.Title, r.Summary, int(r.Importance)
				if r.Impact != "" {
					ev.MarketImpact = r.Impact
				}
				if r.Mechanism != "" {
					ev.Mechanism = r.Mechanism
				}
			}
			if ev.Rel == nil {
				ev.Rel = map[string]int{}
			}
			for u, v := range rel {
				if v > ev.Rel[u] {
					ev.Rel[u] = v
				}
			}
			ev.Relevance = ev.Rel[primary]
			if !ev.HasGeo && hasGeo {
				ev.Country, ev.City, ev.Lat, ev.Lon, ev.HasGeo = r.Country, r.City, lat, lon, true
			}
			ev.ItemCount++
			ev.LastUpdated = now
			if err := c.store.UpdateEvent(ctx, ev); err != nil {
				return 0, err
			}
			if err := c.store.MarkItem(ctx, it.ID, "done", ev.ID); err != nil {
				return 0, err
			}
			if err := c.saveFlow(ctx, ev.ID, r.Flow, now); err != nil {
				return 0, err
			}
			c.emit(ctx, ev.ID, false)
			return ev.ID, nil
		}
	}

	ev := &model.Event{
		Title: r.Title, Summary: r.Summary, Category: r.Category, Importance: int(r.Importance),
		Relevance: rel[primary], Rel: rel, Country: r.Country, City: r.City, Lat: lat, Lon: lon, HasGeo: hasGeo,
		MarketImpact: r.Impact, Mechanism: r.Mechanism, Nature: r.Nature, FirstSeen: now, LastUpdated: now,
	}
	if err := c.store.CreateEvent(ctx, ev); err != nil {
		return 0, err
	}
	open[ev.ID] = ev
	if err := c.store.MarkItem(ctx, it.ID, "done", ev.ID); err != nil {
		return 0, err
	}
	if err := c.saveFlow(ctx, ev.ID, r.Flow, now); err != nil {
		return 0, err
	}
	c.emit(ctx, ev.ID, true)
	return ev.ID, nil
}

func (c *Classifier) saveFlow(ctx context.Context, eventID int64, f *rawFlow, now int64) error {
	if f == nil {
		return nil
	}
	return c.store.UpsertFlow(ctx, &model.Flow{EventID: eventID, AmountUSD: float64(f.AmountUSD),
		FromCountry: f.From, ToCountry: f.To, FlowType: f.Type, Label: f.Label, CreatedAt: now})
}

// structured turns an item that already carries a flow into an event.
func (c *Classifier) structured(ctx context.Context, it model.Item) error {
	now := c.now().Unix()
	imp := 2
	if it.Flow.AmountUSD >= 100e8/7.2 { // 100 亿元
		imp = 3
	}
	hk, _ := geo.Lookup("HK")
	ev := &model.Event{
		Title: it.Title, Summary: it.Summary, Category: "markets", Importance: imp, Relevance: 1,
		Rel:     map[string]int{c.cfg.Users[0].ID: 1},
		Country: "HK", City: "香港", Lat: hk.Lat, Lon: hk.Lon, HasGeo: true,
		MarketImpact: "南向资金方向反映内地资金对港股的态度，持续净买入通常支撑恒生指数。",
		Mechanism:    "港股通是内地资金合规配置港股的主要渠道，额度内跨境但资金闭环回流。",
		Nature:       "fact", FirstSeen: now, LastUpdated: now,
	}
	if err := c.store.CreateEvent(ctx, ev); err != nil {
		return err
	}
	f := *it.Flow
	f.EventID, f.CreatedAt = ev.ID, now
	if err := c.store.UpsertFlow(ctx, &f); err != nil {
		return err
	}
	if err := c.store.MarkItem(ctx, it.ID, "done", ev.ID); err != nil {
		return err
	}
	c.emit(ctx, ev.ID, true)
	return nil
}

func (c *Classifier) emit(ctx context.Context, id int64, created bool) {
	if c.OnEvent == nil {
		return
	}
	ev, err := c.store.GetEvent(ctx, id)
	if err != nil || ev == nil {
		return
	}
	c.OnEvent(ev, created)
}
