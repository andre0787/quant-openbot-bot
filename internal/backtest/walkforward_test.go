package backtest

import (
	"context"
	"math"
	"testing"
	"time"

	"quant-openbot-bot/internal/models"
)

// makeCandles generates n hourly candles starting from baseTime with a simple
// random walk pattern seeded by the index for deterministic testing.
func makeCandles(n int, baseTime time.Time) []models.Candle {
	candles := make([]models.Candle, n)
	price := 100.0
	for i := 0; i < n; i++ {
		// Deterministic price movement based on index.
		change := math.Sin(float64(i)*0.1) * 2.0
		price += change
		if price < 10 {
			price = 10
		}
		candles[i] = models.Candle{
			Timestamp: baseTime.Add(time.Duration(i) * time.Hour).UnixMilli(),
			Open:      price - 0.5,
			High:      price + 1.0,
			Low:       price - 1.0,
			Close:     price,
			Volume:    1000,
		}
	}
	return candles
}

// simpleTrendStrategy returns a Plan that goes long when close > open and
// short otherwise, with a fixed stop fraction. Used as a test harness strategy.
func simpleTrendStrategy(bars []models.Candle) Plan {
	n := len(bars)
	target := make([]int, n)
	stopFrac := make([]float64, n)
	for i := range bars {
		if bars[i].Close > bars[i].Open {
			target[i] = 1
		} else if bars[i].Close < bars[i].Open {
			target[i] = -1
		}
		stopFrac[i] = 0.02 // 2% stop
	}
	return Plan{Name: "simple_trend", Target: target, StopFrac: stopFrac}
}

func TestWalkForwardAnalysis_SufficientData(t *testing.T) {
	// 90 days IS + 30 days OOS = 120 days per window at 24 bars/day = 2880 bars
	// Need at least 3 windows: 3 * 2880 = 8640 bars minimum
	// With step of 30 days (720 bars), we get more windows from longer data.
	baseTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := makeCandles(10000, baseTime) // ~416 days of hourly data

	cfg := WalkForwardConfig{
		InSampleDays:  90,
		OutSampleDays: 30,
		StepDays:      30,
		MinTrades:     1,
	}

	ctx := context.Background()
	results, err := WalkForwardAnalysis(ctx, cfg, candles, simpleTrendStrategy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Calculate expected windows: (totalBars - windowSize) / stepBars + 1
	isBars := cfg.InSampleDays * barsPerDay
	oosBars := cfg.OutSampleDays * barsPerDay
	stepBars := cfg.StepDays * barsPerDay
	windowSize := isBars + oosBars
	expectedWindows := (len(candles) - windowSize) / stepBars + 1

	if len(results) != expectedWindows {
		t.Errorf("got %d windows, want %d", len(results), expectedWindows)
	}

	// Verify each result has valid timestamps and metrics.
	for i, r := range results {
		if r.WindowStart.IsZero() || r.WindowEnd.IsZero() {
			t.Errorf("window %d: zero timestamp", i)
		}
		if r.WindowEnd.Before(r.WindowStart) {
			t.Errorf("window %d: end before start", i)
		}
		if r.TradesIS < 0 || r.TradesOOS < 0 {
			t.Errorf("window %d: negative trade count", i)
		}
	}
}

func TestWalkForwardAnalysis_InsufficientData(t *testing.T) {
	baseTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	// Only 100 days of data, need 3 * (90+30) = 360 days minimum
	candles := makeCandles(2400, baseTime)

	cfg := WalkForwardConfig{
		InSampleDays:  90,
		OutSampleDays: 30,
		StepDays:      30,
		MinTrades:     1,
	}

	ctx := context.Background()
	_, err := WalkForwardAnalysis(ctx, cfg, candles, simpleTrendStrategy)
	if err == nil {
		t.Fatal("expected error for insufficient data, got nil")
	}
}

func TestWalkForwardAnalysis_InvalidConfig(t *testing.T) {
	ctx := context.Background()
	candles := makeCandles(10000, time.Now().UTC())

	tests := []struct {
		name string
		cfg  WalkForwardConfig
	}{
		{"zero IS days", WalkForwardConfig{InSampleDays: 0, OutSampleDays: 30, StepDays: 30}},
		{"zero OOS days", WalkForwardConfig{InSampleDays: 90, OutSampleDays: 0, StepDays: 30}},
		{"zero step days", WalkForwardConfig{InSampleDays: 90, OutSampleDays: 30, StepDays: 0}},
		{"negative min trades", WalkForwardConfig{InSampleDays: 90, OutSampleDays: 30, StepDays: 30, MinTrades: -1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := WalkForwardAnalysis(ctx, tt.cfg, candles, simpleTrendStrategy)
			if err == nil {
				t.Error("expected error for invalid config")
			}
		})
	}
}

func TestComputeEfficiencyRatio(t *testing.T) {
	tests := []struct {
		name     string
		isRet    float64
		oosRet   float64
		expected float64
	}{
		{"normal positive", 10.0, 7.0, 0.7},
		{"perfect efficiency", 10.0, 10.0, 1.0},
		{"low efficiency", 10.0, 3.0, 0.3},
		{"negative OOS", 10.0, -5.0, -0.5},
		{"both zero", 0.0, 0.0, 0.0},
		{"IS zero OOS positive", 0.0, 5.0, 999.0},
		{"IS zero OOS negative", 0.0, -5.0, -999.0},
		{"negative IS positive OOS", -10.0, 5.0, -0.5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := computeEfficiencyRatio(tt.isRet, tt.oosRet)
			if math.Abs(got-tt.expected) > 1e-9 {
				t.Errorf("computeEfficiencyRatio(%f, %f) = %f, want %f",
					tt.isRet, tt.oosRet, got, tt.expected)
			}
		})
	}
}

func TestClassifyVerdict(t *testing.T) {
	tests := []struct {
		name          string
		profitablePct float64
		meanEffRatio  float64
		expected      string
	}{
		{"robust high", 80.0, 0.9, "ROBUST"},
		{"robust boundary", 60.0, 0.7, "ROBUST"},
		{"marginal high", 50.0, 0.6, "MARGINAL"},
		{"marginal boundary", 40.0, 0.5, "MARGINAL"},
		{"overfit low profitable", 30.0, 0.8, "OVERFIT"},
		{"overfit low efficiency", 70.0, 0.3, "OVERFIT"},
		{"overfit both low", 20.0, 0.2, "OVERFIT"},
		{"boundary below robust profitable", 59.9, 0.7, "MARGINAL"},
		{"boundary below robust efficiency", 60.0, 0.69, "MARGINAL"},
		{"boundary below marginal profitable", 39.9, 0.5, "OVERFIT"},
		{"boundary below marginal efficiency", 40.0, 0.49, "OVERFIT"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyVerdict(tt.profitablePct, tt.meanEffRatio)
			if got != tt.expected {
				t.Errorf("classifyVerdict(%f, %f) = %q, want %q",
					tt.profitablePct, tt.meanEffRatio, got, tt.expected)
			}
		})
	}
}

func TestSummarizeWalkForward_Empty(t *testing.T) {
	sum := SummarizeWalkForward(nil)
	if sum.Verdict != "OVERFIT" {
		t.Errorf("empty results verdict = %q, want OVERFIT", sum.Verdict)
	}
	if sum.TotalWindows != 0 {
		t.Errorf("empty results TotalWindows = %d, want 0", sum.TotalWindows)
	}
}

func TestSummarizeWalkForward_Robust(t *testing.T) {
	results := []WalkForwardResult{
		{OOSReturn: 5.0, EfficiencyRatio: 0.8},
		{OOSReturn: 3.0, EfficiencyRatio: 0.75},
		{OOSReturn: 4.0, EfficiencyRatio: 0.9},
		{OOSReturn: 2.0, EfficiencyRatio: 0.7},
		{OOSReturn: 6.0, EfficiencyRatio: 0.85},
	}

	sum := SummarizeWalkForward(results)

	if sum.TotalWindows != 5 {
		t.Errorf("TotalWindows = %d, want 5", sum.TotalWindows)
	}
	if sum.ProfitableOOSWindows != 5 {
		t.Errorf("ProfitableOOSWindows = %d, want 5", sum.ProfitableOOSWindows)
	}
	if sum.ProfitableOOSPct != 100.0 {
		t.Errorf("ProfitableOOSPct = %f, want 100.0", sum.ProfitableOOSPct)
	}
	if sum.Verdict != "ROBUST" {
		t.Errorf("Verdict = %q, want ROBUST", sum.Verdict)
	}
	if sum.MeanEfficiencyRatio < 0.7 {
		t.Errorf("MeanEfficiencyRatio = %f, expected >= 0.7", sum.MeanEfficiencyRatio)
	}
}

func TestSummarizeWalkForward_Marginal(t *testing.T) {
	results := []WalkForwardResult{
		{OOSReturn: 2.0, EfficiencyRatio: 0.6},
		{OOSReturn: -1.0, EfficiencyRatio: 0.4},
		{OOSReturn: 3.0, EfficiencyRatio: 0.7},
		{OOSReturn: 1.0, EfficiencyRatio: 0.5},
		{OOSReturn: -2.0, EfficiencyRatio: 0.3},
	}

	sum := SummarizeWalkForward(results)

	if sum.ProfitableOOSWindows != 3 {
		t.Errorf("ProfitableOOSWindows = %d, want 3", sum.ProfitableOOSWindows)
	}
	if sum.ProfitableOOSPct != 60.0 {
		t.Errorf("ProfitableOOSPct = %f, want 60.0", sum.ProfitableOOSPct)
	}
	// Mean efficiency ratio = (0.6+0.4+0.7+0.5+0.3)/5 = 0.5
	if sum.Verdict != "MARGINAL" {
		t.Errorf("Verdict = %q, want MARGINAL", sum.Verdict)
	}
}

func TestSummarizeWalkForward_Overfit(t *testing.T) {
	results := []WalkForwardResult{
		{OOSReturn: -5.0, EfficiencyRatio: 0.2},
		{OOSReturn: -3.0, EfficiencyRatio: 0.1},
		{OOSReturn: 1.0, EfficiencyRatio: 0.3},
		{OOSReturn: -2.0, EfficiencyRatio: 0.15},
	}

	sum := SummarizeWalkForward(results)

	if sum.ProfitableOOSWindows != 1 {
		t.Errorf("ProfitableOOSWindows = %d, want 1", sum.ProfitableOOSWindows)
	}
	if sum.ProfitableOOSPct != 25.0 {
		t.Errorf("ProfitableOOSPct = %f, want 25.0", sum.ProfitableOOSPct)
	}
	if sum.Verdict != "OVERFIT" {
		t.Errorf("Verdict = %q, want OVERFIT", sum.Verdict)
	}
	if sum.OverfittingWindows != 4 {
		t.Errorf("OverfittingWindows = %d, want 4", sum.OverfittingWindows)
	}
}

func TestWalkForwardAnalysis_ContextCancellation(t *testing.T) {
	baseTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := makeCandles(20000, baseTime) // Large dataset for many windows

	cfg := WalkForwardConfig{
		InSampleDays:  30,
		OutSampleDays: 10,
		StepDays:      10,
		MinTrades:     0,
	}

	// Use a pre-cancelled context to guarantee cancellation is detected.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	results, err := WalkForwardAnalysis(ctx, cfg, candles, simpleTrendStrategy)

	// Should return immediately with context.Canceled error and no results.
	if err != context.Canceled {
		t.Errorf("expected context.Canceled error, got %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results with pre-cancelled context, got %d", len(results))
	}
}

func TestWalkForwardAnalysis_ExactlyMinimumWindows(t *testing.T) {
	// The WFA requires at least 3x window size of data as a sanity gate.
	// Window size = (30+10)*24 = 960 bars; minimum data = 960*3 = 2880 bars.
	// With 2880 bars and step=240: valid starts are 0,240,...,1920 = 9 windows.
	baseTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := makeCandles(2880, baseTime)

	cfg := WalkForwardConfig{
		InSampleDays:  30,
		OutSampleDays: 10,
		StepDays:      10,
		MinTrades:     0,
	}

	ctx := context.Background()
	results, err := WalkForwardAnalysis(ctx, cfg, candles, simpleTrendStrategy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify we get at least the minimum 3 windows required by WFA.
	if len(results) < 3 {
		t.Errorf("got %d windows, want at least 3", len(results))
	}
}

func TestSummarizeWalkForward_StdDeviation(t *testing.T) {
	// All same OOS returns should have zero std deviation.
	results := []WalkForwardResult{
		{OOSReturn: 5.0, EfficiencyRatio: 0.8},
		{OOSReturn: 5.0, EfficiencyRatio: 0.8},
		{OOSReturn: 5.0, EfficiencyRatio: 0.8},
	}

	sum := SummarizeWalkForward(results)

	if sum.StdOOSReturn > 1e-9 {
		t.Errorf("StdOOSReturn = %f, want ~0 for identical returns", sum.StdOOSReturn)
	}
	if math.Abs(sum.MeanOOSReturn-5.0) > 1e-9 {
		t.Errorf("MeanOOSReturn = %f, want 5.0", sum.MeanOOSReturn)
	}
}

func TestWalkForwardAnalysis_WindowTimestamps(t *testing.T) {
	baseTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := makeCandles(5000, baseTime)

	cfg := WalkForwardConfig{
		InSampleDays:  30,
		OutSampleDays: 10,
		StepDays:      10,
		MinTrades:     0,
	}

	ctx := context.Background()
	results, err := WalkForwardAnalysis(ctx, cfg, candles, simpleTrendStrategy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) < 2 {
		t.Skip("need at least 2 windows for timestamp ordering test")
	}

	// Each subsequent window should start later than the previous.
	for i := 1; i < len(results); i++ {
		if !results[i].WindowStart.After(results[i-1].WindowStart) {
			t.Errorf("window %d start (%v) not after window %d start (%v)",
				i, results[i].WindowStart, i-1, results[i-1].WindowStart)
		}
	}
}