package backtest

import (
	"fmt"
	"math"

	"quant-openbot-bot/internal/models"
)

// smaSeries computes Simple Moving Average.
func smaSeries(v []float64, p int) []float64 {
	out := make([]float64, len(v))
	for i := range out {
		out[i] = math.NaN()
	}
	if p <= 0 || len(v) < p {
		return out
	}
	var sum float64
	for i := 0; i < len(v); i++ {
		sum += v[i]
		if i >= p {
			sum -= v[i-p]
		}
		if i >= p-1 {
			out[i] = sum / float64(p)
		}
	}
	return out
}

// macdSeries calculates MACD line, Signal line and Histogram.
func macdSeries(v []float64, fastP, slowP, signalP int) ([]float64, []float64, []float64) {
	fastEMA := emaSeries(v, fastP)
	slowEMA := emaSeries(v, slowP)
	n := len(v)
	macdLine := make([]float64, n)
	for i := range macdLine {
		if math.IsNaN(fastEMA[i]) || math.IsNaN(slowEMA[i]) {
			macdLine[i] = math.NaN()
		} else {
			macdLine[i] = fastEMA[i] - slowEMA[i]
		}
	}
	// signal line is EMA of macdLine
	// compute valid seed
	signalLine := make([]float64, n)
	hist := make([]float64, n)
	for i := range signalLine {
		signalLine[i] = math.NaN()
		hist[i] = math.NaN()
	}

	start := -1
	for i := 0; i < n; i++ {
		if !math.IsNaN(macdLine[i]) {
			start = i
			break
		}
	}
	if start != -1 && n-start >= signalP {
		var seed float64
		for i := start; i < start+signalP; i++ {
			seed += macdLine[i]
		}
		signalLine[start+signalP-1] = seed / float64(signalP)
		k := 2.0 / float64(signalP+1)
		for i := start + signalP; i < n; i++ {
			signalLine[i] = macdLine[i]*k + signalLine[i-1]*(1-k)
		}
	}

	for i := 0; i < n; i++ {
		if !math.IsNaN(macdLine[i]) && !math.IsNaN(signalLine[i]) {
			hist[i] = macdLine[i] - signalLine[i]
		}
	}
	return macdLine, signalLine, hist
}

// adxSeries computes directional indicators (+DI, -DI) and ADX.
func adxSeries(bars []models.Candle, p int) ([]float64, []float64, []float64) {
	n := len(bars)
	adx := make([]float64, n)
	dmp := make([]float64, n)
	dmn := make([]float64, n)
	for i := range adx {
		adx[i], dmp[i], dmn[i] = math.NaN(), math.NaN(), math.NaN()
	}
	if p <= 0 || n <= p*2 {
		return adx, dmp, dmn
	}

	tr := make([]float64, n)
	plusDM := make([]float64, n)
	minusDM := make([]float64, n)

	for i := 1; i < n; i++ {
		h, l := bars[i].High, bars[i].Low
		ph, pl, pc := bars[i-1].High, bars[i-1].Low, bars[i-1].Close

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

	// Wilder smoothing for TR, plusDM, minusDM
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

	for i := p + 1; i < n; i++ {
		trSmooth = trSmooth - (trSmooth / float64(p)) + tr[i]
		plusSmooth = plusSmooth - (plusSmooth / float64(p)) + plusDM[i]
		minusSmooth = minusSmooth - (minusSmooth / float64(p)) + minusDM[i]

		if trSmooth > 0 {
			dmp[i] = (plusSmooth / trSmooth) * 100
			dmn[i] = (minusSmooth / trSmooth) * 100
			diSum := dmp[i] + dmn[i]
			if diSum > 0 {
				dx[i] = (math.Abs(dmp[i]-dmn[i]) / diSum) * 100
			}
		}
	}

	// Smooth DX to get ADX
	startDX := -1
	for i := 0; i < n; i++ {
		if !math.IsNaN(dx[i]) {
			startDX = i
			break
		}
	}
	if startDX != -1 && n-startDX >= p {
		var sumDX float64
		for i := startDX; i < startDX+p; i++ {
			sumDX += dx[i]
		}
		adx[startDX+p-1] = sumDX / float64(p)
		for i := startDX + p; i < n; i++ {
			if !math.IsNaN(dx[i]) {
				adx[i] = (adx[i-1]*float64(p-1) + dx[i]) / float64(p)
			}
		}
	}

	return adx, dmp, dmn
}

// DualConfirmationStrategy requires both MACD and EMA crossovers to agree.
type DualConfirmationStrategy struct {
	FastEMA int
	SlowEMA int
	ATRMult float64
}

func (s DualConfirmationStrategy) Name() string {
	return fmt.Sprintf("dual_xover_ema%d_%d_atr%.0f", s.FastEMA, s.SlowEMA, s.ATRMult)
}

func (s DualConfirmationStrategy) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}
	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)

	fastEMA := emaSeries(c, s.FastEMA)
	slowEMA := emaSeries(c, s.SlowEMA)
	macdLine, macdSignal, _ := macdSeries(c, 12, 26, 9)

	side := 0
	for i := 30; i < n; i++ {
		if math.IsNaN(atr[i]) || math.IsNaN(slowEMA[i]) || math.IsNaN(macdSignal[i]) {
			continue
		}

		emaBull := fastEMA[i] > slowEMA[i]
		macdBull := macdLine[i] > macdSignal[i]

		if side == 0 {
			if emaBull && macdBull {
				side = 1
			} else if !emaBull && !macdBull {
				side = -1
			}
		} else if side == 1 {
			if !emaBull || !macdBull {
				side = 0
			}
		} else if side == -1 {
			if emaBull || macdBull {
				side = 0
			}
		}

		p.Target[i] = side
		p.StopFrac[i] = stops(atr[i], c[i], s.ATRMult)
	}
	return p
}
