package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/models"
)

type pointsFile struct {
	Data struct {
		Series []struct {
			Rows [][]interface{} `json:"rows"`
		} `json:"series"`
	} `json:"data"`
}

func loadPoints(path string) []models.Candle {
	raw, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var pf pointsFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		panic(err)
	}
	rows := pf.Data.Series[0].Rows
	bars := make([]models.Candle, 0, len(rows))
	for _, r := range rows {
		t, _ := time.Parse(time.RFC3339, r[0].(string))
		bars = append(bars, models.Candle{
			Timestamp: t.UnixMilli(),
			Open:      r[1].(float64), High: r[2].(float64), Low: r[3].(float64),
			Close: r[4].(float64), Volume: r[5].(float64),
		})
	}
	return bars
}

func main() {
	file := flag.String("file", "/tmp/om_points.json", "OpenMarket points JSON or CandleFile JSON")
	flag.Parse()

	var bars []models.Candle
	raw, _ := os.ReadFile(*file)
	var probe struct {
		Bars []models.Candle `json:"bars"`
	}
	if err := json.Unmarshal(raw, &probe); err == nil && len(probe.Bars) > 0 {
		bars = probe.Bars
	} else {
		bars = loadPoints(*file)
	}
	if len(bars) == 0 {
		panic("no bars")
	}
	fmt.Printf("bars=%d %s -> %s\n", len(bars),
		time.UnixMilli(bars[0].Timestamp).UTC().Format("2006-01-02 15:04"),
		time.UnixMilli(bars[len(bars)-1].Timestamp).UTC().Format("2006-01-02 15:04"))

	cfg := backtest.ScoreConfig{Threshold: 6.5, ExitScore: 3.5, ATRMult: 3.0, AllowShort: true}
	sig := backtest.BuildSignals("ETH-USDT-SWAP", bars, cfg)

	opts := backtest.DefaultMarginOptions()
	opts.MarginUSD = 10
	opts.MaxParallel = 1
	opts.MaxLeverage = 20
	opts.LiqStopMultiple = 2
	opts.Maintenance = 0.005
	opts.InitialEquity = 1000
	opts.BarsPerYear = 24 * 365
	opts.MaxGrossLev = 10

	out, trades := backtest.RunLeveraged([]backtest.SymbolSignals{sig}, bars[0].Timestamp, bars[len(bars)-1].Timestamp, opts)
	res, _ := json.MarshalIndent(map[string]interface{}{
		"outcome": out, "trades": trades,
	}, "", "  ")
	os.WriteFile("/tmp/om_replay.json", res, 0644)

	n := len(bars) - 1
	fmt.Printf("last bar %s close=%.2f target=%d score=%.2f stopFrac=%.4f longScore=%.2f shortScore=%.2f\n",
		time.UnixMilli(bars[n].Timestamp).UTC().Format("2006-01-02 15:04"), bars[n].Close,
		sig.Target[n], sig.Score[n], sig.Stop[n], sig.Long[n], sig.Short[n])
	fmt.Printf("trades=%d pnl=%.2f ret=%.2f%% dd=%.2f%% sharpe=%.2f liq=%d win=%.1f%% pf=%.2f\n",
		out.Trades, out.PnL, out.ReturnPct, out.MaxDDPct, out.Sharpe, out.Liquidations, out.WinRatePct, out.ProfitFactor)
	for _, tr := range trades {
		fmt.Printf("  %s -> %s dir=%d entry=%.2f exit=%.2f lev=%.1f pnl=%+.2f (%+.1f%%) reason=%s score=%.1f\n",
			time.UnixMilli(tr.EntryTime).UTC().Format("01-02 15:04"),
			time.UnixMilli(tr.ExitTime).UTC().Format("01-02 15:04"),
			tr.Dir, tr.Entry, tr.Exit, tr.Leverage, tr.PnL, tr.ReturnOnMarginPct, tr.Reason, tr.EntryScore)
	}
}
