package risk

import (
	"testing"
)

func TestDynamicMarginRegimeController(t *testing.T) {
	ctrl := NewDynamicMarginRegimeController()

	// 1. Test Regime Tempestade / Risco Elevado (Defensivo) by ATR > P85
	inputVol := MarketRegimeInput{
		ATRPercentile:  88.5,
		ADX14:          25.0,
		VolumeZScore:   0.8,
		FundingRatePct: 0.01,
	}
	allocVol := ctrl.EvaluateRegime(inputVol)
	if allocVol.Regime != RegimeDefensiveStorm {
		t.Fatalf("expected DEFENSIVE_STORM on ATR > P85, got %s", allocVol.Regime)
	}
	if allocVol.TotalMarginCapPct != 20.0 || allocVol.MinFreeCashPct != 80.0 {
		t.Fatalf("expected 20%% margin cap and 80%% cash, got %f%% and %f%%", allocVol.TotalMarginCapPct, allocVol.MinFreeCashPct)
	}
	if allocVol.TrendMarginPct != 15.0 || allocVol.DCAMarginPct != 5.0 {
		t.Fatalf("expected 15%% trend and 5%% DCA, got %f%% and %f%%", allocVol.TrendMarginPct, allocVol.DCAMarginPct)
	}
	if allocVol.MaxRiskPerTradePct != 0.75 {
		t.Fatalf("expected max risk 0.75%%, got %f%%", allocVol.MaxRiskPerTradePct)
	}

	// 2. Test Defensive by High Funding (|F| >= 0.05%)
	inputFunding := MarketRegimeInput{
		ATRPercentile:  40.0,
		ADX14:          22.0,
		FundingRatePct: 0.065, // > 0.05%
	}
	allocFunding := ctrl.EvaluateRegime(inputFunding)
	if allocFunding.Regime != RegimeDefensiveStorm {
		t.Fatalf("expected DEFENSIVE_STORM on funding 0.065%%, got %s", allocFunding.Regime)
	}

	// Negative funding (|F| >= 0.05%)
	inputFundingNeg := MarketRegimeInput{
		ATRPercentile:  40.0,
		ADX14:          22.0,
		FundingRatePct: -0.052,
	}
	if ctrl.EvaluateRegime(inputFundingNeg).Regime != RegimeDefensiveStorm {
		t.Fatalf("expected DEFENSIVE_STORM on negative funding -0.052%%")
	}

	// 3. Test Defensive by Low ADX (ADX < 18 chop)
	inputChop := MarketRegimeInput{
		ATRPercentile:  30.0,
		ADX14:          14.2, // Chop < 18
		FundingRatePct: 0.01,
	}
	allocChop := ctrl.EvaluateRegime(inputChop)
	if allocChop.Regime != RegimeDefensiveStorm {
		t.Fatalf("expected DEFENSIVE_STORM on ADX 14.2, got %s", allocChop.Regime)
	}

	// 4. Test Regime de Alta Convicção / Expansão
	// ADX >= 30, Triple EMA Bullish (EMA9 > EMA21 > EMA200), Z_vol >= 1.5
	inputExp := MarketRegimeInput{
		ADX14:          34.5,
		ATRPercentile:  55.0,
		VolumeZScore:   1.85,
		EMA9:           62000.0,
		EMA21:          60000.0,
		EMA200:         55000.0,
		FundingRatePct: 0.015,
	}
	allocExp := ctrl.EvaluateRegime(inputExp)
	if allocExp.Regime != RegimeExpansionHighConv {
		t.Fatalf("expected EXPANSION_HIGH_CONVICTION, got %s", allocExp.Regime)
	}
	if allocExp.TotalMarginCapPct != 45.0 || allocExp.MinFreeCashPct != 55.0 {
		t.Fatalf("expected 45%% margin and 55%% free cash, got %f%% and %f%%", allocExp.TotalMarginCapPct, allocExp.MinFreeCashPct)
	}
	if allocExp.TrendMarginPct != 32.0 || allocExp.DCAMarginPct != 13.0 {
		t.Fatalf("expected 32%% trend and 13%% DCA, got %f%% and %f%%", allocExp.TrendMarginPct, allocExp.DCAMarginPct)
	}
	if (allocExp.TrendMarginPct + allocExp.DCAMarginPct) != allocExp.TotalMarginCapPct {
		t.Fatalf("expected sub-budgets to sum to total margin cap: %f", allocExp.TrendMarginPct+allocExp.DCAMarginPct)
	}

	// Bearish alignment in Expansion (EMA9 < EMA21 < EMA200)
	inputExpBear := MarketRegimeInput{
		ADX14:          31.0,
		ATRPercentile:  60.0,
		VolumeZScore:   1.6,
		EMA9:           52000.0,
		EMA21:          55000.0,
		EMA200:         60000.0,
		FundingRatePct: -0.01,
	}
	if ctrl.EvaluateRegime(inputExpBear).Regime != RegimeExpansionHighConv {
		t.Fatalf("expected EXPANSION_HIGH_CONVICTION on bearish alignment")
	}

	// 5. Test Regime Neutro / Padrão (Base Golden Ratio)
	// Normal conditions: ADX = 24, normal volume Z = 0.4, normal ATR = P45, normal funding = 0.01%
	inputNeutral := MarketRegimeInput{
		ADX14:          24.0,
		ATRPercentile:  45.0,
		VolumeZScore:   0.4,
		FundingRatePct: 0.01,
		EMA9:           60000.0,
		EMA21:          59500.0,
		EMA200:         58000.0,
	}
	allocNeutral := ctrl.EvaluateRegime(inputNeutral)
	if allocNeutral.Regime != RegimeNeutralStandard {
		t.Fatalf("expected NEUTRAL_STANDARD, got %s", allocNeutral.Regime)
	}
	if allocNeutral.TotalMarginCapPct != 35.0 || allocNeutral.MinFreeCashPct != 65.0 {
		t.Fatalf("expected 35%% margin and 65%% free cash, got %f%% and %f%%", allocNeutral.TotalMarginCapPct, allocNeutral.MinFreeCashPct)
	}
	if allocNeutral.TrendMarginPct != 25.0 || allocNeutral.DCAMarginPct != 10.0 {
		t.Fatalf("expected 25%% trend and 10%% DCA, got %f%% and %f%%", allocNeutral.TrendMarginPct, allocNeutral.DCAMarginPct)
	}
	if (allocNeutral.TrendMarginPct + allocNeutral.DCAMarginPct) != allocNeutral.TotalMarginCapPct {
		t.Fatalf("expected sub-budgets to sum to total margin cap: %f", allocNeutral.TrendMarginPct+allocNeutral.DCAMarginPct)
	}
}

func TestDynamicMarginGate(t *testing.T) {
	equity := 300.0 // $300 real account reference

	// 1. Defensive: 20% cap = $60 max margin
	allocDef := DynamicMarginAllocation{
		Regime:            RegimeDefensiveStorm,
		TotalMarginCapPct: 20.0,
	}
	if !DynamicMarginGate(0, 50, equity, allocDef) {
		t.Fatal("should allow $50 margin on $60 cap")
	}
	if !DynamicMarginGate(50, 10, equity, allocDef) {
		t.Fatal("should allow reaching exactly $60 margin")
	}
	if DynamicMarginGate(55, 10, equity, allocDef) {
		t.Fatal("should reject exceeding $60 margin cap in defensive regime")
	}

	// 2. Neutral: 35% cap = $105 max margin
	allocNeut := DynamicMarginAllocation{
		Regime:            RegimeNeutralStandard,
		TotalMarginCapPct: 35.0,
	}
	if !DynamicMarginGate(90, 15, equity, allocNeut) {
		t.Fatal("should allow reaching exactly $105 margin in neutral regime")
	}
	if DynamicMarginGate(100, 10, equity, allocNeut) {
		t.Fatal("should reject exceeding $105 margin in neutral regime")
	}

	// 3. Expansion: 45% cap = $135 max margin
	allocExp := DynamicMarginAllocation{
		Regime:            RegimeExpansionHighConv,
		TotalMarginCapPct: 45.0,
	}
	if !DynamicMarginGate(125, 10, equity, allocExp) {
		t.Fatal("should allow reaching exactly $135 margin in expansion regime")
	}
	if DynamicMarginGate(130, 10, equity, allocExp) {
		t.Fatal("should reject exceeding $135 margin in expansion regime")
	}

	// Invariant: absolute clamp never exceeds 45.0%
	allocOver := DynamicMarginAllocation{
		Regime:            RegimeExpansionHighConv,
		TotalMarginCapPct: 60.0, // illegal > 45%
	}
	// On $300, 45% is $135. Attempting $140 must be rejected despite 60% configuration
	if DynamicMarginGate(130, 10, equity, allocOver) {
		t.Fatal("should enforce 45% absolute ceiling even if alloc specifies higher")
	}
}

func TestDynamicDCAMarginGate(t *testing.T) {
	equity := 300.0
	maxPerStructurePct := 3.5 // $10.50 on $300

	// Neutral DCA: 10% cap = $30.00
	allocNeut := DynamicMarginAllocation{
		Regime:       RegimeNeutralStandard,
		DCAMarginPct: 10.0,
	}

	// Structure within 3.5% ($10.00) -> Allowed
	if !DynamicDCAMarginGate(0, 10.0, equity, allocNeut, maxPerStructurePct) {
		t.Fatal("should allow $10.00 DCA structure")
	}

	// Structure exceeding 3.5% ($11.00 > $10.50) -> Rejected
	if DynamicDCAMarginGate(0, 11.0, equity, allocNeut, maxPerStructurePct) {
		t.Fatal("should reject structure exceeding 3.5% of equity")
	}

	// Accumulating up to $30.00 total DCA margin (3 structures of $10.00) -> Allowed
	if !DynamicDCAMarginGate(20.0, 10.0, equity, allocNeut, maxPerStructurePct) {
		t.Fatal("should allow reaching $30.00 aggregate DCA margin")
	}

	// Exceeding 10.0% ($31.00 > $30.00) -> Rejected
	if DynamicDCAMarginGate(25.0, 6.0, equity, allocNeut, maxPerStructurePct) {
		t.Fatal("should reject exceeding 10.0% aggregate DCA margin")
	}

	// Defensive DCA: 5% cap = $15.00
	allocDef := DynamicMarginAllocation{
		Regime:       RegimeDefensiveStorm,
		DCAMarginPct: 5.0,
	}
	if !DynamicDCAMarginGate(0, 10.0, equity, allocDef, maxPerStructurePct) {
		t.Fatal("should allow $10 structure under 5% budget")
	}
	if DynamicDCAMarginGate(10.0, 6.0, equity, allocDef, maxPerStructurePct) {
		t.Fatal("should reject exceeding $15.00 defensive DCA budget")
	}
}
