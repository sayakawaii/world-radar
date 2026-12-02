package classify

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/model"
	"github.com/sayakawaii/world-radar/internal/store"
)

type fakeLLM struct {
	replies []string
	calls   int
	prompts []string
}

func (f *fakeLLM) Complete(_ context.Context, _, user string) (string, int, error) {
	f.prompts = append(f.prompts, user)
	r := f.replies[f.calls]
	f.calls++
	return r, 1000, nil
}

func setup(t *testing.T, llm LLM) (*Classifier, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := &config.Config{}
	cfg.Classify = config.Classify{BatchSize: 10, DailyTokenCap: 1500, MaxBacklog: 100, OpenEventWindow: 48 * time.Hour}
	cfg.Fetch.MaxAge = 24 * time.Hour
	c := New(cfg, st, llm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return c, st
}

func addItem(t *testing.T, st *store.Store, url, title string) {
	t.Helper()
	now := time.Now().Unix()
	it := &model.Item{SourceID: "s", SourceName: "S", URL: url, Title: title, PublishedAt: now, FetchedAt: now}
	if _, err := st.InsertItem(context.Background(), it, "new"); err != nil {
		t.Fatal(err)
	}
}

func TestBatchCreatesMergesAndRespectsCap(t *testing.T) {
	ctx := context.Background()
	llm := &fakeLLM{}
	c, st := setup(t, llm)
	var created, updated int
	c.OnEvent = func(e *model.Event, isNew bool) {
		if isNew {
			created++
		} else {
			updated++
		}
	}

	addItem(t, st, "u1", "Russia launches strikes on Kyiv")
	addItem(t, st, "u2", "Celebrity gossip")
	addItem(t, st, "u3", "Model forgot this one")
	llm.replies = []string{`{"results":[
	  {"i":0,"title":"俄军空袭基辅","summary":"s","category":"conflict","importance":4,"relevance":0,"country":"UA","city":"基辅","lat":50.45,"lon":30.52,"nature":"fact","flow":null,"event":null},
	  {"i":1,"skip":true}]}`}
	n, err := c.Batch(ctx)
	if err != nil || n != 3 {
		t.Fatalf("batch 1: n=%d err=%v", n, err)
	}
	if created != 1 {
		t.Fatalf("one event expected, got %d", created)
	}
	if left, _ := st.PendingCount(ctx); left != 0 {
		t.Fatalf("items the model dropped are skipped, not retried; pending=%d", left)
	}
	evs, _ := st.OpenEvents(ctx, 0, 10)
	if len(evs) != 1 || evs[0].Lat != 50.45 || !evs[0].HasGeo {
		t.Fatalf("event stored wrong: %+v", evs)
	}
	id := evs[0].ID

	// A follow-up report escalates the same event and carries a flow.
	addItem(t, st, "u4", "Kyiv strikes: dozens killed, EU pledges aid")
	llm.calls = 0
	llm.replies = []string{fmt.Sprintf(`{"results":[{"i":0,"event":%d,"title":"俄军大规模空袭基辅 数十人死亡","summary":"s2",
	  "category":"conflict","importance":5,"relevance":0,"country":"UA","nature":"fact",
	  "flow":{"amount_usd":2000000000,"from":"EU","to":"UA","type":"aid","label":"欧盟援助 20 亿美元"}}]}`, id)}
	if _, err := c.Batch(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(llm.prompts[len(llm.prompts)-1], fmt.Sprintf("id=%d", id)) {
		t.Error("open events must be offered to the model for merging")
	}
	ev, _ := st.GetEvent(ctx, id)
	if ev.Importance != 5 || ev.ItemCount != 2 || ev.Title != "俄军大规模空袭基辅 数十人死亡" || updated != 1 {
		t.Fatalf("merge/escalation wrong: %+v updated=%d", ev, updated)
	}
	if ev.Flow == nil || ev.Flow.ToCountry != "UA" {
		t.Fatalf("flow not attached: %+v", ev.Flow)
	}

	// 2000 tokens used today against a 1500 cap: nothing more is sent.
	addItem(t, st, "u5", "Another headline here today")
	if n, _ := c.Batch(ctx); n != 0 || llm.calls != 1 {
		t.Fatalf("token cap should stop classification: n=%d calls=%d", n, llm.calls)
	}
}

func TestSameAsMergesWithinBatch(t *testing.T) {
	ctx := context.Background()
	llm := &fakeLLM{replies: []string{`{"results":[
	  {"i":1,"same_as":0,"title":"英伟达与SpaceX合作太空计算","importance":3,"category":"tech"},
	  {"i":0,"title":"英伟达联合SpaceX推出太空计算平台","importance":3,"category":"tech"},
	  {"i":2,"same_as":5,"title":"bogus forward reference","importance":2,"category":"tech"}]}`}}
	c, st := setup(t, llm)
	addItem(t, st, "a", "Nvidia and SpaceX bring Vera Rubin to orbit")
	addItem(t, st, "b", "英伟达与SpaceX合作 将Vera Rubin引入太空")
	addItem(t, st, "c", "Unrelated chip headline")
	if _, err := c.Batch(ctx); err != nil {
		t.Fatal(err)
	}
	evs, _ := st.OpenEvents(ctx, 0, 10)
	if len(evs) != 2 {
		t.Fatalf("two items about one story should make one event, got %d events", len(evs))
	}
	for _, e := range evs {
		if e.Title == "英伟达联合SpaceX推出太空计算平台" && e.ItemCount != 2 {
			t.Errorf("merged event should count both items: %d", e.ItemCount)
		}
	}
}

func TestStructuredFlowBypassesModel(t *testing.T) {
	ctx := context.Background()
	c, st := setup(t, nil)
	now := time.Now().Unix()
	it := &model.Item{SourceID: "southbound", SourceName: "南向", URL: "southbound://2026-12-01",
		Title: "南向资金 净买入 13 亿元", PublishedAt: now, FetchedAt: now,
		Flow: &model.Flow{AmountUSD: 1.8e8, FromCountry: "CN", ToCountry: "HK", FlowType: "southbound"}}
	if _, err := st.InsertItem(ctx, it, "new"); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Batch(ctx); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	flows, _ := st.Flows(ctx, 0, 10)
	if len(flows) != 1 || flows[0].FromCountry != "CN" || flows[0].Title == "" {
		t.Fatalf("southbound flow not stored: %+v", flows)
	}
}
