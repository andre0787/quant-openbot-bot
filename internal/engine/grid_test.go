package engine

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
)

func TestGridPersistsExecutesAndCancels(t *testing.T) {
	path := t.TempDir() + "/grid.db"
	s, err := storage.Open(path, 1000)
	if err != nil {
		t.Fatal(err)
	}
	a := &testMarket{price: 100}
	cfg := config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}
	o := New(cfg, s, a)
	if _, _, _, err = o.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := models.AgentProposal{Symbol: cfg.Symbol, ProposedAction: "SET_GRID", Regime: "RANGE_GRID", Leverage: decimal.NewFromInt(10), RiskPct: decimal.NewFromFloat(0.75), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2), GridSpreadBps: 100}
	r, err := o.ApplyProposal(p)
	if err != nil || !r.Approved {
		t.Fatalf("%+v %v", r, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = storage.Open(path, 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	o = New(cfg, s, a)
	g, err := o.Grid()
	if err != nil || g == nil || len(g.Levels) != 10 || !g.Proposal.Leverage.Equal(decimal.NewFromInt(3)) {
		t.Fatalf("grid %+v %v", g, err)
	}
	a.price = 98.9
	snap, _, _, err := o.Step(context.Background())
	if err != nil || snap.OpenPosition == nil || snap.OpenPosition.Side != "LONG" {
		t.Fatalf("entry %+v %v", snap, err)
	}
	if snap.OpenPosition.NotionalUSD.GreaterThan(decimal.NewFromInt(3000)) {
		t.Fatal("leverage exceeded")
	}
	g, err = o.Grid()
	if err != nil || !g.Levels[0].Consumed {
		t.Fatal("level not consumed", err)
	}
	if _, _, _, err = o.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	ds, err := s.RecentDecisions(10)
	if err != nil || len(ds) != 2 {
		t.Fatal("duplicate grid entry", len(ds), err)
	}
	if err = o.Kill(); err != nil {
		t.Fatal(err)
	}
	g, err = o.Grid()
	if err != nil || g != nil {
		t.Fatal("pending grid survived kill", err)
	}
	pos, err := s.GetOpenPosition(cfg.Symbol)
	if err != nil || pos != nil {
		t.Fatal("open inventory survived kill", err)
	}
}

func TestGridRejectsInvalidOrUnavailableMarket(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := &testMarket{price: 100, synthetic: true}
	o := New(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 1, MaxDailyDDPct: 3}, s, a)
	if _, _, _, err = o.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := models.AgentProposal{Symbol: "BTC-USDC", Regime: "RANGE_GRID", ProposedAction: "SET_GRID", Leverage: decimal.NewFromInt(2), RiskPct: decimal.NewFromInt(1), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2), GridSpreadBps: 100}
	r, err := o.ApplyProposal(p)
	if err != nil || r.Approved {
		t.Fatal(r, err)
	}
	a.synthetic = false
	if _, _, _, err = o.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.GridSpreadBps = 1
	r, err = o.ApplyProposal(p)
	if err != nil || r.Approved {
		t.Fatal(r, err)
	}
}
