package backtest

import (
	"math"
	"testing"

	"quant-openbot-bot/internal/models"
)

func flatSignals(sym string, bars []models.Candle) SymbolSignals {
	n := len(bars)
	s := SymbolSignals{
		Symbol: sym, Bars: bars,
		Long: make([]float64, n), Stop: make([]float64, n),
		Target: make([]int, n), Score: make([]float64, n),
	}
	for i := range bars {
		s.Long[i] = 6
		s.Score[i] = 6
		s.Stop[i] = 0.02
		s.Target[i] = 1
	}
	return s
}

func rampBars(start float64, n int, step float64) []models.Candle {
	bars := make([]models.Candle, n)
	p := start
	for i := range bars {
		o, c := p, p+step
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600_000,
			Open:      o, High: math.Max(o, c) * 1.001, Low: math.Min(o, c) * 0.999,
			Close: c, Volume: 1,
		}
		p = c
	}
	return bars
}

func TestStopBasedLeverageKeepsStopBeforeLiquidation(t *testing.T) {
	lev := StopBasedLeverage(0.03, 2, 0.005, 20)
	// 1/(2*0.03+0.005) = 15.38 -> 15.3 after flooring to 0.1
	if math.Abs(lev-15.3) > 1e-9 {
		t.Fatalf("leverage = %v, want 15.3", lev)
	}
	liqDist := 1/lev - 0.005
	if liqDist < 2*0.03 {
		t.Fatalf("liquidation distance %.4f is inside the stop buffer", liqDist)
	}
	if capped := StopBasedLeverage(0.01, 2, 0.005, 5); capped != 5 {
		t.Fatalf("cap ignored: %v", capped)
	}
	if got := StopBasedLeverage(0, 2, 0.005, 20); got != 0 {
		t.Fatalf("zero stop should give zero leverage, got %v", got)
	}
}

func TestLeveragedUsesFixedMarginAndStopLeverage(t *testing.T) {
	bars := rampBars(100, 40, 1)
	sigs := []SymbolSignals{flatSignals("AAA", bars)}
	o := DefaultMarginOptions()
	o.MarginUSD = 10
	o.MaxLeverage = 50
	o.LiqStopMultiple = 2
	o.InitialEquity = 100
	o.FeeRate, o.Slippage = 0, 0
	out, trades := RunLeveraged(sigs, bars[0].Timestamp, bars[len(bars)-1].Timestamp, o)
	if len(trades) != 1 {
		t.Fatalf("trades = %d, want 1", len(trades))
	}
	tr := trades[0]
	wantLev := StopBasedLeverage(0.02, 2, 0.005, 50)
	if tr.Margin != 10 {
		t.Fatalf("margin = %v, want 10", tr.Margin)
	}
	if tr.Leverage != wantLev || math.Abs(tr.Notional-10*wantLev) > 1e-6 {
		t.Fatalf("leverage %v notional %v, want %v", tr.Leverage, tr.Notional, wantLev)
	}
	if out.FinalEquity <= 100 {
		t.Fatalf("ramp should profit: %+v", out)
	}
}

func TestLeveragedCapsParallelSlots(t *testing.T) {
	var sigs []SymbolSignals
	for _, sym := range []string{"AAA", "BBB", "CCC", "DDD", "EEE"} {
		bars := rampBars(100, 60, 1)
		sigs = append(sigs, flatSignals(sym, bars))
	}
	o := DefaultMarginOptions()
	o.MaxParallel = 2
	o.InitialEquity = 100
	o.FeeRate, o.Slippage = 0, 0
	out, _ := RunLeveraged(sigs, 0, int64(60)*3600_000, o)
	if out.MaxConcurrent != 2 {
		t.Fatalf("max concurrent = %d, want 2", out.MaxConcurrent)
	}
	if len(out.PerSymbol) > 2 {
		t.Fatalf("traded %d symbols with two slots", len(out.PerSymbol))
	}
}

func TestLeveragedLiquidationLossIsCappedAtMargin(t *testing.T) {
	bars := []models.Candle{
		{Timestamp: 0, Open: 100, High: 101, Low: 99, Close: 100},
		{Timestamp: 3600_000, Open: 100, High: 101, Low: 99, Close: 100},
		{Timestamp: 7200_000, Open: 70, High: 71, Low: 69, Close: 70},
		{Timestamp: 10800_000, Open: 70, High: 71, Low: 69, Close: 70},
	}
	sigs := []SymbolSignals{flatSignals("AAA", bars)}
	o := DefaultMarginOptions()
	o.FixedLeverage = 5 // liquidation near 80.5
	o.InitialEquity = 100
	o.FeeRate, o.Slippage = 0, 0
	out, trades := RunLeveraged(sigs, bars[0].Timestamp, bars[len(bars)-1].Timestamp, o)
	if len(trades) == 0 || trades[0].Reason != "liquidation" {
		t.Fatalf("trades = %+v", trades)
	}
	if out.FinalEquity < 90-1e-9 {
		t.Fatalf("lost more than the margin: equity %v", out.FinalEquity)
	}
	if out.Liquidations != 1 {
		t.Fatalf("liquidations = %d", out.Liquidations)
	}
}

func TestLeveragedStopFillsBeforeLiquidation(t *testing.T) {
	bars := []models.Candle{
		{Timestamp: 0, Open: 100, High: 101, Low: 99, Close: 100},
		{Timestamp: 3600_000, Open: 100, High: 101, Low: 99, Close: 100},
		{Timestamp: 7200_000, Open: 100, High: 101, Low: 95, Close: 97},
		{Timestamp: 10800_000, Open: 97, High: 98, Low: 96, Close: 97},
	}
	sigs := []SymbolSignals{flatSignals("AAA", bars)}
	o := DefaultMarginOptions()
	o.FixedLeverage = 5
	o.InitialEquity = 100
	o.FeeRate, o.Slippage = 0, 0
	out, trades := RunLeveraged(sigs, bars[0].Timestamp, bars[len(bars)-1].Timestamp, o)
	if len(trades) == 0 || trades[0].Reason != "stop" {
		t.Fatalf("trades = %+v", trades)
	}
	if out.Liquidations != 0 {
		t.Fatalf("stop run must not liquidate")
	}
	// Loss is limited to the stop distance: 2% of a 5x notional, i.e. 10% of margin.
	if trades[0].ReturnOnMarginPct > -9 || trades[0].ReturnOnMarginPct < -11 {
		t.Fatalf("stop loss = %.2f%% of margin", trades[0].ReturnOnMarginPct)
	}
}

func TestBuildSignalsTradesTheMirroredScore(t *testing.T) {
	bars := rampBars(200, 220, -0.5)
	sig := BuildSignals("DOWN", bars, ScoreConfig{Threshold: 4, ExitScore: 2.5, ATRMult: 2.5, AllowShort: true})
	shorts := 0
	for i := range sig.Target {
		if sig.Target[i] == -1 {
			shorts++
		}
	}
	if shorts < 50 {
		t.Fatalf("downtrend produced %d short bars", shorts)
	}
	long := BuildSignals("DOWN", bars, ScoreConfig{Threshold: 4, ExitScore: 2.5, ATRMult: 2.5})
	for i := range long.Target {
		if long.Target[i] != 0 {
			t.Fatalf("long-only signal on a downtrend at bar %d", i)
		}
	}
}

func TestTrailingStopLocksInProfit(t *testing.T) {
	// Rise from 100 to 120, then fall back to 114. The fixed 10% stop would
	// still be open; the trailing 3% stop exits near 116.
	bars := make([]models.Candle, 0, 30)
	price := 100.0
	for i := 0; i < 20; i++ {
		price += 1
		bars = append(bars, models.Candle{Timestamp: int64(i) * 3600_000, Open: price - 1, High: price + 0.2, Low: price - 1.2, Close: price})
	}
	for i := 0; i < 10; i++ {
		price -= 1
		bars = append(bars, models.Candle{Timestamp: int64(20+i) * 3600_000, Open: price + 1, High: price + 1.2, Low: price - 0.2, Close: price})
	}
	sig := flatSignals("AAA", bars)
	for i := range sig.Stop {
		sig.Stop[i] = 0.03
	}
	o := DefaultMarginOptions()
	o.FixedLeverage = 5
	o.InitialEquity = 100
	o.Trailing = true
	o.FeeRate, o.Slippage = 0, 0
	out, trades := RunLeveraged([]SymbolSignals{sig}, bars[0].Timestamp, bars[len(bars)-1].Timestamp, o)
	if len(trades) == 0 {
		t.Fatal("no trades")
	}
	if trades[0].Reason != "stop" || trades[0].PnL <= 0 {
		t.Fatalf("trailing exit = %+v, want a profitable stop", trades[0])
	}
	if out.FinalEquity <= 100 {
		t.Fatalf("equity = %v, want profit", out.FinalEquity)
	}
}

func TestRegimeFilterBlocksCounterTrendLong(t *testing.T) {
	bars := rampBars(300, 400, -0.5)
	sig := BuildSignals("DOWN", bars, ScoreConfig{Threshold: 4, ExitScore: 2.5, ATRMult: 2.5, Regime: true})
	for i := 60; i < len(sig.Target); i++ {
		if sig.Target[i] != 0 {
			t.Fatalf("long entry against a falling EMA200 at bar %d", i)
		}
	}
}
