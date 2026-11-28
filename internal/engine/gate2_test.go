package engine

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
)

// fixedTime returns a deterministic time source for testing.
func fixedTime(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

// makeSystemState creates a SystemState with the given parameters.
func makeSystemState(regime string, riskPct, maxLev string, gridBps int, killSwitch, tradingEnabled bool) models.SystemState {
	return models.SystemState{
		Regime:           regime,
		RiskPct:          decimal.RequireFromString(riskPct),
		MaxLeverage:      decimal.RequireFromString(maxLev),
		GridSpreadBps:    gridBps,
		KillSwitchActive: killSwitch,
		TradingEnabled:   tradingEnabled,
	}
}

// makeDailyReturns generates n daily returns starting from startDate with
// the given base return pattern. Used to build correlated or uncorrelated curves.
func makeDailyReturns(startDate string, n int, baseReturn float64, noise []float64) []models.DailyReturn {
	days := make([]models.DailyReturn, n)
	t, _ := time.Parse("2006-01-02", startDate)
	equity := decimal.NewFromInt(10000)
	for i := 0; i < n; i++ {
		ret := baseReturn
		if i < len(noise) {
			ret += noise[i]
		}
		dRet := decimal.NewFromFloat(ret)
		equity = equity.Mul(decimal.NewFromFloat(1 + ret))
		days[i] = models.DailyReturn{
			Date:   t.AddDate(0, 0, i).Format("2006-01-02"),
			Return: dRet,
			Equity: equity,
		}
	}
	return days
}

// ---------------------------------------------------------------------------
// Test 1: ValidateReconciliation — matching states pass
// ---------------------------------------------------------------------------
func TestValidateReconciliation_Match(t *testing.T) {
	v := NewGate2Validator()
	state := makeSystemState("BULL_TREND", "0.5", "3.0", 50, false, true)

	if err := v.ValidateReconciliation(state, state); err != nil {
		t.Fatalf("expected no error for identical states, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Test 2: ValidateReconciliation — mismatched regime fails
// ---------------------------------------------------------------------------
func TestValidateReconciliation_RegimeMismatch(t *testing.T) {
	v := NewGate2Validator()
	paper := makeSystemState("BULL_TREND", "0.5", "3.0", 50, false, true)
	live := makeSystemState("BEAR_TREND", "0.5", "3.0", 50, false, true)

	err := v.ValidateReconciliation(paper, live)
	if err == nil {
		t.Fatal("expected reconciliation error for regime mismatch")
	}
	if !contains(err.Error(), "regime mismatch") {
		t.Fatalf("expected regime mismatch error, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Test 3: ValidateLatency — within limit passes
// ---------------------------------------------------------------------------
func TestValidateLatency_WithinLimit(t *testing.T) {
	v := NewGate2Validator()
	executions := []models.ExecutionRecord{
		{OrderID: "ord-1", LatencyMs: 100},
		{OrderID: "ord-2", LatencyMs: 250},
		{OrderID: "ord-3", LatencyMs: 499},
	}

	if err := v.ValidateLatency(executions, 500); err != nil {
		t.Fatalf("expected no error for latencies within limit, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Test 4: ValidateLatency — exceeds limit fails
// ---------------------------------------------------------------------------
func TestValidateLatency_ExceedsLimit(t *testing.T) {
	v := NewGate2Validator()
	executions := []models.ExecutionRecord{
		{OrderID: "ord-1", LatencyMs: 100},
		{OrderID: "ord-2", LatencyMs: 600}, // Exceeds 500ms
	}

	err := v.ValidateLatency(executions, 500)
	if err == nil {
		t.Fatal("expected latency error for execution exceeding limit")
	}
	if !contains(err.Error(), "latency") {
		t.Fatalf("expected latency error, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Test 5: ValidateRiskCompliance — zero violations passes
// ---------------------------------------------------------------------------
func TestValidateRiskCompliance_ZeroViolations(t *testing.T) {
	v := NewGate2Validator()

	if err := v.ValidateRiskCompliance(nil); err != nil {
		t.Fatalf("expected no error for zero violations, got: %v", err)
	}
	if err := v.ValidateRiskCompliance([]models.RiskViolation{}); err != nil {
		t.Fatalf("expected no error for empty violations slice, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Test 6: ValidateRiskCompliance — violations present fails
// ---------------------------------------------------------------------------
func TestValidateRiskCompliance_ViolationsPresent(t *testing.T) {
	v := NewGate2Validator()
	violations := []models.RiskViolation{
		{
			TimestampUTC: "2026-11-28T10:00:00Z",
			Rule:         "MAX_DAILY_DD",
			Description:  "Daily drawdown exceeded 5%",
			Severity:     "HALT",
			StrategyID:   "breakout-v1",
		},
	}

	err := v.ValidateRiskCompliance(violations)
	if err == nil {
		t.Fatal("expected risk compliance error for non-zero violations")
	}
	if !contains(err.Error(), "1 violation(s)") {
		t.Fatalf("expected violation count in error, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Test 7: ValidateStatisticalAdherence — high correlation passes
// ---------------------------------------------------------------------------
func TestValidateStatisticalAdherence_HighCorrelation(t *testing.T) {
	v := NewGate2Validator()
	// Generate two highly correlated return series (identical + tiny noise).
	base := make([]float64, 60)
	for i := range base {
		base[i] = 0.001 * float64(i%10-5) // Deterministic pattern
	}
	paper := makeDailyReturns("2026-01-01", 60, 0.001, base)
	backtest := makeDailyReturns("2026-01-01", 60, 0.001, base) // Identical

	result, err := v.ValidateStatisticalAdherence(paper, backtest)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.PassesThreshold {
		t.Fatalf("expected adherence to pass for identical curves, got correlation=%s message=%s",
			result.Correlation.String(), result.Message)
	}
	if result.SampleSize != 60 {
		t.Fatalf("expected sample size 60, got %d", result.SampleSize)
	}
}

// ---------------------------------------------------------------------------
// Test 8: ValidateStatisticalAdherence — low correlation fails
// ---------------------------------------------------------------------------
func TestValidateStatisticalAdherence_LowCorrelation(t *testing.T) {
	v := NewGate2Validator()
	// Generate two anti-correlated return series.
	noiseA := make([]float64, 60)
	noiseB := make([]float64, 60)
	for i := range noiseA {
		noiseA[i] = 0.01 * float64(i%10-5)
		noiseB[i] = -0.01 * float64(i%10-5) // Inverted
	}
	paper := makeDailyReturns("2026-01-01", 60, 0.0, noiseA)
	backtest := makeDailyReturns("2026-01-01", 60, 0.0, noiseB)

	result, err := v.ValidateStatisticalAdherence(paper, backtest)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.PassesThreshold {
		t.Fatalf("expected adherence to fail for anti-correlated curves, got correlation=%s",
			result.Correlation.String())
	}
}

// ---------------------------------------------------------------------------
// Test 9: PromoteToLive — full success path
// ---------------------------------------------------------------------------
func TestPromoteToLive_Success(t *testing.T) {
	fixedNow := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	v := &Gate2Validator{
		MaxLatencyMs:   500,
		MinCorrelation: decimal.RequireFromString("0.70"),
		Now:            fixedTime(fixedNow),
	}

	state := makeSystemState("BULL_TREND", "0.5", "3.0", 50, false, true)
	executions := []models.ExecutionRecord{
		{OrderID: "ord-1", LatencyMs: 100},
		{OrderID: "ord-2", LatencyMs: 200},
	}

	base := make([]float64, 60)
	for i := range base {
		base[i] = 0.001 * float64(i%10-5)
	}
	paperCurve := makeDailyReturns("2026-01-01", 60, 0.001, base)
	btCurve := makeDailyReturns("2026-01-01", 60, 0.001, base)

	result, err := v.PromoteToLive(
		context.Background(),
		"breakout-v1",
		state, state,
		executions,
		nil, // Zero violations
		paperCurve, btCurve,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Approved {
		t.Fatalf("expected approved=true, got false. Rejections: %v", result.RejectionReasons)
	}
	if !result.ReconciliationPass || !result.LatencyPass || !result.RiskCompliancePass || !result.AdherencePass {
		t.Fatalf("expected all checks to pass, got recon=%v lat=%v risk=%v adh=%v",
			result.ReconciliationPass, result.LatencyPass, result.RiskCompliancePass, result.AdherencePass)
	}
	if result.StrategyID != "breakout-v1" {
		t.Fatalf("expected strategyID=breakout-v1, got %s", result.StrategyID)
	}
	if result.MaxLatencyObservedMs != 200 {
		t.Fatalf("expected max latency 200ms, got %d", result.MaxLatencyObservedMs)
	}
}

// ---------------------------------------------------------------------------
// Test 10: PromoteToLive — failure due to multiple check failures
// ---------------------------------------------------------------------------
func TestPromoteToLive_Failure(t *testing.T) {
	fixedNow := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	v := &Gate2Validator{
		MaxLatencyMs:   500,
		MinCorrelation: decimal.RequireFromString("0.70"),
		Now:            fixedTime(fixedNow),
	}

	paperState := makeSystemState("BULL_TREND", "0.5", "3.0", 50, false, true)
	liveState := makeSystemState("BEAR_TREND", "0.75", "5.0", 100, true, false) // Everything different

	executions := []models.ExecutionRecord{
		{OrderID: "ord-1", LatencyMs: 800}, // Exceeds 500ms
	}
	violations := []models.RiskViolation{
		{TimestampUTC: "2026-11-28T10:00:00Z", Rule: "MAX_DD", Severity: "HALT"},
	}

	// Anti-correlated curves for adherence failure.
	noiseA := make([]float64, 60)
	noiseB := make([]float64, 60)
	for i := range noiseA {
		noiseA[i] = 0.01 * float64(i%10-5)
		noiseB[i] = -0.01 * float64(i%10-5)
	}
	paperCurve := makeDailyReturns("2026-01-01", 60, 0.0, noiseA)
	btCurve := makeDailyReturns("2026-01-01", 60, 0.0, noiseB)

	result, err := v.PromoteToLive(
		context.Background(),
		"failing-strategy",
		paperState, liveState,
		executions,
		violations,
		paperCurve, btCurve,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Approved {
		t.Fatal("expected approved=false for failing promotion")
	}
	if len(result.RejectionReasons) < 3 {
		t.Fatalf("expected at least 3 rejection reasons, got %d: %v",
			len(result.RejectionReasons), result.RejectionReasons)
	}
	if result.ViolationCount != 1 {
		t.Fatalf("expected violation count 1, got %d", result.ViolationCount)
	}
}

// ---------------------------------------------------------------------------
// Test 11: PromoteToLive — empty strategyID returns error
// ---------------------------------------------------------------------------
func TestPromoteToLive_EmptyStrategyID(t *testing.T) {
	v := NewGate2Validator()
	_, err := v.PromoteToLive(context.Background(), "", models.SystemState{}, models.SystemState{}, nil, nil, nil, nil)
	if err == nil {
		t.Fatal("expected error for empty strategyID")
	}
}

// ---------------------------------------------------------------------------
// Test 12: PromoteToLive — cancelled context returns error
// ---------------------------------------------------------------------------
func TestPromoteToLive_CancelledContext(t *testing.T) {
	v := NewGate2Validator()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := v.PromoteToLive(ctx, "test", models.SystemState{}, models.SystemState{}, nil, nil, nil, nil)
	if err == nil {
		t.Fatal("expected error for cancelled context")
	}
	if !contains(err.Error(), "context cancelled") {
		t.Fatalf("expected context cancelled error, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Test 13: ValidateLatency — empty executions returns error
// ---------------------------------------------------------------------------
func TestValidateLatency_EmptyExecutions(t *testing.T) {
	v := NewGate2Validator()
	err := v.ValidateLatency(nil, 500)
	if err == nil {
		t.Fatal("expected error for empty executions")
	}
	if !contains(err.Error(), "no execution records") {
		t.Fatalf("expected insufficient data error, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Test 14: ValidateStatisticalAdherence — insufficient samples returns error
// ---------------------------------------------------------------------------
func TestValidateStatisticalAdherence_InsufficientSamples(t *testing.T) {
	v := NewGate2Validator()
	short := makeDailyReturns("2026-01-01", 10, 0.001, nil)

	_, err := v.ValidateStatisticalAdherence(short, short)
	if err == nil {
		t.Fatal("expected error for insufficient samples")
	}
	if !contains(err.Error(), "need at least") {
		t.Fatalf("expected insufficient data error, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Test 15: MaxObservedLatency helper
// ---------------------------------------------------------------------------
func TestMaxObservedLatency(t *testing.T) {
	executions := []models.ExecutionRecord{
		{LatencyMs: 100},
		{LatencyMs: 350},
		{LatencyMs: 200},
	}
	if got := MaxObservedLatency(executions); got != 350 {
		t.Fatalf("expected max latency 350, got %d", got)
	}
	if got := MaxObservedLatency(nil); got != 0 {
		t.Fatalf("expected max latency 0 for nil, got %d", got)
	}
}

// contains is a test helper to check substring presence.
func contains(s, substr string) bool {
	return len(s) >= len(substr) && searchString(s, substr)
}

func searchString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// Ensure fmt is used (for potential debug output in future).
var _ = fmt.Sprintf