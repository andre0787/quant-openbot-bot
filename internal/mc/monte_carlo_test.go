package mc

import (
	"math/rand"
	"testing"
)

func generateSyntheticTrades(count int, winRate float64, avgWin, avgLoss, fee float64) []Trade {
	r := rand.New(rand.NewSource(12345))
	trades := make([]Trade, count)
	for i := 0; i < count; i++ {
		isWin := r.Float64() < winRate
		pnl := -avgLoss
		if isWin {
			pnl = avgWin
		}
		trades[i] = Trade{
			PnL:       pnl - fee,
			ReturnPct: pnl / 100.0,
			Fee:       fee,
			Slippage:  0.02,
			HoldBars:  12,
		}
	}
	return trades
}

func TestMonteCarloSimulation(t *testing.T) {
	// 100 trades with 55% win rate, 2:1 profit ratio
	trades := generateSyntheticTrades(100, 0.55, 3.0, 1.5, 0.1)

	cfg := Config{
		Runs:        1000,
		BlockSize:   5,
		CostMult:    2.0,
		InitialBank: 1000.0,
		Seed:        999,
	}

	res, err := RunSimulation(trades, cfg)
	if err != nil {
		t.Fatalf("RunSimulation failed: %v", err)
	}

	if res.Runs != 1000 {
		t.Fatalf("expected 1000 runs, got %d", res.Runs)
	}
	if res.MeanPnL <= 0 {
		t.Fatalf("expected positive mean PnL, got %f", res.MeanPnL)
	}
	if res.ProfitFactorMean <= 1.0 {
		t.Fatalf("expected profit factor > 1.0, got %f", res.ProfitFactorMean)
	}
	if res.PBO > 0.30 {
		t.Fatalf("PBO unexpectedly high: %f", res.PBO)
	}

	// Verify Cost Stress Logic
	stressed := ApplyCostStress(trades, 2.0)
	if len(stressed) != len(trades) {
		t.Fatalf("length mismatch in stressed trades")
	}
	if stressed[0].Fee != trades[0].Fee*2.0 {
		t.Fatalf("expected fee 2x, got %f", stressed[0].Fee)
	}
}

func TestBlockBootstrap(t *testing.T) {
	trades := generateSyntheticTrades(20, 0.5, 2.0, 1.0, 0.05)
	r := rand.New(rand.NewSource(42))

	sampled := BlockBootstrap(trades, 30, 4, r)
	if len(sampled) != 30 {
		t.Fatalf("expected 30 sampled trades, got %d", len(sampled))
	}
}
