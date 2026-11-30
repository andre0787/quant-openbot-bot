package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/engine"
	"quant-openbot-bot/internal/exchange"
	"quant-openbot-bot/internal/execution"
	"quant-openbot-bot/internal/monitor"
	"quant-openbot-bot/internal/notify"
	"quant-openbot-bot/internal/papertrader"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/venues/okx"
	"quant-openbot-bot/internal/web"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	once := flag.Bool("once", false, "executa um ciclo e encerra")
	flag.Parse()
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	store, err := storage.Open(cfg.DBPath, cfg.InitialEquity)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	venue, err := execution.Build(cfg)
	if err != nil {
		log.Fatal(err)
	}
	var o *engine.Orchestrator
	if venue != nil {
		probe, cancel := context.WithTimeout(ctx, 15*time.Second)
		if err := venue.Probe(probe); err != nil {
			cancel()
			log.Fatalf("venue probe: %v", err)
		}
		cancel()
		market, ok := venue.(engine.MarketFeed)
		if !ok {
			log.Fatal("venue does not provide market data")
		}
		manager := execution.New(venue, store, cfg)
		manager.Timeout = time.Duration(cfg.ExecutionTimeout * float64(time.Second))
		o = engine.NewWithVenue(cfg, store, market, manager)
		log.Printf("execution mode=%s symbol=%s", cfg.ExecutionMode, cfg.Symbol)
	} else {
		o = engine.New(cfg, store, exchange.NewPaperAdapter())
	}
	notifier, err := loadNotifier()
	if err != nil {
		log.Fatal(err)
	}
	step := func() {
		snap, wake, reason, e := o.Step(ctx)
		if e != nil {
			log.Printf("market step: %v", e)
			return
		}
		log.Printf("source=%s price=%s trigger=%t reason=%s", snap.DataSource, snap.Price.String(), wake, reason)
		if notifier != nil {
			sd := notify.SignalData{
				Symbol:   snap.Symbol,
				Strategy: "GenBreakout", // default strategy; overridden by position when available
				Side:     "NONE",       // explicit placeholder when no position is open
				Size:     "0",          // explicit zero size when no position is open
				Reason:   reason,
				Price:    snap.Price.String(),
				RiskPct:  snap.MaxRiskPct.String(),
			}
			if pos := snap.OpenPosition; pos != nil {
				sd.Strategy = pos.ID // Position.ID encodes strategy in papertrader signalKey format
				sd.Side = pos.Side
				sd.Size = pos.Size.String()
			}
			if e := notifier.SendFull(ctx, sd); e != nil {
				log.Printf("strategist signal: %v", e)
			}
		}
	}
	if *once {
		snap, _, _, e := o.Step(ctx)
		if e != nil {
			log.Fatal(e)
		}
		fmt.Printf("cycle completed; source=%s\n", snap.DataSource)
		return
	}
	step()
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				step()
			}
		}
	}()
	scanner := monitor.New(okx.NewPublicMarket())
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			quoteCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := scanner.RefreshProtection(quoteCtx)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Printf("proteção: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(monitor.Interval)
		defer ticker.Stop()
		for {
			scan := scanner.Scan(ctx)
			log.Printf("strategy scan assets=%d ready=%d evaluations=%d status=%q", len(scan.Assets), scan.Ready, scan.Evaluated, scan.Error)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(cfg.Port))
	srv := &http.Server{Addr: addr, Handler: web.NewWithPaperHistory(o, scanner.Snapshot, papertrader.DefaultStatePath()), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("dashboard: http://%s", addr)
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func loadNotifier() (*notify.Sender, error) {
	endpoint := os.Getenv("OPENBOT_WEBHOOK_URL")
	if endpoint == "" {
		return nil, nil
	}
	secretPath := os.Getenv("OPENBOT_WEBHOOK_SECRET_FILE")
	info, err := os.Stat(secretPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("webhook secret file must exist and be owner-only")
	}
	secret, err := os.ReadFile(secretPath)
	if err != nil {
		return nil, fmt.Errorf("cannot read webhook secret")
	}
	return notify.New(endpoint, bytes.TrimSpace(secret))
}
