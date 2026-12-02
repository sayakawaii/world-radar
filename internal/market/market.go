// Package market polls quotes for the ticker strip from Yahoo Finance's
// public chart endpoint. A symbol that fails keeps its last stored quote.
package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/model"
	"github.com/sayakawaii/world-radar/internal/store"
)

type Poller struct {
	cfg    *config.Config
	store  *store.Store
	client *http.Client
	log    *slog.Logger
	base   string
	// OnUpdate receives the quotes refreshed in a round.
	OnUpdate func([]model.Quote)
}

func New(cfg *config.Config, st *store.Store, log *slog.Logger) *Poller {
	return &Poller{cfg: cfg, store: st, log: log, client: &http.Client{Timeout: 15 * time.Second},
		base: "https://query1.finance.yahoo.com/v8/finance/chart/"}
}

func (p *Poller) Run(ctx context.Context) {
	t := time.NewTicker(p.cfg.Market.Interval)
	defer t.Stop()
	for {
		p.Round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (p *Poller) Round(ctx context.Context) {
	var got []model.Quote
	failed := 0
	for _, m := range p.cfg.Markets {
		q, err := p.quote(ctx, m)
		if err != nil {
			failed++
			p.log.Debug("quote failed", "symbol", m.Symbol, "err", err)
			continue
		}
		if err := p.store.UpsertQuote(ctx, q); err != nil {
			p.log.Error("store quote", "err", err)
			continue
		}
		got = append(got, q)
	}
	if failed > 0 {
		p.log.Warn("quotes", "ok", len(got), "failed", failed)
	}
	if len(got) > 0 && p.OnUpdate != nil {
		p.OnUpdate(got)
	}
}

func (p *Poller) quote(ctx context.Context, m config.Market) (model.Quote, error) {
	u := p.base + url.PathEscape(m.Symbol) + "?range=1d&interval=1d"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return model.Quote{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; WorldRadar/1.0)")
	resp, err := p.client.Do(req)
	if err != nil {
		return model.Quote{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return model.Quote{}, fmt.Errorf("http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return model.Quote{}, err
	}
	return parseChart(body, m)
}

func parseChart(body []byte, m config.Market) (model.Quote, error) {
	var doc struct {
		Chart struct {
			Result []struct {
				Meta struct {
					Price      float64  `json:"regularMarketPrice"`
					PrevClose  float64  `json:"chartPreviousClose"`
					ChangePct  *float64 `json:"regularMarketChangePercent"`
					MarketTime int64    `json:"regularMarketTime"`
				} `json:"meta"`
			} `json:"result"`
		} `json:"chart"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return model.Quote{}, err
	}
	if len(doc.Chart.Result) == 0 || doc.Chart.Result[0].Meta.Price == 0 {
		return model.Quote{}, fmt.Errorf("no price")
	}
	meta := doc.Chart.Result[0].Meta
	pct := 0.0
	switch {
	case meta.ChangePct != nil:
		pct = *meta.ChangePct
	case meta.PrevClose > 0:
		pct = (meta.Price - meta.PrevClose) / meta.PrevClose * 100
	}
	return model.Quote{Symbol: m.Symbol, Name: m.Name, Price: meta.Price, ChangePct: pct, UpdatedAt: meta.MarketTime}, nil
}
