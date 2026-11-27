package papertrader

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"quant-openbot-bot/internal/monitor"
)

func TestTokenMatrix_BreakoutMultiples(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	// ARB (Cluster A: Breakout) -> beMult=1.0, t1Mult=2.0, tpMult=3.0
	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "ARB-USDT-SWAP", Class: "Cripto", OIUSD: 1000000,
				Readings: []monitor.Reading{{
					Status: "Avaliado", Timeframe: "1H",
					Signals: []monitor.Signal{{Strategy: "Donchian 40/20", Side: "LONG", ReferencePrice: 0.1000, ReferenceStop: 0.0900}},
				}},
			},
		},
	}

	_, err := syncFilteredFixture(context.Background(), snap, p, now, []string{"ARB-USDT-SWAP"}, nil)
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}

	pos, exists := p.Positions["ARB-USDT-SWAP"]
	if !exists {
		t.Fatalf("expected ARB position to be opened")
	}

	riskDist := pos.EntryPrice - pos.StopLoss
	expectedBE := pos.EntryPrice + 1.0*riskDist
	expectedT1 := pos.EntryPrice + 2.0*riskDist
	expectedTP := pos.EntryPrice + 3.0*riskDist

	if math.Abs(pos.BreakevenPrice-expectedBE) > 0.001 {
		t.Errorf("ARB BE mismatch: got %f, want %f", pos.BreakevenPrice, expectedBE)
	}
	if math.Abs(pos.Target1Price-expectedT1) > 0.001 {
		t.Errorf("ARB T1 mismatch: got %f, want %f", pos.Target1Price, expectedT1)
	}
	if math.Abs(pos.TakeProfit-expectedTP) > 0.001 {
		t.Errorf("ARB TP mismatch: got %f, want %f", pos.TakeProfit, expectedTP)
	}
}

func TestTokenMatrix_MeanReversionMultiples(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	// HYPE (Cluster B: Mean Reversion) -> beMult=0.75, t1Mult=0, tpMult=1.5
	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "HYPE-USDT-SWAP", Class: "Cripto", OIUSD: 500000,
				Readings: []monitor.Reading{{
					Status: "Avaliado", Timeframe: "15m",
					Signals: []monitor.Signal{{Strategy: "Donchian 40/20", Side: "SHORT", ReferencePrice: 60.0, ReferenceStop: 65.0}},
				}},
			},
		},
	}

	_, err := syncFilteredFixture(context.Background(), snap, p, now, []string{"HYPE-USDT-SWAP"}, nil)
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}

	pos, exists := p.Positions["HYPE-USDT-SWAP"]
	if !exists {
		t.Fatalf("expected HYPE position to be opened")
	}

	riskDist := math.Abs(pos.EntryPrice - pos.StopLoss)
	expectedBE := pos.EntryPrice - 0.75*riskDist
	expectedTP := pos.EntryPrice - 1.5*riskDist

	if math.Abs(pos.BreakevenPrice-expectedBE) > 0.01 {
		t.Errorf("HYPE BE mismatch: got %f, want %f", pos.BreakevenPrice, expectedBE)
	}
	if pos.Target1Price != 0 {
		t.Errorf("HYPE T1 should be 0 (no partials for mean reversion), got %f", pos.Target1Price)
	}
	if math.Abs(pos.TakeProfit-expectedTP) > 0.01 {
		t.Errorf("HYPE TP mismatch: got %f, want %f", pos.TakeProfit, expectedTP)
	}
}

func TestTokenMatrix_LINK_ShortBlocked(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "LINK-USDT-SWAP", Class: "Cripto", OIUSD: 800000,
				Readings: []monitor.Reading{{
					Status: "Avaliado", Timeframe: "1H",
					Signals: []monitor.Signal{{Strategy: "Donchian 40/20", Side: "SHORT", ReferencePrice: 9.0, ReferenceStop: 9.5}},
				}},
			},
		},
	}

	_, err := syncFilteredFixture(context.Background(), snap, p, now, []string{"LINK-USDT-SWAP"}, nil)
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}

	if _, exists := p.Positions["LINK-USDT-SWAP"]; exists {
		t.Fatalf("LINK SHORT should be blocked per preferential Long bias rule")
	}
}

func TestTokenMatrix_NEAR_HysteresisLock(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	// Initial NEAR SHORT position opened 20 minutes ago
	p.Positions["NEAR-USDT-SWAP"] = &Position{
		ID: "POS-NEAR-1", Symbol: "NEAR-USDT-SWAP", Strategy: "Donchian 40/20", Timeframe: "1H",
		Side: "SHORT", EntryTime: now.Add(-20 * time.Minute), EntryPrice: 3.00, StopLoss: 3.20,
		Margin: 10, Leverage: 2, Size: 6.66, CurrentPrice: 2.99, // Move of only 0.33% (< 0.5%)
	}

	// Snapshot receives a reversal to LONG
	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "NEAR-USDT-SWAP", Class: "Cripto",
				Readings: []monitor.Reading{{
					Status: "Avaliado", Timeframe: "1H", ClosePrice: 2.99,
					Signals: []monitor.Signal{{Strategy: "Donchian 40/20", Side: "LONG"}},
				}},
			},
		},
		Quotes: map[string]monitor.Quote{
			"NEAR-USDT-SWAP": {Bid: decimal.NewFromFloat(2.99), Ask: decimal.NewFromFloat(2.99), At: now},
		},
	}

	_, err := SyncFiltered(context.Background(), snap, p, now, []string{"NEAR-USDT-SWAP"}, nil)
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}

	// Since holding time was 20m (< 1h) and move was < 0.5%, NEAR should NOT be closed by reversal!
	pos, exists := p.Positions["NEAR-USDT-SWAP"]
	if !exists {
		t.Fatalf("NEAR position was prematurely closed! Hysteresis lock should prevent flip")
	}
	if pos.Side != "SHORT" {
		t.Fatalf("NEAR position side changed prematurely")
	}
}
