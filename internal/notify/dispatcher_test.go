package notify

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/model"
	"github.com/sayakawaii/world-radar/internal/store"
)

type captured struct{ msgs []Message }

func (c *captured) Send(_ context.Context, m Message) error {
	c.msgs = append(c.msgs, m)
	return nil
}

func TestDispatcherPerUser(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := config.Push{MinImportance: 5, RelevantMinImportance: 4, RelevantMinRelevance: 2, DailyCap: 6,
		MinSpacing: 20 * time.Minute, QuietStart: "23:00", QuietEnd: "07:30", DigestAt: "08:00", DigestSize: 5}
	her := base
	her.RelevantMinImportance, her.RelevantMinRelevance, her.DailyCap = 3, 3, 1
	her.QuietStart, her.QuietEnd, her.StrictQuiet = "22:00", "10:00", true
	cfg := &config.Config{PublicURL: "https://radar.example", Users: []config.User{
		{ID: "ming", Push: base}, {ID: "stacyy", Push: her}}}
	ming, stacyy := &captured{}, &captured{}
	d := NewDispatcher(cfg, st, map[string]Notifier{"ming": ming, "stacyy": stacyy},
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 14:00 Beijing: an industry story only she cares about.
	now := time.Date(2026, 12, 4, 14, 0, 0, 0, config.Beijing)
	d.now = func() time.Time { return now }
	robot := &model.Event{Title: "普渡融资", Category: "tech", Importance: 3, LastUpdated: now.Unix(),
		Rel: map[string]int{"ming": 0, "stacyy": 3}}
	if err := st.CreateEvent(ctx, robot); err != nil {
		t.Fatal(err)
	}
	d.Offer(robot)
	d.Tick(ctx)
	if len(ming.msgs) != 0 || len(stacyy.msgs) != 1 {
		t.Fatalf("only she should be alerted: ming=%d stacyy=%d", len(ming.msgs), len(stacyy.msgs))
	}
	if !strings.Contains(stacyy.msgs[0].URL, "?u=stacyy#/e/") {
		t.Errorf("alert should open her view: %s", stacyy.msgs[0].URL)
	}

	// Her cap of 1 is used up; his queue is unaffected by it.
	war := &model.Event{Title: "war", Category: "conflict", Importance: 5, LastUpdated: now.Unix(),
		Rel: map[string]int{"ming": 1, "stacyy": 1}}
	if err := st.CreateEvent(ctx, war); err != nil {
		t.Fatal(err)
	}
	d.Offer(war)
	d.Tick(ctx)
	if len(ming.msgs) != 1 || len(stacyy.msgs) != 1 {
		t.Fatalf("caps are per user: ming=%d stacyy=%d", len(ming.msgs), len(stacyy.msgs))
	}

	// Re-offering what was pushed does not alert again.
	ev, _ := st.GetEvent(ctx, robot.ID)
	d.Offer(ev)
	if _, again := d.recipients[1].pending[robot.ID]; again {
		t.Fatal("pushed level is remembered per user")
	}
	if _, held := d.recipients[1].pending[war.ID]; !held {
		t.Fatal("over her cap, the top event waits for tomorrow's budget")
	}
}

func TestStrictQuietHoldsTopEvents(t *testing.T) {
	p := NewPolicy(config.Push{MinImportance: 5, RelevantMinImportance: 3, RelevantMinRelevance: 3, DailyCap: 4,
		MinSpacing: 30 * time.Minute, QuietStart: "22:00", QuietEnd: "10:00", DigestAt: "10:00", StrictQuiet: true})
	night := time.Date(2026, 12, 4, 8, 0, 0, 0, config.Beijing)
	top := model.Event{ID: 1, Importance: 5, LastUpdated: night.Unix()}
	if send, keep := p.Decide(night, []model.Event{top}, nil); len(send) != 0 || len(keep) != 1 {
		t.Fatalf("strict quiet hours hold even top events: send=%d keep=%d", len(send), len(keep))
	}
	if send, _ := p.Decide(night.Add(2*time.Hour), []model.Event{top}, nil); len(send) != 1 {
		t.Fatal("held events go out when quiet hours end")
	}
}
