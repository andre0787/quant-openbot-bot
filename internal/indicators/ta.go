package indicators

import (
	"math"
	"quant-openbot-bot/internal/models"
)

func CalculateEMA(values []float64, period int) float64 {
	if period <= 0 || len(values) < period {
		return 0
	}
	var x float64
	for _, v := range values[:period] {
		x += v
	}
	x /= float64(period)
	a := 2 / float64(period+1)
	for _, v := range values[period:] {
		x += a * (v - x)
	}
	return x
}
func CalculateRSI(c []models.Candle, p int) float64 {
	if p <= 0 || len(c) < p+1 {
		return 50
	}
	var g, l float64
	for i := 1; i <= p; i++ {
		d := c[i].Close - c[i-1].Close
		if d > 0 {
			g += d
		} else {
			l -= d
		}
	}
	g /= float64(p)
	l /= float64(p)
	for i := p + 1; i < len(c); i++ {
		d := c[i].Close - c[i-1].Close
		gain, loss := math.Max(d, 0), math.Max(-d, 0)
		g = (g*float64(p-1) + gain) / float64(p)
		l = (l*float64(p-1) + loss) / float64(p)
	}
	if l == 0 {
		if g == 0 {
			return 50
		}
		return 100
	}
	return 100 - 100/(1+g/l)
}
func CalculateATR(c []models.Candle, p int) float64 {
	if p <= 0 || len(c) < p+1 {
		return 0
	}
	tr := func(i int) float64 {
		return math.Max(c[i].High-c[i].Low, math.Max(math.Abs(c[i].High-c[i-1].Close), math.Abs(c[i].Low-c[i-1].Close)))
	}
	var a float64
	for i := 1; i <= p; i++ {
		a += tr(i)
	}
	a /= float64(p)
	for i := p + 1; i < len(c); i++ {
		a = (a*float64(p-1) + tr(i)) / float64(p)
	}
	return a
}
func CalculateBollingerWidthPct(c []models.Candle, p int, m float64) float64 {
	if p <= 0 || len(c) < p || m <= 0 {
		return 0
	}
	x := c[len(c)-p:]
	var mean float64
	for _, v := range x {
		mean += v.Close
	}
	mean /= float64(p)
	if mean <= 0 {
		return 0
	}
	var variance float64
	for _, v := range x {
		variance += math.Pow(v.Close-mean, 2)
	}
	return 2 * m * math.Sqrt(variance/float64(p)) / mean * 100
}

// CalculateSqueeze detects Bollinger Bands Squeeze inside Keltner Channels (TTM Squeeze).
// Parameters:
//   bbPeriod: period for Bollinger Bands (typically 20)
//   bbMult: multiplier for Bollinger Bands standard deviation (typically 2.0)
//   kcPeriod: period for Keltner Channels ATR (typically 14 or 20)
//   kcMult: multiplier for Keltner Channels ATR (typically 1.5)
// Returns:
//   squeezeOn: true when BB is entirely inside KC (volatility compression)
//   squeezeRatio: ratio of (bbMult * stdDev) / (kcMult * atr). When <= 1.0, Squeeze is ON.
//   momentum: price difference relative to SMA base (positive = bullish bias, negative = bearish)
func CalculateSqueeze(c []models.Candle, bbPeriod int, bbMult float64, kcPeriod int, kcMult float64) (bool, float64, float64) {
	if bbPeriod <= 0 || len(c) < bbPeriod || kcPeriod <= 0 || len(c) < kcPeriod+1 || bbMult <= 0 || kcMult <= 0 {
		return false, 0, 0
	}
	// 1. SMA of Close for bbPeriod
	x := c[len(c)-bbPeriod:]
	var sum float64
	for _, v := range x {
		sum += v.Close
	}
	mean := sum / float64(bbPeriod)

	// 2. Standard deviation of Close
	var variance float64
	for _, v := range x {
		variance += math.Pow(v.Close-mean, 2)
	}
	stdDev := math.Sqrt(variance / float64(bbPeriod))
	bbHalfWidth := bbMult * stdDev

	// 3. ATR for kcPeriod
	atr := CalculateATR(c, kcPeriod)
	kcHalfWidth := kcMult * atr

	if kcHalfWidth <= 0 {
		return false, 0, 0
	}

	ratio := bbHalfWidth / kcHalfWidth
	squeezeOn := ratio <= 1.0
	momentum := c[len(c)-1].Close - mean

	return squeezeOn, ratio, momentum
}

func CalculateVolumeZScore(c []models.Candle, p int) float64 {
	if p <= 1 || len(c) < p {
		return 0
	}
	x := c[len(c)-p:]
	var mean float64
	for _, v := range x {
		mean += v.Volume
	}
	mean /= float64(p)
	var variance float64
	for _, v := range x {
		variance += math.Pow(v.Volume-mean, 2)
	}
	sd := math.Sqrt(variance / float64(p))
	if sd == 0 {
		return 0
	}
	return (x[len(x)-1].Volume - mean) / sd
}
func CalculateGridLevels(mid float64, spread, count int) ([]float64, []float64) {
	if mid <= 0 || spread <= 0 || count <= 0 {
		return nil, nil
	}
	var buys, sells []float64
	for i := 1; i <= count; i++ {
		d := float64(spread) * float64(i) / 10000
		if d >= 1 {
			break
		}
		buys = append(buys, mid*(1-d))
		sells = append(sells, mid*(1+d))
	}
	return buys, sells
}

// CalculateVWAP computes Volume-Weighted Average Price over period p (or all candles if p <= 0).
func CalculateVWAP(c []models.Candle, p int) float64 {
	if len(c) == 0 {
		return 0
	}
	start := 0
	if p > 0 && len(c) > p {
		start = len(c) - p
	}
	var sumVol, sumTypicalVol float64
	for i := start; i < len(c); i++ {
		typical := (c[i].High + c[i].Low + c[i].Close) / 3.0
		sumTypicalVol += typical * c[i].Volume
		sumVol += c[i].Volume
	}
	if sumVol <= 0 {
		return c[len(c)-1].Close
	}
	return sumTypicalVol / sumVol
}

// DetectLiquiditySweep detects liquidity sweeps / stop hunts from OpenMarket Price Action.
// bullSweep (SHORT trigger): broke prior high but closed below it with upper rejection wick.
// bearSweep (LONG trigger): broke prior low but closed above it with lower rejection wick.
func DetectLiquiditySweep(c []models.Candle, lookback int) (bullSweep bool, bearSweep bool) {
	if lookback < 2 || len(c) < lookback+1 {
		return false, false
	}
	curr := c[len(c)-1]
	priorHigh, priorLow := c[len(c)-1-lookback].High, c[len(c)-1-lookback].Low
	for i := len(c) - 1 - lookback; i < len(c)-1; i++ {
		priorHigh = math.Max(priorHigh, c[i].High)
		priorLow = math.Min(priorLow, c[i].Low)
	}

	body := math.Abs(curr.Close - curr.Open)
	upperWick := curr.High - math.Max(curr.Open, curr.Close)
	lowerWick := math.Min(curr.Open, curr.Close) - curr.Low

	if curr.High > priorHigh && curr.Close < priorHigh && upperWick >= math.Max(body, (curr.High-curr.Low)*0.35) {
		bullSweep = true
	}
	if curr.Low < priorLow && curr.Close > priorLow && lowerWick >= math.Max(body, (curr.High-curr.Low)*0.35) {
		bearSweep = true
	}
	return bullSweep, bearSweep
}

// DetectFairValueGap checks for 3-candle imbalance (Fair Value Gap / FVG) from OpenMarket.
func DetectFairValueGap(c []models.Candle) (bullishFVG bool, bearishFVG bool, gapHigh float64, gapLow float64) {
	if len(c) < 3 {
		return false, false, 0, 0
	}
	i := len(c) - 1
	if c[i].Low > c[i-2].High {
		return true, false, c[i].Low, c[i-2].High
	}
	if c[i].High < c[i-2].Low {
		return false, true, c[i-2].Low, c[i].High
	}
	return false, false, 0, 0
}
func ComputeAll(c []models.Candle, spread int) models.TechnicalIndicators {
	v := make([]float64, len(c))
	for i, x := range c {
		v[i] = x.Close
	}
	rsi := CalculateRSI(c, 14)
	ema9 := CalculateEMA(v, 9)
	ema21 := CalculateEMA(v, 21)
	ema200 := CalculateEMA(v, 200)
	atr14 := CalculateATR(c, 14)
	bbWidth := CalculateBollingerWidthPct(c, 20, 2)
	volZ := CalculateVolumeZScore(c, 20)
	bullScore := ComputeBullishCompositeScore(c, rsi, ema9, ema21)
	adx, _, _ := CalculateADX(c, 14)
	_, _, macdHist, _ := CalculateMACD(c, 12, 26, 9)
	vwap := CalculateVWAP(c, 50)
	bullSweep, bearSweep := DetectLiquiditySweep(c, 20)
	sweepStr := "NONE"
	if bullSweep {
		sweepStr = "BULL_SWEEP_REJECTION" // Bearish / Short opportunity
	} else if bearSweep {
		sweepStr = "BEAR_SWEEP_REJECTION" // Bullish / Long opportunity
	}
	squeezeOn, squeezeRatio, _ := CalculateSqueeze(c, 20, 2.0, 14, 1.5)

	r := models.TechnicalIndicators{
		RSI14:          rsi,
		EMA9:           ema9,
		EMA21:          ema21,
		EMA200:         ema200,
		ATR14:          atr14,
		BBWidthPct:     bbWidth,
		VolumeZScore:   volZ,
		BullishScore:   bullScore,
		ADX14:          adx,
		MACDHist:       macdHist,
		VWAP:           vwap,
		LiquiditySweep: sweepStr,
		SqueezeOn:      squeezeOn,
		SqueezeRatio:   squeezeRatio,
	}
	if len(c) > 0 {
		r.GridBuyLevels, r.GridSellLevels = CalculateGridLevels(c[len(c)-1].Close, spread, 5)
	}
	return r
}
