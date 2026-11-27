package risk

import (
	"math"
	"testing"
)

// TestKellyFractionDecimalPrecision validates that Kelly fraction calculation
// maintains precision with decimal arithmetic for edge cases.
func TestKellyFractionDecimalPrecision(t *testing.T) {
	// Case where float64 would lose precision: very small win rate advantage
	f := KellyFraction(0.5001, 2.0, 0.25)
	if f <= 0 {
		t.Fatalf("expected positive Kelly for slight edge, got %f", f)
	}
	if f > 0.25 {
		t.Fatalf("Kelly should be capped at maxFraction, got %f", f)
	}

	// Boundary: exactly at max fraction cap
	f = KellyFraction(0.75, 3.0, 0.25)
	if f != 0.25 {
		t.Fatalf("expected Kelly capped at 0.25, got %f", f)
	}

	// Negative expectancy with precise values
	f = KellyFraction(0.4999, 1.0, 0.25)
	if f != 0.0 {
		t.Fatalf("expected 0 for negative edge, got %f", f)
	}
}

// TestVolatilityTargetSizeDecimalPrecision validates position sizing precision.
func TestVolatilityTargetSizeDecimalPrecision(t *testing.T) {
	// Standard case: equity=10000, targetVol=1.5%, currentATR=3.0% -> size=5000
	size := VolatilityTargetSize(10000.0, 1.5, 3.0)
	if math.Abs(size-5000.0) > 0.01 {
		t.Fatalf("expected ~5000, got %f", size)
	}

	// Precision test: values that would cause float64 drift
	size = VolatilityTargetSize(12345.67, 2.345, 4.678)
	expected := 12345.67 * (2.345 / 4.678)
	if math.Abs(size-expected)/expected > 0.0001 {
		t.Fatalf("precision loss: expected ~%f, got %f", expected, size)
	}

	// Edge: very small ATR (high vol targeting)
	size = VolatilityTargetSize(1000.0, 0.1, 0.01)
	if size != 10000.0 {
		t.Fatalf("expected 10000 for 10x vol scalar, got %f", size)
	}
}

// TestDrawdownThrottlingDecimalPrecision validates throttle factor precision.
func TestDrawdownThrottlingDecimalPrecision(t *testing.T) {
	// Precise fractional drawdown
	throttle := DrawdownThrottling(1.234567, 3.0)
	expected := (3.0 - 1.234567) / 3.0
	if math.Abs(throttle-expected) > 1e-10 {
		t.Fatalf("precision loss: expected %f, got %f", expected, throttle)
	}

	// Near-zero remaining capacity
	throttle = DrawdownThrottling(2.999999, 3.0)
	if throttle <= 0 || throttle > 0.000001 {
		t.Fatalf("expected near-zero throttle, got %f", throttle)
	}

	// Exact boundary
	throttle = DrawdownThrottling(3.0, 3.0)
	if throttle != 0.0 {
		t.Fatalf("expected 0 at exact limit, got %f", throttle)
	}
}

// TestCostAwareGateDecimalPrecision validates friction gate precision.
func TestCostAwareGateDecimalPrecision(t *testing.T) {
	// Exactly at 2.5x threshold
	friction := 0.0014
	exactThreshold := 2.5 * friction // 0.0035

	// Just below threshold should fail
	if CostAwareGate(exactThreshold-0.0000001, friction) {
		t.Fatal("should reject return just below 2.5x friction")
	}

	// At threshold should pass
	if !CostAwareGate(exactThreshold, friction) {
		t.Fatal("should accept return at exactly 2.5x friction")
	}

	// Just above threshold should pass
	if !CostAwareGate(exactThreshold+0.0000001, friction) {
		t.Fatal("should accept return just above 2.5x friction")
	}

	// Very small friction values
	if !CostAwareGate(0.0000025, 0.000001) {
		t.Fatal("should handle micro-friction values")
	}
}