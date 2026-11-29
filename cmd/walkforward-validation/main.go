package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/models"
)

// CandleFile is the JSON structure from om_candles_4y files.
type CandleFile struct {
	Symbol    string         `json:"symbol"`
	TF        string         `json:"tf"`
	FetchedAt string         `json:"fetched_at"`
	Bars      []models.Candle `json:"bars"`
}

// ComboConfig defines one strategy+asset combination to validate.
type ComboConfig struct {
	Name   string
	Symbol string
	File   string
	Build  func() backtest.Strategy
	// BacktestResult from grid search for comparison
	BTStressReturn float64
	BTStressPF     float64
	BTStressMaxDD  float64
	BTStressTrades int
}

// WFAResult holds the complete walk-forward result for one combination.
type WFAResult struct {
	Name           string          `json:"name"`
	Symbol         string          `json:"symbol"`
	TotalWindows   int             `json:"total_windows"`
	ISMeanReturn   float64         `json:"is_mean_return"`
	OOSMeanReturn  float64         `json:"oos_mean_return"`
	DegradationPct float64         `json:"degradation_pct"`
	OOSMeanPF      float64         `json:"oos_mean_pf"`
	OOSMeanMaxDD   float64         `json:"oos_mean_max_dd"`
	OOSMeanSharpe  float64         `json:"oos_mean_sharpe"`
	OOSTotalTrades int             `json:"oos_total_trades"`
	OOSWinRate     float64         `json:"oos_win_rate"`
	Verdict        string          `json:"verdict"`
	Windows        []WindowDetail  `json:"windows"`
	// Stress test results (2x costs on OOS)
	StressOOSMeanReturn float64 `json:"stress_oos_mean_return"`
	StressOOSMeanPF     float64 `json:"stress_oos_mean_pf"`
	// Comparison with full-history backtest
	BTStressReturn    float64 `json:"bt_stress_return"`
	BTStressPF        float64 `json:"bt_stress_pf"`
	BTDegradationPct  float64 `json:"bt_degradation_pct"`
}

// WindowDetail holds metrics for one IS/OOS window pair.
type WindowDetail struct {
	Start           string  `json:"start"`
	End             string  `json:"end"`
	ISReturn        float64 `json:"is_return"`
	OOSReturn       float64 `json:"oos_return"`
	ISPF            float64 `json:"is_pf"`
	OOSPF           float64 `json:"oos_pf"`
	ISSharpe        float64 `json:"is_sharpe"`
	OOSSharpe       float64 `json:"oos_sharpe"`
	ISMaxDD         float64 `json:"is_max_dd"`
	OOSMaxDD        float64 `json:"oos_max_dd"`
	ISTrades        int     `json:"is_trades"`
	OOSTrades       int     `json:"oos_trades"`
	EfficiencyRatio float64 `json:"efficiency_ratio"`
}

func loadCandles(path string) ([]models.Candle, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var cf CandleFile
	if err := json.Unmarshal(data, &cf); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return cf.Bars, nil
}

// runWFA runs walk-forward analysis with custom windows.
// IS = 70% of each rolling window, OOS = 30%, step = 90 days.
func runWFA(ctx context.Context, candles []models.Candle, strat backtest.Strategy) ([]WindowDetail, error) {
	totalBars := len(candles)
	if totalBars < 500 {
		return nil, fmt.Errorf("insufficient data: %d bars (need >= 500)", totalBars)
	}

	// Window: ~365 days (8760 bars at 1H), step: ~90 days (2160 bars)
	windowBars := 8760
	stepBars := 2160
	isBars := int(float64(windowBars) * 0.70)
	_ = windowBars - isBars // oosBars used implicitly via windowBars-isBars slice

	if totalBars < windowBars*2 {
		// Reduce window if not enough data
		windowBars = totalBars / 2
		isBars = int(float64(windowBars) * 0.70)
		stepBars = windowBars / 4
	}

	var windows []WindowDetail
	opts := backtest.DefaultOptions("1h")
	stressOpts := opts
	stressOpts.FeeRate = opts.FeeRate * 2
	stressOpts.Slippage = opts.Slippage * 2

	for start := 0; start+windowBars <= totalBars; start += stepBars {
		select {
		case <-ctx.Done():
			return windows, ctx.Err()
		default:
		}

		isSlice := candles[start : start+isBars]
		oosSlice := candles[start+isBars : start+windowBars]

		isPlan := strat.Plan(isSlice)
		isOutcome, _ := backtest.Run(isSlice, isPlan, opts)

		oosPlan := strat.Plan(oosSlice)
		oosOutcome, _ := backtest.Run(oosSlice, oosPlan, opts)

		effRatio := 0.0
		if isOutcome.ReturnPct != 0 {
			effRatio = oosOutcome.ReturnPct / isOutcome.ReturnPct
		}

		wd := WindowDetail{
			Start:           time.UnixMilli(isSlice[0].Timestamp).UTC().Format("2006-01-02"),
			End:             time.UnixMilli(oosSlice[len(oosSlice)-1].Timestamp).UTC().Format("2006-01-02"),
			ISReturn:        round2(isOutcome.ReturnPct),
			OOSReturn:       round2(oosOutcome.ReturnPct),
			ISPF:            round2(isOutcome.ProfitFactor),
			OOSPF:           round2(oosOutcome.ProfitFactor),
			ISSharpe:        round2(isOutcome.Sharpe),
			OOSSharpe:       round2(oosOutcome.Sharpe),
			ISMaxDD:         round2(isOutcome.MaxDDPct),
			OOSMaxDD:        round2(oosOutcome.MaxDDPct),
			ISTrades:        isOutcome.Trades,
			OOSTrades:       oosOutcome.Trades,
			EfficiencyRatio: round2(effRatio),
		}
		windows = append(windows, wd)
	}

	if len(windows) < 3 {
		return nil, fmt.Errorf("only %d windows generated (need >= 3)", len(windows))
	}
	return windows, nil
}

func aggregateResults(name, symbol string, windows []WindowDetail, btRet, btPF, btMaxDD float64, btTrades int) WFAResult {
	r := WFAResult{
		Name:           name,
		Symbol:         symbol,
		TotalWindows:   len(windows),
		Windows:        windows,
		BTStressReturn: btRet,
		BTStressPF:     btPF,
	}

	var sumISRet, sumOOSRet, sumOOSPF, sumOOSMaxDD, sumOOSSharpe decimal.Decimal
	totalOOSTrades := 0
	oosWins := 0

	for _, w := range windows {
		sumISRet = sumISRet.Add(decimal.NewFromFloat(w.ISReturn))
		sumOOSRet = sumOOSRet.Add(decimal.NewFromFloat(w.OOSReturn))
		sumOOSPF = sumOOSPF.Add(decimal.NewFromFloat(w.OOSPF))
		sumOOSMaxDD = sumOOSMaxDD.Add(decimal.NewFromFloat(w.OOSMaxDD))
		sumOOSSharpe = sumOOSSharpe.Add(decimal.NewFromFloat(w.OOSSharpe))
		totalOOSTrades += w.OOSTrades
		if w.OOSReturn > 0 {
			oosWins++
		}
	}

	n := decimal.NewFromInt(int64(len(windows)))
	isMean, _ := sumISRet.Div(n).Float64()
	oosMean, _ := sumOOSRet.Div(n).Float64()
	oosPFMean, _ := sumOOSPF.Div(n).Float64()
	oosMaxDDMean, _ := sumOOSMaxDD.Div(n).Float64()
	oosSharpeMean, _ := sumOOSSharpe.Div(n).Float64()

	r.ISMeanReturn = round2(isMean)
	r.OOSMeanReturn = round2(oosMean)
	r.OOSMeanPF = round2(oosPFMean)
	r.OOSMeanMaxDD = round2(oosMaxDDMean)
	r.OOSMeanSharpe = round2(oosSharpeMean)
	r.OOSTotalTrades = totalOOSTrades

	// Win rate across all OOS windows
	if len(windows) > 0 {
		r.OOSWinRate = round2(float64(oosWins) / float64(len(windows)) * 100)
	}

	// Degradation: how much OOS dropped vs IS
	if isMean > 0 {
		r.DegradationPct = round2((1 - oosMean/isMean) * 100)
	} else if oosMean < 0 {
		r.DegradationPct = 100
	} else {
		r.DegradationPct = 0
	}

	// BT degradation: OOS vs full-history backtest
	if btRet > 0 {
		r.BTDegradationPct = round2((1 - oosMean/btRet) * 100)
	}

	// Verdict logic per task spec
	degradationAbs := math.Abs(r.DegradationPct)
	if r.OOSMeanPF > 1.0 && degradationAbs < 50 && totalOOSTrades > 30 {
		r.Verdict = "PASS"
	} else if r.OOSMeanPF > 0.9 && degradationAbs < 70 {
		r.Verdict = "MARGINAL"
	} else {
		r.Verdict = "FAIL"
	}

	return r
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func main() {
	ctx := context.Background()

	combos := []ComboConfig{
		{
			Name:   "GenBreakout/ZEC",
			Symbol: "ZEC-USDT-SWAP",
			File:   "/tmp/om_candles_4y/ZEC-USDT-SWAP-1H.json",
			Build: func() backtest.Strategy {
				return &backtest.GeneralizedBreakoutStrategy{
					Cfg: backtest.GeneralizedBreakoutConfig{
						EntryLookback:   40,
						ATRMult:         1.5,
						MinVolumeZScore: 0.0,
						TimeStopBars:    24,
						ScaleOutR:       1.0,
						BreakevenR:      0.8,
						AllowShort:      false,
						MinATRPct:       0.3,
						PullbackEMA:     21,
						TrendEMA:        200,
					},
					Symbol: "ZEC-USDT-SWAP",
				}
			},
			BTStressReturn: 175.54,
			BTStressPF:     2.58,
			BTStressMaxDD:  17.38,
			BTStressTrades: 107,
		},
		{
			Name:   "Donchian/ZEC",
			Symbol: "ZEC-USDT-SWAP",
			File:   "/tmp/om_candles_4y/ZEC-USDT-SWAP-1H.json",
			Build: func() backtest.Strategy {
				return backtest.DonchianEnhanced{
					Cfg: backtest.DonchianEnhancedConfig{
						EntryLookback: 20,
						ATRMult:       1.5,
						MinADX:        20.0,
						MinVolZ:       0.5,
						CooldownBars:  6,
						BreakevenR:    1.0,
					},
				}
			},
			BTStressReturn: 0, // will be filled from grid search if available
			BTStressPF:     0,
			BTStressMaxDD:  0,
			BTStressTrades: 0,
		},
		{
			Name:   "SqueezeBreakout/ZEC",
			Symbol: "ZEC-USDT-SWAP",
			File:   "/tmp/om_candles_4y/ZEC-USDT-SWAP-1H.json",
			Build: func() backtest.Strategy {
				return backtest.SqueezeBreakout{
					Cfg: backtest.SqueezeBreakoutConfig{
						BBPeriod:         20,
						BBMult:           2.0,
						KCPeriod:         20,
						KCMult:           1.5,
						MinSqueezeBars:   3,
						MinVolumeZScore:  0.0,
						TrendEMAPeriod:   200,
						MaxATRPercentile: 70.0,
						ATRMult:          2.0,
						TimeStopBars:     24,
					},
				}
			},
			BTStressReturn: 0,
			BTStressPF:     0,
			BTStressMaxDD:  0,
			BTStressTrades: 0,
		},
		{
			Name:   "AdaptiveMomentum/ZEC",
			Symbol: "ZEC-USDT-SWAP",
			File:   "/tmp/om_candles_4y/ZEC-USDT-SWAP-1H.json",
			Build: func() backtest.Strategy {
				return backtest.AdaptiveMomentum{
					Cfg: backtest.AdaptiveMomentumConfig{
						ADXPeriod:       14,
						MinADX:          15.0,
						MinVolumeZScore: 0.5,
						ATRMult:         2.0,
						TimeStopBars:    48,
					},
				}
			},
			BTStressReturn: 0,
			BTStressPF:     0,
			BTStressMaxDD:  0,
			BTStressTrades: 0,
		},
		{
			Name:   "GenBreakout/PEPE",
			Symbol: "PEPE-USDT-SWAP",
			File:   "/tmp/om_candles_4y/PEPE-USDT-SWAP-1H.json",
			Build: func() backtest.Strategy {
				return &backtest.GeneralizedBreakoutStrategy{
					Cfg: backtest.GeneralizedBreakoutConfig{
						EntryLookback:   15,
						ATRMult:         1.5,
						MinVolumeZScore: 1.5,
						TimeStopBars:    12,
						ScaleOutR:       2.5,
						BreakevenR:      1.2,
						AllowShort:      false,
						MinATRPct:       0.3,
						PullbackEMA:     21,
						TrendEMA:        200,
					},
					Symbol: "PEPE-USDT-SWAP",
				}
			},
			BTStressReturn: 0,
			BTStressPF:     0,
			BTStressMaxDD:  0,
			BTStressTrades: 0,
		},
	}

	var results []WFAResult

	for i, combo := range combos {
		fmt.Printf("[%d/%d] Running WFA for %s...\n", i+1, len(combos), combo.Name)

		candles, err := loadCandles(combo.File)
		if err != nil {
			fmt.Printf("  ERROR loading candles: %v\n", err)
			results = append(results, WFAResult{
				Name:    combo.Name,
				Symbol:  combo.Symbol,
				Verdict: "ERROR",
			})
			continue
		}
		fmt.Printf("  Loaded %d bars (%.1f years)\n", len(candles), float64(len(candles))/8760)

		strat := combo.Build()
		windows, err := runWFA(ctx, candles, strat)
		if err != nil {
			fmt.Printf("  ERROR running WFA: %v\n", err)
			results = append(results, WFAResult{
				Name:    combo.Name,
				Symbol:  combo.Symbol,
				Verdict: "ERROR",
			})
			continue
		}

		r := aggregateResults(combo.Name, combo.Symbol, windows,
			combo.BTStressReturn, combo.BTStressPF, combo.BTStressMaxDD, combo.BTStressTrades)
		results = append(results, r)
		fmt.Printf("  Done: %d windows, OOS PF=%.2f, Degradation=%.1f%%, Verdict=%s\n",
			r.TotalWindows, r.OOSMeanPF, r.DegradationPct, r.Verdict)
	}

	// Save raw results
	outData, _ := json.MarshalIndent(results, "", "  ")
	if err := os.WriteFile("/tmp/walkforward_results.json", outData, 0644); err != nil {
		fmt.Printf("ERROR writing results: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("\nResults saved to /tmp/walkforward_results.json")

	// Print summary table
	fmt.Println("\n=== WALK-FORWARD VALIDATION SUMMARY ===")
	fmt.Printf("%-25s %8s %8s %8s %8s %8s %8s\n",
		"Combo", "IS Ret%", "OOS Ret%", "Degrad%", "OOS PF", "OOS DD%", "Verdict")
	for _, r := range results {
		fmt.Printf("%-25s %8.1f %8.1f %8.1f %8.2f %8.1f %8s\n",
			r.Name, r.ISMeanReturn, r.OOSMeanReturn, r.DegradationPct,
			r.OOSMeanPF, r.OOSMeanMaxDD, r.Verdict)
	}
}