package risk

import (
	"github.com/shopspring/decimal"
	"context"
	"math"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"testing"
)

func TestGuardian(t *testing.T) {
	cfg := config.Config{MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}
	s := models.SystemState{TradingEnabled: true}
	m := models.DailyMetrics{}
	snap := models.MarketSnapshot{Symbol: "BTC-USDC", Price: decimal.NewFromInt(100), EquityUSDC: decimal.NewFromInt(1000), Indicators: models.TechnicalIndicators{ATR14: 2}}
	p := models.AgentProposal{Symbol: snap.Symbol, ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(3), RiskPct: decimal.RequireFromString("0.75"), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)}
	r := Evaluate(context.Background(), cfg, s, m, snap, p)
	if !r.Approved || !r.PositionSizeUSD.Equal(decimal.NewFromInt(375)) || !r.StopLossPrice.Equal(decimal.NewFromInt(98)) || !r.TakeProfitPrice.Equal(decimal.NewFromInt(104)) {
		t.Fatal(r)
	}
	p.Leverage = decimal.NewFromInt(10)
	if !Evaluate(context.Background(), cfg, s, m, snap, p).Approved || ClampLeverage(cfg, number(p.Leverage)) != 3 {
		t.Fatal("leverage not clamped")
	}
	p.Leverage = decimal.NewFromInt(3)
	m.MaxDrawdownPct = decimal.NewFromInt(3)
	if Evaluate(context.Background(), cfg, s, m, snap, p).Approved {
		t.Fatal("drawdown accepted")
	}
	m.MaxDrawdownPct = decimal.Zero
	s.KillSwitchActive = true
	if Evaluate(context.Background(), cfg, s, m, snap, p).Approved {
		t.Fatal("kill switch accepted")
	}
	s.KillSwitchActive = false
	p.RiskPct = decimal.NewFromFloat(math.NaN())
	if Evaluate(context.Background(), cfg, s, m, snap, p).Approved {
		t.Fatal("NaN accepted")
	}
}

func TestCloseRemainsAvailableDuringRiskLock(t *testing.T) {
	r := Evaluate(context.Background(), config.Config{}, models.SystemState{KillSwitchActive: true}, models.DailyMetrics{MaxDrawdownPct: decimal.NewFromInt(4)}, models.MarketSnapshot{Symbol: "BTC-USDC"}, models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "CLOSE_ALL"})
	if !r.Approved {
		t.Fatal(r)
	}
}

func TestMaxMarginAllocationGate(t *testing.T) {
	// Equity $1000, 25% max margin allocation ($250)
	equity := 1000.0
	maxMarginPct := 25.0

	// 0 allocated, adding $10 -> allowed (10 <= 250)
	if !MaxMarginAllocationGate(0, 10, equity, maxMarginPct) {
		t.Fatal("should allow $10 margin on $1000 equity")
	}

	// $240 allocated, adding $10 -> allowed (250 <= 250)
	if !MaxMarginAllocationGate(240, 10, equity, maxMarginPct) {
		t.Fatal("should allow reaching exactly $250 margin")
	}

	// $245 allocated, adding $10 -> rejected (255 > 250)
	if MaxMarginAllocationGate(245, 10, equity, maxMarginPct) {
		t.Fatal("should reject exceeding 25% margin allocation")
	}

	// Test fraction format (0.25 instead of 25.0)
	if !MaxMarginAllocationGate(240, 10, equity, 0.25) {
		t.Fatal("should support 0.25 ratio format")
	}
	if MaxMarginAllocationGate(245, 10, equity, 0.25) {
		t.Fatal("should reject exceeding 0.25 ratio format")
	}

	// Zero or negative equity/margin limit
	if MaxMarginAllocationGate(0, 10, 0, maxMarginPct) {
		t.Fatal("should reject with 0 equity")
	}
	if MaxMarginAllocationGate(0, 10, equity, 0) {
		t.Fatal("should reject with 0 max margin pct")
	}
}

func TestDCAMarginGateAndSymbols(t *testing.T) {
	equity := 1000.0
	maxDCAMarginPct := 7.0
	maxPerStructurePct := 3.5

	// Check approved symbols
	for _, sym := range []string{"SOL-USDT-SWAP", "NEAR-USDT-SWAP", "BTC-USDT-SWAP", "ETH-USDT-SWAP", "SUI-USDT-SWAP"} {
		if !IsApprovedDCASymbol(sym) {
			t.Fatalf("expected %s to be approved for DCA", sym)
		}
	}
	if IsApprovedDCASymbol("DOGE-USDT-SWAP") {
		t.Fatal("DOGE should not be approved for production DCA")
	}

	// 1 structure of $35 (3.5%) -> Allowed
	if !DCAMarginGate(0, 35, equity, maxDCAMarginPct, maxPerStructurePct) {
		t.Fatal("should allow $35 DCA margin")
	}

	// 2nd structure of $35 (reaches $70 total = 7.0%) -> Allowed
	if !DCAMarginGate(35, 35, equity, maxDCAMarginPct, maxPerStructurePct) {
		t.Fatal("should allow reaching exactly $70 (7.0%) DCA margin")
	}

	// Single structure exceeding 3.5% ($36) -> Rejected
	if DCAMarginGate(0, 36, equity, maxDCAMarginPct, maxPerStructurePct) {
		t.Fatal("should reject structure exceeding 3.5% margin")
	}

	// Exceeding 7.0% total DCA margin ($75) -> Rejected
	if DCAMarginGate(35, 36, equity, maxDCAMarginPct, maxPerStructurePct) {
		t.Fatal("should reject exceeding 7.0% total DCA margin")
	}
}
