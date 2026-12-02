// Package fetch polls the configured sources, normalises their entries into
// items, drops duplicates and stores the rest for classification.
package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/dedup"
	"github.com/sayakawaii/world-radar/internal/model"
	"github.com/sayakawaii/world-radar/internal/store"
)

const (
	maxBody   = 8 << 20
	userAgent = "Mozilla/5.0 (compatible; WorldRadar/1.0)"
)

type Fetcher struct {
	cfg    *config.Config
	store  *store.Store
	dedup  *dedup.Filter
	client *http.Client
	log    *slog.Logger
	// Notify is called after a round that stored at least one new item.
	Notify func()
}

func New(cfg *config.Config, st *store.Store, log *slog.Logger) *Fetcher {
	return &Fetcher{
		cfg:    cfg,
		store:  st,
		dedup:  dedup.New(4000),
		client: &http.Client{Timeout: 20 * time.Second},
		log:    log,
	}
}

func (f *Fetcher) Run(ctx context.Context) {
	titles, err := f.store.RecentTitles(ctx, time.Now().Add(-72*time.Hour).Unix())
	if err != nil {
		f.log.Error("seed dedup", "err", err)
	}
	f.dedup.Seed(titles)
	t := time.NewTicker(f.cfg.Fetch.Interval)
	defer t.Stop()
	for {
		f.Round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Round polls every source once, a few at a time.
func (f *Fetcher) Round(ctx context.Context) {
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for _, src := range f.cfg.Sources {
		src := src
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			n := f.pollSource(ctx, src)
			mu.Lock()
			total += n
			mu.Unlock()
		}()
	}
	wg.Wait()
	if total > 0 {
		f.log.Info("fetch round", "new_items", total)
		if f.Notify != nil {
			f.Notify()
		}
	}
}

func (f *Fetcher) pollSource(ctx context.Context, src config.Source) int {
	now := time.Now()
	items, err := f.fetchSource(ctx, src)
	h := model.SourceHealth{ID: src.ID, Name: src.Name, CheckedAt: now.Unix(), OK: err == nil, LastCount: len(items)}
	if err != nil {
		h.LastError = truncate(err.Error(), 200)
		f.log.Warn("source failed", "source", src.ID, "err", err)
	} else {
		h.LastOK = now.Unix()
	}
	if err := f.store.RecordSource(ctx, h); err != nil {
		f.log.Error("record source", "err", err)
	}
	limit := src.Limit
	if limit <= 0 {
		limit = f.cfg.Fetch.PerSourceLimit
	}
	if len(items) > limit {
		items = items[:limit]
	}
	minPublished := now.Add(-f.cfg.Fetch.MaxAge).Unix()
	added := 0
	for i := range items {
		it := &items[i]
		it.SourceID, it.SourceName, it.Hint, it.FetchedAt = src.ID, src.Name, src.Hint, now.Unix()
		if it.PublishedAt == 0 || it.PublishedAt > now.Unix()+3600 {
			it.PublishedAt = now.Unix()
		}
		known, err := f.store.KnownURL(ctx, it.URL)
		if err != nil || known {
			continue
		}
		status := "new"
		switch {
		case it.PublishedAt < minPublished:
			status = "skipped"
		case f.dedup.Check(it.Title):
			status = "duplicate"
		}
		ok, err := f.store.InsertItem(ctx, it, status)
		if err != nil {
			f.log.Error("insert item", "err", err)
			continue
		}
		if ok && status == "new" {
			added++
		}
	}
	return added
}

func (f *Fetcher) fetchSource(ctx context.Context, src config.Source) ([]model.Item, error) {
	body, err := f.get(ctx, src.URL)
	if err != nil {
		return nil, err
	}
	switch src.Kind {
	case "rss", "":
		return parseRSSItems(body)
	case "wscn":
		return parseWSCN(body, src.MinScore)
	case "usgs":
		return parseUSGS(body, src.MinMag)
	case "southbound":
		return parseSouthbound(body, time.Now())
	}
	return nil, fmt.Errorf("unknown source kind %q", src.Kind)
}

func (f *Fetcher) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, application/json, */*")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBody))
}

func parseRSSItems(body []byte) ([]model.Item, error) {
	entries, err := parseFeed(body)
	if err != nil {
		return nil, err
	}
	out := make([]model.Item, 0, len(entries))
	for _, e := range entries {
		if e.Title == "" || e.Link == "" {
			continue
		}
		var pub int64
		if !e.Published.IsZero() {
			pub = e.Published.Unix()
		}
		out = append(out, model.Item{URL: e.Link, Title: e.Title, Summary: e.Summary, PublishedAt: pub})
	}
	if len(out) == 0 && len(entries) == 0 {
		return nil, errors.New("feed has no entries")
	}
	return out, nil
}

func parseWSCN(body []byte, minScore int) ([]model.Item, error) {
	var doc struct {
		Code int `json:"code"`
		Data struct {
			Items []struct {
				ID          int64  `json:"id"`
				Title       string `json:"title"`
				ContentText string `json:"content_text"`
				DisplayTime int64  `json:"display_time"`
				URI         string `json:"uri"`
				Score       int    `json:"score"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if doc.Code != 20000 {
		return nil, fmt.Errorf("wscn code %d", doc.Code)
	}
	var out []model.Item
	for _, it := range doc.Data.Items {
		if it.Score < minScore {
			continue
		}
		text := cleanText(it.ContentText, 400)
		title := cleanText(it.Title, 200)
		if title == "" {
			title = cleanText(it.ContentText, 90)
		}
		if title == "" {
			continue
		}
		url := it.URI
		if url == "" {
			url = fmt.Sprintf("https://wallstreetcn.com/livenews/%d", it.ID)
		}
		out = append(out, model.Item{URL: url, Title: title, Summary: text, PublishedAt: it.DisplayTime})
	}
	return out, nil
}

func parseUSGS(body []byte, minMag float64) ([]model.Item, error) {
	var doc struct {
		Features []struct {
			ID         string `json:"id"`
			Properties struct {
				Mag     float64 `json:"mag"`
				Place   string  `json:"place"`
				Time    int64   `json:"time"`
				URL     string  `json:"url"`
				Title   string  `json:"title"`
				Tsunami int     `json:"tsunami"`
			} `json:"properties"`
			Geometry struct {
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	var out []model.Item
	for _, ft := range doc.Features {
		p := ft.Properties
		if p.Mag < minMag || len(ft.Geometry.Coordinates) < 2 || p.URL == "" {
			continue
		}
		lon, lat := ft.Geometry.Coordinates[0], ft.Geometry.Coordinates[1]
		sum := fmt.Sprintf("Magnitude %.1f earthquake, %s.", p.Mag, p.Place)
		if p.Tsunami == 1 {
			sum += " Tsunami advisory issued."
		}
		out = append(out, model.Item{URL: p.URL, Title: p.Title, Summary: sum, PublishedAt: p.Time / 1000,
			Lat: &lat, Lon: &lon})
	}
	return out, nil
}

// CNYPerUSD converts eastmoney's yuan amounts; it only needs to be roughly
// right for sizing arcs.
const CNYPerUSD = 7.2

func parseSouthbound(body []byte, now time.Time) ([]model.Item, error) {
	var doc struct {
		Result struct {
			Data []struct {
				TradeDate  string   `json:"TRADE_DATE"`
				NetDealAmt *float64 `json:"NET_DEAL_AMT"` // million yuan
			} `json:"data"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	bj := now.In(config.Beijing)
	today := bj.Format("2006-01-02")
	var out []model.Item
	for _, row := range doc.Result.Data {
		if row.NetDealAmt == nil || len(row.TradeDate) < 10 {
			continue
		}
		date := row.TradeDate[:10]
		// Today's figure is only final after the Hong Kong close.
		if date == today && bj.Hour()*60+bj.Minute() < 16*60+40 {
			continue
		}
		yi := *row.NetDealAmt / 100 // 亿元
		verb, from, to := "净买入", "CN", "HK"
		if yi < 0 {
			verb, from, to = "净卖出", "HK", "CN"
		}
		abs := yi
		if abs < 0 {
			abs = -abs
		}
		title := fmt.Sprintf("南向资金 %s %s港股 %.2f 亿元", date, verb, abs)
		ts, _ := time.ParseInLocation("2006-01-02 15:04", date+" 16:10", config.Beijing)
		usd := abs * 1e8 / CNYPerUSD
		out = append(out, model.Item{
			URL:         "southbound://" + date,
			Title:       title,
			Summary:     fmt.Sprintf("港股通（南向）%s 当日合计%s %.2f 亿元人民币。", date, verb, abs),
			PublishedAt: ts.Unix(),
			Flow: &model.Flow{AmountUSD: usd, FromCountry: from, ToCountry: to, FlowType: "southbound",
				Label: fmt.Sprintf("南向%s %.0f 亿元", verb, abs)},
		})
		break
	}
	return out, nil
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}
