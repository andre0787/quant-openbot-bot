package backtest

import (
	"math"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

// EnsembleStrategy wraps multiple strategies and combines their signals using
// regime-based dynamic weights. It implements the Strategy interface so it can
// be used directly with Simulate() and WalkForwardAnalysis().
type EnsembleStrategy struct {
	name       string
	strategies []Strategy
	weights    map[risk.DynamicRegimeType][]models.StrategyWeight
	controller *risk.DynamicMarginRegimeController
}

// NewEnsembleStrategy creates an ensemble from a set of strategies and optional
// weight mappings. If weights is nil, DefaultEnsembleWeights() is used.
func NewEnsembleStrategy(name string, strategies []Strategy, weights map[risk.DynamicRegimeType][]models.StrategyWeight) *EnsembleStrategy {
	if weights == nil {
		weights = defaultEnsembleWeights()
	}
	return &EnsembleStrategy{
		name:       name,
		strategies: strategies,
		weights:    weights,
		controller: risk.NewDynamicMarginRegimeController(),
	}
}

// Name returns the ensemble strategy name.
func (e *EnsembleStrategy) Name() string {
	return e.name
}

// Plan generates a combined trading plan by:
// 1. Getting individual Plans from each wrapped strategy
// 2. Detecting regime per-bar using DynamicMarginRegimeController logic
// 3. Weighting signals by regime-appropriate weights
// 4. Producing a composite Target[] signal (weighted average, rounded to nearest integer direction)
func (e *EnsembleStrategy) Plan(bars []models.Candle) Plan {
	if len(bars) == 0 || len(e.strategies) == 0 {
		return Plan{Name: e.name}
	}

	// Generate individual plans.
	plans := make([]Plan, len(e.strategies))
	for i, s := range e.strategies {
		plans[i] = s.Plan(bars)
	}

	target := make([]int, len(bars))
	stopFrac := make([]float64, len(bars))

	// Build ATR series for percentile calculation.
	atrSeries := computeATRSeries(bars, atrPeriod)

	for i := range bars {
		regime := e.detectRegimeAtBar(bars, i, atrSeries)
		w := e.weightsForRegime(regime)

		// Compute weighted target signal.
		var weightedSignal decimal.Decimal
		var weightedStop decimal.Decimal
		totalWeight := decimal.Zero

		for j, p := range plans {
			if i >= len(p.Target) {
				continue
			}
			stratName := e.strategyNameAt(j)
			stratWeight := e.findWeight(w, stratName)
			if stratWeight.IsZero() {
				continue
			}

			sig := decimal.NewFromInt(int64(p.Target[i]))
			weightedSignal = weightedSignal.Add(sig.Mul(stratWeight))
			totalWeight = totalWeight.Add(stratWeight)

			if i < len(p.StopFrac) && p.StopFrac[i] > 0 {
				sf := decimal.NewFromFloat(p.StopFrac[i])
				weightedStop = weightedStop.Add(sf.Mul(stratWeight))
			}
		}

		if totalWeight.IsPositive() {
			// Round weighted signal to nearest integer direction: -1, 0, or 1.
			signalF, _ := weightedSignal.Div(totalWeight).Float64()
			target[i] = roundToDirection(signalF)

			stopF, _ := weightedStop.Div(totalWeight).Float64()
			stopFrac[i] = stopF
		}
	}

	return Plan{
		Name:     e.name,
		Target:   target,
		StopFrac: stopFrac,
	}
}

// detectRegimeAtBar evaluates market indicators at a specific bar index and
// returns the detected DynamicRegimeType. Uses the same deterministic logic
// as DynamicMarginRegimeController.EvaluateRegime.
func (e *EnsembleStrategy) detectRegimeAtBar(bars []models.Candle, barIdx int, atrSeries []float64) risk.DynamicRegimeType {
	if barIdx < atrPeriod || barIdx >= len(bars) {
		return risk.RegimeNeutralStandard
	}

	atr := atrSeries[barIdx]
	atrPct := computePercentile(atrSeries[:barIdx+1], atr)

	// Compute EMA values from available bars.
	ema9 := computeEMA(bars[:barIdx+1], 9)
	ema21 := computeEMA(bars[:barIdx+1], 21)
	ema200 := computeEMA(bars[:barIdx+1], 200)

	// Compute ADX approximation from price changes.
	adx := computeADXApprox(bars[:barIdx+1], 14)

	// Volume Z-score.
	volZ := computeVolumeZScore(bars[:barIdx+1], 20)

	input := risk.MarketRegimeInput{
		ADX14:          adx,
		ATR14:          atr,
		ATRPercentile:  atrPct,
		FundingRatePct: 0, // Not available in backtest candles.
		VolumeZScore:   volZ,
		EMA9:           ema9,
		EMA21:          ema21,
		EMA200:         ema200,
		IsHighVol:      atrPct > 85.0,
		TrendAligned:   isTripleAligned(ema9, ema21, ema200),
	}

	alloc := e.controller.EvaluateRegime(input)
	return alloc.Regime
}

// weightsForRegime returns the strategy weights for a given regime, falling
// back to NEUTRAL_STANDARD if the regime has no explicit mapping.
func (e *EnsembleStrategy) weightsForRegime(regime risk.DynamicRegimeType) []models.StrategyWeight {
	if w, ok := e.weights[regime]; ok {
		return w
	}
	if w, ok := e.weights[risk.RegimeNeutralStandard]; ok {
		return w
	}
	return nil
}

// findWeight locates the weight for a named strategy within a weight slice.
// Returns zero if not found.
func (e *EnsembleStrategy) findWeight(weights []models.StrategyWeight, name string) decimal.Decimal {
	for _, w := range weights {
		if w.Name == name {
			return w.Weight
		}
	}
	return decimal.Zero
}

// strategyNameAt returns the name of the strategy at the given index.
func (e *EnsembleStrategy) strategyNameAt(idx int) string {
	if idx < len(e.strategies) {
		return e.strategies[idx].Name()
	}
	return ""
}

// roundToDirection rounds a weighted signal to -1, 0, or 1.
// Thresholds: > 0.33 -> 1 (long), < -0.33 -> -1 (short), else 0 (flat).
func roundToDirection(signal float64) int {
	if signal > 0.33 {
		return 1
	}
	if signal < -0.33 {
		return -1
	}
	return 0
}

// defaultEnsembleWeights mirrors engine.DefaultEnsembleWeights but avoids
// circular imports between backtest and engine packages.
func defaultEnsembleWeights() map[risk.DynamicRegimeType][]models.StrategyWeight {
	return map[risk.DynamicRegimeType][]models.StrategyWeight{
		risk.RegimeDefensiveStorm: {
			{Name: "donchian_conservative", Weight: decimal.RequireFromString("0.70")},
			{Name: "grid_dca", Weight: decimal.RequireFromString("0.20")},
			{Name: "breakout", Weight: decimal.RequireFromString("0.10")},
		},
		risk.RegimeNeutralStandard: {
			{Name: "trend_following", Weight: decimal.RequireFromString("0.40")},
			{Name: "mean_reversion_grid", Weight: decimal.RequireFromString("0.30")},
			{Name: "breakout", Weight: decimal.RequireFromString("0.30")},
		},
		risk.RegimeExpansionHighConv: {
			{Name: "trend_breakout", Weight: decimal.RequireFromString("0.60")},
			{Name: "momentum", Weight: decimal.RequireFromString("0.25")},
			{Name: "grid", Weight: decimal.RequireFromString("0.15")},
		},
	}
}

// --- Indicator helpers for per-bar regime detection ---

// computeATRSeries computes ATR for each bar using True Range.
func computeATRSeries(bars []models.Candle, period int) []float64 {
	n := len(bars)
	atr := make([]float64, n)
	if n < 2 {
		return atr
	}

	tr := make([]float64, n)
	tr[0] = bars[0].High - bars[0].Low
	for i := 1; i < n; i++ {
		hl := bars[i].High - bars[i].Low
		hc := math.Abs(bars[i].High - bars[i-1].Close)
		lc := math.Abs(bars[i].Low - bars[i-1].Close)
		tr[i] = math.Max(hl, math.Max(hc, lc))
	}

	// Simple moving average for initial ATR.
	if n < period {
		var sum float64
		for i := 0; i < n; i++ {
			sum += tr[i]
		}
		avg := sum / float64(n)
		for i := 0; i < n; i++ {
			atr[i] = avg
		}
		return atr
	}

	var sum float64
	for i := 0; i < period; i++ {
		sum += tr[i]
	}
	atr[period-1] = sum / float64(period)
	for i := period; i < n; i++ {
		atr[i] = (atr[i-1]*float64(period-1) + tr[i]) / float64(period)
	}
	// Fill early bars with first valid ATR.
	for i := 0; i < period-1; i++ {
		atr[i] = atr[period-1]
	}
	return atr
}

// computePercentile calculates what percentile value falls at within sorted data.
func computePercentile(data []float64, value float64) float64 {
	if len(data) == 0 {
		return 50.0
	}
	count := 0
	for _, v := range data {
		if v <= value {
			count++
		}
	}
	return float64(count) / float64(len(data)) * 100.0
}

// computeEMA computes exponential moving average over closes.
func computeEMA(bars []models.Candle, period int) float64 {
	if len(bars) == 0 {
		return 0
	}
	multiplier := 2.0 / float64(period+1)
	ema := bars[0].Close
	for i := 1; i < len(bars); i++ {
		ema = (bars[i].Close-ema)*multiplier + ema
	}
	return ema
}

// computeADXApprox provides a simplified ADX approximation from directional movement.
func computeADXApprox(bars []models.Candle, period int) float64 {
	if len(bars) < period+1 {
		return 25.0 // Neutral default when insufficient data.
	}
	n := len(bars)
	var plusDM, minusDM, trSum float64
	start := n - period
	for i := start; i < n; i++ {
		upMove := bars[i].High - bars[i-1].High
		downMove := bars[i-1].Low - bars[i].Low
		if upMove > downMove && upMove > 0 {
			plusDM += upMove
		}
		if downMove > upMove && downMove > 0 {
			minusDM += downMove
		}
		hl := bars[i].High - bars[i].Low
		hc := math.Abs(bars[i].High - bars[i-1].Close)
		lc := math.Abs(bars[i].Low - bars[i-1].Close)
		trSum += math.Max(hl, math.Max(hc, lc))
	}
	if trSum == 0 {
		return 0
	}
	plusDI := plusDM / trSum * 100
	minusDI := minusDM / trSum * 100
	diSum := plusDI + minusDI
	if diSum == 0 {
		return 0
	}
	dx := math.Abs(plusDI-minusDI) / diSum * 100
	return dx // Simplified: single-period DX as ADX proxy.
}

// computeVolumeZScore computes z-score of the latest volume against a lookback window.
func computeVolumeZScore(bars []models.Candle, lookback int) float64 {
	n := len(bars)
	if n < lookback+1 {
		return 0
	}
	start := n - lookback - 1
	var sum, sumSq float64
	count := 0
	for i := start; i < n-1; i++ {
		sum += bars[i].Volume
		sumSq += bars[i].Volume * bars[i].Volume
		count++
	}
	if count == 0 {
		return 0
	}
	mean := sum / float64(count)
	variance := sumSq/float64(count) - mean*mean
	if variance <= 0 {
		return 0
	}
	sd := math.Sqrt(variance)
	if sd == 0 {
		return 0
	}
	return (bars[n-1].Volume - mean) / sd
}

// isTripleAligned checks if EMA9, EMA21, EMA200 are in bullish or bearish alignment.
func isTripleAligned(ema9, ema21, ema200 float64) bool {
	if ema200 == 0 || ema21 == 0 || ema9 == 0 {
		return false
	}
	bullish := ema9 > ema21 && ema21 > ema200
	bearish := ema9 < ema21 && ema21 < ema200
	return bullish || bearish
}