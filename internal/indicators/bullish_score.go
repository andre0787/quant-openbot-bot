package indicators

import (
	"math"

	"quant-openbot-bot/internal/models"
)

// CalculateSMA computes simple moving average.
func CalculateSMA(c []models.Candle, p int) float64 {
	if p <= 0 || len(c) < p {
		return 0
	}
	var sum float64
	for _, bar := range c[len(c)-p:] {
		sum += bar.Close
	}
	return sum / float64(p)
}

// CalculateMACD calculates MACD Line, Signal Line and Histogram for the latest bar.
func CalculateMACD(c []models.Candle, fastP, slowP, signalP int) (float64, float64, float64, float64) {
	if len(c) < slowP+signalP {
		return 0, 0, 0, 0
	}
	v := make([]float64, len(c))
	for i, x := range c {
		v[i] = x.Close
	}

	// Calculate fast EMA and slow EMA series
	calcEMASeries := func(vals []float64, period int) []float64 {
		out := make([]float64, len(vals))
		for i := range out {
			out[i] = math.NaN()
		}
		if period <= 0 || len(vals) < period {
			return out
		}
		var seed float64
		for i := 0; i < period; i++ {
			seed += vals[i]
		}
		out[period-1] = seed / float64(period)
		k := 2.0 / float64(period+1)
		for i := period; i < len(vals); i++ {
			out[i] = vals[i]*k + out[i-1]*(1-k)
		}
		return out
	}

	fastEMA := calcEMASeries(v, fastP)
	slowEMA := calcEMASeries(v, slowP)

	macdLine := make([]float64, len(v))
	for i := range macdLine {
		if math.IsNaN(fastEMA[i]) || math.IsNaN(slowEMA[i]) {
			macdLine[i] = math.NaN()
		} else {
			macdLine[i] = fastEMA[i] - slowEMA[i]
		}
	}

	signalLine := make([]float64, len(v))
	for i := range signalLine {
		signalLine[i] = math.NaN()
	}

	start := -1
	for i := 0; i < len(v); i++ {
		if !math.IsNaN(macdLine[i]) {
			start = i
			break
		}
	}

	if start != -1 && len(v)-start >= signalP {
		var seed float64
		for i := start; i < start+signalP; i++ {
			seed += macdLine[i]
		}
		signalLine[start+signalP-1] = seed / float64(signalP)
		k := 2.0 / float64(signalP+1)
		for i := start + signalP; i < len(v); i++ {
			signalLine[i] = macdLine[i]*k + signalLine[i-1]*(1-k)
		}
	}

	n := len(v)
	latestLine := macdLine[n-1]
	latestSignal := signalLine[n-1]
	latestHist := latestLine - latestSignal

	prevHist := 0.0
	if n >= 2 && !math.IsNaN(macdLine[n-2]) && !math.IsNaN(signalLine[n-2]) {
		prevHist = macdLine[n-2] - signalLine[n-2]
	}

	return latestLine, latestSignal, latestHist, prevHist
}

// CalculateADX computes the average directional index and directional movements (+DI, -DI).
func CalculateADX(c []models.Candle, p int) (float64, float64, float64) {
	n := len(c)
	if p <= 0 || n <= p*2 {
		return 0, 0, 0
	}

	tr := make([]float64, n)
	plusDM := make([]float64, n)
	minusDM := make([]float64, n)

	for i := 1; i < n; i++ {
		h, l := c[i].High, c[i].Low
		ph, pl, pc := c[i-1].High, c[i-1].Low, c[i-1].Close

		hl := h - l
		hpc := math.Abs(h - pc)
		lpc := math.Abs(l - pc)
		tr[i] = math.Max(hl, math.Max(hpc, lpc))

		upMove := h - ph
		downMove := pl - l
		if upMove > downMove && upMove > 0 {
			plusDM[i] = upMove
		}
		if downMove > upMove && downMove > 0 {
			minusDM[i] = downMove
		}
	}

	var trSmooth, plusSmooth, minusSmooth float64
	for i := 1; i <= p; i++ {
		trSmooth += tr[i]
		plusSmooth += plusDM[i]
		minusSmooth += minusDM[i]
	}

	dx := make([]float64, n)
	for i := range dx {
		dx[i] = math.NaN()
	}

	var dmp, dmn float64
	for i := p + 1; i < n; i++ {
		trSmooth = trSmooth - (trSmooth / float64(p)) + tr[i]
		plusSmooth = plusSmooth - (plusSmooth / float64(p)) + plusDM[i]
		minusSmooth = minusSmooth - (minusSmooth / float64(p)) + minusDM[i]

		if trSmooth > 0 {
			dmp = (plusSmooth / trSmooth) * 100
			dmn = (minusSmooth / trSmooth) * 100
			diSum := dmp + dmn
			if diSum > 0 {
				dx[i] = (math.Abs(dmp-dmn) / diSum) * 100
			}
		}
	}

	startDX := -1
	for i := 0; i < n; i++ {
		if !math.IsNaN(dx[i]) {
			startDX = i
			break
		}
	}

	adx := 0.0
	if startDX != -1 && n-startDX >= p {
		var sumDX float64
		for i := startDX; i < startDX+p; i++ {
			sumDX += dx[i]
		}
		adx = sumDX / float64(p)
		for i := startDX + p; i < n; i++ {
			if !math.IsNaN(dx[i]) {
				adx = (adx*float64(p-1) + dx[i]) / float64(p)
			}
		}
	}

	return adx, dmp, dmn
}

// ComputeBullishCompositeScore calculates the multi-factor score (0 to 9.5) from trading_skills.
func ComputeBullishCompositeScore(c []models.Candle, rsi, ema9, ema21 float64) float64 {
	if len(c) < 50 {
		return 0
	}
	latestPrice := c[len(c)-1].Close

	score := 0.0

	// 1. SMA Trend Conditions (+2.0 max)
	sma20 := CalculateSMA(c, 20)
	sma50 := CalculateSMA(c, 50)
	if sma20 > 0 && latestPrice > sma20 {
		score += 1.0
	}
	if sma50 > 0 && latestPrice > sma50 {
		score += 1.0
	}

	// 2. RSI Healthy Momentum (+1.0 max)
	if rsi >= 50 && rsi <= 70 {
		score += 1.0
	} else if rsi >= 30 && rsi < 50 {
		score += 0.5
	} else if rsi < 30 {
		score += 0.25
	}

	// 3. MACD Momentum Acceleration (+1.5 max)
	macdLine, macdSignal, macdHist, prevHist := CalculateMACD(c, 12, 26, 9)
	if macdLine > macdSignal {
		score += 1.0
	}
	if macdHist > prevHist {
		score += 0.5
	}

	// 4. EMA Golden/Death cross (+0.5 or -0.25)
	if ema9 > 0 && ema21 > 0 {
		if ema9 > ema21 {
			score += 0.5
		} else {
			score -= 0.25
		}
	}

	// 5. ADX Trend Strength (+1.5 max)
	adx, dmp, dmn := CalculateADX(c, 14)
	if adx > 25 && dmp > dmn {
		score += 1.5
	} else if dmp > dmn {
		score += 0.5
	}

	if score < 0 {
		score = 0
	}
	return math.Round(score*100) / 100
}
