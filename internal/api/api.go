// Package api serves the REST endpoints, the SSE stream and the embedded
// frontend.
package api

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/geo"
	"github.com/sayakawaii/world-radar/internal/model"
	"github.com/sayakawaii/world-radar/internal/store"
)

//go:embed all:webdist
var webdist embed.FS

type Server struct {
	cfg     *config.Config
	store   *store.Store
	hub     *Hub
	log     *slog.Logger
	version string
}

func New(cfg *config.Config, st *store.Store, hub *Hub, log *slog.Logger, version string) *Server {
	return &Server{cfg: cfg, store: st, hub: hub, log: log, version: version}
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RealIP, middleware.Recoverer)
	r.Get("/healthz", s.healthz)
	r.Route("/api", func(r chi.Router) {
		r.Use(middleware.Compress(5, "application/json"))
		r.Get("/events", s.listEvents)
		r.Get("/events/{id}", s.getEvent)
		r.Get("/flows", s.listFlows)
		r.Get("/markets", s.markets)
		r.Get("/sources", s.sources)
		r.Get("/stats", s.stats)
		r.Get("/users", s.users)
	})
	r.Get("/api/stream", s.stream)
	r.Handle("/*", s.static())
	return r
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		http.Error(w, "db unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "version": s.version})
}

func intParam(r *http.Request, name string, def, lo, hi int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	hours := intParam(r, "hours", 48, 1, 24*30)
	f := store.EventFilter{
		Since:         time.Now().Add(-time.Duration(hours) * time.Hour).Unix(),
		MinImportance: intParam(r, "min", 2, 1, 5),
		MinRelevance:  intParam(r, "rel", 0, 0, 3),
		User:          s.user(r).ID,
		Category:      r.URL.Query().Get("category"),
		Limit:         intParam(r, "limit", 200, 1, 500),
	}
	evs, err := s.store.ListEvents(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	for i := range evs {
		withCoords(evs[i].Flow)
	}
	if evs == nil {
		evs = []model.Event{}
	}
	writeJSON(w, evs)
}

func (s *Server) getEvent(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	ev, err := s.store.GetEvent(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if ev == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	withCoords(ev.Flow)
	writeJSON(w, ev)
}

// FlowArc is a set of flows between the same pair of places, merged for
// drawing.
type FlowArc struct {
	From      string       `json:"from"`
	To        string       `json:"to"`
	FromLat   float64      `json:"from_lat"`
	FromLon   float64      `json:"from_lon"`
	ToLat     float64      `json:"to_lat"`
	ToLon     float64      `json:"to_lon"`
	AmountUSD float64      `json:"amount_usd"`
	Latest    int64        `json:"latest"`
	Flows     []model.Flow `json:"flows"`
}

func (s *Server) listFlows(w http.ResponseWriter, r *http.Request) {
	hours := intParam(r, "hours", 24, 1, 24*30)
	limit := intParam(r, "limit", 15, 1, 100)
	flows, err := s.store.Flows(r.Context(), time.Now().Add(-time.Duration(hours)*time.Hour).Unix(), 500)
	if err != nil {
		s.fail(w, err)
		return
	}
	if r.URL.Query().Get("merge") == "0" {
		for i := range flows {
			withCoords(&flows[i])
		}
		if flows == nil {
			flows = []model.Flow{}
		}
		writeJSON(w, flows)
		return
	}
	writeJSON(w, MergeFlows(flows, limit))
}

// MergeFlows groups flows by origin and destination and returns the largest
// groups.
func MergeFlows(flows []model.Flow, limit int) []FlowArc {
	byPair := map[string]*FlowArc{}
	var order []string
	for _, f := range flows {
		withCoords(&f)
		k := f.FromCountry + ">" + f.ToCountry
		a, ok := byPair[k]
		if !ok {
			a = &FlowArc{From: f.FromCountry, To: f.ToCountry, FromLat: f.FromLat, FromLon: f.FromLon,
				ToLat: f.ToLat, ToLon: f.ToLon}
			byPair[k] = a
			order = append(order, k)
		}
		a.AmountUSD += f.AmountUSD
		if f.CreatedAt > a.Latest {
			a.Latest = f.CreatedAt
		}
		a.Flows = append(a.Flows, f)
	}
	out := make([]FlowArc, 0, len(order))
	for _, k := range order {
		out = append(out, *byPair[k])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].AmountUSD > out[j].AmountUSD })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func withCoords(f *model.Flow) {
	if f == nil {
		return
	}
	if c, ok := geo.Lookup(f.FromCountry); ok {
		f.FromLat, f.FromLon = c.Lat, c.Lon
	}
	if c, ok := geo.Lookup(f.ToCountry); ok {
		f.ToLat, f.ToLon = c.Lat, c.Lon
	}
}

func (s *Server) markets(w http.ResponseWriter, r *http.Request) {
	qs, err := s.store.Quotes(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]model.Quote, 0, len(s.cfg.Markets))
	for _, m := range s.cfg.Markets {
		if q, ok := qs[m.Symbol]; ok {
			q.Name = m.Name
			out = append(out, q)
		}
	}
	writeJSON(w, out)
}

func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	src, err := s.store.Sources(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, src)
}

// user returns the user named by ?u=, or the primary user.
func (s *Server) user(r *http.Request) config.User {
	id := r.URL.Query().Get("u")
	for _, u := range s.cfg.Users {
		if u.ID == id {
			return u
		}
	}
	return s.cfg.Primary()
}

// users lists who the page can be viewed as; profiles and keys stay private.
func (s *Server) users(w http.ResponseWriter, r *http.Request) {
	type pub struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	out := make([]pub, len(s.cfg.Users))
	for i, u := range s.cfg.Users {
		out[i] = pub{u.ID, u.Name}
	}
	writeJSON(w, out)
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	bj := now.In(config.Beijing)
	start := time.Date(bj.Year(), bj.Month(), bj.Day(), 0, 0, 0, 0, config.Beijing)
	u := s.user(r)
	st, err := s.store.Stats(r.Context(), now, bj.Format("2006-01-02"), start.Unix(), u.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	src, err := s.store.Sources(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	ok := 0
	for _, h := range src {
		if h.OK {
			ok++
		}
	}
	writeJSON(w, map[string]any{
		"stats":         st,
		"sources_ok":    ok,
		"sources_total": len(s.cfg.Sources),
		"viewers":       s.hub.Count(),
		"token_cap":     s.cfg.Classify.DailyTokenCap,
		"push_cap":      u.Push.DailyCap,
		"server_time":   now.Unix(),
	})
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	ch := s.hub.Subscribe()
	defer s.hub.Unsubscribe(ch)
	_, _ = w.Write([]byte("retry: 5000\n: connected\n\n"))
	fl.Flush()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			if _, err := w.Write(msg); err != nil {
				return
			}
			fl.Flush()
		case <-ping.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

// static serves the built frontend, falling back to index.html.
func (s *Server) static() http.Handler {
	sub, err := fs.Sub(webdist, "webdist")
	if err != nil {
		panic(err)
	}
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(sub, p); err == nil {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		idx, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.Error(w, "frontend not built; run make web", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(idx)
	})
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.log.Error("api", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
