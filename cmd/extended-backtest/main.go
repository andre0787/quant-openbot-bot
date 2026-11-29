package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/models"
)

// ExtendedResult holds the full-history backtest output for one strategy.
type ExtendedResult struct {
	Name         string            `json:"name"`
	Symbols      []string          `json:"symbols"`
	DateRange    map[string]string `json:"date_range"` // symbol -> "first..last"
	Nominal      backtest.Outcome  `json:"nominal"`
	Stress       backtest.Outcome  `json:"stress"`
	PerSymbol    []SymbolDetail    `json:"per_symbol"`
	EquityCurve  []EquityPoint     `json:"equity_curve"`
	ShortWindow  *backtest.Outcome `json:"short_window,omitempty"`
}

type SymbolDetail struct {
	Symbol     string             `json:"symbol"`
	FirstDate  string             `json:"first_date"`
	LastDate   string             `json:"last_date"`
	Bars       int                `json:"bars"`
	Nominal    backtest.Outcome   `json:"nominal"`
	Stress     backtest.Outcome   `json:"stress"`
}

type EquityPoint struct {
	Date   string  `json:"date"`
	Equity float64 `json:"equity"`
}

func main() {
	candleDir := os.Getenv("CANDLE_DIR")
	if candleDir == "" {
		home, _ := os.UserHomeDir()
		candleDir = filepath.Join(home, ".config", "quant", "candles")
	}

	symbols := []string{"BTC", "ETH", "SOL", "NEAR", "LINK", "ARB", "SUI", "HYPE", "INJ", "PYTH", "UNI", "AAPL", "NVDA", "TSLA", "XAU"}

	// Load all candles
	type loaded struct {
		symbol string
		bars   []struct {
			Timestamp int64   `json:"timestamp"`
			Open      float64 `json:"open"`
			High      float64 `json:"high"`
			Low       float64 `json:"low"`
			Close     float64 `json:"close"`
			Volume    float64 `json:"volume"`
		}
	}

	allBars := map[string][]models.Candle{}
	dateRanges := map[string]string{}

	for _, sym := range symbols {
		path := filepath.Join(candleDir, sym+"-USDT.json")
		data, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "SKIP %s: %v\n", sym, err)
			continue
		}
		var cf backtest.CandleFile
		if err := json.Unmarshal(data, &cf); err != nil {
			fmt.Fprintf(os.Stderr, "SKIP %s: %v\n", sym, err)
			continue
		}
		cf.Bars = backtest.SortBars(cf.Bars)
		if len(cf.Bars) < 200 {
			fmt.Fprintf(os.Stderr, "SKIP %s: only %d bars\n", sym, len(cf.Bars))
			continue
		}
		allBars[sym] = cf.Bars
		first := time.UnixMilli(cf.Bars[0].Timestamp).UTC().Format("2006-01-02")
		last := time.UnixMilli(cf.Bars[len(cf.Bars)-1].Timestamp).UTC().Format("2006-01-02")
		dateRanges[sym] = first + " to " + last
		fmt.Fprintf(os.Stderr, "OK %s: %d bars (%s to %s)\n", sym, len(cf.Bars), first, last)
	}

	if len(allBars) == 0 {
		fmt.Fprintln(os.Stderr, "no data loaded")
		os.Exit(1)
	}

	// Define strategies matching audit/RESULTADOS.md
	type stratDef struct {
		name    string
		strat   backtest.Strategy
		symbols []string // empty = all
	}

	strategies := []stratDef{
		{"Donchian 20/10", backtest.Donchian{Lookback: 20, ATRMult: 2}, nil},
		{"Donchian 40/20", backtest.Donchian{Lookback: 40, ATRMult: 2}, nil},
		{"Donchian 55/20 ATR 3.0", backtest.Donchian{Lookback: 55, ATRMult: 3}, nil},
		{"EMA Trend 9/100", backtest.EMATrend{Fast: 9, Slow: 100, ATRMult: 2}, nil},
		{"Momento Composto 6.5", backtest.BullishScoreStrategy{Threshold: 6.5, ExitScore: 3.5, ATRMult: 2.5}, nil},
		{"SOL Especialista Breakout", backtest.Donchian{Lookback: 20, ATRMult: 2}, []string{"SOL"}},
		{"ETH Alavancado", backtest.EMATrend{Fast: 9, Slow: 55, ATRMult: 2}, []string{"ETH"}},

		// P5-1: Enhanced GeneralizedBreakout
		{"GeneralizedBreakout V2", &backtest.GeneralizedBreakoutStrategy{Cfg: backtest.GeneralizedBreakoutConfig{
			EntryLookback: 20, PullbackEMA: 21, TrendEMA: 200, ATRMult: 3.0,
			MinATRPct: 0.8, MaxATRPct: 8.0, AllowShort: true,
			BreakevenR: 1.1, TakeProfitR: 2.0,
			MinVolumeZScore: 1.0, RequireSqueeze: true, MinSqueezeBars: 6,
			TimeStopBars: 48, ScaleOutR: 1.5,
		}}, nil},

		// P5-2: LiquiditySweepReversal
		{"LiquiditySweepReversal", backtest.LiquiditySweepReversal{Cfg: backtest.DefaultLiquiditySweepReversalConfig()}, nil},

		// P5-3: SqueezeBreakout
		{"SqueezeBreakout", backtest.SqueezeBreakout{Cfg: backtest.DefaultSqueezeBreakoutConfig()}, nil},

		// P5-4: Enhanced Donchian
		{"DonchianEnhanced", backtest.DonchianEnhanced{Cfg: backtest.DefaultDonchianEnhancedConfig()}, nil},

		// P5-7: AdaptiveMomentumRegime
		{"AdaptiveMomentumRegime", backtest.AdaptiveMomentum{Cfg: backtest.DefaultAdaptiveMomentumConfig()}, nil},

		// P5-8: VWAPMeanReversion
		{"VWAPMeanReversion", backtest.VWAPMeanReversion{Cfg: backtest.DefaultVWAPMeanReversionConfig()}, nil},

		// P5-10: VolRiskParity
		{"VolRiskParity", backtest.VolRiskParity{Cfg: backtest.DefaultVolRiskParityConfig()}, nil},

		// === CARTEIRA OTIMIZADA (Top performers do backtest anterior) ===
		{"SOL Donchian Optimized", backtest.Donchian{Lookback: 60, ATRMult: 3.5}, []string{"SOL"}},
		{"SOL Donchian Tight", backtest.Donchian{Lookback: 45, ATRMult: 2.8}, []string{"SOL"}},
		{"ARB Squeeze Optimized", backtest.SqueezeBreakout{Cfg: backtest.SqueezeBreakoutConfig{
			BBPeriod: 20, KCMult: 1.5, MinSqueezeBars: 4, MinVolumeZScore: 0.8,
			TrendEMAPeriod: 200, MaxATRPercentile: 65, TimeStopBars: 24,
		}}, []string{"ARB"}},
		{"SUI GenBreakout Optimized", &backtest.GeneralizedBreakoutStrategy{Cfg: backtest.GeneralizedBreakoutConfig{
			EntryLookback: 25, PullbackEMA: 21, TrendEMA: 200, ATRMult: 2.5,
			MinATRPct: 0.6, MaxATRPct: 7.0, AllowShort: true,
			BreakevenR: 1.0, TakeProfitR: 2.5,
			MinVolumeZScore: 0.8, RequireSqueeze: false, MinSqueezeBars: 4,
			TimeStopBars: 36, ScaleOutR: 1.3,
		}}, []string{"SUI"}},

		// === NOVAS COMBINAÇÕES EM ATIVOS DE ALTA VOL/LIQUIDEZ ===
		{"NEAR Donchian 55/3", backtest.Donchian{Lookback: 55, ATRMult: 3.0}, []string{"NEAR"}},
		{"NEAR SqueezeBreakout", backtest.SqueezeBreakout{Cfg: backtest.DefaultSqueezeBreakoutConfig()}, []string{"NEAR"}},
		{"LINK AdaptiveMomentum", backtest.AdaptiveMomentum{Cfg: backtest.DefaultAdaptiveMomentumConfig()}, []string{"LINK"}},
		{"LINK GenBreakout V2", &backtest.GeneralizedBreakoutStrategy{Cfg: backtest.GeneralizedBreakoutConfig{
			EntryLookback: 20, PullbackEMA: 21, TrendEMA: 200, ATRMult: 3.0,
			MinATRPct: 0.8, MaxATRPct: 8.0, AllowShort: true,
			BreakevenR: 1.1, TakeProfitR: 2.0,
			MinVolumeZScore: 1.0, RequireSqueeze: true, MinSqueezeBars: 6,
			TimeStopBars: 48, ScaleOutR: 1.5,
		}}, []string{"LINK"}},
		{"INJ DonchianEnhanced", backtest.DonchianEnhanced{Cfg: backtest.DefaultDonchianEnhancedConfig()}, []string{"INJ"}},
		{"INJ SqueezeBreakout", backtest.SqueezeBreakout{Cfg: backtest.SqueezeBreakoutConfig{
			BBPeriod: 20, KCMult: 1.5, MinSqueezeBars: 5, MinVolumeZScore: 1.2,
			TrendEMAPeriod: 200, MaxATRPercentile: 75, TimeStopBars: 30,
		}}, []string{"INJ"}},
		{"HYPE AdaptiveMomentum", backtest.AdaptiveMomentum{Cfg: backtest.AdaptiveMomentumConfig{
			ADXPeriod: 14, MinADX: 15, MinVolumeZScore: 0.3, ATRMult: 2.5, TimeStopBars: 24,
		}}, []string{"HYPE"}},
	}

	nominalOpts := backtest.Options{
		RiskPct: 0.75, MaxLeverage: 3, FeeRate: 0.0005, Slippage: 0.0002,
		InitialEquity: 1000, BarsPerYear: 24 * 365,
	}
	stressOpts := backtest.Options{
		RiskPct: 0.75, MaxLeverage: 3, FeeRate: 0.001, Slippage: 0.0004,
		InitialEquity: 1000, BarsPerYear: 24 * 365,
	}

	// Short window: Sep 1 - Nov 27 2026
	shortStart := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	shortEnd := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC).UnixMilli()

	results := make([]ExtendedResult, 0, len(strategies))

	for _, sd := range strategies {
		targetSyms := sd.symbols
		if len(targetSyms) == 0 {
			targetSyms = make([]string, 0, len(allBars))
			for s := range allBars {
				targetSyms = append(targetSyms, s)
			}
			sort.Strings(targetSyms)
		}

		res := ExtendedResult{
			Name:      sd.name,
			Symbols:   targetSyms,
			DateRange: map[string]string{},
		}

		var nomEquity, stressEquity float64
		nomEquity = nominalOpts.InitialEquity
		stressEquity = stressOpts.InitialEquity
		var equityPoints []EquityPoint

		for _, sym := range targetSyms {
			bars, ok := allBars[sym]
			if !ok {
				continue
			}
			res.DateRange[sym] = dateRanges[sym]

			plan := sd.strat.Plan(bars)

			// Full history nominal
			nomOut := backtest.Simulate(bars, plan, nominalOpts)
			// Full history stress
			stressOut := backtest.Simulate(bars, plan, stressOpts)

			sd := SymbolDetail{
				Symbol:    sym,
				FirstDate: time.UnixMilli(bars[0].Timestamp).UTC().Format("2006-01-02"),
				LastDate:  time.UnixMilli(bars[len(bars)-1].Timestamp).UTC().Format("2006-01-02"),
				Bars:      len(bars),
				Nominal:   nomOut,
				Stress:    stressOut,
			}
			res.PerSymbol = append(res.PerSymbol, sd)

			// Aggregate equity (simple sum of PnL contributions)
			nomEquity += nomOut.FinalEquity - nominalOpts.InitialEquity
			stressEquity += stressOut.FinalEquity - stressOpts.InitialEquity
		}

		// Build aggregate outcomes
		res.Nominal = aggregateOutcome(res.PerSymbol, false, nominalOpts.InitialEquity, len(targetSyms))
		res.Stress = aggregateOutcome(res.PerSymbol, true, stressOpts.InitialEquity, len(targetSyms))

		// Short window comparison
		var shortDetails []SymbolDetail
		for _, sym := range targetSyms {
			bars, ok := allBars[sym]
			if !ok {
				continue
			}
			// Filter bars to short window
			startIdx := sort.Search(len(bars), func(i int) bool { return bars[i].Timestamp >= shortStart })
			endIdx := sort.Search(len(bars), func(i int) bool { return bars[i].Timestamp > shortEnd })
			if startIdx >= endIdx || endIdx-startIdx < 50 {
				continue
			}
			shortBars := bars[startIdx:endIdx]
			plan := sd.strat.Plan(shortBars)
			out := backtest.Simulate(shortBars, plan, nominalOpts)
			shortDetails = append(shortDetails, SymbolDetail{Nominal: out})
		}
		if len(shortDetails) > 0 {
			sw := aggregateOutcome(shortDetails, false, nominalOpts.InitialEquity, len(shortDetails))
			res.ShortWindow = &sw
		}

		// Simple equity curve from per-symbol data (use last bar date as proxy)
		equityPoints = append(equityPoints, EquityPoint{
			Date:   time.Now().UTC().Format("2006-01-02"),
			Equity: nomEquity,
		})
		res.EquityCurve = equityPoints

		results = append(results, res)
	}

	// Output JSON
	out, _ := json.MarshalIndent(results, "", "  ")
	os.WriteFile("/tmp/extended-backtest-results.json", out, 0644)
	fmt.Println("Results written to /tmp/extended-backtest-results.json")
}

func aggregateOutcome(details []SymbolDetail, stress bool, initEquity float64, nSyms int) backtest.Outcome {
	if len(details) == 0 {
		return backtest.Outcome{FinalEquity: initEquity}
	}
	var totalPnL, totalReturn float64
	var maxDD, totalSharpe, totalWinRate float64
	var totalTrades, posCount int
	var weightedPFSum float64
	var totalWeightedTrades int

	for _, d := range details {
		o := d.Nominal
		if stress {
			o = d.Stress
		}
		totalPnL += o.FinalEquity - initEquity
		totalReturn += o.ReturnPct
		if o.MaxDDPct > maxDD {
			maxDD = o.MaxDDPct
		}
		totalSharpe += o.Sharpe
		totalTrades += o.Trades
		// Weight PF by trade count so symbols with more data have proportional influence.
		if o.ProfitFactor > 0 && o.Trades > 0 {
			weightedPFSum += o.ProfitFactor * float64(o.Trades)
			totalWeightedTrades += o.Trades
		}
		totalWinRate += o.WinRatePct
		if o.ReturnPct > 0 {
			posCount++
		}
	}
	n := float64(len(details))
	// Trade-weighted PF: avoids single worst-symbol dominating the aggregate metric.
	var pf float64
	if totalWeightedTrades > 0 {
		pf = weightedPFSum / float64(totalWeightedTrades)
	}
	return backtest.Outcome{
		FinalEquity:  initEquity + totalPnL,
		ReturnPct:    totalReturn / n,
		MaxDDPct:     maxDD,
		Sharpe:       totalSharpe / n,
		Trades:       totalTrades,
		WinRatePct:   totalWinRate / n,
		ProfitFactor: pf,
	}
}

