// Command worldradar runs the World Radar service: source polling, DeepSeek
// classification, market quotes, phone notifications, and the web UI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sayakawaii/world-radar/config"
	"github.com/sayakawaii/world-radar/internal/api"
	"github.com/sayakawaii/world-radar/internal/classify"
	"github.com/sayakawaii/world-radar/internal/fetch"
	"github.com/sayakawaii/world-radar/internal/market"
	"github.com/sayakawaii/world-radar/internal/model"
	"github.com/sayakawaii/world-radar/internal/notify"
	"github.com/sayakawaii/world-radar/internal/store"
)

var version = "dev"

func main() {
	testPush := flag.Bool("test-push", false, "send one test notification and exit")
	testUser := flag.String("user", "", "with -test-push, the user to notify (default: every user with a key)")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}

	notifiers := map[string]notify.Notifier{}
	for _, u := range cfg.Users {
		if u.BarkKey != "" {
			notifiers[u.ID] = notify.NewBark(cfg.BarkURL, u.BarkKey, cfg.PublicURL+"/icon-192.png")
		}
	}
	if *testPush {
		sent := 0
		for _, u := range cfg.Users {
			n, ok := notifiers[u.ID]
			if !ok || (*testUser != "" && *testUser != u.ID) {
				continue
			}
			err := n.Send(context.Background(), notify.Message{
				Title: fmt.Sprintf("World Radar 已为 %s 开通", u.Name),
				Body:  "这是一条测试推送。之后只有与你相关的高分事件才会推到这里。",
				URL:   fmt.Sprintf("%s/?u=%s", cfg.PublicURL, u.ID), Level: "active",
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "test push to %s failed: %v\n", u.ID, err)
				os.Exit(1)
			}
			fmt.Println("test push sent to", u.ID)
			sent++
		}
		if sent == 0 {
			fmt.Fprintln(os.Stderr, "no matching user with a Bark key")
			os.Exit(1)
		}
		return
	}

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Error("store", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := st.AdoptLegacy(ctx, cfg.Primary().ID); err != nil {
		log.Error("adopt legacy data", "err", err)
		os.Exit(1)
	}

	hub := api.NewHub()
	dispatcher := notify.NewDispatcher(cfg, st, notifiers, log)

	var llm classify.LLM
	if cfg.DeepSeekKey != "" {
		llm = classify.NewDeepSeek(cfg.DeepSeekURL, cfg.DeepSeekKey, cfg.Classify.Model)
	} else {
		log.Warn("DEEPSEEK_API_KEY not set; items are collected but not classified")
	}
	classifier := classify.New(cfg, st, llm, log)
	classifier.OnEvent = func(e *model.Event, created bool) {
		kind := "event.update"
		if created {
			kind = "event.new"
		}
		hub.Publish(kind, e)
		dispatcher.Offer(e)
	}

	fetcher := fetch.New(cfg, st, log)
	fetcher.Notify = classifier.Wake

	poller := market.New(cfg, st, log)
	poller.OnUpdate = func(qs []model.Quote) { hub.Publish("markets", qs) }

	if !cfg.DisableFetch {
		go fetcher.Run(ctx)
		go poller.Run(ctx)
	}
	go classifier.Run(ctx)
	go dispatcher.Run(ctx)
	go prune(ctx, st, cfg.Retention, log)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.New(cfg, st, hub, log, version).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	log.Info("world radar listening", "addr", cfg.Addr, "version", version, "sources", len(cfg.Sources),
		"users", len(cfg.Users), "push_channels", len(notifiers))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("http", "err", err)
		os.Exit(1)
	}
}

func prune(ctx context.Context, st *store.Store, keep time.Duration, log *slog.Logger) {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		if err := st.Prune(ctx, time.Now().Add(-keep).Unix()); err != nil && ctx.Err() == nil {
			log.Error("prune", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
