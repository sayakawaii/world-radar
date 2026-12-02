package notify

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/model"
	"github.com/sayakawaii/world-radar/internal/store"
)

var categoryZH = map[string]string{
	"conflict": "局势", "macro": "宏观", "markets": "资本", "energy": "能源", "tech": "科技",
	"policy": "政策", "disaster": "灾害", "other": "其他",
}

// Dispatcher queues qualifying events and flushes them once a minute.
type Dispatcher struct {
	policy    Policy
	digestN   int
	store     *store.Store
	notifier  Notifier
	publicURL string
	log       *slog.Logger
	now       func() time.Time

	mu      sync.Mutex
	pending map[int64]model.Event
}

func NewDispatcher(cfg *config.Config, st *store.Store, n Notifier, log *slog.Logger) *Dispatcher {
	return &Dispatcher{policy: NewPolicy(cfg.Push), digestN: cfg.Push.DigestSize, store: st, notifier: n,
		publicURL: cfg.PublicURL, log: log, now: time.Now, pending: map[int64]model.Event{}}
}

// Offer considers an event created or updated by the classifier.
func (d *Dispatcher) Offer(e *model.Event) {
	if !d.policy.Qualifies(e) {
		return
	}
	d.mu.Lock()
	d.pending[e.ID] = *e
	d.mu.Unlock()
}

func (d *Dispatcher) Run(ctx context.Context) {
	// Re-queue events that qualified shortly before a restart.
	if evs, err := d.store.OpenEvents(ctx, d.now().Add(-6*time.Hour).Unix(), 200); err == nil {
		for i := range evs {
			d.Offer(&evs[i])
		}
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.Tick(ctx)
		}
	}
}

func (d *Dispatcher) Tick(ctx context.Context) {
	now := d.now()
	if err := d.flush(ctx, now); err != nil {
		d.log.Warn("push alert", "err", err)
	}
	if err := d.digest(ctx, now); err != nil {
		d.log.Warn("push digest", "err", err)
	}
}

func dayStart(t time.Time) time.Time {
	bj := t.In(config.Beijing)
	return time.Date(bj.Year(), bj.Month(), bj.Day(), 0, 0, 0, 0, config.Beijing)
}

func (d *Dispatcher) flush(ctx context.Context, now time.Time) error {
	d.mu.Lock()
	pending := make([]model.Event, 0, len(d.pending))
	for _, e := range d.pending {
		pending = append(pending, e)
	}
	d.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	times, err := d.store.PushTimes(ctx, dayStart(now).Unix())
	if err != nil {
		return err
	}
	send, keep := d.policy.Decide(now, pending, times)

	d.mu.Lock()
	d.pending = make(map[int64]model.Event, len(keep))
	for _, e := range keep {
		d.pending[e.ID] = e
	}
	d.mu.Unlock()
	if len(send) == 0 {
		return nil
	}

	msg := d.alertMessage(send)
	if err := d.notifier.Send(ctx, msg); err != nil {
		// Put them back so the next tick retries.
		d.mu.Lock()
		for _, e := range send {
			d.pending[e.ID] = e
		}
		d.mu.Unlock()
		return err
	}
	ids := make([]int64, len(send))
	for i, e := range send {
		ids[i] = e.ID
		if err := d.store.SetPushedLevel(ctx, e.ID, e.Importance); err != nil {
			return err
		}
	}
	d.log.Info("pushed alert", "events", len(send), "title", msg.Title)
	return d.store.RecordPush(ctx, now.Unix(), "alert", msg.Title, ids)
}

func (d *Dispatcher) alertMessage(evs []model.Event) Message {
	level := "active"
	for _, e := range evs {
		if e.Importance >= 5 {
			level = "timeSensitive"
		}
	}
	if len(evs) == 1 {
		e := evs[0]
		body := e.Summary
		if e.MarketImpact != "" {
			body += "\n影响：" + e.MarketImpact
		}
		return Message{
			Title: fmt.Sprintf("[%d·%s] %s", e.Importance, categoryZH[e.Category], e.Title),
			Body:  body,
			URL:   fmt.Sprintf("%s/#/e/%d", d.publicURL, e.ID),
			Level: level,
		}
	}
	var b strings.Builder
	for i, e := range evs {
		if i == 6 {
			fmt.Fprintf(&b, "…另有 %d 条", len(evs)-6)
			break
		}
		fmt.Fprintf(&b, "[%d·%s] %s\n", e.Importance, categoryZH[e.Category], e.Title)
	}
	return Message{
		Title: fmt.Sprintf("World Radar · %d 条重要事件", len(evs)),
		Body:  strings.TrimSpace(b.String()),
		URL:   d.publicURL + "/",
		Level: level,
	}
}

func (d *Dispatcher) digest(ctx context.Context, now time.Time) error {
	last, err := d.store.GetKV(ctx, "digest_day")
	if err != nil {
		return err
	}
	day := now.In(config.Beijing).Format("2006-01-02")
	// A fresh install has nothing worth summarising yet; start tomorrow.
	if last == "" {
		return d.store.SetKV(ctx, "digest_day", day)
	}
	if !d.policy.DigestDue(now, last) {
		return nil
	}
	evs, err := d.store.TopEvents(ctx, now.Add(-24*time.Hour).Unix(), d.digestN)
	if err != nil {
		return err
	}
	if len(evs) == 0 {
		return d.store.SetKV(ctx, "digest_day", day)
	}
	var b strings.Builder
	ids := make([]int64, len(evs))
	for i, e := range evs {
		ids[i] = e.ID
		fmt.Fprintf(&b, "%d. [%d·%s] %s\n", i+1, e.Importance, categoryZH[e.Category], e.Title)
	}
	msg := Message{
		Title: "World Radar 早报 " + now.In(config.Beijing).Format("01-02"),
		Body:  strings.TrimSpace(b.String()),
		URL:   d.publicURL + "/",
		Level: "passive",
	}
	if err := d.notifier.Send(ctx, msg); err != nil {
		return err
	}
	if err := d.store.RecordPush(ctx, now.Unix(), "digest", msg.Title, ids); err != nil {
		return err
	}
	return d.store.SetKV(ctx, "digest_day", day)
}

// LogNotifier stands in when no Bark key is configured.
type LogNotifier struct{ Log *slog.Logger }

func (l LogNotifier) Send(_ context.Context, m Message) error {
	l.Log.Info("notification (no channel configured)", "title", m.Title, "level", m.Level)
	return nil
}
