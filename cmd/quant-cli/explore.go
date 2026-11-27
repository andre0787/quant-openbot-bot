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

// exploreVariant is one complete strategy configuration, independent of the
// family that produced the signals.
type exploreVariant struct {
	Name      string                   `json:"name"`
	Family    string                   `json:"family"`
	Config    levConfig                `json:"config"`
	Breakeven float64                  `json:"breakeven_r,omitempty"`
	Trailing  bool                     `json:"trailing"`
	Breakout  *backtest.BreakoutConfig `json:"breakout,omitempty"`
	Rotation  *backtest.RotationConfig `json:"rotation,omitempty"`
}

type variantResult struct {
	Name        string                 `json:"name"`
	Family      string                 `json:"family"`
	IS1         backtest.MarginOutcome `json:"is_first_half"`
	IS2         backtest.MarginOutcome `json:"is_second_half"`
	IS          backtest.MarginOutcome `json:"in_sample"`
	OOS         backtest.MarginOutcome `json:"out_of_sample"`
	Months      []monthStat            `json:"months"`
	MonthTotal  float64                `json:"monthly_total_pnl"`
	PosMonths   int                    `json:"positive_months"`
	MonthWorst  float64                `json:"monthly_worst_pnl"`
	MonthMedian float64                `json:"monthly_median_pnl"`
}

type exploreStudy struct {
	GeneratedAt string `json:"generated_at"`
	Timeframe   string `json:"timeframe"`
	Symbols     int    `json:"symbols"`
	Bars        int    `json:"bars"`
	Window      struct {
		Start int64 `json:"start"`
		Mid   int64 `json:"is_mid"`
		Split int64 `json:"is_oos_split"`
		End   int64 `json:"end"`
	} `json:"window"`
	Settings struct {
		MarginUSD     float64 `json:"margin_usd"`
		MaxParallel   int     `json:"max_parallel"`
		InitialEquity float64 `json:"initial_equity"`
		FeeRate       float64 `json:"fee_rate"`
		Slippage      float64 `json:"slippage"`
		MaxLeverage   float64 `json:"max_leverage"`
	} `json:"settings"`
	Variants   []variantResult `json:"variants"`
	Strict     *variantResult  `json:"strict_best"`
	Walk       []walkMonth     `json:"walk_forward_months"`
	WalkTotal  float64         `json:"walk_forward_pnl"`
	WalkPos    int             `json:"walk_forward_positive_months"`
	WalkWorst  float64         `json:"walk_forward_worst_month"`
	WalkMedian float64         `json:"walk_forward_median"`
	Coverage   struct {
		FundingSymbols int `json:"funding_symbols"`
		FundingDays    int `json:"funding_days"`
		StockSymbols   int `json:"stock_symbols"`
		TopOIFilter    int `json:"top_oi_filter,omitempty"`
	} `json:"coverage"`
}

func exploreCommand(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("explore", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("dir", "", "candle cache directory")
	fundingDir := fs.String("funding-dir", "", "funding cache directory")
	oiFile := fs.String("oi-file", "", "open interest snapshot file")
	topOI := fs.Int("top-oi", 0, "filter universe to top K symbols by Open Interest (0 = all)")
	tf := fs.String("tf", "4h", "timeframe: 1h, 2h, 4h")
	minBars := fs.Int("min-bars", 1000, "drop symbols with fewer bars")
	split := fs.Float64("split", 70, "in-sample share, percent")
	margin := fs.Float64("margin", 10, "isolated margin per trade, USD")
	parallel := fs.Int("parallel", 5, "maximum positions open at once")
	equity := fs.Float64("equity", 1000, "bankroll that absorbs the PnL, USD")
	maxLeverage := fs.Float64("max-leverage", 20, "maximum leverage per position")
	prefix := fs.String("out", "", "output prefix; writes <prefix>.json")
	fundingGate := fs.Bool("funding", true, "add the funding-rate variants when data exists")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *maxLeverage < 1 || math.IsNaN(*maxLeverage) || math.IsInf(*maxLeverage, 0) {
		return fmt.Errorf("max-leverage must be finite and at least 1")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if *dir == "" {
		*dir = filepath.Join(home, ".config", "quant", "candles")
	}
	if *fundingDir == "" {
		*fundingDir = filepath.Join(home, ".config", "quant", "funding")
	}
	if *oiFile == "" {
		*oiFile = filepath.Join(home, ".config", "quant", "open_interest.json")
	}
	tfMul := 4
	switch *tf {
	case "1h":
		tfMul = 1
	case "2h":
		tfMul = 2
	case "4h":
		tfMul = 4
	default:
		return fmt.Errorf("unsupported timeframe %q", *tf)
	}

	type sample struct {
		sym  string
		bars []models.Candle
	}
	var samples []sample
	files, err := filepath.Glob(filepath.Join(*dir, "*-USDT.json"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	var earliest, end int64
	for _, f := range files {
		cf, err := backtest.LoadFile(f)
		if err != nil || len(cf.Bars) < *minBars*tfMul {
			continue
		}
		bars := backtest.Resample(cf.Bars, tfMul)
		if len(bars) < *minBars {
			continue
		}
		sym := cf.Symbol
		samples = append(samples, sample{sym: sym, bars: bars})
		if earliest == 0 || bars[0].Timestamp < earliest {
			earliest = bars[0].Timestamp
		}
		if bars[len(bars)-1].Timestamp > end {
			end = bars[len(bars)-1].Timestamp
		}
	}
	if len(samples) == 0 {
		return fmt.Errorf("no symbols")
	}

	if *topOI > 0 {
		snap, err := backtest.LoadOISnapshot(*oiFile)
		if err == nil && len(snap.Instruments) > 0 {
			var symList []string
			for _, s := range samples {
				symList = append(symList, s.sym)
			}
			kept := backtest.FilterUniverseByOI(symList, snap, *topOI, 0)
			keptSet := map[string]bool{}
			for _, k := range kept {
				keptSet[k] = true
			}
			var filtered []sample
			for _, s := range samples {
				if keptSet[s.sym] {
					filtered = append(filtered, s)
				}
			}
			if len(filtered) > 0 {
				samples = filtered
			}
		}
	}

	stockSymbols := 0
	stockTickers := map[string]bool{
		"NVDA-USDT-SWAP": true, "TSLA-USDT-SWAP": true, "AAPL-USDT-SWAP": true,
		"MSFT-USDT-SWAP": true, "AMZN-USDT-SWAP": true, "GOOGL-USDT-SWAP": true,
		"COIN-USDT-SWAP": true, "MSTR-USDT-SWAP": true, "SPY-USDT-SWAP": true,
		"QQQ-USDT-SWAP": true,
	}
	for _, s := range samples {
		if stockTickers[s.sym] {
			stockSymbols++
		}
	}
	splitTs := earliest + int64(float64(end-earliest)**split/100)
	midTs := earliest + (splitTs-earliest)/2

	// Month windows.
	type monthWin struct {
		key      string
		from, to int64
	}
	mset := map[string]*monthWin{}
	for _, s := range samples {
		for _, b := range s.bars {
			key := time.UnixMilli(b.Timestamp).UTC().Format("2006-01")
			m := mset[key]
			if m == nil {
				m = &monthWin{key: key, from: b.Timestamp, to: b.Timestamp}
				mset[key] = m
			}
			if b.Timestamp < m.from {
				m.from = b.Timestamp
			}
			if b.Timestamp > m.to {
				m.to = b.Timestamp
			}
		}
	}
	var months []monthWin
	for _, m := range mset {
		months = append(months, *m)
	}
	sort.Slice(months, func(i, j int) bool { return months[i].key < months[j].key })
	if len(months) > 2 {
		months = months[2:]
	}

	// Funding overlay, aligned per symbol. Only the last ~90 days exist, so the
	// gate simply stays neutral outside that window.
	funding := map[string][]float64{}
	if *fundingGate {
		for _, s := range samples {
			path := backtest.FundingPath(*fundingDir, baseSymbol(s.sym))
			ff, err := backtest.LoadFunding(path)
			if err != nil || len(ff.Points) < 50 {
				continue
			}
			funding[s.sym] = backtest.FundingZ(s.bars, ff.Points, 60)
		}
	}

	// Base symbol signals used by every composite variant.
	prepared := map[string]backtest.SymbolSignals{}
	for _, s := range samples {
		prepared[s.sym] = backtest.PrepareSignals(s.sym, s.bars)
	}
	var universe []backtest.SymbolSignals
	for _, s := range samples {
		universe = append(universe, prepared[s.sym])
	}

	runOpts := func(v exploreVariant) backtest.MarginOptions {
		o := backtest.DefaultMarginOptions()
		o.MarginUSD, o.MaxParallel, o.InitialEquity = *margin, *parallel, *equity
		o.MaxLeverage = *maxLeverage
		o.LiqStopMultiple = v.Config.LiqStopMultiple
		o.CooldownBars = v.Config.CooldownBars
		o.BreakevenR = v.Breakeven
		o.Trailing = v.Trailing
		o.BarsPerYear = 24 * 365 / float64(tfMul)
		return o
	}

	build := func(v exploreVariant) []backtest.SymbolSignals {
		switch v.Family {
		case "rotation":
			return backtest.RotationSignals(universe, *v.Rotation)
		case "breakout", "combined":
			var out []backtest.SymbolSignals
			for _, s := range samples {
				f := funding[s.sym]
				sig := backtest.BreakoutSignalsWithFunding(s.sym, s.bars, f, *v.Breakout)
				if v.Family == "combined" {
					sig = backtest.ConfirmBreakout(sig, prepared[s.sym], v.Config.Threshold)
				}
				out = append(out, sig)
			}
			return out
		default:
			cfg := v.Config.score()
			var out []backtest.SymbolSignals
			for _, s := range samples {
				baseSig := prepared[s.sym]
				if f, ok := funding[s.sym]; ok {
					baseSig.Funding = f
				}
				sig := baseSig.ApplyConfig(cfg)
				out = append(out, sig)
			}
			return out
		}
	}

	// Variant list: composite, breakout and rotation, all at the same cost.
	var variants []exploreVariant
	for _, thr := range []float64{6.0, 6.5} {
		for _, gate := range []bool{false, true} {
			v := exploreVariant{
				Name:   fmt.Sprintf("comp_thr%.1f_gate%v", thr, gate),
				Family: "composite",
				Config: levConfig{Threshold: thr, ExitScore: 3.5, ATRMult: 2.5,
					AllowShort: true, Regime: true, FundingGate: gate, FundingHigh: 2, FundingLow: -2,
					LiqStopMultiple: 1.5, CooldownBars: 6, MaxLeverage: 20},
			}
			v.Config.Trailing = true
			v.Trailing = true
			v.Breakeven = 1
			variants = append(variants, v)
		}
	}
	for _, entry := range []int{20, 40, 55} {
		for _, exit := range []int{10, 20} {
			for _, atr := range []float64{2.5, 3.0} {
				cfg := backtest.DefaultBreakoutConfig()
				cfg.EntryLookback, cfg.ExitLookback, cfg.ATRMult = entry, exit, atr
				v := exploreVariant{
					Name:     fmt.Sprintf("brk_e%d_x%d_atr%.1f", entry, exit, atr),
					Family:   "breakout",
					Breakout: &cfg,
					Config:   levConfig{LiqStopMultiple: 1.5, CooldownBars: 3, MaxLeverage: 20},
				}
				v.Breakeven = 1
				variants = append(variants, v)
			}
		}
	}
	for _, entry := range []int{20, 40} {
		cfg := backtest.DefaultBreakoutConfig()
		cfg.EntryLookback, cfg.ATRMult = entry, 2.5
		variants = append(variants, exploreVariant{
			Name: fmt.Sprintf("brk_e%d_comp6", entry), Family: "combined", Breakout: &cfg, Breakeven: 1,
			Config: levConfig{Threshold: 6, LiqStopMultiple: 1.5, CooldownBars: 3, MaxLeverage: *maxLeverage},
		})
	}
	// Add FundingGate variant on best configuration
	{
		cfgGate := backtest.DefaultBreakoutConfig()
		cfgGate.EntryLookback, cfgGate.ExitLookback, cfgGate.ATRMult = 40, 20, 3.0
		cfgGate.FundingGate = true
		vGate := exploreVariant{
			Name:     "brk_e40_x20_atr3.0_gate",
			Family:   "breakout",
			Breakout: &cfgGate,
			Config:   levConfig{LiqStopMultiple: 1.5, CooldownBars: 3, MaxLeverage: 20},
		}
		vGate.Breakeven = 1
		variants = append(variants, vGate)
	}
	// Add faster Breakeven variant (0.75 R)
	{
		cfgFastBE := backtest.DefaultBreakoutConfig()
		cfgFastBE.EntryLookback, cfgFastBE.ExitLookback, cfgFastBE.ATRMult = 40, 20, 3.0
		vFastBE := exploreVariant{
			Name:     "brk_e40_x20_atr3.0_be0.75",
			Family:   "breakout",
			Breakout: &cfgFastBE,
			Config:   levConfig{LiqStopMultiple: 1.5, CooldownBars: 3, MaxLeverage: 20},
		}
		vFastBE.Breakeven = 0.75
		variants = append(variants, vFastBE)
	}
	for _, lb := range []int{20, 30, 60} {
		for _, k := range []int{3, 5} {
			cfg := backtest.DefaultRotationConfig()
			cfg.Lookback, cfg.TopK, cfg.ExitRank = lb, k, k*2
			v := exploreVariant{
				Name:     fmt.Sprintf("rot_lb%d_k%d", lb, k),
				Family:   "rotation",
				Rotation: &cfg,
				Config:   levConfig{LiqStopMultiple: 1.5, CooldownBars: 3, MaxLeverage: 20},
			}
			v.Breakeven = 1
			variants = append(variants, v)
		}
	}

	var results []variantResult
	for _, v := range variants {
		sigs := build(v)
		o := runOpts(v)
		r := variantResult{Name: v.Name, Family: v.Family}
		r.IS1, _ = backtest.RunLeveraged(sigs, earliest, midTs, o)
		r.IS2, _ = backtest.RunLeveraged(sigs, midTs, splitTs, o)
		r.IS, _ = backtest.RunLeveraged(sigs, earliest, splitTs, o)
		r.OOS, _ = backtest.RunLeveraged(sigs, splitTs, end, o)
		var vals []float64
		for _, m := range months {
			mo := o
			mo.InitialEquity = *equity
			res, _ := backtest.RunLeveraged(sigs, m.from, m.to, mo)
			r.Months = append(r.Months, monthStat{Month: m.key, PnL: res.PnL, Trades: res.Trades})
			vals = append(vals, res.PnL)
			r.MonthTotal += res.PnL
			if res.PnL > 0 {
				r.PosMonths++
			}
		}
		r.MonthWorst, r.MonthMedian = minFloat(vals), medianFloat(vals)
		results = append(results, r)
	}

	// Strict protocol: rank by the two in-sample halves only.
	strictScore := func(r variantResult) float64 {
		s := (r.IS1.Sharpe + r.IS2.Sharpe) / 2
		if r.IS1.PnL <= 0 || r.IS2.PnL <= 0 || r.IS1.Trades < 15 || r.IS2.Trades < 15 {
			s -= 5
		}
		return s
	}
	byStrict := append([]variantResult(nil), results...)
	sort.SliceStable(byStrict, func(i, j int) bool { return strictScore(byStrict[i]) > strictScore(byStrict[j]) })
	strict := byStrict[0]

	// Walk-forward across variants: each month sees only earlier months.
	walk := walkForward{Note: "cada mês escolhe a variante com os meses anteriores"}
	if len(months) > 4 {
		walk.StartMonth = months[3].key
	}
	for k := 3; k < len(months); k++ {
		best, bestPos, bestTotal := -1, -1, math.Inf(-1)
		for i := range results {
			if len(results[i].Months) < k {
				continue
			}
			pos, total := 0, 0.0
			for _, m := range results[i].Months[:k] {
				if m.PnL > 0 {
					pos++
				}
				total += m.PnL
			}
			if pos > bestPos || (pos == bestPos && total > bestTotal) {
				best, bestPos, bestTotal = i, pos, total
			}
		}
		if best < 0 {
			continue
		}
		m := results[best].Months[k]
		walk.Months = append(walk.Months, walkMonth{Month: m.Month, Config: results[best].Name, PnL: m.PnL, Trades: m.Trades})
		walk.TotalPnL += m.PnL
		walk.Trades += m.Trades
		if m.PnL > 0 {
			walk.PositiveMonths++
		}
	}
	{
		var vals []float64
		for _, m := range walk.Months {
			vals = append(vals, m.PnL)
		}
		walk.MedianPnL, walk.WorstPnL = medianFloat(vals), minFloat(vals)
	}

	rep := exploreStudy{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Timeframe:   *tf,
		Symbols:     len(samples),
		Bars:        len(samples[0].bars),
		Variants:    results,
		Strict:      &strict,
		Walk:        walk.Months,
		WalkTotal:   walk.TotalPnL,
		WalkPos:     walk.PositiveMonths,
		WalkWorst:   walk.WorstPnL,
		WalkMedian:  walk.MedianPnL,
	}
	rep.Window.Start, rep.Window.Mid, rep.Window.Split, rep.Window.End = earliest, midTs, splitTs, end
	rep.Settings.MarginUSD, rep.Settings.MaxParallel, rep.Settings.InitialEquity = *margin, *parallel, *equity
	rep.Settings.FeeRate, rep.Settings.Slippage = 0.0005, 0.0002
	rep.Settings.MaxLeverage = *maxLeverage
	rep.Coverage.FundingSymbols = len(funding)
	rep.Coverage.FundingDays = 90
	rep.Coverage.StockSymbols = stockSymbols
	rep.Coverage.TopOIFilter = *topOI

	if *prefix != "" {
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*prefix+".json", data, 0o644); err != nil {
			return err
		}
	}
	printExploreSummary(out, rep)
	return nil
}

func (c levConfig) score() backtest.ScoreConfig {
	return backtest.ScoreConfig{
		Threshold: c.Threshold, ExitScore: c.ExitScore, ATRMult: c.ATRMult,
		AllowShort: c.AllowShort, Regime: c.Regime, StopOnly: c.StopOnly,
		FundingGate: c.FundingGate, FundingHigh: c.FundingHigh, FundingLow: c.FundingLow,
	}
}

func baseSymbol(sym string) string {
	return strings.TrimSuffix(sym, "-SWAP")
}

func printExploreSummary(out io.Writer, rep exploreStudy) {
	fmt.Fprintf(out, "Universo: %d pares | %s | %d candles | funding em %d pares\n",
		rep.Symbols, rep.Timeframe, rep.Bars, rep.Coverage.FundingSymbols)
	sort.SliceStable(rep.Variants, func(i, j int) bool { return rep.Variants[i].MonthTotal > rep.Variants[j].MonthTotal })
	fmt.Fprintln(out, "Top variantes por PnL mensal somado:")
	for _, r := range rep.Variants[:min(8, len(rep.Variants))] {
		fmt.Fprintf(out, "  %-22s %-10s meses %2d/%2d  total %8.1f  mediana %6.1f  pior %7.1f  OOS %7.1f  tr %3d  dd %4.1f\n",
			r.Name, r.Family, r.PosMonths, len(r.Months), r.MonthTotal, r.MonthMedian, r.MonthWorst, r.OOS.PnL, r.OOS.Trades, r.OOS.MaxDDPct)
	}
	s := rep.Strict
	fmt.Fprintf(out, "Estrito (70/30): %s | IS %.1f | OOS %.1f (%.1f%%) | DD %.1f%% | %d trades\n",
		s.Name, s.IS.PnL, s.OOS.PnL, s.OOS.ReturnPct, s.OOS.MaxDDPct, s.OOS.Trades)
	fmt.Fprintf(out, "Walk-forward: %d/%d meses | total %.1f | mediana %.1f | pior %.1f\n",
		rep.WalkPos, len(rep.Walk), rep.WalkTotal, rep.WalkMedian, rep.WalkWorst)
}
