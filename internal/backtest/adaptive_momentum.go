package backtest

import (
	"fmt"
	"math"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

// AdaptiveMomentumConfig holds parameters for the adaptive momentum strategy.
// Lookback and threshold adapt dynamically based on detected market regime:
// - BULL_TREND / EXPANSION: 24h lookback, 2% threshold, LONG only
// - BEAR_TREND: 24h lookback, 2% threshold, SHORT only
// - RANGE_GRID / NEUTRAL: 12h lookback, 4% threshold, BOTH directions
// - LOW_VOL: 48h lookback, 1.5% threshold, BOTH directions
// - HIGH_VOL / DEFENSIVE_STORM: flat (no entries)
type AdaptiveMomentumConfig struct {
	ADXPeriod        int
	MinADX           float64
	MinVolumeZScore  float64
	ATRMult          float64
	TimeStopBars     int
	SkipRegimeFilter bool // disables regime-based entry gating (unit testing only)
}

// DefaultAdaptiveMomentumConfig returns baseline parameters tuned for crypto
// perpetual futures on 1H timeframe.
func DefaultAdaptiveMomentumConfig() AdaptiveMomentumConfig {
	return AdaptiveMomentumConfig{
		ADXPeriod:       14,
		MinADX:          20.0,
		MinVolumeZScore: 0.5,
		ATRMult:         2.0,
		TimeStopBars:    36,
	}
}

// regimeParams defines lookback and threshold for each regime category.
type regimeParams struct {
	lookback    int
	threshold   float64 // as fraction (e.g. 0.02 = 2%)
	allowLong   bool
	allowShort  bool
}

// regimeParamMap maps DynamicRegimeType to adaptive parameters.
var regimeParamMap = map[risk.DynamicRegimeType]regimeParams{
	risk.RegimeExpansionHighConv: {lookback: 24, threshold: 0.02, allowLong: true, allowShort: false},
	risk.RegimeNeutralStandard:   {lookback: 12, threshold: 0.04, allowLong: true, allowShort: true},
	risk.RegimeDefensiveStorm:    {lookback: 0, threshold: 0, allowLong: false, allowShort: false}, // flat
}

// AdaptiveMomentum implements the Strategy interface with regime-adaptive
// lookback and ROC thresholds. It reuses detectRegimeAtBar from ensemble.go.
type AdaptiveMomentum struct {
	Cfg AdaptiveMomentumConfig
}

func (s AdaptiveMomentum) Name() string {
	return fmt.Sprintf("adapt_mom_adx%.0f", s.Cfg.MinADX)
}

// Plan generates trading signals using regime-adaptive momentum detection.
// Entry: ROC(regimeLookback) > regimeThreshold AND ADX > MinADX AND VolumeZScore > MinVolumeZScore
// Direction constrained by regime (BULL=LONG, BEAR=SHORT, RANGE=BOTH, HIGH_VOL=flat).
// Exit: time-stop or regime change to incompatible direction.
func (s AdaptiveMomentum) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}

	if n < 50 {
		return p
	}

	cfg := s.Cfg
	if cfg.ADXPeriod <= 0 {
		cfg.ADXPeriod = 14
	}
	if cfg.TimeStopBars <= 0 {
		cfg.TimeStopBars = 36
	}
	if cfg.ATRMult <= 0 {
		cfg.ATRMult = 2.0
	}

	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)
	adxVals, _, _ := adxSeries(bars, cfg.ADXPeriod)
	volZ := volumeZScoreSeries(bars, 20)

	// Build ATR series for per-bar regime detection.
	atrFull := computeATRSeries(bars, atrPeriod)

	// Create a temporary EnsembleStrategy just for regime detection.
	detector := &EnsembleStrategy{
		controller: risk.NewDynamicMarginRegimeController(),
	}

	side := 0
	entryBar := 0

	for i := 50; i < n; i++ {
		if math.IsNaN(atr[i]) || math.IsNaN(adxVals[i]) {
			continue
		}

		// Detect regime at this bar.
		regime := detector.detectRegimeAtBar(bars, i, atrFull)

		// SkipRegimeFilter forces neutral parameters (unit testing only).
		if cfg.SkipRegimeFilter {
			regime = risk.RegimeNeutralStandard
		}

		params, ok := regimeParamMap[regime]
		if !ok {
			// Unknown regime: treat as neutral.
			params = regimeParamMap[risk.RegimeNeutralStandard]
		}

		// If regime says flat, close any position.
		if params.lookback == 0 || (!params.allowLong && !params.allowShort) {
			if side != 0 {
				side = 0
			}
			p.Target[i] = 0
			continue
		}

		// Compute ROC over regime-specific lookback.
		if i < params.lookback || c[i-params.lookback] <= 0 {
			p.Target[i] = side
			if side != 0 && atr[i] > 0 && c[i] > 0 {
				p.StopFrac[i] = stops(atr[i], c[i], cfg.ATRMult)
			}
			continue
		}

		roc := c[i]/c[i-params.lookback] - 1.0

		// Filter conditions.
		adxOK := adxVals[i] > cfg.MinADX
		volOK := volZ[i] > cfg.MinVolumeZScore

		switch side {
		case 0:
			// Entry conditions.
			if roc > params.threshold && adxOK && volOK && params.allowLong {
				side = 1
				entryBar = i
			} else if roc < -params.threshold && adxOK && volOK && params.allowShort {
				side = -1
				entryBar = i
			}
		case 1:
			// Exit long: time-stop or regime no longer allows long.
			held := i - entryBar
			if held >= cfg.TimeStopBars || !params.allowLong {
				side = 0
			} else if roc < -params.threshold && params.allowShort {
				// Reverse signal.
				side = 0
			}
		case -1:
			// Exit short: time-stop or regime no longer allows short.
			held := i - entryBar
			if held >= cfg.TimeStopBars || !params.allowShort {
				side = 0
			} else if roc > params.threshold && params.allowLong {
				// Reverse signal.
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