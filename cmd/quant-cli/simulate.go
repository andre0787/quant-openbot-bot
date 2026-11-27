package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/models"
)

type TradeLogEntry struct {
	Index       int     `json:"index"`
	Symbol      string  `json:"symbol"`
	Timeframe   string  `json:"timeframe"`
	Direction   string  `json:"direction"`
	EntryTime   string  `json:"entry_time"`
	ExitTime    string  `json:"exit_time"`
	EntryPrice  float64 `json:"entry_price"`
	ExitPrice   float64 `json:"exit_price"`
	Size        float64 `json:"size"`
	NotionalUSD float64 `json:"notional_usd"`
	PnLUSD      float64 `json:"pnl_usd"`
	ReturnPct   float64 `json:"return_pct"`
	Bars        int     `json:"bars"`
	Reason      string  `json:"reason"`
	EquityAfter float64 `json:"equity_after"`
}

type SimulationTimelineReport struct {
	Strategy      string          `json:"strategy"`
	GeneratedAt   string          `json:"generated_at"`
	InitialEquity float64         `json:"initial_equity"`
	FinalEquity   float64         `json:"final_equity"`
	TotalReturn   float64         `json:"total_return_pct"`
	TotalTrades   int             `json:"total_trades"`
	WinningTrades int             `json:"winning_trades"`
	LosingTrades  int             `json:"losing_trades"`
	WinRatePct    float64         `json:"win_rate_pct"`
	ProfitFactor  float64         `json:"profit_factor"`
	MaxDrawdown   float64         `json:"max_drawdown_pct"`
	Trades        []TradeLogEntry `json:"trades"`
}

func simulateTimelineCommand(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("simulate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	symbol := fs.String("symbol", "SOL", "crypto symbol to simulate (e.g., SOL, LINK, BTC, INJ)")
	tf := fs.String("tf", "1h", "timeframe (1h, 4h, 1d)")
	initialEquity := fs.Float64("equity", 10000.0, "initial equity USD")
	outFile := fs.String("out", "", "output json path")
	if err := fs.Parse(args); err != nil {
		return err
	}

	home, _ := os.UserHomeDir()
	cacheDir := filepath.Join(home, ".config", "quant", "candles")
	cachePath := filepath.Join(cacheDir, fmt.Sprintf("%s-USDT.json", *symbol))

	raw, err := os.ReadFile(cachePath)
	if err != nil {
		return fmt.Errorf("reading cache file %s: %w", cachePath, err)
	}

	var fileContent struct {
		Bars []models.Candle `json:"bars"`
	}
	if err := json.Unmarshal(raw, &fileContent); err != nil {
		return fmt.Errorf("unmarshaling candles: %w", err)
	}
	bars := fileContent.Bars

	// Filter / resample timeframe if needed
	var simBars []models.Candle
	if *tf == "4h" {
		simBars = backtest.Resample(bars, 4)
	} else if *tf == "1d" {
		simBars = backtest.Resample(bars, 24)
	} else {
		simBars = bars
	}

	// 70% In-Sample / 30% Out-of-Sample slice
	splitIdx := int(float64(len(simBars)) * 0.70)
	oosBars := simBars[splitIdx:]

	strategy := backtest.BullishScoreStrategy{
		Threshold: 6.0,
		ExitScore: 3.5,
		ATRMult:   3.0,
	}

	plan := strategy.Plan(oosBars)
	options := backtest.Options{
		InitialEquity: *initialEquity,
		FeeRate:       0.0005,
		Slippage:      0.0002,
		RiskPct:       1.0,
		MaxLeverage:   3.0,
	}

	outcome, trades := backtest.Run(oosBars, plan, options)

	timelineReport := SimulationTimelineReport{
		Strategy:      strategy.Name(),
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		InitialEquity: *initialEquity,
		FinalEquity:   outcome.FinalEquity,
		TotalReturn:   outcome.ReturnPct,
		TotalTrades:   outcome.Trades,
		WinRatePct:    outcome.WinRatePct,
		ProfitFactor:  outcome.ProfitFactor,
		MaxDrawdown:   outcome.MaxDDPct,
	}

	currentEq := *initialEquity
	for i, t := range trades {
		currentEq += t.PnL
		dirStr := "LONG"
		if t.Dir < 0 {
			dirStr = "SHORT"
		}
		if t.PnL > 0 {
			timelineReport.WinningTrades++
		} else {
			timelineReport.LosingTrades++
		}

		timelineReport.Trades = append(timelineReport.Trades, TradeLogEntry{
			Index:       i + 1,
			Symbol:      *symbol,
			Timeframe:   *tf,
			Direction:   dirStr,
			EntryTime:   time.UnixMilli(t.EntryTime).UTC().Format("2006-01-02 15:04"),
			ExitTime:    time.UnixMilli(t.ExitTime).UTC().Format("2006-01-02 15:04"),
			EntryPrice:  t.Entry,
			ExitPrice:   t.Exit,
			Size:        t.Size,
			NotionalUSD: t.Notional,
			PnLUSD:      t.PnL,
			ReturnPct:   t.ReturnPct,
			Bars:        t.Bars,
			Reason:      t.Reason,
			EquityAfter: currentEq,
		})
	}

	outBytes, err := json.MarshalIndent(timelineReport, "", "  ")
	if err != nil {
		return err
	}

	if *outFile != "" {
		if err := os.WriteFile(*outFile, outBytes, 0644); err != nil {
			return err
		}
	}

	fmt.Fprintf(out, "Simulação concluída para %s (%s):\n", *symbol, *tf)
	fmt.Fprintf(out, "Período OOS: %d candles | Trades executados: %d\n", len(oosBars), len(trades))
	fmt.Fprintf(out, "Patrimônio inicial: $%.2f -> Final: $%.2f (Retorno: +%.2f%%)\n", *initialEquity, outcome.FinalEquity, outcome.ReturnPct)
	fmt.Fprintf(out, "Win Rate: %.1f%% | Profit Factor: %.2f | Max DD: %.2f%%\n", outcome.WinRatePct, outcome.ProfitFactor, outcome.MaxDDPct)

	return nil
}
