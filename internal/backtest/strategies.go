package backtest

import (
	"fmt"
	"math"

	"quant-openbot-bot/internal/models"
)

func stops(atr, price, mult float64) float64 {
	if price <= 0 || atr <= 0 || mult <= 0 {
		return 0
	}
	f := mult * atr / price
	if f < minStopFrac {
		return minStopFrac
	}
	if f > maxStopFrac {
		return maxStopFrac
	}
	return f
}

func closes(bars []models.Candle) []float64 {
	out := make([]float64, len(bars))
	for i, b := range bars {
		out[i] = b.Close
	}
	return out
}

func emaSeries(v []float64, p int) []float64 {
	out := make([]float64, len(v))
	for i := range out {
		out[i] = math.NaN()
	}
	if p <= 0 || len(v) < p {
		return out
	}
	var seed float64
	for i := 0; i < p; i++ {
		seed += v[i]
	}
	out[p-1] = seed / float64(p)
	k := 2.0 / float64(p+1)
	for i := p; i < len(v); i++ {
		out[i] = v[i]*k + out[i-1]*(1-k)
	}
	return out
}

func atrSeries(bars []models.Candle, p int) []float64 {
	out := make([]float64, len(bars))
	for i := range out {
		out[i] = math.NaN()
	}
	if p <= 0 || len(bars) <= p {
		return out
	}
	tr := make([]float64, len(bars))
	for i := 1; i < len(bars); i++ {
		h, l, pc := bars[i].High, bars[i].Low, bars[i-1].Close
		tr[i] = math.Max(h-l, math.Max(math.Abs(h-pc), math.Abs(l-pc)))
	}
	var sum float64
	for i := 1; i <= p; i++ {
		sum += tr[i]
	}
	out[p] = sum / float64(p)
	for i := p + 1; i < len(bars); i++ {
		out[i] = (out[i-1]*float64(p-1) + tr[i]) / float64(p)
	}
	return out
}

func rsiSeries(bars []models.Candle, p int) []float64 {
	out := make([]float64, len(bars))
	for i := range out {
		out[i] = math.NaN()
	}
	if p <= 0 || len(bars) <= p {
		return out
	}
	var gain, loss float64
	for i := 1; i <= p; i++ {
		d := bars[i].Close - bars[i-1].Close
		if d > 0 {
			gain += d
		} else {
			loss -= d
		}
	}
	gain /= float64(p)
	loss /= float64(p)
	out[p] = rsiValue(gain, loss)
	for i := p + 1; i < len(bars); i++ {
		d := bars[i].Close - bars[i-1].Close
		up, down := math.Max(d, 0), math.Max(-d, 0)
		gain = (gain*float64(p-1) + up) / float64(p)
		loss = (loss*float64(p-1) + down) / float64(p)
		out[i] = rsiValue(gain, loss)
	}
	return out
}

func rsiValue(gain, loss float64) float64 {
	if loss == 0 {
		if gain == 0 {
			return 50
		}
		return 100
	}
	return 100 - 100/(1+gain/loss)
}

// priorExtremes returns the max high and min low of the n bars before i.
// Monotonic deques keep it O(n) instead of O(n*n) for long lookbacks.
func priorExtremes(bars []models.Candle, n int) (hi, lo []float64) {
	hi = make([]float64, len(bars))
	lo = make([]float64, len(bars))
	for i := range bars {
		hi[i] = math.NaN()
		lo[i] = math.NaN()
	}
	if n <= 0 || len(bars) <= n {
		return hi, lo
	}
	maxQ := make([]int, 0, n) // indices, high decreasing
	minQ := make([]int, 0, n) // indices, low increasing
	for i := 0; i < len(bars); i++ {
		// Add bar i-1 (the newest bar fully before i).
		if j := i - 1; j >= 0 {
			for len(maxQ) > 0 && bars[maxQ[len(maxQ)-1]].High <= bars[j].High {
				maxQ = maxQ[:len(maxQ)-1]
			}
			maxQ = append(maxQ, j)
			for len(minQ) > 0 && bars[minQ[len(minQ)-1]].Low >= bars[j].Low {
				minQ = minQ[:len(minQ)-1]
			}
			minQ = append(minQ, j)
		}
		// Drop bars older than the window.
		for len(maxQ) > 0 && maxQ[0] < i-n {
			maxQ = maxQ[1:]
		}
		for len(minQ) > 0 && minQ[0] < i-n {
			minQ = minQ[1:]
		}
		if i >= n && len(maxQ) > 0 && len(minQ) > 0 {
			hi[i] = bars[maxQ[0]].High
			lo[i] = bars[minQ[0]].Low
		}
	}
	return hi, lo
}

// EMATrend holds the side of a fast/slow EMA spread with an ATR stop.
type EMATrend struct {
	Fast, Slow int
	ATRMult    float64
}

func (s EMATrend) Name() string { return fmt.Sprintf("ema%d_%d_atr%.0f", s.Fast, s.Slow, s.ATRMult) }

func (s EMATrend) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}
	c := closes(bars)
	fast, slow, atr := emaSeries(c, s.Fast), emaSeries(c, s.Slow), atrSeries(bars, atrPeriod)
	for i := 0; i < n; i++ {
		if math.IsNaN(fast[i]) || math.IsNaN(slow[i]) || math.IsNaN(atr[i]) {
			continue
		}
		switch {
		case fast[i] > slow[i]:
			p.Target[i] = 1
		case fast[i] < slow[i]:
			p.Target[i] = -1
		}
		p.StopFrac[i] = stops(atr[i], c[i], s.ATRMult)
	}
	return p
}

// Donchian breaks out of a prior n-bar range and holds until the other side.
type Donchian struct {
	Lookback int
	ATRMult  float64
}

func (s Donchian) Name() string { return fmt.Sprintf("donchian%d_atr%.0f", s.Lookback, s.ATRMult) }

func (s Donchian) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}
	c := closes(bars)
	hi, lo := priorExtremes(bars, s.Lookback)
	atr := atrSeries(bars, atrPeriod)
	side := 0
	for i := 0; i < n; i++ {
		if math.IsNaN(hi[i]) || math.IsNaN(lo[i]) || math.IsNaN(atr[i]) {
			continue
		}
		switch {
		case c[i] > hi[i]:
			side = 1
		case c[i] < lo[i]:
			side = -1
		}
		p.Target[i] = side
		p.StopFrac[i] = stops(atr[i], c[i], s.ATRMult)
	}
	return p
}

// RSIMean buys oversold and sells overbought, exiting at the midline.
type RSIMean struct {
	Period, Low, High int
	ATRMult           float64
}

func (s RSIMean) Name() string {
	return fmt.Sprintf("rsi%d_%d_%d_atr%.0f", s.Period, s.Low, s.High, s.ATRMult)
}

func (s RSIMean) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}
	c := closes(bars)
	rsi, atr := rsiSeries(bars, s.Period), atrSeries(bars, atrPeriod)
	side := 0
	for i := 0; i < n; i++ {
		if math.IsNaN(rsi[i]) || math.IsNaN(atr[i]) {
			continue
		}
		switch {
		case side == 1 && rsi[i] >= 50:
			side = 0
		case side == -1 && rsi[i] <= 50:
			side = 0
		case side == 0 && rsi[i] <= float64(s.Low):
			side = 1
		case side == 0 && rsi[i] >= float64(s.High):
			side = -1
		}
		p.Target[i] = side
		p.StopFrac[i] = stops(atr[i], c[i], s.ATRMult)
	}
	return p
}

// BollingerMean fades closes outside the bands and exits at the middle band.
type BollingerMean struct {
	Period  int
	Mult    float64
	ATRMult float64
}

func (s BollingerMean) Name() string {
	return fmt.Sprintf("boll%d_%.1f_atr%.0f", s.Period, s.Mult, s.ATRMult)
}

func (s BollingerMean) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}
	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)
	mid := make([]float64, n)
	upper := make([]float64, n)
	lower := make([]float64, n)
	for i := range mid {
		mid[i], upper[i], lower[i] = math.NaN(), math.NaN(), math.NaN()
	}
	if s.Period > 0 && n >= s.Period {
		var sum, sumSq float64
		for i := 0; i < n; i++ {
			sum += c[i]
			sumSq += c[i] * c[i]
			if i >= s.Period {
				sum -= c[i-s.Period]
				sumSq -= c[i-s.Period] * c[i-s.Period]
			}
			if i < s.Period-1 {
				continue
			}
			p := float64(s.Period)
			m := sum / p
			variance := sumSq/p - m*m
			if variance < 0 {
				variance = 0
			}
			sd := math.Sqrt(variance)
			mid[i] = m
			upper[i] = m + s.Mult*sd
			lower[i] = m - s.Mult*sd
		}
	}
	side := 0
	for i := 0; i < n; i++ {
		if math.IsNaN(upper[i]) || math.IsNaN(atr[i]) {
			continue
		}
		switch {
		case side == 1 && c[i] >= mid[i]:
			side = 0
		case side == -1 && c[i] <= mid[i]:
			side = 0
		case side == 0 && c[i] < lower[i]:
			side = 1
		case side == 0 && c[i] > upper[i]:
			side = -1
		}
		p.Target[i] = side
		p.StopFrac[i] = stops(atr[i], c[i], s.ATRMult)
	}
	return p
}

// Momentum follows a return threshold over a lookback window.
type Momentum struct {
	Lookback     int
	ThresholdPct float64
	ATRMult      float64
}

func (s Momentum) Name() string {
	return fmt.Sprintf("mom%d_%.0f_atr%.0f", s.Lookback, s.ThresholdPct, s.ATRMult)
}

func (s Momentum) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}
	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)
	thr := s.ThresholdPct / 100
	for i := 0; i < n; i++ {
		if i < s.Lookback || math.IsNaN(atr[i]) || c[i-s.Lookback] <= 0 {
			continue
		}
		roc := c[i]/c[i-s.Lookback] - 1
		switch {
		case roc > thr:
			p.Target[i] = 1
		case roc < -thr:
			p.Target[i] = -1
		}
		p.StopFrac[i] = stops(atr[i], c[i], s.ATRMult)
	}
	return p
}
