package engine

import (
	"context"
	"testing"
	"time"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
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
	return models.Position{ID: "test-position", Symbol: symbol, Side: side, EntryPrice: price, Size: notional / price, NotionalUSD: notional, Leverage: leverage, StopLoss: sl, TakeProfit: tp, Status: "OPEN", OpenedAt: time.Now().UTC().Format(time.RFC3339Nano)}, nil
}
func (a *testMarket) CalcUnrealizedPnL(p models.Position, price float64) float64 {
	return (price - p.EntryPrice) * p.Size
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
	r, e := o.ApplyProposal(models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "OPEN_LONG", Leverage: 2, RiskPct: 0.75, SLATRMult: 1, TPATRMult: 2})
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
	r, e := o.ApplyProposal(models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "OPEN_LONG", Leverage: 2, RiskPct: 1, SLATRMult: 1, TPATRMult: 2})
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
