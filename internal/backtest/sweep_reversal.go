package backtest

import (
	"fmt"
	"math"

	"quant-openbot-bot/internal/models"
)

// LiquiditySweepReversalConfig holds parameters for the liquidity sweep reversal
// strategy. The alpha thesis: stop-hunts create predictable reversals when price
// sweeps a prior swing high/low but fails to sustain, especially in ranging or
// low-volatility regimes where institutional liquidity grabs are common.
type LiquiditySweepReversalConfig struct {
	// SweepLookback is the number of bars to look back for swing high/low detection.
	SweepLookback int
	// ADXPeriod is the period for ADX trend strength filter.
	ADXPeriod int
	// MaxADX is the maximum ADX value allowed for entry (avoid trending markets).
	MaxADX float64
	// MinVolumeZScore is the minimum volume z-score for confirmation.
	MinVolumeZScore float64
	// VWAPPeriod is the period for VWAP directional confirmation.
	VWAPPeriod int
	// ATRMult is the stop distance as a multiple of ATR from the sweep candle wick.
	ATRMult float64
	// ScaleOutR is the R-multiple at which 50% position is closed.
	ScaleOutR float64
	// TimeStopBars is the maximum bars to hold before forced exit.
	TimeStopBars int
}

// DefaultLiquiditySweepReversalConfig returns baseline parameters tuned for
// crypto perpetual futures on 1H timeframe.
func DefaultLiquiditySweepReversalConfig() LiquiditySweepReversalConfig {
	return LiquiditySweepReversalConfig{
		SweepLookback:   20,
		ADXPeriod:       14,
		MaxADX:          30.0,
		MinVolumeZScore: 0.5,
		VWAPPeriod:      50,
		ATRMult:         1.5,
		ScaleOutR:       1.5,
		TimeStopBars:    18,
	}
}

// LiquiditySweepReversal implements the Strategy interface for stop-hunt
// reversal trading. It detects liquidity sweeps using the same logic as
// indicators.DetectLiquiditySweep but in causal series form.
type LiquiditySweepReversal struct {
	Cfg LiquiditySweepReversalConfig
}

func (s LiquiditySweepReversal) Name() string {
	return fmt.Sprintf("sweep_reversal_lb%d_adx%.0f", s.Cfg.SweepLookback, s.Cfg.MaxADX)
}

// Plan generates trading signals based on liquidity sweep detection.
// LONG: bearSweep AND ADX < MaxADX AND VolumeZScore > MinVolumeZScore AND Close > VWAP
// SHORT: bullSweep AND ADX < MaxADX AND VolumeZScore > MinVolumeZScore AND Close < VWAP
// Exit: opposite signal, time-stop, or scale-out target hit.
func (s LiquiditySweepReversal) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}

	if n < s.Cfg.SweepLookback+2 || s.Cfg.SweepLookback < 2 {
		return p
	}

	cfg := s.Cfg
	if cfg.ADXPeriod <= 0 {
		cfg.ADXPeriod = 14
	}
	if cfg.VWAPPeriod <= 0 {
		cfg.VWAPPeriod = 50
	}
	if cfg.ATRMult <= 0 {
		cfg.ATRMult = 1.5
	}
	if cfg.TimeStopBars <= 0 {
		cfg.TimeStopBars = 18
	}

	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)
	adxVals, _, _ := adxSeries(bars, cfg.ADXPeriod)
	vwapVals := vwapSeries(bars, cfg.VWAPPeriod)
	volZ := volumeZScoreSeries(bars, 20)

	side := 0
	entryBar := 0

	for i := cfg.SweepLookback + 1; i < n; i++ {
		if math.IsNaN(atr[i]) || math.IsNaN(adxVals[i]) || math.IsNaN(vwapVals[i]) {
			continue
		}

		// Detect liquidity sweep at bar i using causal window.
		bullSweep, bearSweep := detectSweepAtBar(bars, i, cfg.SweepLookback)

		// Filter conditions.
		adxOK := adxVals[i] < cfg.MaxADX
		volOK := volZ[i] > cfg.MinVolumeZScore
		aboveVWAP := c[i] > vwapVals[i]
		belowVWAP := c[i] < vwapVals[i]

		switch side {
		case 0:
			// Entry conditions.
			if bearSweep && adxOK && volOK && aboveVWAP {
				side = 1
				entryBar = i
			} else if bullSweep && adxOK && volOK && belowVWAP {
				side = -1
				entryBar = i
			}
		case 1:
			// Exit long: time-stop or opposite sweep.
			held := i - entryBar
			if held >= cfg.TimeStopBars || bullSweep {
				side = 0
			}
		case -1:
			// Exit short: time-stop or opposite sweep.
			held := i - entryBar
			if held >= cfg.TimeStopBars || bearSweep {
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

// detectSweepAtBar checks for liquidity sweep at a specific bar index.
// This is the causal series version of indicators.DetectLiquiditySweep.
func detectSweepAtBar(bars []models.Candle, idx, lookback int) (bullSweep, bearSweep bool) {
	if idx < lookback || idx >= len(bars) {
		return false, false
	}

	curr := bars[idx]

	// Find prior swing high and low over [idx-lookback, idx-1].
	priorHigh := bars[idx-lookback].High
	priorLow := bars[idx-lookback].Low
	for j := idx - lookback; j < idx; j++ {
		if bars[j].High > priorHigh {
			priorHigh = bars[j].High
		}
		if bars[j].Low < priorLow {
			priorLow = bars[j].Low
		}
	}

	body := math.Abs(curr.Close - curr.Open)
	range_ := curr.High - curr.Low
	upperWick := curr.High - math.Max(curr.Open, curr.Close)
	lowerWick := math.Min(curr.Open, curr.Close) - curr.Low

	wickThreshold := math.Max(body, range_*0.35)

	// Bull sweep (SHORT trigger): broke prior high but closed below with upper rejection.
	if curr.High > priorHigh && curr.Close < priorHigh && upperWick >= wickThreshold {
		bullSweep = true
	}
	// Bear sweep (LONG trigger): broke prior low but closed above with lower rejection.
	if curr.Low < priorLow && curr.Close > priorLow && lowerWick >= wickThreshold {
		bearSweep = true
	}

	return bullSweep, bearSweep
}

// vwapSeries computes rolling VWAP over a lookback window for each bar.
func vwapSeries(bars []models.Candle, period int) []float64 {
	n := len(bars)
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	if period <= 0 || n < period {
		return out
	}

	for i := period - 1; i < n; i++ {
		var sumTypVol, sumVol float64
		for j := i - period + 1; j <= i; j++ {
			typical := (bars[j].High + bars[j].Low + bars[j].Close) / 3.0
			sumTypVol += typical * bars[j].Volume
			sumVol += bars[j].Volume
		}
		if sumVol > 0 {
			out[i] = sumTypVol / sumVol
		}
	}
	return out
}

// volumeZScoreSeries computes rolling volume z-score for each bar.
func volumeZScoreSeries(bars []models.Candle, period int) []float64 {
	n := len(bars)
	out := make([]float64, n)
	for i := range out {
		out[i] = 0
	}
	if period <= 1 || n < period+1 {
		return out
	}

	for i := period; i < n; i++ {
		var sum, sumSq float64
		for j := i - period; j < i; j++ {
			sum += bars[j].Volume
			sumSq += bars[j].Volume * bars[j].Volume
		}
		mean := sum / float64(period)
		variance := sumSq/float64(period) - mean*mean
		if variance <= 0 {
			continue
		}
		sd := math.Sqrt(variance)
		if sd == 0 {
			continue
		}
		out[i] = (bars[i].Volume - mean) / sd
	}
	return out
}