package backtest

import (
	"fmt"
	"math"

	"quant-openbot-bot/internal/models"
)

// SqueezeBreakoutConfig holds parameters for the TTM Squeeze breakout strategy.
// The alpha thesis: periods of volatility compression (BB inside KC) followed by
// expansion produce directional moves with above-average follow-through when
// confirmed by volume and momentum alignment.
type SqueezeBreakoutConfig struct {
	// BBPeriod is the Bollinger Bands period.
	BBPeriod int
	// BBMult is the Bollinger Bands standard deviation multiplier.
	BBMult float64
	// KCPeriod is the Keltner Channel ATR period.
	KCPeriod int
	// KCMult is the Keltner Channel ATR multiplier.
	KCMult float64
	// MinSqueezeBars is the minimum consecutive squeeze-on bars before valid breakout.
	MinSqueezeBars int
	// MinVolumeZScore is the minimum volume z-score for entry confirmation.
	MinVolumeZScore float64
	// TrendEMAPeriod is the EMA period for trend filter (Close > EMA200 for longs).
	TrendEMAPeriod int
	// MaxATRPercentile caps entry to avoid extreme-volatility entries.
	MaxATRPercentile float64
	// ATRMult is the stop distance as a multiple of ATR.
	ATRMult float64
	// TimeStopBars is the maximum bars to hold before forced exit.
	TimeStopBars int
}

// DefaultSqueezeBreakoutConfig returns baseline parameters tuned for crypto
// perpetual futures on 1H timeframe.
func DefaultSqueezeBreakoutConfig() SqueezeBreakoutConfig {
	return SqueezeBreakoutConfig{
		BBPeriod:         20,
		BBMult:           2.0,
		KCPeriod:         20,
		KCMult:           1.5,
		MinSqueezeBars:   6,
		MinVolumeZScore:  1.0,
		TrendEMAPeriod:   200,
		MaxATRPercentile: 70.0,
		ATRMult:          2.0,
		TimeStopBars:     36,
	}
}

// SqueezeBreakout implements the Strategy interface for TTM Squeeze breakout trading.
type SqueezeBreakout struct {
	Cfg SqueezeBreakoutConfig
}

func (s SqueezeBreakout) Name() string {
	return fmt.Sprintf("squeeze_bo_bb%d_kc%d_atr%.0f", s.Cfg.BBPeriod, s.Cfg.KCPeriod, s.Cfg.ATRMult)
}

// Plan generates trading signals based on squeeze-off detection.
// Entry: squeeze was ON for >= MinSqueezeBars and just turned OFF + momentum direction
//        + VolumeZScore > threshold + Close > EMA200 (long) or < EMA200 (short)
//        + ATR percentile < MaxATRPercentile
// Exit: squeeze turns back ON, time-stop, or opposite breakout.
func (s SqueezeBreakout) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}

	if n < s.Cfg.BBPeriod+10 || s.Cfg.BBPeriod <= 0 {
		return p
	}

	cfg := s.Cfg
	if cfg.KCPeriod <= 0 {
		cfg.KCPeriod = 20
	}
	if cfg.MinSqueezeBars <= 0 {
		cfg.MinSqueezeBars = 6
	}
	if cfg.TrendEMAPeriod <= 0 {
		cfg.TrendEMAPeriod = 200
	}
	if cfg.ATRMult <= 0 {
		cfg.ATRMult = 2.0
	}
	if cfg.TimeStopBars <= 0 {
		cfg.TimeStopBars = 36
	}

	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)
	trendEMA := emaSeries(c, cfg.TrendEMAPeriod)
	volZ := volumeZScoreSeries(bars, 20)

	// Compute squeeze series and momentum.
	squeezeOn, momentum := squeezeSeries(bars, cfg.BBPeriod, cfg.BBMult, cfg.KCPeriod, cfg.KCMult)

	// Build ATR series for percentile calculation.
	atrFull := computeATRSeries(bars, atrPeriod)

	side := 0
	entryBar := 0
	consecutiveSqueeze := 0

	for i := cfg.BBPeriod; i < n; i++ {
		if math.IsNaN(atr[i]) || math.IsNaN(trendEMA[i]) {
			continue
		}

		// Track consecutive squeeze-on bars.
		if squeezeOn[i] {
			consecutiveSqueeze++
		} else {
			// Check if this is a squeeze-off transition after sufficient compression.
			wasSqueeze := i > 0 && squeezeOn[i-1]
			if wasSqueeze && consecutiveSqueeze >= cfg.MinSqueezeBars && side == 0 {
				// Squeeze just released — check entry conditions.
				momPositive := momentum[i] > 0
				momNegative := momentum[i] < 0
				volOK := volZ[i] > cfg.MinVolumeZScore
				aboveTrend := c[i] > trendEMA[i]
				belowTrend := c[i] < trendEMA[i]

				// ATR percentile filter.
				atrPct := computePercentile(atrFull[:i+1], atrFull[i])
				atrOK := atrPct < cfg.MaxATRPercentile

				if momPositive && volOK && aboveTrend && atrOK {
					side = 1
					entryBar = i
				} else if momNegative && volOK && belowTrend && atrOK {
					side = -1
					entryBar = i
				}
			}
			consecutiveSqueeze = 0
		}

		// Exit conditions while in position.
		if side != 0 {
			held := i - entryBar
			squeezeBackOn := squeezeOn[i]
			if held >= cfg.TimeStopBars || squeezeBackOn {
				side = 0
			}
		}

		p.Target[i] = side
		if side != 0 && atr[i] > 0 && c[i] > 0 {
			p.StopFrac[i] = stops(atr[i], c[i], cfg.ATRMult)
		}
	}

	return p
}

// squeezeSeries computes TTM Squeeze state and momentum for each bar.
// Returns squeezeOn[] (true when BB is inside KC) and momentum[] (price - SMA).
func squeezeSeries(bars []models.Candle, bbPeriod int, bbMult float64, kcPeriod int, kcMult float64) ([]bool, []float64) {
	n := len(bars)
	on := make([]bool, n)
	mom := make([]float64, n)

	if bbPeriod <= 0 || kcPeriod <= 0 || n < max(bbPeriod, kcPeriod) {
		return on, mom
	}

	c := closes(bars)
	atr := atrSeries(bars, kcPeriod)
	sma := smaSeries(c, bbPeriod)

	for i := max(bbPeriod, kcPeriod) - 1; i < n; i++ {
		if math.IsNaN(sma[i]) || math.IsNaN(atr[i]) || atr[i] <= 0 {
			continue
		}

		// Compute BB standard deviation over window.
		var sumSq float64
		start := i - bbPeriod + 1
		if start < 0 {
			start = 0
		}
		count := 0
		for j := start; j <= i; j++ {
			diff := c[j] - sma[i]
			sumSq += diff * diff
			count++
		}
		if count == 0 {
			continue
		}
		stdDev := math.Sqrt(sumSq / float64(count))
		bbHalfWidth := bbMult * stdDev
		kcHalfWidth := kcMult * atr[i]

		ratio := bbHalfWidth / kcHalfWidth
		on[i] = ratio <= 1.0
		mom[i] = c[i] - sma[i]
	}

	return on, mom
}

