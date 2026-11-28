package backtest

import (
	"math"
	"testing"
)

func TestDetectFundingArb_Entry(t *testing.T) {
	cfg := DefaultFundingArbConfig()
	cfg.MinSpreadBps = 3.0
	cfg.ZScoreEntry = 1.0
	cfg.LookbackPeriods = 5
	cfg.FeeRateBps = 0.0   // disable friction for detection logic test
	cfg.MinYieldRatio = 0.0 // disable return/cost gate for detection logic test

	// Varying historical spread around ~1bp, then a large spike at the end.
	// The variation ensures non-zero SD so the z-score is computable.
	ratesA := []float64{0.0001, 0.0002, 0.00005, 0.00015, 0.0001, 0.00018, -0.0003}
	ratesB := []float64{0.0002, 0.0001, 0.0002, 0.0001, 0.0002, 0.0001, 0.0004}
	// Historical spreads: -1bp, +1bp, -1.5bp, +0.5bp, -1bp, +0.8bp => mean~-0.2bp, sd~0.9bp
	// Current spread: -3bp - 4bp = -7bp => |7bp| > 3bp MinSpreadBps
	// Z-score of -7bp vs mean~-0.2bp with sd~0.9bp => large magnitude

	sig := DetectFundingArb("BTC-USDT-SWAP", "okx", "lighter", ratesA, ratesB, cfg)
	if sig == nil {
		t.Fatal("expected signal for spread exceeding threshold")
	}
	if sig.SpreadBps < 3.0 {
		t.Errorf("spread bps = %f, want >= 3.0", sig.SpreadBps)
	}
	if sig.Symbol != "BTC-USDT-SWAP" {
		t.Errorf("symbol = %q, want BTC-USDT-SWAP", sig.Symbol)
	}
}

func TestDetectFundingArb_NoSignal(t *testing.T) {
	cfg := DefaultFundingArbConfig()
	cfg.MinSpreadBps = 5.0
	cfg.ZScoreEntry = 1.0
	cfg.LookbackPeriods = 5

	// Small spread: 1 bp
	ratesA := make([]float64, 10)
	ratesB := make([]float64, 10)
	for i := range ratesA {
		ratesA[i] = 0.0001
		ratesB[i] = 0.0002
	}

	sig := DetectFundingArb("ETH-USDT-SWAP", "okx", "lighter", ratesA, ratesB, cfg)
	if sig != nil {
		t.Fatalf("expected no signal for small spread, got %+v", sig)
	}
}

func TestDetectFundingArb_Direction(t *testing.T) {
	cfg := DefaultFundingArbConfig()
	cfg.MinSpreadBps = 1.0
	cfg.ZScoreEntry = 0.5
	cfg.LookbackPeriods = 5
	cfg.FeeRateBps = 0.0    // disable friction for direction logic test
	cfg.MinYieldRatio = 0.0 // disable return/cost gate for direction logic test

	// Varying historical spread, then venue A has much higher rate at the end.
	ratesA := []float64{0.0001, 0.0002, 0.00015, 0.0001, 0.0002, 0.00012, 0.0005}
	ratesB := []float64{0.0001, 0.00015, 0.0001, 0.0002, 0.0001, 0.00018, -0.0002}
	// Historical spreads: 0, +0.5bp, +0.5bp, -1bp, +1bp, -0.6bp => varying
	// Current spread: 5bp - (-2bp) = 7bp => |7bp| > 1bp MinSpreadBps
	// Venue A rate (5bp) > Venue B rate (-2bp) => long B (lighter), short A (okx)

	sig := DetectFundingArb("SOL-USDT-SWAP", "okx", "lighter", ratesA, ratesB, cfg)
	if sig == nil {
		t.Fatal("expected signal")
	}
	if sig.LongVenue != "lighter" {
		t.Errorf("long venue = %q, want lighter (lower rate)", sig.LongVenue)
	}
	if sig.ShortVenue != "okx" {
		t.Errorf("short venue = %q, want okx (higher rate)", sig.ShortVenue)
	}
	if sig.LongRate > sig.ShortRate {
		t.Errorf("long rate %f should be <= short rate %f", sig.LongRate, sig.ShortRate)
	}
}

func TestFundingArbStrategy_Plan(t *testing.T) {
	cfg := DefaultFundingArbConfig()
	cfg.MinSpreadBps = 2.0
	cfg.ZScoreEntry = 1.0
	cfg.LookbackPeriods = 5
	cfg.MaxHoldPeriods = 10
	cfg.FeeRateBps = 0.0   // disable friction for plan logic test
	cfg.MinYieldRatio = 0.0 // disable return/cost gate for plan logic test

	n := 30
	ratesA := make([]float64, n)
	ratesB := make([]float64, n)

	// Phase 1 (0-9): small varying spread around 0 (provides z-score variance)
	for i := 0; i < 10; i++ {
		ratesA[i] = 0.0001 + float64(i%3)*0.00001
		ratesB[i] = 0.0001
	}
	// Phase 2 (10-19): large positive spread (A > B), well above MinSpreadBps
	for i := 10; i < 20; i++ {
		ratesA[i] = 0.0006
		ratesB[i] = 0.0001
	}
	// Phase 3 (20-29): convergence
	for i := 20; i < 30; i++ {
		ratesA[i] = 0.0001
		ratesB[i] = 0.0001
	}

	plan := BuildFundingArbPlan("okx", "lighter", ratesA, ratesB, cfg)
	if len(plan.Targets) != n {
		t.Fatalf("plan length = %d, want %d", len(plan.Targets), n)
	}

	// First LookbackPeriods+1 entries must be flat
	for i := 0; i <= cfg.LookbackPeriods; i++ {
		if plan.Targets[i] != 0 {
			t.Errorf("target[%d] = %d, want 0 (warmup)", i, plan.Targets[i])
		}
	}

	// Should have at least one non-zero target during high-spread phase
	hasEntry := false
	for i := cfg.LookbackPeriods + 1; i < 20; i++ {
		if plan.Targets[i] != 0 {
			hasEntry = true
			break
		}
	}
	if !hasEntry {
		t.Error("expected at least one entry during high-spread phase")
	}

	// After convergence, positions should eventually close
	lastNonZero := -1
	for i := 0; i < n; i++ {
		if plan.Targets[i] != 0 {
			lastNonZero = i
		}
	}
	if lastNonZero >= 29 {
		t.Error("expected position to close before end of convergent phase")
	}
}

func TestShouldExit_Convergence(t *testing.T) {
	cfg := DefaultFundingArbConfig()
	cfg.ExitSpreadBps = 1.0

	if !ShouldExit(0.5, 5.0, 1, 1, 1, cfg) {
		t.Error("expected exit on spread convergence below threshold")
	}
	if ShouldExit(2.0, 5.0, 1, 1, 1, cfg) {
		t.Error("should not exit when spread still above threshold")
	}
}

func TestShouldExit_TimeStop(t *testing.T) {
	cfg := DefaultFundingArbConfig()
	cfg.MaxHoldPeriods = 5
	cfg.ExitSpreadBps = 0.1

	if !ShouldExit(3.0, 5.0, 5, 1, 1, cfg) {
		t.Error("expected exit at max hold periods")
	}
	if !ShouldExit(3.0, 5.0, 10, 1, 1, cfg) {
		t.Error("expected exit beyond max hold periods")
	}
	if ShouldExit(3.0, 5.0, 3, 1, 1, cfg) {
		t.Error("should not exit before max hold periods when spread is wide")
	}
}

func TestShouldExit_Reversal(t *testing.T) {
	cfg := DefaultFundingArbConfig()
	cfg.ExitSpreadBps = 0.1
	cfg.MaxHoldPeriods = 100

	if !ShouldExit(5.0, 5.0, 1, -1, 1, cfg) {
		t.Error("expected exit on spread sign reversal")
	}
	if ShouldExit(5.0, 5.0, 1, 1, 1, cfg) {
		t.Error("should not exit when sign is maintained and spread is wide")
	}
}

func TestEstimateAnnualizedYield(t *testing.T) {
	tests := []struct {
		spreadBps     float64
		periodsPerDay int
		want          float64
	}{
		{1.0, 3, 1.0 / 100.0 * 3 * 365},   // 1 bp * 3x/day * 365
		{5.0, 3, 5.0 / 100.0 * 3 * 365},   // 5 bp
		{0.0, 3, 0.0},                       // zero spread
		{10.0, 0, 0.0},                      // zero periods
		{2.0, 1, 2.0 / 100.0 * 1 * 365},    // 1 settlement/day
	}
	for _, tc := range tests {
		got := EstimateAnnualizedYield(tc.spreadBps, tc.periodsPerDay)
		if math.Abs(got-tc.want) > 0.01 {
			t.Errorf("EstimateAnnualizedYield(%f, %d) = %f, want %f",
				tc.spreadBps, tc.periodsPerDay, got, tc.want)
		}
	}
}

func TestFundingArb_ZScore(t *testing.T) {
	// Constant spread => zero variance => NaN is correct behavior
	ratesAConst := []float64{0.0001, 0.0001, 0.0001, 0.0001, 0.0001, 0.0001, 0.0005}
	ratesBConst := []float64{0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0}
	zConst := SpreadZScore(ratesAConst, ratesBConst, 5)
	if !math.IsNaN(zConst) {
		t.Errorf("expected NaN for constant spread (zero variance), got %f", zConst)
	}

	// Varying historical spread with large current spike => positive z-score
	ratesA := []float64{0.0001, 0.0002, 0.0001, 0.0003, 0.0001, 0.0002, 0.0008}
	ratesB := []float64{0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0}
	z := SpreadZScore(ratesA, ratesB, 5)
	if math.IsNaN(z) {
		t.Fatal("z-score should not be NaN with varying data")
	}
	if z <= 0 {
		t.Errorf("z-score = %f, expected positive (current > mean)", z)
	}
}

func TestFundingArb_EdgeCases(t *testing.T) {
	cfg := DefaultFundingArbConfig()

	// Empty data
	sig := DetectFundingArb("BTC", "a", "b", nil, nil, cfg)
	if sig != nil {
		t.Error("expected nil for empty rates")
	}

	// Single period
	sig = DetectFundingArb("BTC", "a", "b", []float64{0.001}, []float64{0.0}, cfg)
	if sig != nil {
		t.Error("expected nil for single period (insufficient lookback)")
	}

	// Identical rates
	rates := make([]float64, 20)
	for i := range rates {
		rates[i] = 0.0001
	}
	sig = DetectFundingArb("BTC", "a", "b", rates, rates, cfg)
	if sig != nil {
		t.Error("expected nil for identical rates (zero spread)")
	}

	// Z-score with insufficient lookback
	z := SpreadZScore([]float64{0.001}, []float64{0.0}, 5)
	if !math.IsNaN(z) {
		t.Errorf("expected NaN for insufficient data, got %f", z)
	}

	// Plan with empty data
	plan := BuildFundingArbPlan("a", "b", nil, nil, cfg)
	if len(plan.Targets) != 0 {
		t.Errorf("expected empty plan, got %d targets", len(plan.Targets))
	}
}

func TestPassesReturnCostGate(t *testing.T) {
	cfg := DefaultFundingArbConfig()
	// P5-9: Friction = 4 * 2 = 8 bps, min yield ratio = 2.0 => need >= 16 bps
	if PassesReturnCostGate(10.0, cfg) {
		t.Error("10 bps should not pass gate with 8 bps friction * 2.0x")
	}
	if !PassesReturnCostGate(20.0, cfg) {
		t.Error("20 bps should pass gate (20 >= 8*2.0=16)")
	}
	if !PassesReturnCostGate(16.0, cfg) {
		t.Error("16 bps should pass gate (16 >= 16)")
	}
}

func TestDefaultFundingArbConfig_P5_9(t *testing.T) {
	cfg := DefaultFundingArbConfig()
	if cfg.MinYieldRatio != 2.0 {
		t.Errorf("MinYieldRatio = %f, want 2.0 (P5-9)", cfg.MinYieldRatio)
	}
	if cfg.MaxHoldPeriods != 30 {
		t.Errorf("MaxHoldPeriods = %d, want 30 (P5-9)", cfg.MaxHoldPeriods)
	}
}

func TestRollingMeanSpread(t *testing.T) {
	ratesA := []float64{0.0001, 0.0002, 0.0003, 0.0004, 0.0005}
	ratesB := []float64{0.0, 0.0, 0.0, 0.0, 0.0}

	mean := RollingMeanSpread(ratesA, ratesB, 3)
	if math.IsNaN(mean) {
		t.Fatal("expected valid rolling mean")
	}
	// Last 3 spreads: 3bp, 4bp, 5bp => mean = 4bp
	expected := 4.0
	if math.Abs(mean-expected) > 0.01 {
		t.Errorf("rolling mean = %f, want ~%f", mean, expected)
	}

	// Insufficient data.
	meanShort := RollingMeanSpread([]float64{0.0001}, []float64{0.0}, 5)
	if !math.IsNaN(meanShort) {
		t.Errorf("expected NaN for insufficient data, got %f", meanShort)
	}
}

func TestSpreadMeanReversionSignal(t *testing.T) {
	sig, dir := SpreadMeanReversionSignal(10.0, 5.0, 3.0)
	if !sig || dir != 1 {
		t.Errorf("expected signal=true, dir=1 for spread above mean; got sig=%v, dir=%d", sig, dir)
	}

	sig, dir = SpreadMeanReversionSignal(1.0, 5.0, 3.0)
	if !sig || dir != -1 {
		t.Errorf("expected signal=true, dir=-1 for spread below mean; got sig=%v, dir=%d", sig, dir)
	}

	sig, dir = SpreadMeanReversionSignal(5.5, 5.0, 3.0)
	if sig {
		t.Error("expected no signal when deviation < threshold")
	}

	sig, dir = SpreadMeanReversionSignal(5.0, math.NaN(), 3.0)
	if sig {
		t.Error("expected no signal when rolling mean is NaN")
	}
}

func TestAsymmetricFrictionBps(t *testing.T) {
	frictions := DefaultVenueFrictions()

	total := AsymmetricFrictionBps("okx", "lighter", frictions)
	// OKX: 12+12=24, Lighter: 10+10=20 => total = 44
	expected := 44.0
	if math.Abs(total-expected) > 0.01 {
		t.Errorf("asymmetric friction = %f, want %f", total, expected)
	}

	// Unknown venue falls back to 4 bps.
	totalUnknown := AsymmetricFrictionBps("unknown", "lighter", frictions)
	// unknown: 4, lighter: 20 => total = 24
	if math.Abs(totalUnknown-24.0) > 0.01 {
		t.Errorf("friction with unknown venue = %f, want 24.0", totalUnknown)
	}
}

func TestPassesAsymmetricReturnCostGate(t *testing.T) {
	frictions := DefaultVenueFrictions()
	// OKX+Lighter friction = 44 bps, yieldRatio = 2.0 => need >= 88 bps
	if PassesAsymmetricReturnCostGate(50.0, "okx", "lighter", 2.0, frictions) {
		t.Error("50 bps should not pass with 44 bps friction * 2.0x")
	}
	if !PassesAsymmetricReturnCostGate(100.0, "okx", "lighter", 2.0, frictions) {
		t.Error("100 bps should pass with 44 bps friction * 2.0x (need 88)")
	}
}

func TestSortSignalsByYield(t *testing.T) {
	signals := []FundingArbSignal{
		{Symbol: "A", ExpectedYield: 10.0},
		{Symbol: "B", ExpectedYield: 50.0},
		{Symbol: "C", ExpectedYield: 30.0},
	}
	SortSignalsByYield(signals)
	if signals[0].Symbol != "B" || signals[1].Symbol != "C" || signals[2].Symbol != "A" {
		t.Errorf("unexpected sort order: %v", signals)
	}
}