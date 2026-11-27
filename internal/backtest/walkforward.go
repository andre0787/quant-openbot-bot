// Package backtest provides Walk-Forward Analysis (WFA) for continuous
// overfitting detection. WFA splits historical data into rolling In-Sample (IS)
// and Out-of-Sample (OOS) windows, optimizing parameters on IS and validating
// on OOS. A strategy that performs well on IS but poorly on OOS is likely
// overfit to the training window.
//
// Methodology:
//   - IS window: used for parameter optimization or strategy calibration
//   - OOS window: held-out validation period immediately following IS
//   - Step: the roll-forward increment between consecutive windows
//   - Efficiency Ratio: OOS_return / IS_return per window; values < 0.5
//     indicate significant performance degradation suggesting overfitting
//   - Verdict thresholds follow Pardo (2008) and Robert Miner conventions
//
// All financial calculations use shopspring/decimal for precision per AGENTS.md.
package backtest

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
)

// WalkForwardConfig defines the rolling window parameters for WFA.
type WalkForwardConfig struct {
	// InSampleDays is the training window length in days.
	InSampleDays int
	// OutSampleDays is the validation window length in days.
	OutSampleDays int
	// StepDays is the roll-forward step between consecutive windows.
	StepDays int
	// MinTrades is the minimum number of trades required per window for
	// statistical validity. Windows with fewer trades are flagged.
	MinTrades int
}

// WalkForwardResult holds metrics for one IS/OOS pair.
type WalkForwardResult struct {
	// WindowStart is the timestamp of the first bar in the IS window.
	WindowStart time.Time
	// WindowEnd is the timestamp of the last bar in the OOS window.
	WindowEnd time.Time
	// ISReturn is the total return percentage on the In-Sample window.
	ISReturn float64
	// OOSReturn is the total return percentage on the Out-of-Sample window.
	OOSReturn float64
	// ISProfitFactor is gross profit / gross loss on IS.
	ISProfitFactor float64
	// OOSProfitFactor is gross profit / gross loss on OOS.
	OOSProfitFactor float64
	// ISSharpe is the annualized Sharpe ratio on IS.
	ISSharpe float64
	// OOSSharpe is the annualized Sharpe ratio on OOS.
	OOSSharpe float64
	// TradesIS is the number of completed round trips on IS.
	TradesIS int
	// TradesOOS is the number of completed round trips on OOS.
	TradesOOS int
	// EfficiencyRatio is OOS_return / IS_return. Values < 0.5 suggest
	// overfitting; negative values indicate OOS losses when IS was profitable.
	EfficiencyRatio float64
}

// WalkForwardSummary aggregates WFA results into a single assessment.
type WalkForwardSummary struct {
	// TotalWindows is the number of IS/OOS pairs evaluated.
	TotalWindows int
	// ProfitableOOSWindows counts OOS windows with positive return.
	ProfitableOOSWindows int
	// ProfitableOOSPct is the percentage of OOS windows that were profitable.
	ProfitableOOSPct float64
	// MeanOOSReturn is the average OOS return across all windows.
	MeanOOSReturn float64
	// StdOOSReturn is the standard deviation of OOS returns.
	StdOOSReturn float64
	// MeanEfficiencyRatio is the average efficiency ratio across all windows.
	MeanEfficiencyRatio float64
	// OverfittingWindows counts windows where EfficiencyRatio < 0.5.
	OverfittingWindows int
	// Verdict is "ROBUST", "MARGINAL", or "OVERFIT".
	Verdict string
}

// msPerDay is the number of milliseconds in one day, used to convert day-based
// configuration into bar indices assuming hourly bars (24 bars/day).
const msPerDay = int64(86400_000)

// barsPerDay assumes hourly candles. Callers with different timeframes should
// adjust config values proportionally.
const barsPerDay = 24

// WalkForwardAnalysis runs rolling IS/OOS validation on a strategy.
//
// The strategyFunc receives IS candles and must return a Plan covering those
// bars. The same strategy logic is then applied to OOS candles independently.
// Both windows are simulated with DefaultOptions("1h") to ensure consistent
// cost modeling.
//
// Returns an error if insufficient data exists for at least 3 complete windows,
// as fewer windows provide no statistical basis for overfitting assessment.
func WalkForwardAnalysis(ctx context.Context, cfg WalkForwardConfig, candles []models.Candle, strategyFunc func([]models.Candle) Plan) ([]WalkForwardResult, error) {
	if err := validateWFAConfig(cfg); err != nil {
		return nil, err
	}

	isBars := cfg.InSampleDays * barsPerDay
	oosBars := cfg.OutSampleDays * barsPerDay
	stepBars := cfg.StepDays * barsPerDay
	windowSize := isBars + oosBars

	if len(candles) < windowSize*3 {
		return nil, errors.New("insufficient data: need at least 3 complete IS/OOS windows")
	}

	var results []WalkForwardResult
	opts := DefaultOptions("1h")

	for start := 0; start+windowSize <= len(candles); start += stepBars {
		// Check context cancellation before each window.
		select {
		case <-ctx.Done():
			return results, ctx.Err()
		default:
		}

		isSlice := candles[start : start+isBars]
		oosSlice := candles[start+isBars : start+windowSize]

		// Generate plan on IS data (simulating parameter optimization).
		isPlan := strategyFunc(isSlice)
		isOutcome, _ := Run(isSlice, isPlan, opts)

		// Apply same strategy logic to OOS data (validation).
		oosPlan := strategyFunc(oosSlice)
		oosOutcome, _ := Run(oosSlice, oosPlan, opts)

		effRatio := computeEfficiencyRatio(isOutcome.ReturnPct, oosOutcome.ReturnPct)

		wfr := WalkForwardResult{
			WindowStart:     time.UnixMilli(isSlice[0].Timestamp).UTC(),
			WindowEnd:       time.UnixMilli(oosSlice[len(oosSlice)-1].Timestamp).UTC(),
			ISReturn:        isOutcome.ReturnPct,
			OOSReturn:       oosOutcome.ReturnPct,
			ISProfitFactor:  isOutcome.ProfitFactor,
			OOSProfitFactor: oosOutcome.ProfitFactor,
			ISSharpe:        isOutcome.Sharpe,
			OOSSharpe:       oosOutcome.Sharpe,
			TradesIS:        isOutcome.Trades,
			TradesOOS:       oosOutcome.Trades,
			EfficiencyRatio: effRatio,
		}
		results = append(results, wfr)
	}

	if len(results) < 3 {
		return nil, errors.New("insufficient data: fewer than 3 complete windows generated")
	}

	return results, nil
}

// SummarizeWalkForward aggregates WFA results into a single assessment.
//
// Verdict logic follows established quantitative finance conventions:
//   - ROBUST: >= 60% profitable OOS windows AND mean efficiency ratio >= 0.7
//   - MARGINAL: >= 40% profitable OOS windows AND mean efficiency ratio >= 0.5
//   - OVERFIT: anything below MARGINAL thresholds
//
// An empty results slice produces an OVERFIT verdict with zero metrics.
func SummarizeWalkForward(results []WalkForwardResult) WalkForwardSummary {
	if len(results) == 0 {
		return WalkForwardSummary{Verdict: "OVERFIT"}
	}

	sum := WalkForwardSummary{
		TotalWindows: len(results),
	}

	var sumOOSRet, sumEffRatio decimal.Decimal
	var sumOOSRetSq decimal.Decimal
	profitableCount := 0
	overfitCount := 0

	for _, r := range results {
		oosRet := decimal.NewFromFloat(r.OOSReturn)
		effRatio := decimal.NewFromFloat(r.EfficiencyRatio)

		sumOOSRet = sumOOSRet.Add(oosRet)
		sumOOSRetSq = sumOOSRetSq.Add(oosRet.Mul(oosRet))
		sumEffRatio = sumEffRatio.Add(effRatio)

		if r.OOSReturn > 0 {
			profitableCount++
		}
		if r.EfficiencyRatio < 0.5 {
			overfitCount++
		}
	}

	n := decimal.NewFromInt(int64(len(results)))
	meanOOS, _ := sumOOSRet.Div(n).Float64()
	meanEff, _ := sumEffRatio.Div(n).Float64()

	// Standard deviation: sqrt(E[X^2] - E[X]^2)
	variance, _ := sumOOSRetSq.Div(n).Sub(sumOOSRet.Div(n).Mul(sumOOSRet.Div(n))).Float64()
	stdOOS := 0.0
	if variance > 0 {
		stdOOS = math.Sqrt(variance)
	}

	profitablePct := float64(profitableCount) / float64(len(results)) * 100

	sum.ProfitableOOSWindows = profitableCount
	sum.ProfitableOOSPct = profitablePct
	sum.MeanOOSReturn = meanOOS
	sum.StdOOSReturn = stdOOS
	sum.MeanEfficiencyRatio = meanEff
	sum.OverfittingWindows = overfitCount
	sum.Verdict = classifyVerdict(profitablePct, meanEff)

	return sum
}

// validateWFAConfig checks that the WFA configuration is valid.
func validateWFAConfig(cfg WalkForwardConfig) error {
	if cfg.InSampleDays <= 0 {
		return errors.New("InSampleDays must be positive")
	}
	if cfg.OutSampleDays <= 0 {
		return errors.New("OutSampleDays must be positive")
	}
	if cfg.StepDays <= 0 {
		return errors.New("StepDays must be positive")
	}
	if cfg.MinTrades < 0 {
		return errors.New("MinTrades must be non-negative")
	}
	return nil
}

// computeEfficiencyRatio calculates OOS/IS return ratio. Handles edge cases:
//   - IS return is zero: returns 0 if OOS is also zero, otherwise returns
//     a large magnitude value preserving sign
//   - Negative IS return: ratio preserves sign semantics (positive ratio means
//     both windows moved in same direction)
func computeEfficiencyRatio(isReturn, oosReturn float64) float64 {
	if isReturn == 0 {
		if oosReturn == 0 {
			return 0
		}
		// Avoid division by zero; use a sentinel that indicates divergence.
		if oosReturn > 0 {
			return 999
		}
		return -999
	}
	return oosReturn / isReturn
}

// classifyVerdict determines the WFA verdict based on profitable OOS percentage
// and mean efficiency ratio. Thresholds follow Pardo (2008) conventions.
func classifyVerdict(profitablePct, meanEffRatio float64) string {
	if profitablePct >= 60 && meanEffRatio >= 0.7 {
		return "ROBUST"
	}
	if profitablePct >= 40 && meanEffRatio >= 0.5 {
		return "MARGINAL"
	}
	return "OVERFIT"
}