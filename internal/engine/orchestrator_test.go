package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/venues"
)

type testMarket struct {
	price     float64
	synthetic bool
}

func (a *testMarket) FetchCandles(context.Context, string, int) ([]models.Candle, error) {
	c := make([]models.Candle, 250)
	for i := range c {
		c[i] = models.Candle{Timestamp: time.Now().UnixMilli(), Open: a.price, High: a.price + 1, Low: a.price - 1, Close: a.price, Volume: 100}
	}
	return c, nil
}
func (a *testMarket) FetchFundingRate(context.Context, string) float64 { return 0 }
func (a *testMarket) LastFeedSynthetic() bool                          { return a.synthetic }
func (a *testMarket) ExecuteOrder(symbol, side string, price, notional, leverage, sl, tp float64) (models.Position, error) {
	return models.Position{ID: "test-position", Symbol: symbol, Side: side, EntryPrice: decimal.NewFromFloat(price), Size: decimal.NewFromFloat(notional / price), NotionalUSD: decimal.NewFromFloat(notional), Leverage: decimal.NewFromFloat(leverage), StopLoss: decimal.NewFromFloat(sl), TakeProfit: decimal.NewFromFloat(tp), Status: "OPEN", OpenedAt: time.Now().UTC().Format(time.RFC3339Nano)}, nil
}
func (a *testMarket) CalcUnrealizedPnL(p models.Position, price float64) float64 {
	entryF, _ := p.EntryPrice.Float64()
	sizeF, _ := p.Size.Float64()
	return (price - entryF) * sizeF
}
func TestOpensAndStopsPosition(t *testing.T) {
	s, e := storage.Open(":memory:", 1000)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a := &testMarket{price: 100}
	o := New(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}, s, a)
	_, _, _, e = o.Step(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	r, e := o.ApplyProposal(models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(2), RiskPct: decimal.NewFromFloat(0.75), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)})
	if e != nil || !r.Approved {
		t.Fatalf("%+v %v", r, e)
	}
	a.price = 97
	_, _, _, e = o.Step(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.GetOpenPosition("BTC-USDC")
	if e != nil || p != nil {
		t.Fatalf("%+v %v", p, e)
	}
}
func TestSyntheticCannotOpen(t *testing.T) {
	s, e := storage.Open(":memory:", 1000)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	o := New(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 1, MaxDailyDDPct: 3}, s, &testMarket{price: 100, synthetic: true})
	snap, _, _, e := o.Step(context.Background())
	if e != nil || snap.DataSource != "synthetic" {
		t.Fatal(snap, e)
	}
	r, e := o.ApplyProposal(models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(2), RiskPct: decimal.NewFromInt(1), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)})
	if e != nil || r.Approved {
		t.Fatal(r, e)
	}
}

func TestSnapshotIsolationAndKillVisibility(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	o := New(config.Config{Symbol: "BTC-USDC"}, s, &testMarket{price: 100})
	o.last = models.MarketSnapshot{DataSource: "live", OpenPosition: &models.Position{ID: "original"}, Indicators: models.TechnicalIndicators{GridBuyLevels: []float64{99}}}
	snap := o.Snapshot()
	snap.OpenPosition.ID = "changed"
	snap.Indicators.GridBuyLevels[0] = 0
	if got := o.Snapshot(); got.OpenPosition.ID != "original" || got.Indicators.GridBuyLevels[0] != 99 {
		t.Fatal("snapshot exposes mutable state")
	}
	if err = o.Kill(); err != nil {
		t.Fatal(err)
	}
	if !o.Snapshot().KillSwitchActive {
		t.Fatal("kill switch hidden until next market tick")
	}
}

// mockVenue implements VenueManager for testing time-stop and scale-out integration.
type mockVenue struct {
	mu             sync.Mutex
	name           string
	equity         float64
	positions      []venues.Position
	closeAllCalled bool
	scaleOutCalled bool
	timeStopResult []models.Position
	timeStopErr    error
	scaleOutErr    error
	closeAllPrice  float64
	closeAllErr    error
}

func (m *mockVenue) Name() string { return m.name }
func (m *mockVenue) Account(context.Context) (venues.Account, error) {
	return venues.Account{Equity: m.equity, Positions: m.positions}, nil
}
func (m *mockVenue) Reconcile(context.Context, string) (venues.Report, error) {
	return venues.Report{Status: "OK"}, nil
}
func (m *mockVenue) Status() (venues.Report, string) {
	return venues.Report{Status: "OK"}, ""
}
func (m *mockVenue) Preflight(context.Context, string) error { return nil }
func (m *mockVenue) Equity(context.Context) (float64, error) { return m.equity, nil }
func (m *mockVenue) Open(context.Context, models.MarketSnapshot, models.AgentProposal, models.ProposalResult) (models.Position, error) {
	return models.Position{}, errors.New("not implemented")
}
func (m *mockVenue) CloseAll(context.Context, string) (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeAllCalled = true
	return m.closeAllPrice, m.closeAllErr
}
func (m *mockVenue) CancelAll(context.Context, string) error { return nil }
func (m *mockVenue) ScaleOut(context.Context, string, float64, float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scaleOutCalled = true
	return m.scaleOutErr
}
func (m *mockVenue) CheckTimeStops(context.Context, string) ([]models.Position, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.timeStopResult, m.timeStopErr
}

func TestStepTimeStopTriggered(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	mv := &mockVenue{
		name:           "test-venue",
		equity:         10000,
		closeAllPrice:  100.0,
		timeStopResult: []models.Position{{ID: "ts-1", Symbol: "BTC-USDC", Side: "LONG", OpenedAt: "2025-01-01T00:00:00Z"}},
	}

	market := &testMarket{price: 100}
	o := NewWithVenue(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 5}, s, market, mv)

	// Seed a position so the orchestrator has something to close.
	pos := models.Position{
		ID: "ts-1", Symbol: "BTC-USDC", Side: "LONG",
		EntryPrice: decimal.NewFromFloat(100), Size: decimal.NewFromFloat(1),
		NotionalUSD: decimal.NewFromFloat(100), StopLoss: decimal.NewFromFloat(95),
		TakeProfit: decimal.NewFromFloat(110), Status: "OPEN",
		OpenedAt: "2025-01-01T00:00:00Z",
	}
	if err := s.CommitPosition(pos, 0); err != nil {
		t.Fatal(err)
	}

	_, _, _, err = o.Step(context.Background())
	if err != nil {
		t.Fatalf("step failed: %v", err)
	}

	mv.mu.Lock()
	closed := mv.closeAllCalled
	mv.mu.Unlock()
	if !closed {
		t.Fatal("expected CloseAll to be called on time-stop trigger")
	}

	remaining, err := s.GetOpenPosition("BTC-USDC")
	if err != nil {
		t.Fatal(err)
	}
	if remaining != nil {
		t.Fatal("position should be closed after time-stop")
	}
}

func TestStepScaleOutTriggered(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	mv := &mockVenue{
		name:   "test-venue",
		equity: 10000,
		positions: []venues.Position{{Symbol: "BTC-USDC", Side: "LONG", Size: 2}},
	}

	// Price at 107.5 => currentReturn = 7.5, riskPerUnit = 5, targetReturn = 7.5 (1.5R)
	market := &testMarket{price: 107.5}
	o := NewWithVenue(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 5}, s, market, mv)

	pos := models.Position{
		ID: "so-1", Symbol: "BTC-USDC", Side: "LONG",
		EntryPrice: decimal.NewFromFloat(100), Size: decimal.NewFromFloat(2),
		NotionalUSD: decimal.NewFromFloat(200), StopLoss: decimal.NewFromFloat(95),
		TakeProfit: decimal.NewFromFloat(115), Status: "OPEN",
		OpenedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := s.CommitPosition(pos, 0); err != nil {
		t.Fatal(err)
	}

	_, _, _, err = o.Step(context.Background())
	if err != nil {
		t.Fatalf("step failed: %v", err)
	}

	mv.mu.Lock()
	scaled := mv.scaleOutCalled
	mv.mu.Unlock()
	if !scaled {
		t.Fatal("expected ScaleOut to be called when price hits 1.5R")
	}
}

func TestStepNoTimeStopOrScaleOut(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	mv := &mockVenue{
		name:           "test-venue",
		equity:         10000,
		positions:      []venues.Position{{Symbol: "BTC-USDC", Side: "LONG", Size: 1}},
		timeStopResult: nil, // no expired positions
	}

	// Price at 101 => currentReturn = 1, riskPerUnit = 5, targetReturn = 7.5 => not triggered
	market := &testMarket{price: 101}
	o := NewWithVenue(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 5}, s, market, mv)

	pos := models.Position{
		ID: "no-1", Symbol: "BTC-USDC", Side: "LONG",
		EntryPrice: decimal.NewFromFloat(100), Size: decimal.NewFromFloat(1),
		NotionalUSD: decimal.NewFromFloat(100), StopLoss: decimal.NewFromFloat(95),
		TakeProfit: decimal.NewFromFloat(115), Status: "OPEN",
		OpenedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := s.CommitPosition(pos, 0); err != nil {
		t.Fatal(err)
	}

	_, _, _, err = o.Step(context.Background())
	if err != nil {
		t.Fatalf("step failed: %v", err)
	}

	mv.mu.Lock()
	closed := mv.closeAllCalled
	scaled := mv.scaleOutCalled
	mv.mu.Unlock()
	if closed {
		t.Fatal("CloseAll should NOT be called when no time-stop triggered")
	}
	if scaled {
		t.Fatal("ScaleOut should NOT be called when price below 1.5R")
	}

	remaining, err := s.GetOpenPosition("BTC-USDC")
	if err != nil {
		t.Fatal(err)
	}
	if remaining == nil {
		t.Fatal("position should still be open")
	}
}
