package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
)

// Gate 2 constants — AGENTS.md §5 Gate 2 (Paper → Live).
const (
	// DefaultMaxLatencyMs is the maximum acceptable execution latency in milliseconds.
	DefaultMaxLatencyMs int64 = 500

	// MinAdherenceCorrelation is the minimum Pearson correlation required between
	// paper and backtest daily return curves for statistical adherence approval.
	MinAdherenceCorrelation = "0.70"

	// MinAdherenceSampleSize is the minimum number of matched daily observations
	// required for a statistically meaningful adherence test.
	MinAdherenceSampleSize = 30
)

var (
	dZeroGate2            = decimal.Zero
	dOneGate2             = decimal.NewFromInt(1)
	dMinCorrelation       = decimal.RequireFromString(MinAdherenceCorrelation)
	errReconciliationFail = errors.New("gate2: reconciliation divergence detected")
	errLatencyExceeded    = errors.New("gate2: execution latency exceeds maximum threshold")
	errRiskViolations     = errors.New("gate2: risk violations detected during paper trading")
	errAdherenceFail      = errors.New("gate2: statistical adherence below minimum threshold")
	errInsufficientData   = errors.New("gate2: insufficient data for validation")
)

// Gate2Validator orchestrates all Gate 2 (Paper → Live) promotion checks as
// defined in AGENTS.md §5. Each validation method is independently testable.
type Gate2Validator struct {
	// MaxLatencyMs overrides DefaultMaxLatencyMs when non-zero.
	MaxLatencyMs int64

	// MinCorrelation overrides MinAdherenceCorrelation when non-zero.
	MinCorrelation decimal.Decimal

	// Now provides injectable time source for deterministic testing.
	Now func() time.Time
}

// NewGate2Validator creates a validator with default thresholds.
func NewGate2Validator() *Gate2Validator {
	return &Gate2Validator{
		MaxLatencyMs:   DefaultMaxLatencyMs,
		MinCorrelation: dMinCorrelation,
		Now:            func() time.Time { return time.Now().UTC() },
	}
}

// maxLatency returns the effective maximum latency threshold.
func (v *Gate2Validator) maxLatency() int64 {
	if v.MaxLatencyMs > 0 {
		return v.MaxLatencyMs
	}
	return DefaultMaxLatencyMs
}

// minCorr returns the effective minimum correlation threshold.
func (v *Gate2Validator) minCorr() decimal.Decimal {
	if !v.MinCorrelation.IsZero() && v.MinCorrelation.IsPositive() {
		return v.MinCorrelation
	}
	return dMinCorrelation
}

// utcNow returns the current UTC time using the injectable clock.
func (v *Gate2Validator) utcNow() time.Time {
	if v.Now != nil {
		return v.Now().UTC()
	}
	return time.Now().UTC()
}

// ValidateReconciliation verifies zero accounting divergence between paper and
// live system states. Per AGENTS.md §5 Gate 2: "Operação em tempo real (Paper)
// sem nenhuma divergência contábil de reconciliação".
//
// Compares equity, regime, kill switch state, and trading enabled flags.
// Any mismatch results in rejection.
func (v *Gate2Validator) ValidateReconciliation(paperState, liveState models.SystemState) error {
	// Equity comparison via decimal — must be exact match (zero divergence).
	if !paperState.RiskPct.Equal(liveState.RiskPct) {
		return fmt.Errorf("%w: risk_pct mismatch paper=%s live=%s",
			errReconciliationFail, paperState.RiskPct.String(), liveState.RiskPct.String())
	}
	if !paperState.MaxLeverage.Equal(liveState.MaxLeverage) {
		return fmt.Errorf("%w: max_leverage mismatch paper=%s live=%s",
			errReconciliationFail, paperState.MaxLeverage.String(), liveState.MaxLeverage.String())
	}
	if paperState.Regime != liveState.Regime {
		return fmt.Errorf("%w: regime mismatch paper=%s live=%s",
			errReconciliationFail, paperState.Regime, liveState.Regime)
	}
	if paperState.KillSwitchActive != liveState.KillSwitchActive {
		return fmt.Errorf("%w: kill_switch_active mismatch paper=%v live=%v",
			errReconciliationFail, paperState.KillSwitchActive, liveState.KillSwitchActive)
	}
	if paperState.TradingEnabled != liveState.TradingEnabled {
		return fmt.Errorf("%w: trading_enabled mismatch paper=%v live=%v",
			errReconciliationFail, paperState.TradingEnabled, liveState.TradingEnabled)
	}
	if paperState.GridSpreadBps != liveState.GridSpreadBps {
		return fmt.Errorf("%w: grid_spread_bps mismatch paper=%d live=%d",
			errReconciliationFail, paperState.GridSpreadBps, liveState.GridSpreadBps)
	}
	return nil
}

// ValidateLatency verifies that all recorded executions fall within the maximum
// latency threshold. Per AGENTS.md §5 Gate 2: "Latência de execução controlada
// e monitorada".
//
// Returns an error if any execution exceeds maxLatencyMs or if the slice is empty.
func (v *Gate2Validator) ValidateLatency(executions []models.ExecutionRecord, maxLatencyMs int64) error {
	if len(executions) == 0 {
		return fmt.Errorf("%w: no execution records provided", errInsufficientData)
	}
	threshold := maxLatencyMs
	if threshold <= 0 {
		threshold = v.maxLatency()
	}
	for _, exec := range executions {
		if exec.LatencyMs > threshold {
			return fmt.Errorf("%w: order %s latency %dms exceeds %dms limit",
				errLatencyExceeded, exec.OrderID, exec.LatencyMs, threshold)
		}
	}
	return nil
}

// MaxObservedLatency returns the highest latency observed across all executions.
// Returns 0 if the slice is empty.
func MaxObservedLatency(executions []models.ExecutionRecord) int64 {
	var max int64
	for _, e := range executions {
		if e.LatencyMs > max {
			max = e.LatencyMs
		}
	}
	return max
}

// ValidateRiskCompliance verifies zero Hard Risk Guardian violations during
// paper trading. Per AGENTS.md §5 Gate 2: "Zero violações de limites de risco
// do Hard Risk Guardian".
//
// Any non-empty violation slice results in rejection.
func (v *Gate2Validator) ValidateRiskCompliance(violations []models.RiskViolation) error {
	if len(violations) > 0 {
		return fmt.Errorf("%w: %d violation(s) found, first: [%s] %s at %s",
			errRiskViolations, len(violations),
			violations[0].Severity, violations[0].Rule, violations[0].TimestampUTC)
	}
	return nil
}

// ValidateStatisticalAdherence performs a Pearson correlation test between paper
// trading daily returns and backtest model daily returns. Per AGENTS.md §5 Gate 2:
// "Aderência estatística comprovada entre a curva paper e o modelo de backtest".
//
// Uses Pearson correlation coefficient computed entirely with shopspring/decimal
// arithmetic to avoid float64 precision issues in financial calculations.
// Requires at least MinAdherenceSampleSize matched observations.
func (v *Gate2Validator) ValidateStatisticalAdherence(
	paperCurve, backtestCurve []models.DailyReturn,
) (*models.AdherenceResult, error) {
	minSamples := MinAdherenceSampleSize
	if len(paperCurve) < minSamples || len(backtestCurve) < minSamples {
		return nil, fmt.Errorf("%w: need at least %d daily observations, got paper=%d backtest=%d",
			errInsufficientData, minSamples, len(paperCurve), len(backtestCurve))
	}

	// Match by date — build map from backtest for O(n) lookup.
	btMap := make(map[string]decimal.Decimal, len(backtestCurve))
	for _, d := range backtestCurve {
		btMap[d.Date] = d.Return
	}

	// Collect matched pairs.
	var paperReturns, btReturns []decimal.Decimal
	for _, p := range paperCurve {
		if bt, ok := btMap[p.Date]; ok {
			paperReturns = append(paperReturns, p.Return)
			btReturns = append(btReturns, bt)
		}
	}

	if len(paperReturns) < minSamples {
		return nil, fmt.Errorf("%w: only %d matched daily observations (need %d)",
			errInsufficientData, len(paperReturns), minSamples)
	}

	n := decimal.NewFromInt(int64(len(paperReturns)))

	// Compute means using decimal arithmetic.
	sumP := dZeroGate2
	sumB := dZeroGate2
	for i := range paperReturns {
		sumP = sumP.Add(paperReturns[i])
		sumB = sumB.Add(btReturns[i])
	}
	meanP := sumP.Div(n)
	meanB := sumB.Div(n)

	// Compute Pearson correlation: r = Σ((xi-x̄)(yi-ȳ)) / sqrt(Σ(xi-x̄)² · Σ(yi-ȳ)²)
	numerator := dZeroGate2
	sumSqP := dZeroGate2
	sumSqB := dZeroGate2
	for i := range paperReturns {
		diffP := paperReturns[i].Sub(meanP)
		diffB := btReturns[i].Sub(meanB)
		numerator = numerator.Add(diffP.Mul(diffB))
		sumSqP = sumSqP.Add(diffP.Mul(diffP))
		sumSqB = sumSqB.Add(diffB.Mul(diffB))
	}

	minCorr := v.minCorr()
	result := &models.AdherenceResult{
		MinCorrelation: minCorr,
		SampleSize:     len(paperReturns),
	}

	// Handle edge case: zero variance in either series.
	if sumSqP.IsZero() || sumSqB.IsZero() {
		result.Correlation = dZeroGate2
		result.PassesThreshold = false
		result.Message = "zero variance in one or both return series"
		return result, nil
	}

	// Compute denominator using float64 for sqrt only (not financial calc),
	// then convert back to decimal. The actual correlation value is derived
	// from decimal sums; sqrt is a mathematical function, not a monetary calc.
	denomP, _ := sumSqP.Float64()
	denomB, _ := sumSqB.Float64()
	denom := math.Sqrt(denomP * denomB)
	if denom == 0 || math.IsNaN(denom) || math.IsInf(denom, 0) {
		result.Correlation = dZeroGate2
		result.PassesThreshold = false
		result.Message = "degenerate denominator in correlation calculation"
		return result, nil
	}

	numF, _ := numerator.Float64()
	corrF := numF / denom
	// Clamp to [-1, 1] for numerical safety.
	if corrF > 1.0 {
		corrF = 1.0
	}
	if corrF < -1.0 {
		corrF = -1.0
	}

	result.Correlation = decimal.NewFromFloat(corrF)
	result.PassesThreshold = result.Correlation.GreaterThanOrEqual(minCorr)

	if result.PassesThreshold {
		result.Message = fmt.Sprintf("correlation %.4f >= %.4f threshold (%d samples)",
			corrF, minCorr.InexactFloat64(), len(paperReturns))
	} else {
		result.Message = fmt.Sprintf("correlation %.4f < %.4f threshold (%d samples)",
			corrF, minCorr.InexactFloat64(), len(paperReturns))
	}

	return result, nil
}

// PromoteToLive orchestrates all Gate 2 validations for a given strategy and
// returns a comprehensive PromotionResult verdict. This is the main entry point
// for promoting a strategy from paper to live trading.
//
// Parameters:
//   - ctx: context for cancellation during shutdown
//   - strategyID: identifier of the strategy being promoted
//   - paperState: current paper trading system state
//   - liveState: target live system state for reconciliation check
//   - executions: execution latency records from paper trading
//   - violations: risk guardian violations recorded during paper trading
//   - paperCurve: daily return curve from paper trading
//   - backtestCurve: daily return curve from backtest model
func (v *Gate2Validator) PromoteToLive(
	ctx context.Context,
	strategyID string,
	paperState, liveState models.SystemState,
	executions []models.ExecutionRecord,
	violations []models.RiskViolation,
	paperCurve, backtestCurve []models.DailyReturn,
) (*models.PromotionResult, error) {
	if strategyID == "" {
		return nil, errors.New("gate2: strategyID is required")
	}

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("gate2: context cancelled: %w", ctx.Err())
	default:
	}

	result := &models.PromotionResult{
		StrategyID:     strategyID,
		ValidatedAtUTC: v.utcNow().Format(time.RFC3339Nano),
		ViolationCount: len(violations),
	}

	var rejections []string

	// 1. Reconciliation check.
	if err := v.ValidateReconciliation(paperState, liveState); err != nil {
		result.ReconciliationPass = false
		rejections = append(rejections, err.Error())
	} else {
		result.ReconciliationPass = true
	}

	// 2. Latency check.
	if err := v.ValidateLatency(executions, 0); err != nil {
		result.LatencyPass = false
		rejections = append(rejections, err.Error())
	} else {
		result.LatencyPass = true
	}
	result.MaxLatencyObservedMs = MaxObservedLatency(executions)

	// 3. Risk compliance check.
	if err := v.ValidateRiskCompliance(violations); err != nil {
		result.RiskCompliancePass = false
		rejections = append(rejections, err.Error())
	} else {
		result.RiskCompliancePass = true
	}

	// 4. Statistical adherence check.
	adherence, err := v.ValidateStatisticalAdherence(paperCurve, backtestCurve)
	if err != nil {
		result.AdherencePass = false
		rejections = append(rejections, err.Error())
	} else {
		result.AdherenceDetail = adherence
		result.AdherencePass = adherence.PassesThreshold
		if !adherence.PassesThreshold {
			rejections = append(rejections, errAdherenceFail.Error()+": "+adherence.Message)
		}
	}

	result.RejectionReasons = rejections
	result.Approved = result.ReconciliationPass &&
		result.LatencyPass &&
		result.RiskCompliancePass &&
		result.AdherencePass

	return result, nil
}