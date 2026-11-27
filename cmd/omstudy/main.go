package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"time"

	"quant-openbot-bot/internal/backtest"
)

type variant struct {
	Name   string
	Score  backtest.ScoreConfig
	Margin backtest.MarginOptions
}

type row struct {
	Name         string  `json:"name"`
	PnL          float64 `json:"pnl"`
	ReturnPct    float64 `json:"return_pct"`
	MaxDDPct     float64 `json:"max_dd_pct"`
	Sharpe       float64 `json:"sharpe"`
	Trades       int     `json:"trades"`
	WinRatePct   float64 `json:"win_rate_pct"`
	ProfitFactor float64 `json:"profit_factor"`
	Liquidations int     `json:"liquidations"`
	AvgLeverage  float64 `json:"avg_leverage"`
	AvgTradePct  float64 `json:"avg_trade_pct"`
}

func main() {
	file := flag.String("file", "", "CandleFile JSON (required)")
	bpy := flag.Float64("bpy", 8760, "bars per year for Sharpe")
	out := flag.String("out", "", "output JSON path")
	flag.Parse()
	if *file == "" {
		fmt.Fprintln(os.Stderr, "--file required")
		os.Exit(2)
	}
	cf, err := backtest.LoadFile(*file)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	bars := cf.Bars
	fmt.Printf("%s bars=%d %s -> %s\n", cf.Symbol, len(bars),
		time.UnixMilli(bars[0].Timestamp).UTC().Format("2006-01-02"),
		time.UnixMilli(bars[len(bars)-1].Timestamp).UTC().Format("2006-01-02 15:04"))

	baseScore := backtest.ScoreConfig{Threshold: 6.5, ExitScore: 3.5, ATRMult: 3.0, AllowShort: true}
	baseMargin := func() backtest.MarginOptions {
		o := backtest.DefaultMarginOptions()
		o.MarginUSD = 10
		o.MaxParallel = 1
		o.MaxLeverage = 20
		o.LiqStopMultiple = 2
		o.Maintenance = 0.005
		o.InitialEquity = 1000
		o.BarsPerYear = *bpy
		o.MaxGrossLev = 10
		return o
	}

	variants := []variant{
		{"base", baseScore, baseMargin()},
		{"regime_ema200", func() backtest.ScoreConfig { c := baseScore; c.Regime = true; return c }(), baseMargin()},
		{"trail", baseScore, func() backtest.MarginOptions { o := baseMargin(); o.Trailing = true; return o }()},
		{"regime+trail", func() backtest.ScoreConfig { c := baseScore; c.Regime = true; return c }(), func() backtest.MarginOptions { o := baseMargin(); o.Trailing = true; return o }()},
		{"minADX20", func() backtest.ScoreConfig { c := baseScore; c.MinADX = 20; return c }(), baseMargin()},
		{"minADX25", func() backtest.ScoreConfig { c := baseScore; c.MinADX = 25; return c }(), baseMargin()},
		{"minATR0.3pct", func() backtest.ScoreConfig { c := baseScore; c.MinATRFrac = 0.003; return c }(), baseMargin()},
		{"minATR0.5pct", func() backtest.ScoreConfig { c := baseScore; c.MinATRFrac = 0.005; return c }(), baseMargin()},
		{"adx25+atr0.3", func() backtest.ScoreConfig { c := baseScore; c.MinADX = 25; c.MinATRFrac = 0.003; return c }(), baseMargin()},
		{"adx20+atr0.5", func() backtest.ScoreConfig { c := baseScore; c.MinADX = 20; c.MinATRFrac = 0.005; return c }(), baseMargin()},
		{"tp1.5R_50%", baseScore, func() backtest.MarginOptions { o := baseMargin(); o.TakeProfitR = 1.5; o.PartialFrac = 0.5; return o }()},
		{"tp1.5R_50%+trail", baseScore, func() backtest.MarginOptions {
			o := baseMargin()
			o.TakeProfitR = 1.5
			o.PartialFrac = 0.5
			o.Trailing = true
			return o
		}()},
		{"tp1.0R_50%", baseScore, func() backtest.MarginOptions { o := baseMargin(); o.TakeProfitR = 1.0; o.PartialFrac = 0.5; return o }()},
		{"tp1.5R_50%+regime", func() backtest.ScoreConfig { c := baseScore; c.Regime = true; return c }(), func() backtest.MarginOptions { o := baseMargin(); o.TakeProfitR = 1.5; o.PartialFrac = 0.5; return o }()},
		{"best_combo_guess", func() backtest.ScoreConfig { c := baseScore; c.Regime = true; c.MinADX = 20; return c }(), func() backtest.MarginOptions {
			o := baseMargin()
			o.Trailing = true
			o.TakeProfitR = 1.5
			o.PartialFrac = 0.5
			return o
		}()},
	}

	prepared := backtest.PrepareSignals(cf.Symbol, bars)
	var rows []row
	for _, v := range variants {
		sig := prepared.ApplyConfig(v.Score)
		out, _ := backtest.RunLeveraged([]backtest.SymbolSignals{sig}, bars[0].Timestamp, bars[len(bars)-1].Timestamp, v.Margin)
		rows = append(rows, row{
			Name: v.Name, PnL: out.PnL, ReturnPct: out.ReturnPct, MaxDDPct: out.MaxDDPct,
			Sharpe: out.Sharpe, Trades: out.Trades, WinRatePct: out.WinRatePct,
			ProfitFactor: out.ProfitFactor, Liquidations: out.Liquidations,
			AvgLeverage: out.AvgLeverage, AvgTradePct: out.AvgTradePct,
		})
		fmt.Printf("%-22s pnl=%+8.2f ret=%+6.2f%% dd=%5.2f%% sharpe=%5.2f trades=%4d win=%5.1f%% pf=%5.2f liq=%d\n",
			v.Name, out.PnL, out.ReturnPct, out.MaxDDPct, out.Sharpe, out.Trades, out.WinRatePct, out.ProfitFactor, out.Liquidations)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Sharpe > rows[j].Sharpe })
	if *out != "" {
		b, _ := json.MarshalIndent(rows, "", "  ")
		os.WriteFile(*out, b, 0644)
	}
}
