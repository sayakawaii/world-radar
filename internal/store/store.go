// Package store persists items, events, flows, quotes and source health in
// SQLite (WAL mode, pure Go driver).
package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sayakawaii/world-radar/internal/model"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS items (
  id INTEGER PRIMARY KEY,
  source_id TEXT NOT NULL,
  source_name TEXT NOT NULL,
  hint TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  published_at INTEGER NOT NULL,
  fetched_at INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'new',   -- new, done, skipped, duplicate
  event_id INTEGER NOT NULL DEFAULT 0,
  lat REAL, lon REAL,
  flow_json TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS items_status ON items(status, published_at);
CREATE INDEX IF NOT EXISTS items_event ON items(event_id);
CREATE INDEX IF NOT EXISTS items_fetched ON items(fetched_at);

CREATE TABLE IF NOT EXISTS events (
  id INTEGER PRIMARY KEY,
  title TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL,
  importance INTEGER NOT NULL,
  relevance INTEGER NOT NULL DEFAULT 0,
  country TEXT NOT NULL DEFAULT '',
  city TEXT NOT NULL DEFAULT '',
  lat REAL NOT NULL DEFAULT 0,
  lon REAL NOT NULL DEFAULT 0,
  has_geo INTEGER NOT NULL DEFAULT 0,
  market_impact TEXT NOT NULL DEFAULT '',
  mechanism TEXT NOT NULL DEFAULT '',
  nature TEXT NOT NULL DEFAULT 'fact',
  first_seen INTEGER NOT NULL,
  last_updated INTEGER NOT NULL,
  item_count INTEGER NOT NULL DEFAULT 1,
  pushed_level INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS events_updated ON events(last_updated);

-- Per-user relevance and push state. events.relevance mirrors the primary
-- user's row; events.pushed_level is legacy.
CREATE TABLE IF NOT EXISTS event_rel (
  event_id INTEGER NOT NULL,
  user_id TEXT NOT NULL,
  relevance INTEGER NOT NULL DEFAULT 0,
  pushed_level INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (event_id, user_id)
);
CREATE INDEX IF NOT EXISTS event_rel_user ON event_rel(user_id, relevance);

CREATE TABLE IF NOT EXISTS flows (
  id INTEGER PRIMARY KEY,
  event_id INTEGER NOT NULL,
  amount_usd REAL NOT NULL,
  from_country TEXT NOT NULL,
  to_country TEXT NOT NULL,
  flow_type TEXT NOT NULL,
  label TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS flows_event ON flows(event_id);
CREATE INDEX IF NOT EXISTS flows_created ON flows(created_at);

CREATE TABLE IF NOT EXISTS quotes (
  symbol TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  price REAL NOT NULL,
  change_pct REAL NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sources (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  ok INTEGER NOT NULL,
  last_ok INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  last_count INTEGER NOT NULL DEFAULT 0,
  checked_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS pushes (
  id INTEGER PRIMARY KEY,
  at INTEGER NOT NULL,
  kind TEXT NOT NULL,          -- alert, digest
  title TEXT NOT NULL,
  event_ids TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS pushes_at ON pushes(at);

CREATE TABLE IF NOT EXISTS token_usage (
  day TEXT PRIMARY KEY,
  tokens INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS kv (
  k TEXT PRIMARY KEY,
  v TEXT NOT NULL
);
`

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.Join(dir, "worldradar.db") +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One writer keeps SQLite simple; reads are fast enough on one connection
	// at this scale and it avoids SQLITE_BUSY entirely.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) migrate() error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM pragma_table_info('pushes') WHERE name = 'user_id'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := s.db.Exec(`ALTER TABLE pushes ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	_, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS pushes_user_at ON pushes(user_id, at)`)
	return err
}

// AdoptLegacy assigns single-reader data (relevance, push state, push log,
// digest day) to the given user. Idempotent.
func (s *Store) AdoptLegacy(ctx context.Context, user string) error {
	stmts := []struct {
		q    string
		args []any
	}{
		{`INSERT OR IGNORE INTO event_rel (event_id, user_id, relevance, pushed_level)
			SELECT id, ?, relevance, pushed_level FROM events`, []any{user}},
		{`UPDATE pushes SET user_id = ? WHERE user_id = ''`, []any{user}},
		{`INSERT OR IGNORE INTO kv (k, v) SELECT ?, v FROM kv WHERE k = 'digest_day'`, []any{"digest_day:" + user}},
	}
	for _, st := range stmts {
		if _, err := s.db.ExecContext(ctx, st.q, st.args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// ---- items

// InsertItem stores an item; it reports false if the URL was already known.
func (s *Store) InsertItem(ctx context.Context, it *model.Item, status string) (bool, error) {
	flow := ""
	if it.Flow != nil {
		flow = encodeFlow(it.Flow)
	}
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO items
		(source_id, source_name, hint, url, title, summary, published_at, fetched_at, status, lat, lon, flow_json)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		it.SourceID, it.SourceName, it.Hint, it.URL, it.Title, it.Summary, it.PublishedAt, it.FetchedAt,
		status, it.Lat, it.Lon, flow)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 1 {
		it.ID, _ = res.LastInsertId()
	}
	return n == 1, nil
}

func (s *Store) KnownURL(ctx context.Context, url string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM items WHERE url = ?`, url).Scan(&n)
	return n > 0, err
}

// RecentTitles returns item titles fetched since the given time, used to seed
// the in-memory near-duplicate filter after a restart.
func (s *Store) RecentTitles(ctx context.Context, since int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT title FROM items WHERE fetched_at >= ? ORDER BY fetched_at`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// PendingItems returns up to n unclassified items, newest first.
func (s *Store) PendingItems(ctx context.Context, n int) ([]model.Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, source_id, source_name, hint, url, title, summary,
		published_at, fetched_at, lat, lon, flow_json FROM items WHERE status = 'new'
		ORDER BY published_at DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Item
	for rows.Next() {
		var it model.Item
		var lat, lon sql.NullFloat64
		var flow string
		if err := rows.Scan(&it.ID, &it.SourceID, &it.SourceName, &it.Hint, &it.URL, &it.Title, &it.Summary,
			&it.PublishedAt, &it.FetchedAt, &lat, &lon, &flow); err != nil {
			return nil, err
		}
		if lat.Valid && lon.Valid {
			it.Lat, it.Lon = &lat.Float64, &lon.Float64
		}
		if flow != "" {
			it.Flow = decodeFlow(flow)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// TrimBacklog marks pending items beyond the newest keep as skipped, and
// pending items older than minPublished as skipped too.
func (s *Store) TrimBacklog(ctx context.Context, keep int, minPublished int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE items SET status = 'skipped' WHERE status = 'new' AND (
		published_at < ? OR id NOT IN (SELECT id FROM items WHERE status = 'new' ORDER BY published_at DESC LIMIT ?))`,
		minPublished, keep)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) MarkItem(ctx context.Context, id int64, status string, eventID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE items SET status = ?, event_id = ? WHERE id = ?`, status, eventID, id)
	return err
}

func (s *Store) PendingCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM items WHERE status = 'new'`).Scan(&n)
	return n, err
}

// ---- events

const eventCols = `id, title, summary, category, importance, relevance, country, city, lat, lon, has_geo,
	market_impact, mechanism, nature, first_seen, last_updated, item_count, pushed_level`

// eventColsE is eventCols qualified with the alias e, for joins.
var eventColsE = func() string {
	cols := strings.Split(eventCols, ",")
	for i, c := range cols {
		cols[i] = "e." + strings.TrimSpace(c)
	}
	return strings.Join(cols, ", ")
}()

func scanEvent(sc interface{ Scan(...any) error }) (model.Event, error) {
	var e model.Event
	var hasGeo int
	err := sc.Scan(&e.ID, &e.Title, &e.Summary, &e.Category, &e.Importance, &e.Relevance, &e.Country, &e.City,
		&e.Lat, &e.Lon, &hasGeo, &e.MarketImpact, &e.Mechanism, &e.Nature, &e.FirstSeen, &e.LastUpdated,
		&e.ItemCount, &e.PushedLevel)
	e.HasGeo = hasGeo == 1
	return e, err
}

func (s *Store) CreateEvent(ctx context.Context, e *model.Event) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO events (title, summary, category, importance, relevance,
		country, city, lat, lon, has_geo, market_impact, mechanism, nature, first_seen, last_updated, item_count)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1)`,
		e.Title, e.Summary, e.Category, e.Importance, e.Relevance, e.Country, e.City, e.Lat, e.Lon,
		boolInt(e.HasGeo), e.MarketImpact, e.Mechanism, e.Nature, e.FirstSeen, e.LastUpdated)
	if err != nil {
		return err
	}
	e.ID, _ = res.LastInsertId()
	e.ItemCount = 1
	return s.saveRel(ctx, e)
}

func (s *Store) saveRel(ctx context.Context, e *model.Event) error {
	for u, r := range e.Rel {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO event_rel (event_id, user_id, relevance) VALUES (?,?,?)
			ON CONFLICT(event_id, user_id) DO UPDATE SET relevance = excluded.relevance`, e.ID, u, r); err != nil {
			return err
		}
	}
	return nil
}

// loadRel fills Rel and Pushed for a set of events.
func (s *Store) loadRel(ctx context.Context, evs []model.Event) error {
	if len(evs) == 0 {
		return nil
	}
	ids := make([]string, len(evs))
	idx := make(map[int64]int, len(evs))
	for i, e := range evs {
		ids[i] = fmt.Sprint(e.ID)
		idx[e.ID] = i
		evs[i].Rel, evs[i].Pushed = map[string]int{}, map[string]int{}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT event_id, user_id, relevance, pushed_level FROM event_rel
		WHERE event_id IN (`+strings.Join(ids, ",")+`)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var u string
		var rel, pushed int
		if err := rows.Scan(&id, &u, &rel, &pushed); err != nil {
			return err
		}
		if i, ok := idx[id]; ok {
			evs[i].Rel[u] = rel
			if pushed > 0 {
				evs[i].Pushed[u] = pushed
			}
		}
	}
	return rows.Err()
}

// UpdateEvent rewrites the descriptive fields of an event after a merge.
func (s *Store) UpdateEvent(ctx context.Context, e *model.Event) error {
	_, err := s.db.ExecContext(ctx, `UPDATE events SET title=?, summary=?, category=?, importance=?, relevance=?,
		country=?, city=?, lat=?, lon=?, has_geo=?, market_impact=?, mechanism=?, nature=?, last_updated=?,
		item_count=? WHERE id=?`,
		e.Title, e.Summary, e.Category, e.Importance, e.Relevance, e.Country, e.City, e.Lat, e.Lon,
		boolInt(e.HasGeo), e.MarketImpact, e.Mechanism, e.Nature, e.LastUpdated, e.ItemCount, e.ID)
	if err != nil {
		return err
	}
	return s.saveRel(ctx, e)
}

func (s *Store) SetPushedLevel(ctx context.Context, id int64, user string, level int) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO event_rel (event_id, user_id, pushed_level) VALUES (?,?,?)
		ON CONFLICT(event_id, user_id) DO UPDATE SET pushed_level = excluded.pushed_level`, id, user, level)
	return err
}

func (s *Store) GetEvent(ctx context.Context, id int64) (*model.Event, error) {
	e, err := scanEvent(s.db.QueryRowContext(ctx, `SELECT `+eventCols+` FROM events WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, source_id, source_name, url, title, published_at FROM items
		WHERE event_id = ? ORDER BY published_at`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it model.Item
		if err := rows.Scan(&it.ID, &it.SourceID, &it.SourceName, &it.URL, &it.Title, &it.PublishedAt); err != nil {
			return nil, err
		}
		e.Items = append(e.Items, it)
	}
	flows, err := s.flowsWhere(ctx, `f.event_id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(flows) > 0 {
		e.Flow = &flows[0]
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	one := []model.Event{e}
	if err := s.loadRel(ctx, one); err != nil {
		return nil, err
	}
	return &one[0], nil
}

// OpenEvents returns events updated since the given time, highest first, for
// the classifier to merge new items into.
func (s *Store) OpenEvents(ctx context.Context, since int64, limit int) ([]model.Event, error) {
	evs, err := s.queryEvents(ctx, `SELECT `+eventCols+` FROM events WHERE last_updated >= ?
		ORDER BY importance DESC, last_updated DESC LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	return evs, s.loadRel(ctx, evs)
}

type EventFilter struct {
	Since         int64
	MinImportance int
	// MinRelevance applies to User's relevance, or to the primary user's
	// when User is empty.
	MinRelevance int
	User         string
	Category     string
	Limit        int
}

func (s *Store) ListEvents(ctx context.Context, f EventFilter) ([]model.Event, error) {
	q := `SELECT ` + eventCols + ` FROM events WHERE last_updated >= ? AND importance >= ?`
	args := []any{f.Since, f.MinImportance}
	if f.User != "" && f.MinRelevance > 0 {
		q += ` AND id IN (SELECT event_id FROM event_rel WHERE user_id = ? AND relevance >= ?)`
		args = append(args, f.User, f.MinRelevance)
	} else if f.MinRelevance > 0 {
		q += ` AND relevance >= ?`
		args = append(args, f.MinRelevance)
	}
	if f.Category != "" {
		q += ` AND category = ?`
		args = append(args, f.Category)
	}
	q += ` ORDER BY last_updated DESC LIMIT ?`
	args = append(args, f.Limit)
	evs, err := s.queryEvents(ctx, q, args...)
	if err != nil || len(evs) == 0 {
		return evs, err
	}
	return evs, s.attachSummaries(ctx, evs)
}

// attachSummaries adds source names and flows to a page of events.
func (s *Store) attachSummaries(ctx context.Context, evs []model.Event) error {
	ids := make([]string, len(evs))
	idx := map[int64]int{}
	for i, e := range evs {
		ids[i] = fmt.Sprint(e.ID)
		idx[e.ID] = i
	}
	in := strings.Join(ids, ",")
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT event_id, source_name FROM items WHERE event_id IN (`+in+`)`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		if i, ok := idx[id]; ok {
			evs[i].Sources = append(evs[i].Sources, name)
		}
	}
	rows.Close()
	flows, err := s.flowsWhere(ctx, `f.event_id IN (`+in+`)`)
	if err != nil {
		return err
	}
	for i := range flows {
		if j, ok := idx[flows[i].EventID]; ok {
			f := flows[i]
			evs[j].Flow = &f
		}
	}
	return s.loadRel(ctx, evs)
}

// TopEvents returns a user's highest-ranked events in a window, for the
// digest. By relevance, it keeps events relevant to the user (2+) and world
// top events, most relevant first; otherwise it ranks by importance.
func (s *Store) TopEvents(ctx context.Context, user string, since int64, n int, byRelevance bool) ([]model.Event, error) {
	q := `SELECT ` + eventColsE + ` FROM events e
		LEFT JOIN event_rel r ON r.event_id = e.id AND r.user_id = ? WHERE e.first_seen >= ?`
	if byRelevance {
		q += ` AND (COALESCE(r.relevance, 0) >= 2 OR e.importance >= 5)
			ORDER BY COALESCE(r.relevance, 0) DESC, e.importance DESC, e.item_count DESC LIMIT ?`
	} else {
		q += ` ORDER BY e.importance DESC, COALESCE(r.relevance, 0) DESC, e.item_count DESC LIMIT ?`
	}
	evs, err := s.queryEvents(ctx, q, user, since, n)
	if err != nil {
		return nil, err
	}
	return evs, s.loadRel(ctx, evs)
}

func (s *Store) queryEvents(ctx context.Context, q string, args ...any) ([]model.Event, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type Stats struct {
	Events24h   int `json:"events_24h"`
	Important   int `json:"important_24h"`
	Items24h    int `json:"items_24h"`
	Pending     int `json:"pending"`
	TokensToday int `json:"tokens_today"`
	PushesToday int `json:"pushes_today"`
}

// Stats counts today's alerts for the user, or for everyone if user is empty.
func (s *Store) Stats(ctx context.Context, now time.Time, day string, dayStart int64, user string) (Stats, error) {
	var st Stats
	since := now.Add(-24 * time.Hour).Unix()
	err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(1) FROM events WHERE first_seen >= ?),
		(SELECT COUNT(1) FROM events WHERE first_seen >= ? AND importance >= 4),
		(SELECT COUNT(1) FROM items WHERE fetched_at >= ?),
		(SELECT COUNT(1) FROM items WHERE status = 'new'),
		(SELECT COALESCE(SUM(tokens),0) FROM token_usage WHERE day = ?),
		(SELECT COUNT(1) FROM pushes WHERE at >= ? AND kind = 'alert' AND (? = '' OR user_id = ?))`,
		since, since, since, day, dayStart, user, user).Scan(&st.Events24h, &st.Important, &st.Items24h, &st.Pending,
		&st.TokensToday, &st.PushesToday)
	return st, err
}

// ---- flows

func (s *Store) UpsertFlow(ctx context.Context, f *model.Flow) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO flows (event_id, amount_usd, from_country, to_country, flow_type, label, created_at)
		VALUES (?,?,?,?,?,?,?) ON CONFLICT(event_id) DO UPDATE SET amount_usd=excluded.amount_usd,
		from_country=excluded.from_country, to_country=excluded.to_country, flow_type=excluded.flow_type,
		label=excluded.label`,
		f.EventID, f.AmountUSD, f.FromCountry, f.ToCountry, f.FlowType, f.Label, f.CreatedAt)
	return err
}

func (s *Store) Flows(ctx context.Context, since int64, limit int) ([]model.Flow, error) {
	return s.flowsWhere(ctx, `f.created_at >= ? ORDER BY f.amount_usd DESC LIMIT ?`, since, limit)
}

func (s *Store) flowsWhere(ctx context.Context, where string, args ...any) ([]model.Flow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.event_id, f.amount_usd, f.from_country, f.to_country,
		f.flow_type, f.label, f.created_at, COALESCE(e.title, '') FROM flows f LEFT JOIN events e ON e.id = f.event_id
		WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Flow
	for rows.Next() {
		var f model.Flow
		if err := rows.Scan(&f.ID, &f.EventID, &f.AmountUSD, &f.FromCountry, &f.ToCountry, &f.FlowType,
			&f.Label, &f.CreatedAt, &f.Title); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ---- quotes and sources

func (s *Store) UpsertQuote(ctx context.Context, q model.Quote) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO quotes (symbol, name, price, change_pct, updated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(symbol) DO UPDATE SET name=excluded.name, price=excluded.price, change_pct=excluded.change_pct,
		updated_at=excluded.updated_at`, q.Symbol, q.Name, q.Price, q.ChangePct, q.UpdatedAt)
	return err
}

func (s *Store) Quotes(ctx context.Context) (map[string]model.Quote, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT symbol, name, price, change_pct, updated_at FROM quotes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]model.Quote{}
	for rows.Next() {
		var q model.Quote
		if err := rows.Scan(&q.Symbol, &q.Name, &q.Price, &q.ChangePct, &q.UpdatedAt); err != nil {
			return nil, err
		}
		out[q.Symbol] = q
	}
	return out, rows.Err()
}

func (s *Store) RecordSource(ctx context.Context, h model.SourceHealth) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO sources (id, name, ok, last_ok, last_error, last_count, checked_at)
		VALUES (?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name, ok=excluded.ok,
		last_ok=CASE WHEN excluded.ok = 1 THEN excluded.last_ok ELSE sources.last_ok END,
		last_error=excluded.last_error, last_count=excluded.last_count, checked_at=excluded.checked_at`,
		h.ID, h.Name, boolInt(h.OK), h.LastOK, h.LastError, h.LastCount, h.CheckedAt)
	return err
}

func (s *Store) Sources(ctx context.Context) ([]model.SourceHealth, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, ok, last_ok, last_error, last_count, checked_at FROM sources ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.SourceHealth
	for rows.Next() {
		var h model.SourceHealth
		var ok int
		if err := rows.Scan(&h.ID, &h.Name, &ok, &h.LastOK, &h.LastError, &h.LastCount, &h.CheckedAt); err != nil {
			return nil, err
		}
		h.OK = ok == 1
		out = append(out, h)
	}
	return out, rows.Err()
}

// ---- pushes, tokens, kv

func (s *Store) RecordPush(ctx context.Context, user string, at int64, kind, title string, eventIDs []int64) error {
	ids := make([]string, len(eventIDs))
	for i, id := range eventIDs {
		ids[i] = fmt.Sprint(id)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO pushes (user_id, at, kind, title, event_ids) VALUES (?,?,?,?,?)`,
		user, at, kind, title, strings.Join(ids, ","))
	return err
}

// PushTimes returns the times of a user's alert pushes since the given time.
func (s *Store) PushTimes(ctx context.Context, user string, since int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at FROM pushes WHERE user_id = ? AND at >= ? AND kind = 'alert'
		ORDER BY at`, user, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var t int64
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) AddTokens(ctx context.Context, day string, n int) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO token_usage (day, tokens) VALUES (?, ?)
		ON CONFLICT(day) DO UPDATE SET tokens = tokens + excluded.tokens`, day, n)
	return err
}

func (s *Store) Tokens(ctx context.Context, day string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(tokens),0) FROM token_usage WHERE day = ?`, day).Scan(&n)
	return n, err
}

func (s *Store) GetKV(ctx context.Context, k string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT v FROM kv WHERE k = ?`, k).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (s *Store) SetKV(ctx context.Context, k, v string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO kv (k, v) VALUES (?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`, k, v)
	return err
}

// Prune deletes everything older than the cutoff.
func (s *Store) Prune(ctx context.Context, cutoff int64) error {
	stmts := []string{
		`DELETE FROM items WHERE fetched_at < ?`,
		`DELETE FROM flows WHERE created_at < ?`,
		`DELETE FROM events WHERE last_updated < ?`,
		`DELETE FROM pushes WHERE at < ?`,
	}
	for _, q := range stmts {
		if _, err := s.db.ExecContext(ctx, q, cutoff); err != nil {
			return err
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM event_rel WHERE event_id NOT IN (SELECT id FROM events)`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM token_usage WHERE day < ?`,
		time.Unix(cutoff, 0).In(time.FixedZone("CST", 8*3600)).Format("2006-01-02"))
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
