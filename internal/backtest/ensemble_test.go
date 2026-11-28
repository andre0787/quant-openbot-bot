package backtest

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

// mockStrategy is a simple strategy that returns a fixed target for testing.
type mockStrategy struct {
	name   string
	target int
}

func (m *mockStrategy) Name() string { return m.name }
func (m *mockStrategy) Plan(bars []models.Candle) Plan {
	target := make([]int, len(bars))
	stopFrac := make([]float64, len(bars))
	for i := range bars {
		target[i] = m.target
		stopFrac[i] = 0.02 // 2% stop
	}
	return Plan{Name: m.name, Target: target, StopFrac: stopFrac}
}

func generateTestBars(n int) []models.Candle {
	bars := make([]models.Candle, n)
	basePrice := 100.0
	for i := 0; i < n; i++ {
		price := basePrice + float64(i)*0.5
		bars[i] = models.Candle{
			Timestamp: int64(1700000000000 + i*3600000),
			Open:      price,
			High:      price + 1.0,
			Low:       price - 1.0,
			Close:     price + 0.2,
			Volume:    1000 + float64(i%10)*100,
		}
	}
	return bars
}

func TestEnsembleStrategy_Name(t *testing.T) {
	strategies := []Strategy{
		&mockStrategy{name: "strat_a", target: 1},
		&mockStrategy{name: "strat_b", target: -1},
	}
	ens := NewEnsembleStrategy("test_ensemble", strategies, nil)
	if ens.Name() != "test_ensemble" {
		t.Errorf("expected name 'test_ensemble', got '%s'", ens.Name())
	}
}

func TestEnsembleStrategy_Plan_EmptyBars(t *testing.T) {
	strategies := []Strategy{&mockStrategy{name: "a", target: 1}}
	ens := NewEnsembleStrategy("empty", strategies, nil)
	plan := ens.Plan(nil)
	if len(plan.Target) != 0 {
		t.Errorf("expected empty plan for nil bars, got %d targets", len(plan.Target))
	}
}

func TestEnsembleStrategy_Plan_NoStrategies(t *testing.T) {
	ens := NewEnsembleStrategy("no_strats", nil, nil)
	bars := generateTestBars(50)
	plan := ens.Plan(bars)
	if len(plan.Target) != 0 {
		t.Errorf("expected empty plan for no strategies, got %d targets", len(plan.Target))
	}
}

func TestEnsembleStrategy_Plan_UnanimousLong(t *testing.T) {
	strategies := []Strategy{
		&mockStrategy{name: "trend_following", target: 1},
		&mockStrategy{name: "mean_reversion_grid", target: 1},
		&mockStrategy{name: "breakout", target: 1},
	}
	ens := NewEnsembleStrategy("all_long", strategies, nil)
	bars := generateTestBars(100)
	plan := ens.Plan(bars)

	if len(plan.Target) != len(bars) {
		t.Fatalf("expected %d targets, got %d", len(bars), len(plan.Target))
	}

	// After warmup period, all signals should be long (1).
	warmup := atrPeriod + 1
	for i := warmup; i < len(plan.Target); i++ {
		if plan.Target[i] != 1 {
			t.Errorf("bar %d: expected target 1, got %d", i, plan.Target[i])
			break
		}
	}
}

func TestEnsembleStrategy_Plan_MixedSignals(t *testing.T) {
	// Two strategies disagree: one long, one short. With equal weights in neutral,
	// the weighted average should be near zero (flat).
	strategies := []Strategy{
		&mockStrategy{name: "trend_following", target: 1},
		&mockStrategy{name: "mean_reversion_grid", target: -1},
		&mockStrategy{name: "breakout", target: 0},
	}
	customWeights := map[risk.DynamicRegimeType][]models.StrategyWeight{
		risk.RegimeNeutralStandard: {
			{Name: "trend_following", Weight: decimal.RequireFromString("0.40")},
			{Name: "mean_reversion_grid", Weight: decimal.RequireFromString("0.30")},
			{Name: "breakout", Weight: decimal.RequireFromString("0.30")},
		},
	}
	ens := NewEnsembleStrategy("mixed", strategies, customWeights)
	bars := generateTestBars(100)
	plan := ens.Plan(bars)

	if len(plan.Target) != len(bars) {
		t.Fatalf("expected %d targets, got %d", len(bars), len(plan.Target))
	}

	// Weighted signal: 0.4*1 + 0.3*(-1) + 0.3*0 = 0.1 -> rounds to 0 (flat)
	warmup := atrPeriod + 1
	flatCount := 0
	for i := warmup; i < len(plan.Target); i++ {
		if plan.Target[i] == 0 {
			flatCount++
		}
	}
	// Most bars should be flat given the mixed signals.
	if flatCount < (len(bars)-warmup)/2 {
		t.Errorf("expected mostly flat signals from mixed strategies, got only %d/%d flat",
			flatCount, len(bars)-warmup)
	}
}

func TestEnsembleStrategy_Plan_StopFracPopulated(t *testing.T) {
	// Use custom weights that include the strategy name so weight lookup succeeds.
	customWeights := map[risk.DynamicRegimeType][]models.StrategyWeight{
		risk.RegimeNeutralStandard: {
			{Name: "trend_following", Weight: decimal.RequireFromString("1.0")},
		},
	}
	strategies := []Strategy{
		&mockStrategy{name: "trend_following", target: 1},
	}
	ens := NewEnsembleStrategy("stop_test", strategies, customWeights)
	bars := generateTestBars(100)
	plan := ens.Plan(bars)

	warmup := atrPeriod + 1
	hasStop := false
	for i := warmup; i < len(plan.StopFrac); i++ {
		if plan.StopFrac[i] > 0 {
			hasStop = true
			break
		}
	}
	if !hasStop {
		t.Error("expected at least some non-zero stop fractions after warmup")
	}
}

func TestEnsembleStrategy_ImplementsStrategyInterface(t *testing.T) {
	var s Strategy = NewEnsembleStrategy("iface_test", nil, nil)
	if s.Name() != "iface_test" {
		t.Errorf("interface check failed: name = %s", s.Name())
	}
}

func TestRoundToDirection(t *testing.T) {
	tests := []struct {
		signal   float64
		expected int
	}{
		{0.5, 1},
		{0.34, 1},
		{0.33, 0},
		{0.0, 0},
		{-0.33, 0},
		{-0.34, -1},
		{-1.0, -1},
	}
	for _, tt := range tests {
		got := roundToDirection(tt.signal)
		if got != tt.expected {
			t.Errorf("roundToDirection(%f): expected %d, got %d", tt.signal, tt.expected, got)
		}
	}
}

func TestComputeATRSeries(t *testing.T) {
	bars := generateTestBars(50)
	atr := computeATRSeries(bars, 14)
	if len(atr) != len(bars) {
		t.Fatalf("ATR series length %d != bars length %d", len(atr), len(bars))
	}
	// ATR should be positive for valid bars.
	for i, v := range atr {
		if v <= 0 {
			t.Errorf("bar %d: ATR = %f, expected positive", i, v)
			break
		}
	}
}

func TestComputePercentile(t *testing.T) {
	data := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	pct := computePercentile(data, 5)
	if pct < 40 || pct > 60 {
		t.Errorf("percentile of 5 in [1..10]: expected ~50, got %f", pct)
	}
}

func TestIsTripleAligned(t *testing.T) {
	if !isTripleAligned(110, 105, 100) {
		t.Error("expected bullish alignment")
	}
	if !isTripleAligned(90, 95, 100) {
		t.Error("expected bearish alignment")
	}
	if isTripleAligned(105, 100, 110) {
		t.Error("mixed EMAs should not be aligned")
	}
	if isTripleAligned(0, 100, 100) {
		t.Error("zero EMA should not be aligned")
	}
}

func TestEnsembleStrategy_WFACompatible(t *testing.T) {
	// Verify EnsembleStrategy can be used with WalkForwardAnalysis.
	strategies := []Strategy{
		&mockStrategy{name: "trend_following", target: 1},
		&mockStrategy{name: "breakout", target: 0},
	}
	ens := NewEnsembleStrategy("wfa_test", strategies, nil)

	// Generate enough bars for WFA: need >= 3 complete windows.
	// Window = IS(30d) + OOS(10d) = 40d = 960 bars; 3 windows = 2880 bars minimum.
	bars := generateTestBars(3000)

	results, err := WalkForwardAnalysis(context.Background(), WalkForwardConfig{
		InSampleDays:  30,
		OutSampleDays: 10,
		StepDays:      10,
		MinTrades:     0,
	}, bars, func(candles []models.Candle) Plan {
		return ens.Plan(candles)
	})

	if err != nil {
		t.Fatalf("WFA with ensemble failed: %v", err)
	}
	if len(results) < 3 {
		t.Errorf("expected >= 3 WFA windows, got %d", len(results))
	}
}