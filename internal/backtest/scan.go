package backtest

import (
	"sort"
	"time"

	"quant-openbot-bot/internal/models"
)

// Sample is one instrument and timeframe ready for scanning.
type Sample struct {
	Symbol string
	TF     string
	Bars   []models.Candle
}

// Aggregate summarizes one segment across every sample.
type Aggregate struct {
	Symbols        int     `json:"symbols"`
	MedianRetPct   float64 `json:"median_return_pct"`
	MeanRetPct     float64 `json:"mean_return_pct"`
	MedianSharpe   float64 `json:"median_sharpe"`
	PctPositive    float64 `json:"pct_positive"`
	MedianMaxDD    float64 `json:"median_max_dd_pct"`
	WorstMaxDD     float64 `json:"worst_max_dd_pct"`
	Trades         int     `json:"trades"`
	MedianExposure float64 `json:"median_exposure_pct"`
	MedianWinRate  float64 `json:"median_win_rate_pct"`
	MedianPF       float64 `json:"median_profit_factor"`
}

// SymbolResult keeps the per-sample numbers behind an aggregate.
type SymbolResult struct {
	Symbol     string  `json:"symbol"`
	TF         string  `json:"tf"`
	ReturnPct  float64 `json:"return_pct"`
	MaxDDPct   float64 `json:"max_dd_pct"`
	Sharpe     float64 `json:"sharpe"`
	Trades     int     `json:"trades"`
	WinRatePct float64 `json:"win_rate_pct"`
	BuyHoldPct float64 `json:"buy_hold_pct"`
}

// FamilyResult is one strategy family after parameter selection.
type FamilyResult struct {
	Family  string         `json:"family"`
	Params  string         `json:"params"`
	IS      Aggregate      `json:"in_sample"`
	OOS     Aggregate      `json:"out_of_sample"`
	Symbols []SymbolResult `json:"symbols"`
}

// PortfolioResult is the cross-sectional momentum study. Parameters are chosen
// on the in-sample portfolio Sharpe; the out-of-sample half is a cold start.
type PortfolioResult struct {
	Params    string           `json:"params"`
	Lookback  int              `json:"lookback_days"`
	TopK      int              `json:"top_k"`
	Rebalance int              `json:"rebalance_days"`
	IS        PortfolioOutcome `json:"in_sample"`
	OOS       PortfolioOutcome `json:"out_of_sample"`
	Skipped   string           `json:"skipped,omitempty"`
}

// Report is the full scan, reproducible from the same cache.
type Report struct {
	GeneratedAt string             `json:"generated_at"`
	SplitPct    float64            `json:"split_pct"`
	Options     map[string]Options `json:"options"`
	Bars        map[string]int     `json:"bars_"` // symbol -> 1h bars
	Gaps        map[string]int     `json:"gaps"`
	Families    []FamilyResult     `json:"families"`
	Portfolio   *PortfolioResult   `json:"portfolio,omitempty"`
	Robustness  []Scenario         `json:"robustness,omitempty"`
}

// Scenario repeats the study under one changed assumption. It is a diagnostic
// only: parameters are re-chosen in-sample, never from these out-of-sample
// numbers.
type Scenario struct {
	Name      string            `json:"name"`
	Families  []ScenarioFamily  `json:"families"`
	Portfolio *PortfolioOutcome `json:"portfolio,omitempty"`
}

// ScenarioFamily keeps only the out-of-sample aggregate to stay compact.
type ScenarioFamily struct {
	Family string    `json:"family"`
	Params string    `json:"params"`
	OOS    Aggregate `json:"out_of_sample"`
}

type segment struct {
	is, oos Aggregate
	perSym  []SymbolResult
}

// Families returns the candidate parameter grid, grouped by family name.
func Families() map[string][]Strategy {
	return map[string][]Strategy{
		"ema_trend": {
			EMATrend{9, 55, 2}, EMATrend{9, 100, 2}, EMATrend{9, 200, 2},
			EMATrend{21, 55, 2}, EMATrend{21, 100, 2}, EMATrend{21, 200, 2},
			EMATrend{50, 100, 2}, EMATrend{50, 200, 2},
			EMATrend{21, 100, 3}, EMATrend{50, 200, 3},
		},
		"donchian": {
			Donchian{20, 2}, Donchian{20, 3}, Donchian{55, 2},
			Donchian{55, 3}, Donchian{100, 2}, Donchian{100, 3},
		},
		"rsi_mean": {
			RSIMean{7, 25, 75, 2}, RSIMean{7, 30, 70, 2}, RSIMean{14, 25, 75, 2},
			RSIMean{14, 30, 70, 2}, RSIMean{14, 30, 70, 3}, RSIMean{14, 35, 65, 3},
		},
		"bollinger": {
			BollingerMean{20, 2, 2}, BollingerMean{20, 2.5, 2}, BollingerMean{20, 3, 2},
			BollingerMean{50, 2, 2}, BollingerMean{50, 2.5, 2}, BollingerMean{50, 3, 3},
		},
		"momentum": {
			Momentum{24, 1, 2}, Momentum{24, 3, 2}, Momentum{72, 3, 2},
			Momentum{72, 5, 3}, Momentum{168, 3, 3}, Momentum{168, 5, 3},
		},
		"bullish_composite": {
			BullishScoreStrategy{Threshold: 4.5, ExitScore: 2.5, ATRMult: 2.0},
			BullishScoreStrategy{Threshold: 5.0, ExitScore: 3.0, ATRMult: 2.0},
			BullishScoreStrategy{Threshold: 5.5, ExitScore: 3.0, ATRMult: 2.5},
			BullishScoreStrategy{Threshold: 6.0, ExitScore: 3.5, ATRMult: 3.0},
		},
		"dual_confirmation": {
			DualConfirmationStrategy{FastEMA: 9, SlowEMA: 21, ATRMult: 2.0},
			DualConfirmationStrategy{FastEMA: 9, SlowEMA: 50, ATRMult: 2.5},
			DualConfirmationStrategy{FastEMA: 12, SlowEMA: 26, ATRMult: 2.0},
			DualConfirmationStrategy{FastEMA: 21, SlowEMA: 55, ATRMult: 3.0},
		},
	}
}

// FamilyOrder keeps outputs stable between runs.
func FamilyOrder() []string {
	return []string{"ema_trend", "donchian", "rsi_mean", "bollinger", "momentum", "bullish_composite", "dual_confirmation"}
}

// Scan selects parameters in-sample and reports the fixed choice out-of-sample.
// Selection uses the median in-sample Sharpe across symbols, so one lucky coin
// cannot pick the parameters. Out-of-sample is never used for selection.
func Scan(samples []Sample, splitPct float64, opts map[string]Options) Report {
	if splitPct <= 0 || splitPct >= 100 {
		splitPct = 70
	}
	rep := Report{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		SplitPct:    splitPct,
		Options:     opts,
		Bars:        map[string]int{},
		Gaps:        map[string]int{},
	}
	for _, s := range samples {
		if s.TF != "1h" {
			continue
		}
		rep.Bars[s.Symbol] = len(s.Bars)
		rep.Gaps[s.Symbol] = Gaps(s.Bars, 3600_000)
	}
	rep.Families = scanFamilies(samples, splitPct, opts)
	rep.Portfolio = scanPortfolio(samples, splitPct, opts)
	rep.Robustness = robustness(samples, splitPct, opts)
	return rep
}

// scanFamilies runs the per-coin strategy grid and selects parameters by
// in-sample median Sharpe. Out-of-sample values are measured once, after the
// choice is fixed.
func scanFamilies(samples []Sample, splitPct float64, opts map[string]Options) []FamilyResult {
	fams := Families()
	out := make([]FamilyResult, 0, len(fams))
	for _, name := range FamilyOrder() {
		cands := fams[name]
		if len(cands) == 0 {
			continue
		}
		bestIdx, best := 0, -1e9
		var bestSeg segment
		for i, cand := range cands {
			seg := evaluate(samples, cand, splitPct, opts)
			score := seg.is.MedianSharpe
			if seg.is.Trades < 100 {
				score -= 10 // too few trades to trust
			}
			if score > best {
				best, bestIdx, bestSeg = score, i, seg
			}
		}
		out = append(out, FamilyResult{
			Family: name, Params: cands[bestIdx].Name(),
			IS: bestSeg.is, OOS: bestSeg.oos, Symbols: bestSeg.perSym,
		})
	}
	return out
}

// robustness re-runs the study with zero trading costs and with a 50/50 split.
// If a family only turns positive when costs are removed, the signal itself has
// no edge and the cost model is not the problem.
func robustness(samples []Sample, splitPct float64, opts map[string]Options) []Scenario {
	free := make(map[string]Options, len(opts))
	for tf, o := range opts {
		o.FeeRate, o.Slippage = 0, 0
		free[tf] = o
	}
	scenarios := []Scenario{
		{Name: "zero_cost"},
		{Name: "split_50_50"},
	}
	for i := range scenarios {
		sc := &scenarios[i]
		split, use := splitPct, opts
		if sc.Name == "zero_cost" {
			use = free
		} else {
			split = 50
		}
		for _, f := range scanFamilies(samples, split, use) {
			sc.Families = append(sc.Families, ScenarioFamily{Family: f.Family, Params: f.Params, OOS: f.OOS})
		}
		if p := scanPortfolio(samples, split, use); p != nil && p.Skipped == "" {
			sc.Portfolio = &p.OOS
		}
	}
	return scenarios
}

// PortfolioGrid is the cross-sectional parameter space.
func PortfolioGrid() (lookbacks, topKs, rebalances []int) {
	return []int{7, 14, 30, 60, 90}, []int{1, 2, 3, 5}, []int{7, 14, 30}
}

// scanPortfolio builds daily series from the 1d samples and picks the lookback,
// breadth and rebalance that had the best in-sample Sharpe. Only the aggregate
// portfolio equity curve is measured: this is a single strategy, not a per-coin
// average, so the t-statistic of a handful of rebalances is weak by design.
func scanPortfolio(samples []Sample, splitPct float64, opts map[string]Options) *PortfolioResult {
	daily := make([]DailySeries, 0, len(samples))
	for _, s := range samples {
		if s.TF != "1d" || len(s.Bars) < 100 {
			continue
		}
		daily = append(daily, DailySeries{Symbol: s.Symbol, Bars: s.Bars})
	}
	if len(daily) < 3 {
		return &PortfolioResult{Skipped: "need at least 3 daily symbols"}
	}
	sort.Slice(daily, func(i, j int) bool { return daily[i].Symbol < daily[j].Symbol })
	o := opts["1d"]
	if o.InitialEquity <= 0 {
		o = DefaultOptions("1d")
	}
	// Portfolio allocation is fully invested and unlevered: risk sizing does
	// not apply, so neutralise those knobs and keep the cost model.
	o.RiskPct, o.MaxLeverage = 1, 1

	cut := len(daily[0].Bars)
	for _, s := range daily {
		if c := int(float64(len(s.Bars)) * splitPct / 100); c < cut {
			cut = c
		}
	}
	if cut < 60 {
		return &PortfolioResult{Skipped: "in-sample window too short"}
	}
	isSeries := make([]DailySeries, 0, len(daily))
	for _, s := range daily {
		c := int(float64(len(s.Bars)) * splitPct / 100)
		isSeries = append(isSeries, DailySeries{Symbol: s.Symbol, Bars: s.Bars[:c]})
	}

	lookbacks, topKs, rebalances := PortfolioGrid()
	best := PortfolioResult{}
	bestScore := -1e9
	found := false
	for _, lb := range lookbacks {
		for _, k := range topKs {
			for _, rb := range rebalances {
				out := RunPortfolio(isSeries, CrossSectional{Lookback: lb, TopK: k, Rebalance: rb}, o)
				score := out.Sharpe
				if out.Rebalances < 3 || out.Days < lb+30 {
					score -= 10
				}
				if !found || score > bestScore {
					found = true
					bestScore = score
					best = PortfolioResult{
						Params:   portfolioName(lb, k, rb),
						Lookback: lb, TopK: k, Rebalance: rb, IS: out,
					}
				}
			}
		}
	}
	if !found {
		return &PortfolioResult{Skipped: "no portfolio candidate ran"}
	}
	// Out-of-sample: same fixed parameters. The measurement starts at the split
	// date; earlier bars are warmup, so the first ranking uses only history that
	// was already public on that day.
	startTs := daily[0].Bars[cut].Timestamp
	warm := cut - best.Lookback
	if warm < 0 {
		warm = 0
	}
	warmTs := daily[0].Bars[warm].Timestamp
	oosSeries := make([]DailySeries, 0, len(daily))
	for _, s := range daily {
		start := sort.Search(len(s.Bars), func(i int) bool { return s.Bars[i].Timestamp >= warmTs })
		if start >= len(s.Bars)-2 {
			continue
		}
		oosSeries = append(oosSeries, DailySeries{Symbol: s.Symbol, Bars: s.Bars[start:]})
	}
	best.OOS = RunPortfolio(oosSeries, CrossSectional{
		Lookback: best.Lookback, TopK: best.TopK, Rebalance: best.Rebalance, StartTs: startTs,
	}, o)
	return &best
}

func portfolioName(lookback, topK, rebalance int) string {
	return "rank" + itoaSmall(lookback) + "_top" + itoaSmall(topK) + "_rb" + itoaSmall(rebalance)
}

func itoaSmall(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [8]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func evaluate(samples []Sample, strat Strategy, splitPct float64, opts map[string]Options) segment {
	var seg segment
	var isRet, isSharpe, isDD, isExp, isWin, isPF []float64
	var oosRet, oosSharpe, oosDD, oosExp, oosWin, oosPF []float64
	isTrades, oosTrades := 0, 0
	for _, s := range samples {
		if len(s.Bars) < 200 {
			continue
		}
		o := opts[s.TF]
		cut := int(float64(len(s.Bars)) * splitPct / 100)
		if cut < 100 || cut >= len(s.Bars)-50 {
			continue
		}
		plan := strat.Plan(s.Bars)
		isBars, oosBars := s.Bars[:cut], s.Bars[cut:]
		isPlan := Plan{Name: plan.Name, Target: plan.Target[:cut], StopFrac: plan.StopFrac[:cut]}
		oosPlan := Plan{Name: plan.Name, Target: plan.Target[cut:], StopFrac: plan.StopFrac[cut:]}
		isOut := Simulate(isBars, isPlan, o)
		oosOut := Simulate(oosBars, oosPlan, o)
		isRet = append(isRet, isOut.ReturnPct)
		isSharpe = append(isSharpe, isOut.Sharpe)
		isDD = append(isDD, isOut.MaxDDPct)
		isExp = append(isExp, isOut.ExposurePct)
		isWin = append(isWin, isOut.WinRatePct)
		isPF = append(isPF, isOut.ProfitFactor)
		oosRet = append(oosRet, oosOut.ReturnPct)
		oosSharpe = append(oosSharpe, oosOut.Sharpe)
		oosDD = append(oosDD, oosOut.MaxDDPct)
		oosExp = append(oosExp, oosOut.ExposurePct)
		oosWin = append(oosWin, oosOut.WinRatePct)
		oosPF = append(oosPF, oosOut.ProfitFactor)
		isTrades += isOut.Trades
		oosTrades += oosOut.Trades
		seg.perSym = append(seg.perSym, SymbolResult{
			Symbol: s.Symbol, TF: s.TF, ReturnPct: oosOut.ReturnPct, MaxDDPct: oosOut.MaxDDPct,
			Sharpe: oosOut.Sharpe, Trades: oosOut.Trades, WinRatePct: oosOut.WinRatePct,
			BuyHoldPct: oosOut.BuyHoldPct,
		})
	}
	seg.is = aggregate(isRet, isSharpe, isDD, isExp, isWin, isPF)
	seg.oos = aggregate(oosRet, oosSharpe, oosDD, oosExp, oosWin, oosPF)
	seg.is.Trades, seg.oos.Trades = isTrades, oosTrades
	return seg
}

func aggregate(ret, sharpe, dd, exp, win, pf []float64) Aggregate {
	a := Aggregate{Symbols: len(ret)}
	if len(ret) == 0 {
		return a
	}
	a.MedianRetPct = median(ret)
	a.MeanRetPct = mean(ret)
	a.MedianSharpe = median(sharpe)
	pos := 0
	for _, r := range ret {
		if r > 0 {
			pos++
		}
	}
	a.PctPositive = float64(pos) / float64(len(ret)) * 100
	a.MedianMaxDD = median(dd)
	a.WorstMaxDD = maxOf(dd)
	a.MedianExposure = median(exp)
	a.MedianWinRate = median(win)
	a.MedianPF = median(pf)
	return a
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	x := append([]float64(nil), v...)
	sort.Float64s(x)
	m := len(x) / 2
	if len(x)%2 == 1 {
		return x[m]
	}
	return (x[m-1] + x[m]) / 2
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	var s float64
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

func maxOf(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	m := v[0]
	for _, x := range v[1:] {
		if x > m {
			m = x
		}
	}
	return m
}
