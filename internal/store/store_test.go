package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// A database from before multi-user support: pushes has no user_id, and
// relevance and push state live on events.
func TestAdoptLegacy(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "worldradar.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE pushes (id INTEGER PRIMARY KEY, at INTEGER NOT NULL, kind TEXT NOT NULL,
			title TEXT NOT NULL, event_ids TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO pushes (at, kind, title) VALUES (100, 'alert', 'old')`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`INSERT INTO events (id, title, category, importance, relevance, first_seen,
		last_updated, pushed_level) VALUES (7, 't', 'tech', 4, 2, 1, 1, 4)`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetKV(ctx, "digest_day", "2026-12-03"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.AdoptLegacy(ctx, "ming"); err != nil {
			t.Fatal(err)
		}
	}

	ev, err := s.GetEvent(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Rel["ming"] != 2 || ev.Pushed["ming"] != 4 {
		t.Fatalf("legacy relevance and push state not adopted: rel=%v pushed=%v", ev.Rel, ev.Pushed)
	}
	if ts, _ := s.PushTimes(ctx, "ming", 0); len(ts) != 1 {
		t.Fatalf("legacy pushes should count for the primary user: %v", ts)
	}
	if d, _ := s.GetKV(ctx, "digest_day:ming"); d != "2026-12-03" {
		t.Fatalf("digest day not carried over: %q", d)
	}
}
