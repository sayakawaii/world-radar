package notify

import (
	"testing"
	"time"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/model"
)

func testPolicy() Policy {
	return NewPolicy(config.Push{
		MinImportance: 5, RelevantMinImportance: 4, RelevantMinRelevance: 2,
		DailyCap: 6, MinSpacing: 20 * time.Minute,
		QuietStart: "23:00", QuietEnd: "07:30", DigestAt: "08:00", DigestSize: 5,
	})
}

func bj(h, m int) time.Time { return time.Date(2026, 12, 1, h, m, 0, 0, config.Beijing) }

func ev(id int64, imp, rel int, at time.Time) model.Event {
	return model.Event{ID: id, Importance: imp, Relevance: rel, LastUpdated: at.Unix(), Title: "t"}
}

func TestQualifies(t *testing.T) {
	p := testPolicy()
	cases := []struct {
		imp, rel, pushed int
		want             bool
	}{
		{5, 0, 0, true},
		{4, 2, 0, true},
		{4, 1, 0, false},
		{3, 3, 0, false},
		{5, 0, 5, false}, // already pushed at this level
		{5, 0, 4, true},  // escalated since the last push
	}
	for _, c := range cases {
		e := model.Event{Importance: c.imp, Relevance: c.rel, PushedLevel: c.pushed}
		if got := p.Qualifies(&e); got != c.want {
			t.Errorf("imp=%d rel=%d pushed=%d: got %v want %v", c.imp, c.rel, c.pushed, got, c.want)
		}
	}
}

func TestQuietHoursWrapMidnight(t *testing.T) {
	p := testPolicy()
	for _, c := range []struct {
		t    time.Time
		want bool
	}{
		{bj(22, 59), false}, {bj(23, 0), true}, {bj(2, 0), true}, {bj(7, 29), true}, {bj(7, 30), false}, {bj(12, 0), false},
	} {
		if got := p.Quiet(c.t); got != c.want {
			t.Errorf("%s: got %v want %v", c.t.Format("15:04"), got, c.want)
		}
	}
}

func TestDecideQuietOnlyTopEvents(t *testing.T) {
	p := testPolicy()
	now := bj(1, 0)
	send, keep := p.Decide(now, []model.Event{ev(1, 5, 0, now), ev(2, 4, 3, now)}, nil)
	if len(send) != 1 || send[0].ID != 1 {
		t.Fatalf("quiet hours should send only the 5: %+v", send)
	}
	if len(keep) != 1 || keep[0].ID != 2 {
		t.Fatalf("the 4 should wait for morning: %+v", keep)
	}
}

func TestDecideSpacingAndMerging(t *testing.T) {
	p := testPolicy()
	now := bj(10, 0)
	recent := []int64{now.Add(-5 * time.Minute).Unix()}
	send, keep := p.Decide(now, []model.Event{ev(1, 4, 2, now), ev(2, 4, 3, now)}, recent)
	if len(send) != 0 || len(keep) != 2 {
		t.Fatalf("within spacing nothing but a 5 goes out: send=%d keep=%d", len(send), len(keep))
	}
	old := []int64{now.Add(-30 * time.Minute).Unix()}
	send, _ = p.Decide(now, []model.Event{ev(1, 4, 2, now), ev(2, 4, 3, now), ev(3, 5, 0, now)}, old)
	if len(send) != 3 {
		t.Fatalf("after spacing, everything queued goes out as one message: %d", len(send))
	}
	if send[0].ID != 3 || send[1].ID != 2 {
		t.Errorf("highest importance, then relevance, first: %d %d", send[0].ID, send[1].ID)
	}
}

func TestDecideDailyCap(t *testing.T) {
	p := testPolicy()
	now := bj(20, 0)
	var times []int64
	for i := 0; i < 6; i++ {
		times = append(times, now.Add(-time.Duration(6-i)*time.Hour).Unix())
	}
	send, keep := p.Decide(now, []model.Event{ev(1, 5, 3, now)}, times)
	if len(send) != 0 || len(keep) != 1 {
		t.Fatal("the daily cap applies to every event, top ones included")
	}
}

func TestDecideDropsStale(t *testing.T) {
	p := testPolicy()
	now := bj(10, 0)
	send, keep := p.Decide(now, []model.Event{ev(1, 5, 0, now.Add(-13*time.Hour))}, nil)
	if len(send)+len(keep) != 0 {
		t.Fatal("events older than 12h are dropped from the queue")
	}
}

func TestDigestDue(t *testing.T) {
	p := testPolicy()
	if p.DigestDue(bj(7, 59), "") {
		t.Error("not before 08:00")
	}
	if !p.DigestDue(bj(8, 0), "2026-11-30") {
		t.Error("due at 08:00 when not yet sent today")
	}
	if p.DigestDue(bj(9, 0), "2026-12-01") {
		t.Error("only once per day")
	}
}
