package backtest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"quant-openbot-bot/internal/models"
)

type OptResult struct {
	Name       string
	Trades     int
	WinRatePct float64
	PF         float64
	ReturnPct  float64
	MaxDDPct   float64
}

func TestInspectAll(t *testing.T) {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".config", "quant", "candles")

	loadBars := func(sym string) []models.Candle {
		cf, err := LoadFile(filepath.Join(dir, sym+"-USDT.json"))
		if err != nil {
			t.Fatalf("failed to load %s: %v", sym, err)
		}
		return cf.Bars
	}

	btcBars := loadBars("BTC")
	ethBars := loadBars("ETH")
	nvdaBars := loadBars("NVDA")

	defaultOpts := func(bpy float64) MarginOptions {
		return MarginOptions{
			MarginUSD:       10,
			MaxParallel:     5,
			MaxLeverage:     5,
			FixedLeverage:   2.5,
			LiqStopMultiple: 2,
			Maintenance:     0.005,
			MaxGrossLev:     10,
			FeeRate:         0.0005,
			Slippage:        0.0002,
			InitialEquity:   1000,
			BarsPerYear:     bpy,
			CooldownBars:    1,
			BreakevenR:      0.75,
			TakeProfitR:     1.5,
			PartialFrac:     0.5,
			Trailing:        true,
		}
	}

	eval := func(name string, bars []models.Candle, sig SymbolSignals, opt MarginOptions) OptResult {
		out, _ := RunLeveraged([]SymbolSignals{sig}, bars[0].Timestamp, bars[len(bars)-1].Timestamp, opt)
		return OptResult{
			Name:       name,
			Trades:     out.Trades,
			WinRatePct: out.WinRatePct,
			PF:         out.ProfitFactor,
			ReturnPct:  out.ReturnPct,
			MaxDDPct:   out.MaxDDPct,
		}
	}

	fmt.Println("=== BTC 1H & 2H & 4H ===")
	for _, tf := range []int{1, 2, 4} {
		var bars []models.Candle
		var bpy float64
		if tf == 1 {
			bars = btcBars
			bpy = 24 * 365
		} else {
			bars = Resample(btcBars, tf)
			bpy = (24.0 / float64(tf)) * 365
		}
		for _, thr := range []float64{5.5, 6.0, 6.5} {
			for _, adx := range []float64{0, 20} {
				cfg := ScoreConfig{
					Threshold:  thr,
					ExitScore:  3.5,
					ATRMult:    2.5,
					AllowShort: false,
					Regime:     true,
					MinADX:     adx,
				}
				sig := BuildSignals("BTC-USDT-SWAP", bars, cfg)
				opt := defaultOpts(bpy)
				opt.TakeProfitR = 1.5
				opt.BreakevenR = 0.75
				res := eval(fmt.Sprintf("BTC_%dh_thr%.1f_adx%.0f", tf, thr, adx), bars, sig, opt)
				fmt.Printf("BTC %dh (thr=%.1f adx=%.0f) -> Trades: %d | WR: %.1f%% | PF: %.2f | Ret: +%.1f%% | DD: %.1f%%\n",
					tf, thr, adx, res.Trades, res.WinRatePct, res.PF, res.ReturnPct, res.MaxDDPct)
			}
		}
	}

	fmt.Println("=== ETH 1H & 2H & 4H ===")
	for _, tf := range []int{1, 2, 4} {
		var bars []models.Candle
		var bpy float64
		if tf == 1 {
			bars = ethBars
			bpy = 24 * 365
		} else {
			bars = Resample(ethBars, tf)
			bpy = (24.0 / float64(tf)) * 365
		}
		for _, thr := range []float64{5.5, 6.0, 6.5} {
			for _, adx := range []float64{0, 20} {
				cfg := ScoreConfig{
					Threshold:  thr,
					ExitScore:  3.5,
					ATRMult:    2.5,
					AllowShort: false,
					Regime:     true,
					MinADX:     adx,
				}
				sig := BuildSignals("ETH-USDT-SWAP", bars, cfg)
				opt := defaultOpts(bpy)
				opt.TakeProfitR = 1.5
				opt.BreakevenR = 0.75
				res := eval(fmt.Sprintf("ETH_%dh_thr%.1f_adx%.0f", tf, thr, adx), bars, sig, opt)
				fmt.Printf("ETH %dh (thr=%.1f adx=%.0f) -> Trades: %d | WR: %.1f%% | PF: %.2f | Ret: +%.1f%% | DD: %.1f%%\n",
					tf, thr, adx, res.Trades, res.WinRatePct, res.PF, res.ReturnPct, res.MaxDDPct)
			}
		}
	}

	fmt.Println("=== NVDA 1H & 2H & 4H ===")
	for _, tf := range []int{1, 2, 4} {
		var bars []models.Candle
		var bpy float64
		if tf == 1 {
			bars = nvdaBars
			bpy = 24 * 365
		} else {
			bars = Resample(nvdaBars, tf)
			bpy = (24.0 / float64(tf)) * 365
		}
		for _, entry := range []int{20, 30, 40} {
			cfg := BreakoutConfig{
				EntryLookback: entry,
				ExitLookback:  entry / 2,
				ATRMult:       2.5,
				TrendEMA:      100,
				MinATRPct:     0.2,
				MaxATRPct:     8.0,
				AllowShort:    false,
				RequireTrend:  true,
			}
			sig := BreakoutSignals("NVDA-USDT-SWAP", bars, cfg)
			opt := defaultOpts(bpy)
			opt.FixedLeverage = 2.0
			opt.TakeProfitR = 1.5
			opt.BreakevenR = 0.75
			res := eval(fmt.Sprintf("NVDA_%dh_donchian%d", tf, entry), bars, sig, opt)
			fmt.Printf("NVDA %dh (donchian %d) -> Trades: %d | WR: %.1f%% | PF: %.2f | Ret: +%.1f%% | DD: %.1f%%\n",
				tf, entry, res.Trades, res.WinRatePct, res.PF, res.ReturnPct, res.MaxDDPct)
		}
	}
}
