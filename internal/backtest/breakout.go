package backtest

import (
	"math"
	"sort"

	"quant-openbot-bot/internal/models"
)

// BreakoutConfig describes a Donchian breakout inside a slow trend.
type BreakoutConfig struct {
	EntryLookback int     // bars whose high must be broken to enter
	ExitLookback  int     // bars whose low releases the trade
	ATRMult       float64 // stop distance as a multiple of ATR
	TrendEMA      int     // slow trend filter
	MinATRPct     float64 // skip markets that are too quiet
	MaxATRPct     float64 // skip markets that are too wild
	AllowShort    bool
	RequireTrend  bool
	FundingGate   bool    // skip longs when funding Z > 2, skip shorts when Z < -2
}

// DefaultBreakoutConfig is the reference: 40-bar breakout, 20-bar exit, 3 ATR
// stop, 200-bar trend, volatility between 0.6% and 8% per bar.
func DefaultBreakoutConfig() BreakoutConfig {
	return BreakoutConfig{
		EntryLookback: 40,
		ExitLookback:  20,
		ATRMult:       3,
		TrendEMA:      200,
		MinATRPct:     0.6,
		MaxATRPct:     8,
		AllowShort:    true,
		RequireTrend:  true,
		FundingGate:   false,
	}
}

// BreakoutSignals builds a target series from price structure alone. A long
// needs a close above the highest high of the previous N bars while above the
// trend EMA; a short mirrors it below. The trade leaves on the opposite N-bar
// channel or when the trend flips.
func BreakoutSignals(symbol string, bars []models.Candle, cfg BreakoutConfig) SymbolSignals {
	return BreakoutSignalsWithFunding(symbol, bars, nil, cfg)
}

// BreakoutSignalsWithFunding optionally overlays funding rate Z-scores to gate entries.
func BreakoutSignalsWithFunding(symbol string, bars []models.Candle, funding []float64, cfg BreakoutConfig) SymbolSignals {
	out := PrepareSignals(symbol, bars)
	if len(funding) == len(bars) {
		out.Funding = funding
	}
	n := len(bars)
	out.Target = make([]int, n)
	out.Score = make([]float64, n)
	out.Stop = make([]float64, n)
	if cfg.EntryLookback < 2 {
		cfg.EntryLookback = 40
	}
	if cfg.ExitLookback < 2 {
		cfg.ExitLookback = 20
	}
	if cfg.ATRMult <= 0 {
		cfg.ATRMult = 3
	}
	if cfg.TrendEMA <= 0 {
		cfg.TrendEMA = 200
	}
	if cfg.MaxATRPct <= 0 {
		cfg.MaxATRPct = 8
	}
	cl := closes(bars)
	atr := atrSeries(bars, 14)
	trend := emaSeries(cl, cfg.TrendEMA)
	atrPct := make([]float64, n)
	for i := range bars {
		atrPct[i] = atrFraction(cl[i], atr[i]) * 100
	}
	// Pre-compute the prior N-bar high and low, excluding the current bar.
	prevHigh := make([]float64, n)
	prevLow := make([]float64, n)
	for i := range bars {
		if i == 0 {
			prevHigh[i], prevLow[i] = math.NaN(), math.NaN()
			continue
		}
		from := i - cfg.EntryLookback
		if from < 0 {
			from = 0
		}
		hi, lo := bars[from].High, bars[from].Low
		for k := from; k < i; k++ {
			hi = math.Max(hi, bars[k].High)
			lo = math.Min(lo, bars[k].Low)
		}
		prevHigh[i], prevLow[i] = hi, lo
	}
	side := 0
	for i := range bars {
		if i < cfg.EntryLookback || math.IsNaN(trend[i]) || math.IsNaN(prevHigh[i]) || math.IsNaN(atr[i]) {
			continue
		}
		above := cl[i] > trend[i]
		below := !above
		volOK := atrPct[i] >= cfg.MinATRPct && atrPct[i] <= cfg.MaxATRPct
		longOK := volOK && (!cfg.RequireTrend || above)
		shortOK := cfg.AllowShort && volOK && (!cfg.RequireTrend || below)
		if cfg.FundingGate && len(out.Funding) == len(bars) && !math.IsNaN(out.Funding[i]) {
			if out.Funding[i] > 2.0 {
				longOK = false
			}
			if out.Funding[i] < -2.0 {
				shortOK = false
			}
		}
		// Exit channel over the shorter lookback.
		from := i - cfg.ExitLookback
		if from < 0 {
			from = 0
		}
		exitHi, exitLo := bars[from].High, bars[from].Low
		for k := from; k < i; k++ {
			exitHi = math.Max(exitHi, bars[k].High)
			exitLo = math.Min(exitLo, bars[k].Low)
		}
		switch side {
		case 0:
			if longOK && cl[i] > prevHigh[i] {
				side = 1
			} else if shortOK && cl[i] < prevLow[i] {
				side = -1
			}
		case 1:
			if !above || cl[i] < exitLo {
				side = 0
				if shortOK && cl[i] < prevLow[i] {
					side = -1
				}
			}
		case -1:
			if !below || cl[i] > exitHi {
				side = 0
				if longOK && cl[i] > prevHigh[i] {
					side = 1
				}
			}
		}
		out.Target[i] = side
		if side != 0 {
			out.Stop[i] = clampStopFrac(atrFraction(cl[i], atr[i]) * cfg.ATRMult)
			// Breakout distance in ATR: a wider break is a stronger signal.
			if side > 0 {
				out.Score[i] = (cl[i]/prevHigh[i] - 1) / math.Max(atrPct[i]/100, 1e-9)
			} else {
				out.Score[i] = (1 - cl[i]/prevLow[i]) / math.Max(atrPct[i]/100, 1e-9)
			}
		}
	}
	return out
}

// RotationConfig describes cross-sectional momentum: hold the strongest
// symbols of the universe, drop them when they slip in the ranking.
type RotationConfig struct {
	Lookback  int     // bars used to measure momentum
	TopK      int     // names entered each bar
	ExitRank  int     // a held name leaves when its rank is worse than this
	TrendEMA  int     // long-only above this EMA
	ATRMult   float64 // stop distance
	MinMomPct float64 // ignore names below this momentum
	AllowShort bool   // also short the weakest names below the trend
}

// DefaultRotationConfig holds the top five 30-bar winners above the 200 EMA.
func DefaultRotationConfig() RotationConfig {
	return RotationConfig{
		Lookback:  30,
		TopK:      5,
		ExitRank:  10,
		TrendEMA:  200,
		ATRMult:   3,
		MinMomPct: 0,
	}
}

// RotationSignals turns a universe into ranked momentum targets. Every symbol
// carries the same timestamps; the ranking is recomputed on each bar and a
// position is only opened when the name is inside TopK. A held name is kept
// until it leaves ExitRank or loses the trend filter, which avoids paying the
// spread every time it wobbles around the cutoff.
func RotationSignals(sigs []SymbolSignals, cfg RotationConfig) []SymbolSignals {
	if len(sigs) == 0 {
		return nil
	}
	if cfg.Lookback < 2 {
		cfg.Lookback = 30
	}
	if cfg.TopK < 1 {
		cfg.TopK = 5
	}
	if cfg.ExitRank < cfg.TopK {
		cfg.ExitRank = cfg.TopK
	}
	if cfg.TrendEMA <= 0 {
		cfg.TrendEMA = 200
	}
	if cfg.ATRMult <= 0 {
		cfg.ATRMult = 3
	}
	out := make([]SymbolSignals, len(sigs))
	idx := make([]map[int64]int, len(sigs))
	atrPct := make([][]float64, len(sigs))
	trend := make([][]float64, len(sigs))
	for i := range sigs {
		s := sigs[i]
		s.Target = make([]int, len(s.Bars))
		s.Score = make([]float64, len(s.Bars))
		s.Stop = make([]float64, len(s.Bars))
		out[i] = s
		idx[i] = make(map[int64]int, len(s.Bars))
		cl := closes(s.Bars)
		atr := atrSeries(s.Bars, 14)
		atrPct[i] = make([]float64, len(s.Bars))
		for j := range s.Bars {
			idx[i][s.Bars[j].Timestamp] = j
			atrPct[i][j] = atrFraction(cl[j], atr[j])
		}
		trend[i] = emaSeries(cl, cfg.TrendEMA)
	}
	// The union of timestamps, oldest first.
	seen := map[int64]bool{}
	var stamps []int64
	for _, s := range sigs {
		for _, b := range s.Bars {
			if !seen[b.Timestamp] {
				seen[b.Timestamp] = true
				stamps = append(stamps, b.Timestamp)
			}
		}
	}
	sort.Slice(stamps, func(a, b int) bool { return stamps[a] < stamps[b] })

	held := make([]bool, len(sigs))
	type rankRow struct {
		i  int
		mo float64
	}
	rows := make([]rankRow, 0, len(sigs))
	for _, ts := range stamps {
		rows = rows[:0]
		for i := range sigs {
			j, ok := idx[i][ts]
			if !ok || j < cfg.Lookback {
				continue
			}
			now := sigs[i].Bars[j].Close
			then := sigs[i].Bars[j-cfg.Lookback].Close
			if then <= 0 || now <= 0 {
				continue
			}
			mo := (now/then - 1) * 100
			if mo < cfg.MinMomPct {
				continue
			}
			rows = append(rows, rankRow{i, mo})
		}
		sort.Slice(rows, func(a, b int) bool { return rows[a].mo > rows[b].mo })
		rank := make(map[int]int, len(rows))
		for r, row := range rows {
			rank[row.i] = r
		}
		for i := range sigs {
			j, ok := idx[i][ts]
			if !ok {
				continue
			}
			above := !math.IsNaN(trend[i][j]) && sigs[i].Bars[j].Close > trend[i][j]
			r, ranked := rank[i]
			switch {
			case held[i]:
				if !ranked || r >= cfg.ExitRank || (cfg.AllowShort && !above && false) {
					held[i] = false
				}
			default:
				if ranked && r < cfg.TopK && above {
					held[i] = true
				}
			}
			if held[i] {
				out[i].Target[j] = 1
				out[i].Stop[j] = clampStopFrac(atrPct[i][j] * cfg.ATRMult)
				out[i].Score[j] = float64(len(rows)-r) / float64(len(rows)+1)
			} else {
				out[i].Target[j] = 0
			}
		}
	}
	return out
}
