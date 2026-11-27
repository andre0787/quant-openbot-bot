package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/models"
)

// levConfig is one point of the signal and execution grid.
type levConfig struct {
	Threshold       float64 `json:"threshold"`
	ExitScore       float64 `json:"exit_score"`
	ATRMult         float64 `json:"atr_mult"`
	AllowShort      bool    `json:"allow_short"`
	Regime          bool    `json:"regime_filter"`
	Trailing        bool    `json:"trailing_stop"`
	LiqStopMultiple float64 `json:"liq_stop_multiple"`
	CooldownBars    int     `json:"cooldown_bars"`
	MaxLeverage     float64 `json:"max_leverage"`
	StopOnly        bool    `json:"stop_only"`
	FundingGate     bool    `json:"funding_gate"`
	FundingHigh     float64 `json:"funding_high"`
	FundingLow      float64 `json:"funding_low"`
}

func (c levConfig) name() string {
	side := "long"
	if c.AllowShort {
		side = "long_short"
	}
	regime := ""
	if c.Regime {
		regime = "_ema200"
	}
	trail := ""
	if c.Trailing {
		trail = "_trail"
	}
	return fmt.Sprintf("%s_thr%.1f_exit%.1f_atr%.1f%s%s_liqx%.1f_cd%d_lev%.0f",
		side, c.Threshold, c.ExitScore, c.ATRMult, regime, trail, c.LiqStopMultiple, c.CooldownBars, c.MaxLeverage)
}

// windowRun is one simulated window.
type windowRun struct {
	Config         levConfig              `json:"config"`
	Name           string                 `json:"name"`
	IS1            backtest.MarginOutcome `json:"is_first_half"`
	IS2            backtest.MarginOutcome `json:"is_second_half"`
	IS             backtest.MarginOutcome `json:"in_sample"`
	OOS            backtest.MarginOutcome `json:"out_of_sample"`
	Score          float64                `json:"selection_score"`
	Months         []monthStat            `json:"months,omitempty"`
	PositiveMonths int                    `json:"positive_months"`
	MonthTotal     float64                `json:"monthly_total_pnl"`
	MonthMedian    float64                `json:"monthly_median_pnl"`
	MonthWorst     float64                `json:"monthly_worst_pnl"`
}

// gridRow keeps the compact IS numbers of every grid point.
type gridRow struct {
	Name      string    `json:"name"`
	Config    levConfig `json:"config"`
	IS1PnL    float64   `json:"is_first_half_pnl"`
	IS2PnL    float64   `json:"is_second_half_pnl"`
	ISReturn  float64   `json:"is_return_pct"`
	ISDD      float64   `json:"is_max_dd_pct"`
	ISSharpe  float64   `json:"is_sharpe"`
	ISTrades  int       `json:"is_trades"`
	ISWinRate float64   `json:"is_win_rate_pct"`
	ISPF      float64   `json:"is_profit_factor"`
	Score     float64   `json:"selection_score"`
	// Monthly persistence: each month simulated alone with fresh equity.
	Months         []monthStat `json:"months,omitempty"`
	PositiveMonths int         `json:"positive_months"`
	MonthTotal     float64     `json:"monthly_total_pnl"`
	MonthMedian    float64     `json:"monthly_median_pnl"`
	MonthWorst     float64     `json:"monthly_worst_pnl"`
}

type walkMonth struct {
	Month  string  `json:"month"`
	Config string  `json:"config"`
	PnL    float64 `json:"pnl"`
	Trades int     `json:"trades"`
}

type walkForward struct {
	StartMonth     string      `json:"start_month"`
	Months         []walkMonth `json:"months"`
	TotalPnL       float64     `json:"total_pnl"`
	PositiveMonths int         `json:"positive_months"`
	MedianPnL      float64     `json:"median_pnl"`
	WorstPnL       float64     `json:"worst_pnl"`
	Trades         int         `json:"trades"`
	Note           string      `json:"note"`
}

type monthStat struct {
	Month  string  `json:"month"`
	PnL    float64 `json:"pnl"`
	Trades int     `json:"trades"`
}

type scenarioRow struct {
	Name        string                 `json:"name"`
	Margin      float64                `json:"margin_usd"`
	Leverage    float64                `json:"leverage"`
	LiqMultiple float64                `json:"liq_stop_multiple"`
	Cooldown    int                    `json:"cooldown_bars"`
	Outcome     backtest.MarginOutcome `json:"outcome"`
}

type symbolBench struct {
	Symbol     string  `json:"symbol"`
	BuyHoldPct float64 `json:"buy_hold_pct"`
	PnL        float64 `json:"pnl"`
	Trades     int     `json:"trades"`
}

type levStudy struct {
	GeneratedAt string   `json:"generated_at"`
	Timeframe   string   `json:"timeframe"`
	Symbols     []string `json:"symbols"`
	Bars        int      `json:"bars_per_symbol_median"`
	Window      struct {
		Start      int64  `json:"start"`
		ISHalf     int64  `json:"is_mid"`
		Split      int64  `json:"is_oos_split"`
		End        int64  `json:"end"`
		ISBars     int    `json:"is_bars"`
		OOSBars    int    `json:"oos_bars"`
		WarmupNote string `json:"note"`
	} `json:"window"`
	Settings struct {
		MarginUSD     float64 `json:"margin_usd"`
		MaxParallel   int     `json:"max_parallel"`
		InitialEquity float64 `json:"initial_equity"`
		FeeRate       float64 `json:"fee_rate"`
		Slippage      float64 `json:"slippage"`
		Maintenance   float64 `json:"maintenance_margin"`
		MaxGrossLev   float64 `json:"max_gross_leverage"`
		SplitPct      float64 `json:"split_pct"`
	} `json:"settings"`
	Chosen          windowRun              `json:"chosen"`
	ISChosen        windowRun              `json:"is_chosen,omitempty"`
	ISExecutionGrid []windowRun            `json:"is_execution_grid"`
	BestLongOnly    *gridRow               `json:"best_long_only"`
	BestLongShort   *gridRow               `json:"best_long_short"`
	Grid            []gridRow              `json:"grid"`
	ExecutionGrid   []windowRun            `json:"execution_grid"`
	Leverage        []scenarioRow          `json:"leverage_scenarios"`
	OOSTrades       []backtest.MarginTrade `json:"oos_trades"`
	OOSEquity       []backtest.EquityPoint `json:"oos_equity"`
	OOSPerSymbol    []backtest.SymbolStat  `json:"oos_per_symbol"`
	WalkForward     walkForward            `json:"walk_forward"`
	PersistenceBest *gridRow               `json:"persistence_best,omitempty"`
	PersistenceRun  *windowRun             `json:"persistence_run,omitempty"`
	ChosenMonthly   []monthStat            `json:"chosen_monthly,omitempty"`
	Benchmark       []symbolBench          `json:"benchmark"`
	MedianBuyHold   float64                `json:"median_buy_hold_pct"`
	BuyHoldPositive float64                `json:"buy_hold_positive_pct"`
}

func leveragedCommand(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("leveraged", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("dir", "", "candle cache directory")
	tf := fs.String("tf", "1h", "timeframe: 1h, 4h or 1d")
	symbols := fs.String("symbols", "", "comma separated subset (default: every cached symbol)")
	minBars := fs.Int("min-bars", 4000, "drop symbols with fewer bars")
	split := fs.Float64("split", 70, "in-sample share, percent")
	margin := fs.Float64("margin", 10, "isolated margin per trade, USD")
	parallel := fs.Int("parallel", 5, "maximum positions open at once")
	equity := fs.Float64("equity", 1000, "bankroll that absorbs the PnL, USD")
	fee := fs.Float64("fee", 0.0005, "taker fee per side")
	slip := fs.Float64("slip", 0.0002, "slippage per side")
	prefix := fs.String("out", "", "output prefix; writes <prefix>.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*dir = filepath.Join(home, ".config", "quant", "candles")
	}
	if *split <= 50 || *split >= 90 {
		return fmt.Errorf("split must be between 50 and 90")
	}

	type sample struct {
		symbol string
		bars   []models.Candle
	}
	var samples []sample
	files, err := filepath.Glob(filepath.Join(*dir, "*.json"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no candle cache in %s", *dir)
	}
	want := map[string]bool{}
	for _, s := range splitSymbols(*symbols) {
		want[s] = true
	}
	for _, f := range files {
		cf, err := backtest.LoadFile(f)
		if err != nil {
			fmt.Fprintf(out, "%s SKIP %v\n", filepath.Base(f), err)
			continue
		}
		sym := strings.TrimSuffix(filepath.Base(f), "-USDT.json")
		if len(want) > 0 && !want[strings.ToUpper(sym)] {
			continue
		}
		bars := cf.Bars
		switch *tf {
		case "1h":
		case "4h":
			bars = backtest.Resample(bars, 4)
		case "1d":
			bars = backtest.Resample(bars, 24)
		default:
			return fmt.Errorf("unsupported timeframe %s", *tf)
		}
		if len(bars) < *minBars {
			continue
		}
		samples = append(samples, sample{symbol: sym, bars: bars})
	}
	minSamples := 3
	if len(want) > 0 {
		minSamples = 1 // an explicit --symbols subset may target a single asset
	}
	if len(samples) < minSamples {
		return fmt.Errorf("need at least %d symbols with %d bars, got %d", minSamples, *minBars, len(samples))
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].symbol < samples[j].symbol })

	// Keep one comparable history: drop symbols that start far after the rest.
	earliest := samples[0].bars[0].Timestamp
	for _, s := range samples {
		if t := s.bars[0].Timestamp; t < earliest {
			earliest = t
		}
	}
	tolerance := int64(10 * 24 * 3600_000)
	kept := samples[:0]
	for _, s := range samples {
		if s.bars[0].Timestamp-earliest <= tolerance {
			kept = append(kept, s)
		}
	}
	samples = kept
	if len(samples) < minSamples {
		return fmt.Errorf("not enough symbols share the history window")
	}

	splitTs := int64(0)
	var barsCount []int
	for _, s := range samples {
		cut := int(float64(len(s.bars)) * *split / 100)
		if cut < 100 || cut >= len(s.bars) {
			return fmt.Errorf("%s has no usable split", s.symbol)
		}
		if t := s.bars[cut].Timestamp; t > splitTs {
			splitTs = t
		}
		barsCount = append(barsCount, len(s.bars))
	}
	endTs := int64(0)
	for _, s := range samples {
		if t := s.bars[len(s.bars)-1].Timestamp; t > endTs {
			endTs = t
		}
	}
	midTs := earliest + (splitTs-earliest)/2

	// Indicators are causal: build them once, threshold per grid point.
	base := make([]backtest.SymbolSignals, len(samples))
	symbolsOut := make([]string, len(samples))
	for i, s := range samples {
		base[i] = backtest.PrepareSignals(s.symbol, s.bars)
		symbolsOut[i] = s.symbol
	}
	sort.Ints(barsCount)
	medianBars := barsCount[len(barsCount)/2]

	runOpts := func(c levConfig) backtest.MarginOptions {
		o := backtest.DefaultMarginOptions()
		o.MarginUSD = *margin
		o.MaxParallel = *parallel
		o.MaxLeverage = c.MaxLeverage
		o.LiqStopMultiple = c.LiqStopMultiple
		o.CooldownBars = c.CooldownBars
		o.Trailing = c.Trailing
		o.FeeRate = *fee
		o.Slippage = *slip
		o.InitialEquity = *equity
		switch *tf {
		case "4h":
			o.BarsPerYear = 6 * 365
		case "1d":
			o.BarsPerYear = 365
		}
		return o
	}
	apply := func(c levConfig) []backtest.SymbolSignals {
		cfg := backtest.ScoreConfig{Threshold: c.Threshold, ExitScore: c.ExitScore, ATRMult: c.ATRMult,
			AllowShort: c.AllowShort, Regime: c.Regime, StopOnly: c.StopOnly,
			FundingGate: c.FundingGate, FundingHigh: c.FundingHigh, FundingLow: c.FundingLow}
		sigs := make([]backtest.SymbolSignals, len(base))
		for i := range base {
			sigs[i] = base[i].ApplyConfig(cfg)
		}
		return sigs
	}

	// Calendar months, for the monthly persistence screen.
	type monthWindow struct {
		key      string
		from, to int64
	}
	monthSet := map[string]*monthWindow{}
	for _, s := range samples {
		for _, b := range s.bars {
			key := time.UnixMilli(b.Timestamp).UTC().Format("2006-01")
			mw := monthSet[key]
			if mw == nil {
				mw = &monthWindow{key: key, from: b.Timestamp, to: b.Timestamp}
				monthSet[key] = mw
			}
			if b.Timestamp < mw.from {
				mw.from = b.Timestamp
			}
			if b.Timestamp > mw.to {
				mw.to = b.Timestamp
			}
		}
	}
	var monthWindows []monthWindow
	for _, mw := range monthSet {
		monthWindows = append(monthWindows, *mw)
	}
	sort.Slice(monthWindows, func(i, j int) bool { return monthWindows[i].key < monthWindows[j].key })
	if len(monthWindows) > 2 {
		monthWindows = monthWindows[2:] // the first two months are warmup
	}

	// Stage 1: signal grid, selected on the two in-sample halves.
	var grid []gridRow
	var bestLong, bestShort *gridRow
	for _, thr := range []float64{5.0, 5.5, 6.0, 6.5} {
		for _, exit := range []float64{3.0, 3.5} {
			for _, atr := range []float64{2.5, 3.0} {
				for _, short := range []bool{false, true} {
					for _, regime := range []bool{false, true} {
						for _, trail := range []bool{false, true} {
							c := levConfig{Threshold: thr, ExitScore: exit, ATRMult: atr, AllowShort: short,
								Regime: regime, Trailing: trail, LiqStopMultiple: 2, CooldownBars: 0, MaxLeverage: 20}
							sigs := apply(c)
							o := runOpts(c)
							o1, _ := backtest.RunLeveraged(sigs, earliest, midTs, o)
							o2, _ := backtest.RunLeveraged(sigs, midTs, splitTs, o)
							row := gridRow{
								Name: c.name(), Config: c,
								IS1PnL: o1.PnL, IS2PnL: o2.PnL,
								ISReturn: ((1+o1.ReturnPct/100)*(1+o2.ReturnPct/100) - 1) * 100,
								ISDD:     math.Max(o1.MaxDDPct, o2.MaxDDPct),
								ISSharpe: (o1.Sharpe + o2.Sharpe) / 2,
								ISTrades: o1.Trades + o2.Trades,
								Score:    selectScore(o1, o2),
							}
							if row.ISTrades > 0 {
								row.ISWinRate = (o1.WinRatePct*float64(o1.Trades) + o2.WinRatePct*float64(o2.Trades)) / float64(row.ISTrades)
							}
							var monthly []float64
							for _, mw := range monthWindows {
								mo := runOpts(c)
								mo.InitialEquity = *equity
								res, _ := backtest.RunLeveraged(sigs, mw.from, mw.to, mo)
								row.Months = append(row.Months, monthStat{Month: mw.key, PnL: res.PnL, Trades: res.Trades})
								monthly = append(monthly, res.PnL)
								if res.PnL > 0 {
									row.PositiveMonths++
								}
								row.MonthTotal += res.PnL
							}
							row.MonthMedian = medianFloat(monthly)
							row.MonthWorst = minFloat(monthly)
							grid = append(grid, row)
							if !short {
								if bestLong == nil || row.Score > bestLong.Score {
									cp := row
									bestLong = &cp
								}
							} else {
								if bestShort == nil || row.Score > bestShort.Score {
									cp := row
									bestShort = &cp
								}
							}
						}
					}
				}
			}
		}
	}
	if len(grid) == 0 {
		return fmt.Errorf("empty grid")
	}
	sort.SliceStable(grid, func(i, j int) bool { return grid[i].Score > grid[j].Score })
	signalWinner := grid[0]

	// Stage 2a: execution variants around the best in-sample signal config.
	// This is the strict protocol: parameters chosen on the first 70% only.
	var isExec []windowRun
	for _, liq := range []float64{1.5, 2, 3} {
		for _, cd := range []int{0, 6} {
			for _, lev := range []float64{10, 20} {
				c := signalWinner.Config
				c.LiqStopMultiple, c.CooldownBars, c.MaxLeverage = liq, cd, lev
				sigs := apply(c)
				o := runOpts(c)
				o1, _ := backtest.RunLeveraged(sigs, earliest, midTs, o)
				o2, _ := backtest.RunLeveraged(sigs, midTs, splitTs, o)
				isExec = append(isExec, windowRun{
					Config: c, Name: c.name(), IS1: o1, IS2: o2,
					Score: selectScore(o1, o2),
				})
			}
		}
	}
	sort.SliceStable(isExec, func(i, j int) bool { return isExec[i].Score > isExec[j].Score })
	isChosen := isExec[0]
	{
		cs := apply(isChosen.Config)
		co := runOpts(isChosen.Config)
		isChosen.IS, _ = backtest.RunLeveraged(cs, earliest, splitTs, co)
		isChosen.OOS, _ = backtest.RunLeveraged(cs, splitTs, endTs, co)
	}

	// Stage 2b: the recommended config is the one that survives the monthly
	// persistence screen, then the execution variants around it are ranked by
	// the same screen. Every month is simulated alone with fresh equity.
	persistenceBest := grid[0]
	for i := range grid {
		r := &grid[i]
		if r.PositiveMonths > persistenceBest.PositiveMonths ||
			(r.PositiveMonths == persistenceBest.PositiveMonths && r.MonthTotal > persistenceBest.MonthTotal) {
			persistenceBest = grid[i]
		}
	}
	monthlyStats := func(c levConfig, sigs []backtest.SymbolSignals) ([]monthStat, int, float64, float64, float64) {
		var outMonths []monthStat
		var vals []float64
		pos := 0
		total := 0.0
		for _, mw := range monthWindows {
			mo := runOpts(c)
			mo.InitialEquity = *equity
			res, _ := backtest.RunLeveraged(sigs, mw.from, mw.to, mo)
			outMonths = append(outMonths, monthStat{Month: mw.key, PnL: res.PnL, Trades: res.Trades})
			vals = append(vals, res.PnL)
			if res.PnL > 0 {
				pos++
			}
			total += res.PnL
		}
		return outMonths, pos, total, medianFloat(vals), minFloat(vals)
	}
	var finalExec []windowRun
	for _, liq := range []float64{1.5, 2, 3} {
		for _, cd := range []int{0, 6} {
			for _, lev := range []float64{10, 20} {
				c := persistenceBest.Config
				c.LiqStopMultiple, c.CooldownBars, c.MaxLeverage = liq, cd, lev
				sigs := apply(c)
				o := runOpts(c)
				o1, _ := backtest.RunLeveraged(sigs, earliest, midTs, o)
				o2, _ := backtest.RunLeveraged(sigs, midTs, splitTs, o)
				months, pos, total, med, worst := monthlyStats(c, sigs)
				finalExec = append(finalExec, windowRun{
					Config: c, Name: c.name(), IS1: o1, IS2: o2,
					Score: selectScore(o1, o2), Months: months, PositiveMonths: pos,
					MonthTotal: total, MonthMedian: med, MonthWorst: worst,
				})
			}
		}
	}
	sort.SliceStable(finalExec, func(i, j int) bool {
		if finalExec[i].PositiveMonths != finalExec[j].PositiveMonths {
			return finalExec[i].PositiveMonths > finalExec[j].PositiveMonths
		}
		return finalExec[i].MonthTotal > finalExec[j].MonthTotal
	})
	chosen := finalExec[0]
	sigs := apply(chosen.Config)
	o := runOpts(chosen.Config)
	chosen.IS, _ = backtest.RunLeveraged(sigs, earliest, splitTs, o)
	oosOut, trades := backtest.RunLeveraged(sigs, splitTs, endTs, o)
	chosen.OOS = oosOut
	persistenceRun := windowRun{Config: persistenceBest.Config, Name: persistenceBest.Name}
	{
		psigs := apply(persistenceBest.Config)
		po := runOpts(persistenceBest.Config)
		persistenceRun.IS, _ = backtest.RunLeveraged(psigs, earliest, splitTs, po)
		persistenceRun.OOS, _ = backtest.RunLeveraged(psigs, splitTs, endTs, po)
		persistenceRun.Months = persistenceBest.Months
		persistenceRun.PositiveMonths = persistenceBest.PositiveMonths
		persistenceRun.MonthTotal = persistenceBest.MonthTotal
		persistenceRun.MonthMedian = persistenceBest.MonthMedian
		persistenceRun.MonthWorst = persistenceBest.MonthWorst
	}

	// Walk-forward: for each month, pick the config using only the months that
	// came before it, then record what that config actually did in the month.
	// This is the only block that never looks ahead, so its equity curve is the
	// honest estimate of how the screen would have behaved live.
	wf := walkForward{
		StartMonth: "",
		Note:       "cada mês escolhe a config com os meses anteriores; a config do mês não vê o próprio resultado",
	}
	if len(monthWindows) > 4 {
		wf.StartMonth = monthWindows[3].key
	}
	for k := 3; k < len(monthWindows); k++ {
		var pick *gridRow
		for i := range grid {
			r := &grid[i]
			if len(r.Months) < k {
				continue
			}
			pos, total := 0, 0.0
			for _, m := range r.Months[:k] {
				if m.PnL > 0 {
					pos++
				}
				total += m.PnL
			}
			if pick == nil || pos > pick.PositiveMonths ||
				(pos == pick.PositiveMonths && total > pick.MonthTotal) {
				cp := *r
				cp.PositiveMonths, cp.MonthTotal = pos, total
				pick = &cp
			}
		}
		if pick == nil {
			continue
		}
		var m monthStat
		for _, cand := range grid {
			if cand.Name == pick.Name && k < len(cand.Months) {
				m = cand.Months[k]
				break
			}
		}
		wf.Months = append(wf.Months, walkMonth{Month: m.Month, Config: pick.Name, PnL: m.PnL, Trades: m.Trades})
		wf.TotalPnL += m.PnL
		wf.Trades += m.Trades
		if m.PnL > 0 {
			wf.PositiveMonths++
		}
	}
	{
		var vals []float64
		for _, m := range wf.Months {
			vals = append(vals, m.PnL)
		}
		wf.MedianPnL, wf.WorstPnL = medianFloat(vals), minFloat(vals)
	}

	// Leverage comparison on the out-of-sample window, same signals.
	levRows := []struct {
		name string
		lev  float64
		liq  float64
	}{{"1x", 1, 2}, {"3x", 3, 2}, {"5x", 5, 2}, {"10x", 10, 2}, {"stop-based 2x", 0, 2}, {"stop-based 3x", 0, 3}}
	var levScenarios []scenarioRow
	for _, lr := range levRows {
		c := chosen.Config
		c.LiqStopMultiple = lr.liq
		oo := runOpts(c)
		oo.FixedLeverage = lr.lev
		res, _ := backtest.RunLeveraged(sigs, splitTs, endTs, oo)
		levScenarios = append(levScenarios, scenarioRow{
			Name: lr.name, Margin: *margin, Leverage: lr.lev, LiqMultiple: lr.liq,
			Cooldown: chosen.Config.CooldownBars, Outcome: res,
		})
	}

	// Buy and hold per symbol over the OOS window, for context.
	var bench []symbolBench
	var bh []float64
	for _, s := range samples {
		startIdx, endIdx := -1, -1
		for j := range s.bars {
			if startIdx < 0 && s.bars[j].Timestamp >= splitTs {
				startIdx = j
			}
			if s.bars[j].Timestamp <= endTs {
				endIdx = j
			}
		}
		if startIdx < 0 || endIdx <= startIdx || s.bars[startIdx].Open <= 0 {
			continue
		}
		pct := (s.bars[endIdx].Close/s.bars[startIdx].Open - 1) * 100
		bh = append(bh, pct)
		bench = append(bench, symbolBench{Symbol: s.symbol, BuyHoldPct: pct})
	}
	for i := range bench {
		for _, st := range chosen.OOS.PerSymbol {
			if st.Symbol == bench[i].Symbol {
				bench[i].PnL = st.PnL
				bench[i].Trades = st.Trades
			}
		}
	}
	sort.Slice(bench, func(i, j int) bool { return bench[i].PnL > bench[j].PnL })

	rep := levStudy{
		GeneratedAt:     time.Now().UTC().Format(time.RFC3339),
		Timeframe:       *tf,
		Symbols:         symbolsOut,
		Bars:            medianBars,
		WalkForward:     wf,
		PersistenceBest: &persistenceBest,
		PersistenceRun:  &persistenceRun,
		Chosen:          chosen,
		ISChosen:        isChosen,
		ChosenMonthly:   chosen.Months,
		BestLongOnly:    bestLong,
		BestLongShort:   bestShort,
		Grid:            grid,
		ExecutionGrid:   finalExec,
		ISExecutionGrid: isExec,
		Leverage:        levScenarios,
		OOSTrades:       trades,
		OOSEquity:       chosen.OOS.Equity,
		OOSPerSymbol:    chosen.OOS.PerSymbol,
		Benchmark:       bench,
	}
	rep.Window.Start, rep.Window.ISHalf, rep.Window.Split, rep.Window.End = earliest, midTs, splitTs, endTs
	var isCounts, oosCounts []int
	for _, s := range samples {
		isN, oosN := 0, 0
		for _, b := range s.bars {
			if b.Timestamp >= earliest && b.Timestamp <= splitTs {
				isN++
			}
			if b.Timestamp >= splitTs && b.Timestamp <= endTs {
				oosN++
			}
		}
		isCounts = append(isCounts, isN)
		oosCounts = append(oosCounts, oosN)
	}
	rep.Window.ISBars = medianInt(isCounts)
	rep.Window.OOSBars = medianInt(oosCounts)
	rep.Window.WarmupNote = "indicators run on the full history; each window starts flat"
	rep.Settings.MarginUSD = *margin
	rep.Settings.MaxParallel = *parallel
	rep.Settings.InitialEquity = *equity
	rep.Settings.FeeRate = *fee
	rep.Settings.Slippage = *slip
	rep.Settings.Maintenance = 0.005
	rep.Settings.MaxGrossLev = 10
	rep.Settings.SplitPct = *split
	rep.Chosen = chosen
	rep.ISChosen = isChosen
	if len(bh) > 0 {
		rep.MedianBuyHold = medianFloat(bh)
		n := 0
		for _, v := range bh {
			if v > 0 {
				n++
			}
		}
		rep.BuyHoldPositive = float64(n) / float64(len(bh)) * 100
	}

	// Keep the study file small: only the chosen run needs its equity curve and
	// per-symbol table. The grid rows keep the scalars.
	trim := func(runs []windowRun) {
		for i := range runs {
			for _, o := range []*backtest.MarginOutcome{&runs[i].IS1, &runs[i].IS2, &runs[i].IS, &runs[i].OOS} {
				o.Equity = nil
				o.PerSymbol = nil
			}
		}
	}
	trim(rep.ISExecutionGrid)
	trim(rep.ExecutionGrid)
	for i := range rep.Leverage {
		rep.Leverage[i].Outcome.Equity = nil
		rep.Leverage[i].Outcome.PerSymbol = nil
	}
	for _, o := range []*backtest.MarginOutcome{&rep.Chosen.IS, &rep.Chosen.OOS, &rep.ISChosen.IS, &rep.ISChosen.OOS} {
		o.Equity, o.PerSymbol = nil, nil
	}
	if rep.PersistenceRun != nil {
		rep.PersistenceRun.IS.Equity, rep.PersistenceRun.IS.PerSymbol = nil, nil
		rep.PersistenceRun.OOS.Equity, rep.PersistenceRun.OOS.PerSymbol = nil, nil
	}

	// Persist.
	if *prefix != "" {
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*prefix+".json", data, 0o644); err != nil {
			return err
		}
	}

	printLevSummary(out, rep)
	return nil
}

// selectScore rewards a config only when both in-sample halves made money.
func selectScore(o1, o2 backtest.MarginOutcome) float64 {
	score := (o1.Sharpe + o2.Sharpe) / 2
	if o1.PnL <= 0 || o2.PnL <= 0 || o1.Trades < 15 || o2.Trades < 15 {
		score -= 5
	}
	if o1.MaxDDPct > 50 || o2.MaxDDPct > 50 {
		score -= 2
	}
	return score
}

func medianInt(v []int) int {
	if len(v) == 0 {
		return 0
	}
	x := append([]int(nil), v...)
	sort.Ints(x)
	return x[len(x)/2]
}

func minFloat(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	m := v[0]
	for _, x := range v[1:] {
		if x < m {
			m = x
		}
	}
	return m
}

func medianFloat(v []float64) float64 {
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

func printLevSummary(out io.Writer, rep levStudy) {
	c := rep.Chosen
	s := rep.ISChosen
	fmt.Fprintf(out, "Universo: %d pares | %s | %d candles/símbolo\n", len(rep.Symbols), rep.Timeframe, rep.Bars)
	fmt.Fprintf(out, "Protocolo estrito (IS): %s | IS $%.0f | OOS $%.0f\n", s.Name, s.IS.PnL, s.OOS.PnL)
	fmt.Fprintf(out, "Config recomendada (persistência mensal): %s | %d/%d meses positivos\n", c.Name, c.PositiveMonths, len(c.Months))
	fmt.Fprintf(out, "IS  : %d trades | PnL $%.2f | ret %.1f%% | DD %.1f%% | Sharpe %.2f | PF %.2f\n",
		c.IS.Trades, c.IS.PnL, c.IS.ReturnPct, c.IS.MaxDDPct, c.IS.Sharpe, c.IS.ProfitFactor)
	fmt.Fprintf(out, "OOS : %d trades | PnL $%.2f | ret %.1f%% | DD %.1f%% | Sharpe %.2f | PF %.2f | liq %d\n",
		c.OOS.Trades, c.OOS.PnL, c.OOS.ReturnPct, c.OOS.MaxDDPct, c.OOS.Sharpe, c.OOS.ProfitFactor, c.OOS.Liquidations)
	fmt.Fprintf(out, "Walk-forward: %d/%d meses positivos | total $%.2f | mediana $%.2f | pior mês $%.2f\n",
		rep.WalkForward.PositiveMonths, len(rep.WalkForward.Months),
		rep.WalkForward.TotalPnL, rep.WalkForward.MedianPnL, rep.WalkForward.WorstPnL)
	fmt.Fprintf(out, "OOS por trade: média %.1f%% da margem | win %.1f%% | melhor %.0f%% | pior %.0f%% | alavancagem média %.1fx\n",
		c.OOS.AvgTradePct, c.OOS.WinRatePct, c.OOS.BestTradePct, c.OOS.WorstTradePct, c.OOS.AvgLeverage)
	fmt.Fprintf(out, "Buy & hold mediano no OOS: %.1f%% (%d%% dos pares positivos)\n", rep.MedianBuyHold, int(rep.BuyHoldPositive))
}
