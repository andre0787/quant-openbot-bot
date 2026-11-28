package engine

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
)

func TestStepPopulatesMicrostructureFromOrderBook(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	market := &testMarket{price: 100}
	o := New(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}, s, market)

	// Simulate orderbook data arriving via the channel
	ch := make(chan models.OrderBookSnapshot, 1)
	ch <- models.OrderBookSnapshot{
		Symbol:    "BTC-USDC",
		Bids:      []models.DepthLevel{{Price: 99.9, Size: 10}, {Price: 99.8, Size: 20}},
		Asks:      []models.DepthLevel{{Price: 100.1, Size: 8}, {Price: 100.2, Size: 15}},
		Timestamp: time.Now().UTC(),
	}
	o.orderBookCh = ch

	snap, _, _, err := o.Step(context.Background())
	if err != nil {
		t.Fatalf("step failed: %v", err)
	}

	if snap.Microstructure == nil {
		t.Fatal("expected Microstructure to be populated from orderbook data")
	}
	if snap.Microstructure.BestBid != 99.9 {
		t.Fatalf("BestBid = %f, want 99.9", snap.Microstructure.BestBid)
	}
	if snap.Microstructure.BestAsk != 100.1 {
		t.Fatalf("BestAsk = %f, want 100.1", snap.Microstructure.BestAsk)
	}
	if snap.Microstructure.MidPrice != 100.0 {
		t.Fatalf("MidPrice = %f, want 100.0", snap.Microstructure.MidPrice)
	}
	if snap.Microstructure.SpreadBps <= 0 {
		t.Fatalf("SpreadBps = %f, expected positive spread", snap.Microstructure.SpreadBps)
	}
	if snap.Microstructure.Symbol != "BTC-USDC" {
		t.Fatalf("Symbol = %q, want BTC-USDC", snap.Microstructure.Symbol)
	}
}

func TestStepSkipsMicrostructureWhenNoOrderBook(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	market := &testMarket{price: 100}
	o := New(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}, s, market)

	// No orderbook channel set — simulates venue without L2 support
	snap, _, _, err := o.Step(context.Background())
	if err != nil {
		t.Fatalf("step failed: %v", err)
	}

	if snap.Microstructure != nil {
		t.Fatal("expected Microstructure to be nil when no orderbook data available")
	}
}

func TestStepRetainsLastBookSnapshot(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	market := &testMarket{price: 100}
	o := New(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}, s, market)

	// First step with data
	ch := make(chan models.OrderBookSnapshot, 2)
	ch <- models.OrderBookSnapshot{
		Symbol:    "BTC-USDC",
		Bids:      []models.DepthLevel{{Price: 99.9, Size: 10}},
		Asks:      []models.DepthLevel{{Price: 100.1, Size: 8}},
		Timestamp: time.Now().UTC(),
	}
	o.orderBookCh = ch

	snap1, _, _, err := o.Step(context.Background())
	if err != nil {
		t.Fatalf("first step failed: %v", err)
	}
	if snap1.Microstructure == nil {
		t.Fatal("first step should have microstructure")
	}

	// Second step with empty channel — should retain last snapshot
	snap2, _, _, err := o.Step(context.Background())
	if err != nil {
		t.Fatalf("second step failed: %v", err)
	}
	if snap2.Microstructure == nil {
		t.Fatal("second step should retain microstructure from last book snapshot")
	}
	if snap2.Microstructure.BestBid != 99.9 {
		t.Fatalf("retained BestBid = %f, want 99.9", snap2.Microstructure.BestBid)
	}
}

func TestStartOrderBookIsIdempotent(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	market := &testMarket{price: 100}
	o := New(config.Config{Symbol: "BTC-USDC"}, s, market)

	// StartOrderBook with nil Venue should be a no-op
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o.StartOrderBook(ctx)
	o.StartOrderBook(ctx) // second call must not panic or double-subscribe

	if o.orderBookCh != nil {
		t.Fatal("orderBookCh should remain nil when venue doesn't support subscription")
	}
}

func TestStepMicrostructureCVDFromCandles(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	market := &testMarket{price: 100}
	o := New(config.Config{Symbol: "BTC-USDC", MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}, s, market)

	ch := make(chan models.OrderBookSnapshot, 1)
	ch <- models.OrderBookSnapshot{
		Symbol:    "BTC-USDC",
		Bids:      []models.DepthLevel{{Price: 99.9, Size: 10}},
		Asks:      []models.DepthLevel{{Price: 100.1, Size: 8}},
		Timestamp: time.Now().UTC(),
	}
	o.orderBookCh = ch

	snap, _, _, err := o.Step(context.Background())
	if err != nil {
		t.Fatalf("step failed: %v", err)
	}
	if snap.Microstructure == nil {
		t.Fatal("expected microstructure")
	}
	// CVD values come from candle analysis; with uniform test candles they should be zero
	// but the fields must be present (not NaN)
	if snap.Microstructure.CVD1H != snap.Microstructure.CVD1H { // NaN check
		t.Fatal("CVD1H is NaN")
	}
}

// Ensure the existing testMarket still satisfies MarketFeed after changes
var _ MarketFeed = (*testMarket)(nil)

// Compile-time check that Orchestrator has the new fields
func TestOrchestratorHasOrderBookFields(t *testing.T) {
	o := &Orchestrator{}
	_ = o.orderBookCh
	_ = o.lastBookSnap
	_ = decimal.Zero // ensure decimal import is used
}