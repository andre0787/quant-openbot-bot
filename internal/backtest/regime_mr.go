package backtest

import (
	"math"

	"quant-openbot-bot/internal/models"
)

const RegimeMRStrategyName = "RegimeMR 1H (ADX<22 BB+RSI)"

// RegimeMRConfig parameterizes the 1H ADX-gated Bollinger + RSI mean reversion strategy.
type RegimeMRConfig struct {
	BBPeriod  int
	BBMult    float64
	RSIPeriod int
	RSILow    float64
	RSIHigh   float64
	ADXPeriod int
	ADXMax    float64
	ATRPeriod int
	ATRMult   float64
}

// DefaultRegimeMRConfig returns the OOS-validated parameters for RegimeMR-1H.
func DefaultRegimeMRConfig() RegimeMRConfig {
	return RegimeMRConfig{
		BBPeriod:  20,
		BBMult:    2.0,
		RSIPeriod: 14,
		RSILow:    32.0,
		RSIHigh:   68.0,
		ADXPeriod: 14,
		ADXMax:    22.0,
		ATRPeriod: 14,
		ATRMult:   2.5,
	}
}

func (c RegimeMRConfig) withDefaults() RegimeMRConfig {
	d := DefaultRegimeMRConfig()
	if c.BBPeriod <= 0 {
		c.BBPeriod = d.BBPeriod
	}
	if c.BBMult <= 0 {
		c.BBMult = d.BBMult
	}
	if c.RSIPeriod <= 0 {
		c.RSIPeriod = d.RSIPeriod
	}
	if c.RSILow <= 0 {
		c.RSILow = d.RSILow
	}
	if c.RSIHigh <= 0 {
		c.RSIHigh = d.RSIHigh
	}
	if c.ADXPeriod <= 0 {
		c.ADXPeriod = d.ADXPeriod
	}
	if c.ADXMax <= 0 {
		c.ADXMax = d.ADXMax
	}
	if c.ATRPeriod <= 0 {
		c.ATRPeriod = d.ATRPeriod
	}
	if c.ATRMult <= 0 {
		c.ATRMult = d.ATRMult
	}
	return c
}

// bollingerBandsSeries returns causal SMA, upper band, and lower band using population std dev.
func bollingerBandsSeries(c []float64, period int, mult float64) (mid, upper, lower []float64) {
	n := len(c)
	mid = make([]float64, n)
	upper = make([]float64, n)
	lower = make([]float64, n)
	for i := range mid {
		mid[i], upper[i], lower[i] = math.NaN(), math.NaN(), math.NaN()
	}
	if period <= 0 || mult <= 0 || n < period {
		return mid, upper, lower
	}
	var sum, sumSq float64
	for i := 0; i < n; i++ {
		sum += c[i]
		sumSq += c[i] * c[i]
		if i >= period {
			old := c[i-period]
			sum -= old
			sumSq -= old * old
		}
		if i >= period-1 {
			m := sum / float64(period)
			variance := math.Max(0, sumSq/float64(period)-m*m)
			sd := math.Sqrt(variance)
			mid[i] = m
			upper[i] = m + mult*sd
			lower[i] = m - mult*sd
		}
	}
	return mid, upper, lower
}

// RegimeMRSignals evaluates causal RegimeMR-1H entry signals across bars.
// Target[i] is 1 for LONG, -1 for SHORT, 0 otherwise; Stop[i] is the stop distance fraction.
func RegimeMRSignals(symbol string, bars []models.Candle, cfg RegimeMRConfig) SymbolSignals {
	cfg = cfg.withDefaults()
	n := len(bars)
	out := SymbolSignals{
		Symbol: symbol,
		Bars:   bars,
		Target: make([]int, n),
		Score:  make([]float64, n),
		Stop:   make([]float64, n),
		ADX:    make([]float64, n),
	}
	if n < max(cfg.BBPeriod, cfg.ADXPeriod*2, cfg.RSIPeriod+1) {
		return out
	}
	cl := closes(bars)
	_, upper, lower := bollingerBandsSeries(cl, cfg.BBPeriod, cfg.BBMult)
	rsi := rsiSeries(bars, cfg.RSIPeriod)
	adx, _, _ := adxSeries(bars, cfg.ADXPeriod)
	atr := atrSeries(bars, cfg.ATRPeriod)
	out.ADX = adx

	for i := range bars {
		if math.IsNaN(upper[i]) || math.IsNaN(lower[i]) || math.IsNaN(rsi[i]) || math.IsNaN(adx[i]) || math.IsNaN(atr[i]) {
			continue
		}
		if cl[i] <= 0 || atr[i] <= 0 || adx[i] >= cfg.ADXMax {
			continue
		}
		stopFrac := clampStopFrac(atrFraction(cl[i], atr[i]) * cfg.ATRMult)
		if stopFrac <= 0 {
			continue
		}
		if cl[i] < lower[i] && rsi[i] <= cfg.RSILow {
			out.Target[i] = 1
			out.Stop[i] = stopFrac
			out.Score[i] = (cfg.RSILow - rsi[i]) + (lower[i]-cl[i])/atr[i]
		} else if cl[i] > upper[i] && rsi[i] >= cfg.RSIHigh {
			out.Target[i] = -1
			out.Stop[i] = stopFrac
			out.Score[i] = (rsi[i] - cfg.RSIHigh) + (cl[i]-upper[i])/atr[i]
		}
	}
	return out
}

// LatestRegimeMRSignal returns (side, stopPrice, ok) for the latest closed bar.
func LatestRegimeMRSignal(bars []models.Candle, cfg RegimeMRConfig) (int, float64, bool) {
	sig := RegimeMRSignals("", bars, cfg)
	if len(bars) == 0 {
		return 0, 0, false
	}
	i := len(bars) - 1
	if sig.Target[i] == 0 || sig.Stop[i] <= 0 {
		return 0, 0, false
	}
	px := bars[i].Close
	stop := px * (1 - float64(sig.Target[i])*sig.Stop[i])
	return sig.Target[i], stop, true
}
