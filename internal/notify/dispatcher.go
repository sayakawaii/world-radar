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

// Dispatcher queues qualifying events per user and flushes them once a
// minute. Each user has their own rules, cap, digest and channel.
type Dispatcher struct {
	recipients []*recipient
	store      *store.Store
	publicURL  string
	log        *slog.Logger
	now        func() time.Time
}

type recipient struct {
	user     config.User
	policy   Policy
	notifier Notifier

	mu      sync.Mutex
	pending map[int64]model.Event // per-user views, see model.Event.ForUser
}

// NewDispatcher builds one recipient per user; users without a notifier in
// the map get a LogNotifier.
func NewDispatcher(cfg *config.Config, st *store.Store, notifiers map[string]Notifier, log *slog.Logger) *Dispatcher {
	d := &Dispatcher{store: st, publicURL: cfg.PublicURL, log: log, now: time.Now}
	for _, u := range cfg.Users {
		n := notifiers[u.ID]
		if n == nil {
			n = LogNotifier{Log: log.With("user", u.ID)}
		}
		d.recipients = append(d.recipients, &recipient{user: u, policy: NewPolicy(u.Push), notifier: n,
			pending: map[int64]model.Event{}})
	}
	return d
}

// Offer considers an event created or updated by the classifier.
func (d *Dispatcher) Offer(e *model.Event) {
	for _, r := range d.recipients {
		v := e.ForUser(r.user.ID)
		if !r.policy.Qualifies(&v) {
			continue
		}
		r.mu.Lock()
		r.pending[v.ID] = v
		r.mu.Unlock()
	}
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
	for _, r := range d.recipients {
		if err := d.flush(ctx, r, now); err != nil {
			d.log.Warn("push alert", "user", r.user.ID, "err", err)
		}
		if err := d.digest(ctx, r, now); err != nil {
			d.log.Warn("push digest", "user", r.user.ID, "err", err)
		}
	}
}

func dayStart(t time.Time) time.Time {
	bj := t.In(config.Beijing)
	return time.Date(bj.Year(), bj.Month(), bj.Day(), 0, 0, 0, 0, config.Beijing)
}

func (d *Dispatcher) flush(ctx context.Context, r *recipient, now time.Time) error {
	r.mu.Lock()
	pending := make([]model.Event, 0, len(r.pending))
	for _, e := range r.pending {
		pending = append(pending, e)
	}
	r.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	times, err := d.store.PushTimes(ctx, r.user.ID, dayStart(now).Unix())
	if err != nil {
		return err
	}
	send, keep := r.policy.Decide(now, pending, times)

	r.mu.Lock()
	r.pending = make(map[int64]model.Event, len(keep))
	for _, e := range keep {
		r.pending[e.ID] = e
	}
	r.mu.Unlock()
	if len(send) == 0 {
		return nil
	}

	msg := d.alertMessage(r.user.ID, send)
	if err := r.notifier.Send(ctx, msg); err != nil {
		// Put them back so the next tick retries.
		r.mu.Lock()
		for _, e := range send {
			r.pending[e.ID] = e
		}
		r.mu.Unlock()
		return err
	}
	ids := make([]int64, len(send))
	for i, e := range send {
		ids[i] = e.ID
		if err := d.store.SetPushedLevel(ctx, e.ID, r.user.ID, e.Importance); err != nil {
			return err
		}
	}
	d.log.Info("pushed alert", "user", r.user.ID, "events", len(send), "title", msg.Title)
	return d.store.RecordPush(ctx, r.user.ID, now.Unix(), "alert", msg.Title, ids)
}

// link opens the user's view, optionally at an event.
func (d *Dispatcher) link(user string, eventID int64) string {
	u := fmt.Sprintf("%s/?u=%s", d.publicURL, user)
	if eventID != 0 {
		u += fmt.Sprintf("#/e/%d", eventID)
	}
	return u
}

func (d *Dispatcher) alertMessage(user string, evs []model.Event) Message {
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
			URL:   d.link(user, e.ID),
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
		URL:   d.link(user, 0),
		Level: level,
	}
}

func (d *Dispatcher) digest(ctx context.Context, r *recipient, now time.Time) error {
	key := "digest_day:" + r.user.ID
	last, err := d.store.GetKV(ctx, key)
	if err != nil {
		return err
	}
	day := now.In(config.Beijing).Format("2006-01-02")
	// A new user has nothing worth summarising yet; start tomorrow.
	if last == "" {
		return d.store.SetKV(ctx, key, day)
	}
	if !r.policy.DigestDue(now, last) {
		return nil
	}
	evs, err := d.store.TopEvents(ctx, r.user.ID, now.Add(-24*time.Hour).Unix(), r.user.Push.DigestSize,
		r.user.Push.DigestBy == "relevance")
	if err != nil {
		return err
	}
	if len(evs) == 0 {
		return d.store.SetKV(ctx, key, day)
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
		URL:   d.link(r.user.ID, 0),
		Level: "passive",
	}
	if err := r.notifier.Send(ctx, msg); err != nil {
		return err
	}
	if err := d.store.RecordPush(ctx, r.user.ID, now.Unix(), "digest", msg.Title, ids); err != nil {
		return err
	}
	return d.store.SetKV(ctx, key, day)
}

// LogNotifier stands in when no Bark key is configured.
type LogNotifier struct{ Log *slog.Logger }

func (l LogNotifier) Send(_ context.Context, m Message) error {
	l.Log.Info("notification (no channel configured)", "title", m.Title, "level", m.Level)
	return nil
}
