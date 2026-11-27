package backtest

import (
	"math"
	"sort"

	"quant-openbot-bot/internal/models"
)

// DailySeries is one symbol on a daily timeframe.
type DailySeries struct {
	Symbol string
	Bars   []models.Candle
}

// CrossSectional ranks symbols by trailing return and holds the strongest.
// It rebalances every Rebalance days, equal weight, long only.
type CrossSectional struct {
	Lookback  int // trailing days used for the score
	TopK      int // number of symbols held
	Rebalance int // days between rebalances
	// StartTs, when set, marks the first day whose equity counts. Earlier bars
	// are warmup only: they let the first ranking use real history without
	// counting gains made before the measurement window.
	StartTs int64
}

// PortfolioOutcome measures one portfolio run.
type PortfolioOutcome struct {
	ReturnPct    float64 `json:"return_pct"`
	CAGRPct      float64 `json:"cagr_pct"`
	MaxDDPct     float64 `json:"max_dd_pct"`
	Sharpe       float64 `json:"sharpe"`
	TurnoverPct  float64 `json:"turnover_pct"` // average rebalance turnover
	ExposurePct  float64 `json:"exposure_pct"`
	Rebalances   int     `json:"rebalances"`
	Days         int     `json:"days"`
	BenchmarkPct float64 `json:"benchmark_pct"` // equal weight, buy and hold
	BTCOnlyPct   float64 `json:"btc_only_pct"`
}

// RunPortfolio simulates the ranking strategy. Decisions use closes up to day t
// and trade at day t+1's open.
func RunPortfolio(series []DailySeries, p CrossSectional, o Options) PortfolioOutcome {
	o = o.withDefaults()
	out := PortfolioOutcome{}
	if p.Lookback < 2 || p.TopK < 1 || p.Rebalance < 1 {
		return out
	}
	// Unified, sorted timeline and per-symbol lookup.
	tsSet := map[int64]bool{}
	lookup := make([]map[int64]models.Candle, len(series))
	for i, s := range series {
		lookup[i] = make(map[int64]models.Candle, len(s.Bars))
		for _, b := range s.Bars {
			tsSet[b.Timestamp] = true
			lookup[i][b.Timestamp] = b
		}
	}
	ts := make([]int64, 0, len(tsSet))
	for t := range tsSet {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	if len(ts) < p.Lookback+3 {
		return out
	}

	bar := func(i int, t int64) (models.Candle, bool) {
		b, ok := lookup[i][t]
		return b, ok
	}
	start := 0
	if p.StartTs > 0 {
		for start < len(ts) && ts[start] < p.StartTs {
			start++
		}
	}
	if start >= len(ts)-1 {
		return out
	}
	// Benchmark: equal weight across symbols with a bar on the first measured
	// day and the last day.
	var benchFirst, benchLast []float64
	for i := range series {
		f, ok1 := bar(i, ts[start])
		l, ok2 := bar(i, ts[len(ts)-1])
		if ok1 && ok2 && f.Open > 0 {
			benchFirst = append(benchFirst, f.Open)
			benchLast = append(benchLast, l.Close)
		}
	}
	if len(benchFirst) > 0 {
		var acc float64
		for i := range benchFirst {
			acc += benchLast[i] / benchFirst[i]
		}
		out.BenchmarkPct = (acc/float64(len(benchFirst)) - 1) * 100
	}
	for i, s := range series {
		if s.Symbol != "BTC" {
			continue
		}
		if f, ok := bar(i, ts[start]); ok {
			if l, ok := bar(i, ts[len(ts)-1]); ok && f.Open > 0 {
				out.BTCOnlyPct = (l.Close/f.Open - 1) * 100
			}
		}
	}

	cash := o.InitialEquity
	qty := make([]float64, len(series))
	entry := make([]float64, len(series))
	lastClose := make([]float64, len(series))
	var prevEquity float64
	rets := make([]float64, 0, len(ts))
	peak := o.InitialEquity
	traded := 0.0
	exposedDays := 0

	equityAt := func(t int64) float64 {
		e := cash
		for i := range series {
			if qty[i] == 0 {
				continue
			}
			if b, ok := bar(i, t); ok {
				lastClose[i] = b.Close
				e += qty[i] * b.Close
			} else if lastClose[i] > 0 {
				e += qty[i] * lastClose[i]
			} else if entry[i] > 0 {
				e += qty[i] * entry[i]
			}
		}
		return e
	}
	prevEquity = o.InitialEquity
	for d := 0; d < len(ts); d++ {
		t := ts[d]
		for i := range series {
			if b, ok := bar(i, t); ok && b.Close > 0 {
				lastClose[i] = b.Close
			}
		}
		if d > start && (d-start)%p.Rebalance == 0 && d >= p.Lookback && d+1 < len(ts) {
			// Score on closes up to d.
			type scored struct {
				i     int
				score float64
			}
			var ranked []scored
			for i := range series {
				now, ok1 := bar(i, t)
				then, ok2 := bar(i, ts[d-p.Lookback])
				if !ok1 || !ok2 || then.Close <= 0 {
					continue
				}
				ranked = append(ranked, scored{i, now.Close/then.Close - 1})
			}
			sort.Slice(ranked, func(a, b int) bool { return ranked[a].score > ranked[b].score })
			equity := equityAt(t)
			next := ts[d+1]
			want := make(map[int]bool, p.TopK)
			for _, r := range ranked {
				if len(want) >= p.TopK {
					break
				}
				if r.score <= 0 {
					continue
				}
				if _, ok := bar(r.i, next); ok {
					want[r.i] = true
				}
			}
			target := 0.0
			if len(want) > 0 {
				target = equity / float64(len(want))
			}
			// Sell first so cash exists for buys.
			for i := range series {
				if qty[i] == 0 || want[i] {
					continue
				}
				b, ok := bar(i, next)
				if !ok {
					continue
				}
				px := b.Open * (1 - o.Slippage)
				notional := qty[i] * px
				cash += notional * (1 - o.FeeRate)
				traded += notional
				qty[i], entry[i] = 0, 0
			}
			for i := range want {
				b, ok := bar(i, next)
				if !ok {
					continue
				}
				px := b.Open * (1 + o.Slippage)
				cur := qty[i] * px
				delta := target - cur
				if math.Abs(delta) < equity*0.001 {
					continue
				}
				if delta > 0 {
					if delta > cash {
						delta = cash
					}
					if delta <= 0 {
						continue
					}
					fee := delta * o.FeeRate
					qty[i] += delta / px
					cash -= delta + fee
					entry[i] = px
					traded += delta
				} else {
					sell := -delta
					if sell > qty[i]*px {
						sell = qty[i] * px
					}
					qty[i] -= sell / px
					cash += sell * (1 - o.FeeRate)
					traded += sell
				}
			}
			out.Rebalances++
		}
		if d < start {
			continue
		}
		eq := equityAt(t)
		if eq > peak {
			peak = eq
		}
		if peak > 0 {
			if dd := (peak - eq) / peak * 100; dd > out.MaxDDPct {
				out.MaxDDPct = dd
			}
		}
		rets = append(rets, eq/prevEquity-1)
		prevEquity = eq
		if d > start {
			held := false
			for i := range series {
				if qty[i] != 0 {
					held = true
					break
				}
			}
			if held {
				exposedDays++
			}
		}
	}
	final := equityAt(ts[len(ts)-1])
	out.ReturnPct = (final/o.InitialEquity - 1) * 100
	out.Days = len(ts) - start
	if out.Days > 0 {
		years := float64(out.Days) / 365
		if years > 0 && final > 0 {
			out.CAGRPct = (math.Pow(final/o.InitialEquity, 1/years) - 1) * 100
		}
	}
	out.Sharpe = sharpe(rets, 365)
	out.ExposurePct = float64(exposedDays) / float64(out.Days) * 100
	if out.Rebalances > 0 {
		out.TurnoverPct = traded / o.InitialEquity / float64(out.Rebalances) * 100
	}
	return out
}

// SplitDaily cuts a daily series at pct, preserving the warmup lookback in the
// out-of-sample half is intentionally NOT done: OOS starts cold, like live.
func SplitDaily(bars []models.Candle, pct float64) ([]models.Candle, []models.Candle) {
	cut := int(float64(len(bars)) * pct / 100)
	if cut < 2 || cut >= len(bars) {
		return bars, nil
	}
	return bars[:cut], bars[cut:]
}
