package risk

import (
	"github.com/shopspring/decimal"
	"context"
	"math"
	"testing"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
)

// TestMaxMarginAllocationGateDecimalPrecision validates margin gate precision with decimal arithmetic.
func TestMaxMarginAllocationGateDecimalPrecision(t *testing.T) {
	equity := 10000.0
	maxPct := 25.0 // 25% = $2500 limit

	// Exactly at boundary: $2490 + $10 = $2500 (should pass with epsilon)
	if !MaxMarginAllocationGate(2490, 10, equity, maxPct) {
		t.Fatal("should allow reaching exactly the limit")
	}

	// Just over boundary: $2490 + $11 = $2501 (should fail)
	if MaxMarginAllocationGate(2490, 11, equity, maxPct) {
		t.Fatal("should reject exceeding the limit by $1")
	}

	// Precision test with fractional values
	if !MaxMarginAllocationGate(2499.999, 0.001, equity, maxPct) {
		t.Fatal("should handle micro-allocations at boundary")
	}

	// Ratio format (0.25 instead of 25.0)
	if !MaxMarginAllocationGate(2400, 100, equity, 0.25) {
		t.Fatal("should support ratio format at boundary")
	}
}

// TestDCAMarginGateDecimalPrecision validates DCA margin budget precision.
func TestDCAMarginGateDecimalPrecision(t *testing.T) {
	equity := 10000.0
	maxDCA := 7.0    // 7% = $700 total
	maxStruct := 3.5 // 3.5% = $350 per structure

	// Exactly at structure limit
	if !DCAMarginGate(0, 350, equity, maxDCA, maxStruct) {
		t.Fatal("should allow exactly 3.5% per structure")
	}

	// Just over structure limit
	if DCAMarginGate(0, 350.01, equity, maxDCA, maxStruct) {
		t.Fatal("should reject structure exceeding 3.5%")
	}

	// Multiple structures reaching aggregate limit
	if !DCAMarginGate(350, 350, equity, maxDCA, maxStruct) {
		t.Fatal("should allow two structures reaching 7% total")
	}

	// Exceeding aggregate after valid first structure
	if DCAMarginGate(350, 350.01, equity, maxDCA, maxStruct) {
		t.Fatal("should reject exceeding 7% aggregate")
	}

	// Micro-precision at boundary
	if !DCAMarginGate(699.999, 0.001, equity, maxDCA, maxStruct) {
		t.Fatal("should handle micro-margins at aggregate boundary")
	}
}

// TestEvaluateDecimalPrecision validates that Evaluate produces precise stop/target/notional.
func TestEvaluateDecimalPrecision(t *testing.T) {
	cfg := config.Config{MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}
	state := models.SystemState{TradingEnabled: true}
	metrics := models.DailyMetrics{}
	snap := models.MarketSnapshot{
		Symbol:     "BTC-USDC",
		Price:      100000.0,
		EquityUSDC: 10000.0,
		Indicators: models.TechnicalIndicators{ATR14: 1500.0},
	}
	prop := models.AgentProposal{
		Symbol:         snap.Symbol,
		ProposedAction: "OPEN_LONG",
		Leverage:       2,
		RiskPct:        0.5,
		SLATRMult:      1.5,
		TPATRMult:      3.0,
	}

	result := Evaluate(context.Background(), cfg, state, metrics, snap, prop)
	if !result.Approved {
		t.Fatalf("expected approval, got rejection: %s", result.RejectionReason)
	}

	// Stop should be price - (ATR * SL_mult) = 100000 - (1500 * 1.5) = 97750
	expectedStop := 100000.0 - (1500.0 * 1.5)
	if math.Abs(result.StopLossPrice-expectedStop) > 0.01 {
		t.Fatalf("stop precision: expected %f, got %f", expectedStop, result.StopLossPrice)
	}

	// Target should be price + (ATR * TP_mult) = 100000 + (1500 * 3.0) = 104500
	expectedTarget := 100000.0 + (1500.0 * 3.0)
	if math.Abs(result.TakeProfitPrice-expectedTarget) > 0.01 {
		t.Fatalf("target precision: expected %f, got %f", expectedTarget, result.TakeProfitPrice)
	}

	// Notional should be positive and finite
	if result.PositionSizeUSD <= 0 || !finite(result.PositionSizeUSD) {
		t.Fatalf("invalid notional: %f", result.PositionSizeUSD)
	}
}

// TestClampLeveragePreservesBehavior validates ClampLeverage unchanged behavior.
func TestClampLeveragePreservesBehavior(t *testing.T) {
	cfg := config.Config{MaxLeverage: 5}

	// Below ceiling
	if got := ClampLeverage(cfg, 3); got != 3 {
		t.Fatalf("expected 3, got %f", got)
	}

	// Above ceiling
	if got := ClampLeverage(cfg, 10); got != 5 {
		t.Fatalf("expected clamped to 5, got %f", got)
	}

	// NaN passthrough
	nan := math.NaN()
	if got := ClampLeverage(cfg, nan); !math.IsNaN(got) {
		t.Fatalf("expected NaN passthrough, got %f", got)
	}
}