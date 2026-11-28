package risk

import (
	"github.com/shopspring/decimal"
	"context"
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
	p.RiskPct = decimal.RequireFromString("-1")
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

func TestMicrostructureGateIntegration(t *testing.T) {
	cfg := config.Config{MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}
	s := models.SystemState{TradingEnabled: true}
	m := models.DailyMetrics{}
	baseSnap := models.MarketSnapshot{
		Symbol:     "BTC-USDC",
		Price:      decimal.NewFromInt(100),
		EquityUSDC: decimal.NewFromInt(10000),
		Indicators: models.TechnicalIndicators{ATR14: 2},
	}
	baseProp := models.AgentProposal{
		Symbol:         "BTC-USDC",
		ProposedAction: "OPEN_LONG",
		Leverage:       decimal.NewFromInt(2),
		RiskPct:        decimal.RequireFromString("0.5"),
		SLATRMult:      decimal.NewFromInt(1),
		TPATRMult:      decimal.NewFromInt(3),
	}

	// Test 1: nil microstructure -> graceful skip, proposal approved
	snap := baseSnap
	snap.Microstructure = nil
	r := Evaluate(context.Background(), cfg, s, m, snap, baseProp)
	if !r.Approved {
		t.Fatalf("expected approval when microstructure is nil, got rejection: %s", r.RejectionReason)
	}

	// Test 2: microstructure with excessive spread -> rejected
	snap2 := baseSnap
	snap2.Microstructure = &models.MicrostructureMetrics{
		Symbol:         "BTC-USDC",
		MidPrice:       100.0,
		SpreadBps:      10.0, // exceeds 5bps gate
		GateSpreadPass: false,
		GateDepthPass:  true,
		GateCVDAligned: true,
		CVD1H:          500.0,
		OrderBook: models.OrderBookImbalance{
			BidDepthUSD05: 500000.0,
			AskDepthUSD05: 500000.0,
		},
	}
	r2 := Evaluate(context.Background(), cfg, s, m, snap2, baseProp)
	if r2.Approved {
		t.Fatal("expected rejection due to excessive spread, got approval")
	}
	if r2.RejectionReason == "" || len(r2.RejectionReason) < 14 || r2.RejectionReason[:14] != "microstructure" {
		t.Fatalf("expected microstructure rejection reason, got: %s", r2.RejectionReason)
	}

	// Test 3: all microstructure gates pass -> approved
	snap3 := baseSnap
	snap3.Microstructure = &models.MicrostructureMetrics{
		Symbol:         "BTC-USDC",
		MidPrice:       100.0,
		SpreadBps:      2.0, // within 5bps
		GateSpreadPass: true,
		GateDepthPass:  true,
		GateCVDAligned: true,
		CVD1H:          500.0, // positive CVD aligns with LONG
		OrderBook: models.OrderBookImbalance{
			BidDepthUSD05: 500000.0,
			AskDepthUSD05: 500000.0,
		},
	}
	r3 := Evaluate(context.Background(), cfg, s, m, snap3, baseProp)
	if !r3.Approved {
		t.Fatalf("expected approval with passing microstructure gates, got rejection: %s", r3.RejectionReason)
	}

	// Test 4: OPEN_SHORT with CVD divergence -> rejected
	shortProp := baseProp
	shortProp.ProposedAction = "OPEN_SHORT"
	snap4 := baseSnap
	snap4.Microstructure = &models.MicrostructureMetrics{
		Symbol:         "BTC-USDC",
		MidPrice:       100.0,
		SpreadBps:      2.0,
		GateSpreadPass: true,
		GateDepthPass:  true,
		GateCVDAligned: false,
		CVD1H:          5000.0, // strong positive CVD conflicts with SHORT
		OrderBook: models.OrderBookImbalance{
			BidDepthUSD05: 500000.0,
			AskDepthUSD05: 500000.0,
		},
	}
	r4 := Evaluate(context.Background(), cfg, s, m, snap4, shortProp)
	if r4.Approved {
		t.Fatal("expected rejection due to CVD divergence on SHORT, got approval")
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
