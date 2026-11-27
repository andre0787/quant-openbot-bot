package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/venues"
)

type fakeManager struct {
	store  *storage.Store
	report venues.Report
	open   func(models.MarketSnapshot, models.AgentProposal) (models.Position, error)
	closed bool
}

func (f *fakeManager) Name() string { return "okx-demo" }
func (f *fakeManager) Account(context.Context) (venues.Account, error) {
	return venues.Account{Equity: 1000}, nil
}
func (f *fakeManager) Reconcile(context.Context, string) (venues.Report, error) {
	return f.report, nil
}
func (f *fakeManager) Status() (venues.Report, string) { return f.report, "" }
func (f *fakeManager) Preflight(context.Context, string) error {
	if f.report.Status == "DRIFT" {
		return errors.New("drift")
	}
	return nil
}
func (f *fakeManager) Equity(context.Context) (float64, error) { return 1000, nil }
func (f *fakeManager) Open(_ context.Context, snap models.MarketSnapshot, p models.AgentProposal, _ models.ProposalResult) (models.Position, error) {
	if f.open != nil {
		return f.open(snap, p)
	}
	pos := models.Position{ID: "v1", Symbol: p.Symbol, Side: "LONG", EntryPrice: snap.Price, Size: decimal.NewFromInt(1), NotionalUSD: snap.Price, Leverage: p.Leverage, StopLoss: decimal.NewFromInt(90), TakeProfit: decimal.NewFromInt(120), Status: "OPEN", OpenedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := f.store.CommitPosition(pos, 0); err != nil {
		return models.Position{}, err
	}
	return pos, nil
}
func (f *fakeManager) CloseAll(context.Context, string) (float64, error) {
	f.closed = true
	pos, err := f.store.GetOpenPosition("BTC-USDC")
	if err != nil || pos == nil {
		return 100, err
	}
	pos.Status = "CLOSED"
	pos.ClosedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return 100, f.store.CommitPosition(*pos, 0)
}
func (f *fakeManager) CancelAll(context.Context, string) error { return nil }
func (f *fakeManager) ScaleOut(context.Context, string, float64, float64) error { return nil }
func (f *fakeManager) CheckTimeStops(context.Context, string) ([]models.Position, error) {
	return nil, nil
}

func TestVenueModeRoutesExecutionAndRejectsGrid(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fm := &fakeManager{store: s, report: venues.Report{Status: "EMPTY"}}
	o := NewWithVenue(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}, s, &testMarket{price: 100}, fm)
	snap, _, _, err := o.Step(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.ExecutionMode != "okx-demo" || snap.Venue != "okx-demo" || snap.Reconciliation != "EMPTY" {
		t.Fatalf("snapshot = %+v", snap)
	}
	r, err := o.ApplyProposal(models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "SET_GRID", Leverage: decimal.NewFromInt(2), RiskPct: decimal.NewFromFloat(0.75), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2), GridSpreadBps: 50})
	if err != nil || r.Approved || r.RejectionReason == "" {
		t.Fatalf("grid must be rejected in venue mode: %+v %v", r, err)
	}
	r, err = o.ApplyProposal(models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(2), RiskPct: decimal.NewFromFloat(0.75), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)})
	if err != nil || !r.Approved || r.ExecutedAction != "OPEN_LONG" {
		t.Fatalf("open = %+v %v", r, err)
	}
	if p, _ := s.GetOpenPosition("BTC-USDC"); p == nil {
		t.Fatal("venue position not recorded")
	}
	r, err = o.ApplyProposal(models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "CLOSE_ALL", Leverage: decimal.NewFromInt(2), RiskPct: decimal.NewFromFloat(0.75), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)})
	if err != nil || !r.Approved || !fm.closed {
		t.Fatalf("close = %+v %v closed=%t", r, err, fm.closed)
	}
	if p, _ := s.GetOpenPosition("BTC-USDC"); p != nil {
		t.Fatal("local position remained open")
	}
}

func TestVenueDriftBlocksOpen(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fm := &fakeManager{store: s, report: venues.Report{Status: "DRIFT", Issues: []string{"untracked venue position"}}}
	o := NewWithVenue(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 1, MaxDailyDDPct: 3}, s, &testMarket{price: 100}, fm)
	if _, _, _, err := o.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r, err := o.ApplyProposal(models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(2), RiskPct: decimal.NewFromInt(1), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)})
	if err != nil {
		t.Fatal(err)
	}
	if r.Approved {
		t.Fatal("drift did not block entry")
	}
}
