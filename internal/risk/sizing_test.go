package risk

import (
	"testing"
)

func TestKellyFraction(t *testing.T) {
	// Standard profitable edge: 60% win rate, 1.5 payoff
	f := KellyFraction(0.60, 1.5, 0.25)
	if f <= 0 || f > 0.25 {
		t.Fatalf("expected Kelly between 0 and 0.25, got %f", f)
	}

	// Negative expectancy: 40% win rate, 1.0 payoff -> Kelly <= 0 -> 0.0
	if fZero := KellyFraction(0.40, 1.0, 0.25); fZero != 0.0 {
		t.Fatalf("expected 0 for negative edge, got %f", fZero)
	}

	// Edge cases
	if fZero := KellyFraction(0, 1.5, 0.25); fZero != 0.0 {
		t.Fatalf("expected 0 for 0 win rate, got %f", fZero)
	}
	if fZero := KellyFraction(1.0, 1.5, 0.25); fZero != 0.0 {
		t.Fatalf("expected 0 for 1.0 win rate, got %f", fZero)
	}
	if fZero := KellyFraction(0.5, 0, 0.25); fZero != 0.0 {
		t.Fatalf("expected 0 for 0 payoff, got %f", fZero)
	}
}

func TestVolatilityTargetSize(t *testing.T) {
	equity := 1000.0
	targetVol := 2.0
	currentATR := 4.0 // High vol -> size should be halved

	size := VolatilityTargetSize(equity, targetVol, currentATR)
	if size != 500.0 {
		t.Fatalf("expected 500.0, got %f", size)
	}

	// Zero/negative checks
	if s := VolatilityTargetSize(0, 2.0, 4.0); s != 0 {
		t.Fatalf("expected 0, got %f", s)
	}
	if s := VolatilityTargetSize(1000, 0, 4.0); s != 0 {
		t.Fatalf("expected 0, got %f", s)
	}
	if s := VolatilityTargetSize(1000, 2.0, 0); s != 0 {
		t.Fatalf("expected 0, got %f", s)
	}
}

func TestDrawdownThrottling(t *testing.T) {
	maxDD := 3.0
	// No drawdown -> 1.0
	if th := DrawdownThrottling(0, maxDD); th != 1.0 {
		t.Fatalf("expected 1.0, got %f", th)
	}

	// Halfway to max DD -> 0.5
	if th := DrawdownThrottling(1.5, maxDD); th != 0.5 {
		t.Fatalf("expected 0.5, got %f", th)
	}

	// Max DD reached -> 0.0
	if th := DrawdownThrottling(3.0, maxDD); th != 0.0 {
		t.Fatalf("expected 0.0, got %f", th)
	}

	// Over max DD -> 0.0
	if th := DrawdownThrottling(4.0, maxDD); th != 0.0 {
		t.Fatalf("expected 0.0, got %f", th)
	}
}

func TestCostAwareGate(t *testing.T) {
	totalFriction := 0.0014 // 0.14% (fees + slippage)

	// Expected return 0.40% >= 2.5 * 0.14% (0.35%) -> true
	if !CostAwareGate(0.0040, totalFriction) {
		t.Fatal("expected CostAwareGate to pass")
	}

	// Expected return 0.25% < 0.35% -> false
	if CostAwareGate(0.0025, totalFriction) {
		t.Fatal("expected CostAwareGate to fail")
	}

	// Edge cases
	if CostAwareGate(0, totalFriction) {
		t.Fatal("expected fail for 0 return")
	}
	if CostAwareGate(0.0040, 0) {
		t.Fatal("expected fail for 0 friction")
	}
}
