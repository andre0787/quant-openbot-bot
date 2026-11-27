package main

import (
	"fmt"
	"time"

	"quant-openbot-bot/internal/backtest"
)

func main() {
	cf, err := backtest.LoadFile("/home/andreluiz0787/.config/quant/candles/SOL-USDT.json")
	if err != nil {
		fmt.Printf("SOL candle file not found: %v\n", err)
		return
	}
	bars := cf.Bars
	fmt.Printf("SOL-USDT-SWAP bars=%d %s -> %s\n", len(bars),
		time.UnixMilli(bars[0].Timestamp).UTC().Format("2006-01-02"),
		time.UnixMilli(bars[len(bars)-1].Timestamp).UTC().Format("2006-01-02 15:04"))

	cfg := backtest.BreakoutConfig{
		EntryLookback: 20,
		ExitLookback:  10,
		ATRMult:       3.0,
		TrendEMA:      200,
		MinATRPct:     0.4,
		MaxATRPct:     8.0,
		AllowShort:    true,
		RequireTrend:  true,
	}
	sig := backtest.BreakoutSignals(cf.Symbol, bars, cfg)
	opts := backtest.DefaultMarginOptions()
	opts.MarginUSD = 10
	opts.MaxParallel = 1
	opts.MaxLeverage = 4.0
	opts.InitialEquity = 1000

	out, _ := backtest.RunLeveraged([]backtest.SymbolSignals{sig}, bars[0].Timestamp, bars[len(bars)-1].Timestamp, opts)
	fmt.Printf("SOL Breakout 20/10 -> PnL=%+7.2f Ret=%+5.2f%% DD=%5.2f%% Sharpe=%5.2f Trades=%3d Win=%4.1f%% PF=%5.2f\n",
		out.PnL, out.ReturnPct, out.MaxDDPct, out.Sharpe, out.Trades, out.WinRatePct, out.ProfitFactor)
}
