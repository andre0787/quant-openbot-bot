package backtest

import (
	"math"

	"quant-openbot-bot/internal/models"
)

// ScoreConfig parameterizes the Bullish Composite state machine.
type ScoreConfig struct {
	Threshold   float64 // score needed to go with the trend
	ExitScore   float64 // score at or below which the position is closed
	ATRMult     float64 // stop distance as a multiple of ATR
	AllowShort  bool    // also trade the mirrored bearish score
	Regime      bool    // require price on the right side of the 200-bar EMA
	StopOnly    bool    // leave the position only through the stop, not the score
	FundingGate bool    // block entries when funding is crowded on that side
	FundingHigh float64 // z-score above which new longs are blocked
	FundingLow  float64 // z-score below which new shorts are blocked
	MinADX      float64 // minimum ADX(14) for a fresh entry (0 = off)
	MinATRFrac  float64 // minimum ATR/price fraction for a fresh entry (0 = off)
}

// compositeScoreSeries computes the trading_skills Bullish Composite score for
// every bar. dir=1 is the long score; dir=-1 mirrors each condition for the
// short side. Values are NaN while the indicators are still warming up.
func compositeScoreSeries(bars []models.Candle, dir int) []float64 {
	n := len(bars)
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	if n < 51 {
		return out
	}
	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)
	sma20 := smaSeries(c, 20)
	sma50 := smaSeries(c, 50)
	rsi := rsiSeries(bars, 14)
	ema9 := emaSeries(c, 9)
	ema21 := emaSeries(c, 21)
	macdLine, macdSignal, macdHist := macdSeries(c, 12, 26, 9)
	adx, dmp, dmn := adxSeries(bars, 14)
	long := dir >= 0

	for i := 50; i < n; i++ {
		if math.IsNaN(atr[i]) || math.IsNaN(sma50[i]) || math.IsNaN(macdHist[i]) {
			continue
		}
		score := 0.0
		// 1. Price against the two structural averages.
		if !math.IsNaN(sma20[i]) && ((long && c[i] > sma20[i]) || (!long && c[i] < sma20[i])) {
			score += 1.0
		}
		if (long && c[i] > sma50[i]) || (!long && c[i] < sma50[i]) {
			score += 1.0
		}
		// 2. RSI in the momentum band.
		if !math.IsNaN(rsi[i]) {
			if long {
				if rsi[i] >= 50 && rsi[i] <= 70 {
					score += 1.0
				} else if rsi[i] >= 30 && rsi[i] < 50 {
					score += 0.5
				}
			} else {
				if rsi[i] >= 30 && rsi[i] <= 50 {
					score += 1.0
				} else if rsi[i] > 50 && rsi[i] <= 70 {
					score += 0.5
				} else if rsi[i] > 70 {
					score += 0.25
				}
			}
		}
		// 3. MACD position and acceleration.
		if !math.IsNaN(macdLine[i]) && !math.IsNaN(macdSignal[i]) {
			if (long && macdLine[i] > macdSignal[i]) || (!long && macdLine[i] < macdSignal[i]) {
				score += 1.0
			}
		}
		if i > 0 && !math.IsNaN(macdHist[i-1]) {
			if (long && macdHist[i] > macdHist[i-1]) || (!long && macdHist[i] < macdHist[i-1]) {
				score += 0.5
			}
		}
		// 4. Fast EMA against the slow one.
		if !math.IsNaN(ema9[i]) && !math.IsNaN(ema21[i]) {
			if (long && ema9[i] > ema21[i]) || (!long && ema9[i] < ema21[i]) {
				score += 0.5
			} else {
				score -= 0.25
			}
		}
		// 5. Directional strength.
		if !math.IsNaN(adx[i]) && !math.IsNaN(dmp[i]) && !math.IsNaN(dmn[i]) {
			lead := dmp[i] > dmn[i]
			if !long {
				lead = dmn[i] > dmp[i]
			}
			if adx[i] > 25 && lead {
				score += 1.5
			} else if lead {
				score += 0.5
			}
		}
		out[i] = score
	}
	return out
}

// BullishScoreStrategy implements the composite multi-indicator scanner from
// trading_skills. It evaluates SMA20/50, RSI 50-70, MACD histogram, EMA9/21
// cross and ADX trend strength.
type BullishScoreStrategy struct {
	Threshold float64 // Minimum composite score to enter long (e.g., 5.0 or 6.0)
	ExitScore float64 // Score below which position exits (e.g., 3.0)
	ATRMult   float64
}

func (s BullishScoreStrategy) Name() string {
	return compositeName(ScoreConfig{Threshold: s.Threshold, ExitScore: s.ExitScore, ATRMult: s.ATRMult})
}

func (s BullishScoreStrategy) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}
	atr := atrSeries(bars, atrPeriod)
	scores := compositeScoreSeries(bars, 1)

	side := 0
	for i := 0; i < n; i++ {
		if math.IsNaN(scores[i]) {
			continue
		}
		if side == 0 && scores[i] >= s.Threshold {
			side = 1
		} else if side == 1 && scores[i] <= s.ExitScore {
			side = 0
		}
		p.Target[i] = side
		p.StopFrac[i] = stops(atr[i], bars[i].Close, s.ATRMult)
	}
	return p
}

func compositeName(c ScoreConfig) string {
	return "score_thr" + trimNum(c.Threshold) + "_exit" + trimNum(c.ExitScore) + "_atr" + trimNum(c.ATRMult)
}

// trimNum formats a parameter without trailing zeros, for stable names.
func trimNum(v float64) string {
	dec := int(math.Round(v * 10))
	if dec%10 == 0 {
		return itoaSmall(dec / 10)
	}
	return itoaSmall(dec/10) + "p" + itoaSmall(dec%10)
}

// SymbolSignals is one instrument prepared for the portfolio simulator: the
// per-bar composite scores, the state machine target and the stop distance.
type SymbolSignals struct {
	Symbol  string
	Bars    []models.Candle
	Long    []float64
	Short   []float64
	Stop    []float64
	EMA200  []float64
	Funding []float64
	Target  []int
	Score   []float64 // score behind Target; 0 when flat
	ADX     []float64 // ADX(14) per bar, NaN while warming up
}

// PrepareSignals computes the causal indicator series for one symbol: the long
// score, the mirrored short score and the ATR stop distance. It does not apply
// a threshold, so one preparation can serve a whole parameter grid.
func PrepareSignals(symbol string, bars []models.Candle) SymbolSignals {
	atr := atrSeries(bars, atrPeriod)
	adx, _, _ := adxSeries(bars, 14)
	sig := SymbolSignals{
		Symbol:  symbol,
		Bars:    bars,
		Long:    compositeScoreSeries(bars, 1),
		Short:   compositeScoreSeries(bars, -1),
		Stop:    make([]float64, len(bars)),
		EMA200:  emaSeries(closes(bars), 200),
		Funding: make([]float64, len(bars)),
		ADX:     adx,
	}
	for i := range bars {
		sig.Stop[i] = atrFraction(bars[i].Close, atr[i])
	}
	return sig
}

// clampStopFrac bounds a stop distance to the same range the single-asset
// engine uses, so both paths size risk alike.
func clampStopFrac(f float64) float64 {
	if f <= 0 || math.IsNaN(f) {
		return 0
	}
	if f < minStopFrac {
		return minStopFrac
	}
	if f > maxStopFrac {
		return maxStopFrac
	}
	return f
}

// atrFraction is the ATR distance as a fraction of price, unbounded here so the
// caller can apply its own multiple before the stop is clamped.
func atrFraction(price, atr float64) float64 {
	if price <= 0 || atr <= 0 || math.IsNaN(atr) {
		return 0
	}
	return atr / price
}

// ApplyConfig runs the threshold/exit state machine over prepared scores and
// returns a copy carrying the per-bar target and the supporting score.
func (s SymbolSignals) ApplyConfig(cfg ScoreConfig) SymbolSignals {
	out := s
	out.Target = make([]int, len(s.Bars))
	out.Score = make([]float64, len(s.Bars))
	out.Stop = make([]float64, len(s.Bars))
	for i := range s.Bars {
		out.Stop[i] = clampStopFrac(s.Stop[i] * cfg.ATRMult)
	}
	side := 0
	for i := range s.Bars {
		bull := s.Long[i]
		bear := math.NaN()
		if cfg.AllowShort {
			bear = s.Short[i]
		}
		if math.IsNaN(bull) {
			continue
		}
		above, below := true, true
		if cfg.Regime && !math.IsNaN(s.EMA200[i]) {
			above = s.Bars[i].Close > s.EMA200[i]
			below = !above
		}
		longOK, shortOK := true, true
		if cfg.FundingGate && !math.IsNaN(s.Funding[i]) {
			if cfg.FundingHigh > 0 {
				longOK = s.Funding[i] <= cfg.FundingHigh
			}
			if cfg.FundingLow < 0 {
				shortOK = s.Funding[i] >= cfg.FundingLow
			}
		}
		entryOK := func() bool {
			if cfg.MinADX > 0 && (math.IsNaN(s.ADX[i]) || s.ADX[i] < cfg.MinADX) {
				return false
			}
			if cfg.MinATRFrac > 0 && (s.Stop[i] <= 0 || s.Stop[i] < cfg.MinATRFrac) {
				return false
			}
			return true
		}
		switch side {
		case 0:
			if above && longOK && bull >= cfg.Threshold && entryOK() {
				side, out.Score[i] = 1, bull
			} else if cfg.AllowShort && below && shortOK && !math.IsNaN(bear) && bear >= cfg.Threshold && entryOK() {
				side, out.Score[i] = -1, bear
			}
		case 1:
			if !above || (!cfg.StopOnly && bull <= cfg.ExitScore) {
				side = 0
				if cfg.AllowShort && below && shortOK && !math.IsNaN(bear) && bear >= cfg.Threshold {
					side, out.Score[i] = -1, bear
				}
			} else {
				out.Score[i] = bull
			}
		case -1:
			if !below || (!cfg.StopOnly && !math.IsNaN(bear) && bear <= cfg.ExitScore) {
				side = 0
				if above && longOK && bull >= cfg.Threshold {
					side, out.Score[i] = 1, bull
				}
			} else if !math.IsNaN(bear) {
				out.Score[i] = bear
			}
		}
		out.Target[i] = side
	}
	return out
}

// BuildSignals prepares and thresholds one symbol in a single call.
func BuildSignals(symbol string, bars []models.Candle, cfg ScoreConfig) SymbolSignals {
	return PrepareSignals(symbol, bars).ApplyConfig(cfg)
}
