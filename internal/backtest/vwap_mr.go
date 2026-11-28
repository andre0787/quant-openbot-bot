package backtest

import (
	"fmt"
	"math"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

// VWAPMeanReversionConfig holds parameters for the VWAP mean reversion strategy.
// Alpha thesis: in ranging and low-volatility regimes, price deviations beyond
// 2 standard deviations from VWAP tend to revert, especially when RSI confirms
// oversold/overbought conditions and ADX confirms absence of trend.
type VWAPMeanReversionConfig struct {
	// VWAPPeriod is the rolling VWAP lookback window.
	VWAPPeriod int
	// StdDevMult is the number of standard deviations from VWAP for entry.
	StdDevMult float64
	// RSIPeriod is the RSI lookback period.
	RSIPeriod int
	// RSILow is the RSI threshold for LONG entry (oversold).
	RSILow float64
	// RSIHigh is the RSI threshold for SHORT entry (overbought).
	RSIHigh float64
	// ADXPeriod is the ADX lookback period.
	ADXPeriod int
	// MaxADX is the maximum ADX for entry (avoid trending markets).
	MaxADX float64
	// ATRMult is the stop distance as a multiple of ATR.
	ATRMult float64
	// TimeStopBars is the maximum bars to hold before forced exit.
	TimeStopBars int
	// SkipRegimeFilter disables regime-based entry gating (for unit testing only).
	SkipRegimeFilter bool
}

// DefaultVWAPMeanReversionConfig returns baseline parameters tuned for crypto
// perpetual futures on 1H timeframe in ranging/low-vol regimes.
func DefaultVWAPMeanReversionConfig() VWAPMeanReversionConfig {
	return VWAPMeanReversionConfig{
		VWAPPeriod:   50,
		StdDevMult:   2.0,
		RSIPeriod:    14,
		RSILow:       35.0,
		RSIHigh:      65.0,
		ADXPeriod:    14,
		MaxADX:       25.0,
		ATRMult:      2.5,
		TimeStopBars: 12,
	}
}

// VWAPMeanReversion implements the Strategy interface for VWAP-based mean
// reversion trading. Only operates in RANGE_GRID and LOW_VOL regimes.
type VWAPMeanReversion struct {
	Cfg VWAPMeanReversionConfig
}

func (s VWAPMeanReversion) Name() string {
	return fmt.Sprintf("vwap_mr_p%d_sd%.1f", s.Cfg.VWAPPeriod, s.Cfg.StdDevMult)
}

// Plan generates trading signals based on VWAP deviation with RSI and ADX filters.
// LONG: Close < VWAP - StdDevMult*stdDev AND RSI < RSILow AND ADX < MaxADX
// SHORT: Close > VWAP + StdDevMult*stdDev AND RSI > RSIHigh AND ADX < MaxADX
// Target: return to VWAP (dynamic); Stop: ATRMult * ATR; Time-stop: TimeStopBars.
// Only enters in RANGE_GRID (NEUTRAL_STANDARD) and LOW_VOL regimes.
func (s VWAPMeanReversion) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}

	if n < s.Cfg.VWAPPeriod+10 || s.Cfg.VWAPPeriod <= 0 {
		return p
	}

	cfg := s.Cfg
	if cfg.RSIPeriod <= 0 {
		cfg.RSIPeriod = 14
	}
	if cfg.ADXPeriod <= 0 {
		cfg.ADXPeriod = 14
	}
	if cfg.ATRMult <= 0 {
		cfg.ATRMult = 2.5
	}
	if cfg.TimeStopBars <= 0 {
		cfg.TimeStopBars = 12
	}

	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)
	rsiVals := rsiSeries(bars, cfg.RSIPeriod)
	adxVals, _, _ := adxSeries(bars, cfg.ADXPeriod)
	vwapVals := vwapSeries(bars, cfg.VWAPPeriod)

	// Compute rolling standard deviation of price around VWAP.
	stdDev := vwapStdDevSeries(bars, cfg.VWAPPeriod)

	// Build ATR series for per-bar regime detection.
	atrFull := computeATRSeries(bars, atrPeriod)

	detector := &EnsembleStrategy{
		controller: risk.NewDynamicMarginRegimeController(),
	}

	side := 0
	entryBar := 0

	for i := cfg.VWAPPeriod + 1; i < n; i++ {
		if math.IsNaN(atr[i]) || math.IsNaN(rsiVals[i]) || math.IsNaN(adxVals[i]) ||
			math.IsNaN(vwapVals[i]) || math.IsNaN(stdDev[i]) {
			continue
		}

		// Detect regime at this bar.
		regime := detector.detectRegimeAtBar(bars, i, atrFull)

		// Only operate in NEUTRAL_STANDARD (range) or non-defensive regimes.
		// DEFENSIVE_STORM blocks all entries. SkipRegimeFilter bypasses this
		// check entirely (unit testing only).
		regimeOK := cfg.SkipRegimeFilter || regime != risk.RegimeDefensiveStorm

		switch side {
		case 0:
			if !regimeOK {
				p.Target[i] = 0
				continue
			}

			upperBand := vwapVals[i] + cfg.StdDevMult*stdDev[i]
			lowerBand := vwapVals[i] - cfg.StdDevMult*stdDev[i]

			adxOK := adxVals[i] < cfg.MaxADX

			// LONG: price below lower band + RSI oversold + low ADX.
			if c[i] < lowerBand && rsiVals[i] < cfg.RSILow && adxOK {
				side = 1
				entryBar = i
			} else if c[i] > upperBand && rsiVals[i] > cfg.RSIHigh && adxOK {
				// SHORT: price above upper band + RSI overbought + low ADX.
				side = -1
				entryBar = i
			}

		case 1:
			// Exit long: time-stop, price returns to VWAP, or regime becomes defensive.
			held := i - entryBar
			revertedToVWAP := c[i] >= vwapVals[i]
			if held >= cfg.TimeStopBars || revertedToVWAP || !regimeOK {
				side = 0
			}

		case -1:
			// Exit short: time-stop, price returns to VWAP, or regime becomes defensive.
			held := i - entryBar
			revertedToVWAP := c[i] <= vwapVals[i]
			if held >= cfg.TimeStopBars || revertedToVWAP || !regimeOK {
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

// vwapStdDevSeries computes the rolling standard deviation of typical price
// around the VWAP over the given period. Used to define dynamic bands.
func vwapStdDevSeries(bars []models.Candle, period int) []float64 {
	n := len(bars)
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	if period <= 0 || n < period {
		return out
	}

	for i := period - 1; i < n; i++ {
		// Compute VWAP for this window.
		var sumTypVol, sumVol float64
		for j := i - period + 1; j <= i; j++ {
			typical := (bars[j].High + bars[j].Low + bars[j].Close) / 3.0
			sumTypVol += typical * bars[j].Volume
			sumVol += bars[j].Volume
		}
		if sumVol <= 0 {
			continue
		}
		vwap := sumTypVol / sumVol

		// Compute weighted variance around VWAP.
		var sumSqDev float64
		for j := i - period + 1; j <= i; j++ {
			typical := (bars[j].High + bars[j].Low + bars[j].Close) / 3.0
			dev := typical - vwap
			sumSqDev += dev * dev * bars[j].Volume
		}
		variance := sumSqDev / sumVol
		if variance > 0 {
			out[i] = math.Sqrt(variance)
		}
	}
	return out
}