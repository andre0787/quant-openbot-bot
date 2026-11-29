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
	Symbol    string          `json:"symbol"`
	TF        string          `json:"tf"`
	FetchedAt string          `json:"fetched_at"`
	Bars      []models.Candle `json:"bars"`
}

// WindowDetail holds metrics for one IS/OOS window pair.
type WindowDetail struct {
	WindowNum       int     `json:"window_num"`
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
	OOSWinRate      float64 `json:"oos_win_rate"`
	EfficiencyRatio float64 `json:"efficiency_ratio"`
}

// WFAResult holds the complete walk-forward result.
type WFAResult struct {
	Name              string         `json:"name"`
	Symbol            string         `json:"symbol"`
	Params            map[string]any `json:"params"`
	TotalWindows      int            `json:"total_windows"`
	ISMeanReturn      float64        `json:"is_mean_return"`
	OOSMeanReturn     float64        `json:"oos_mean_return"`
	OOSAnnualReturn   float64        `json:"oos_annual_return"`
	DegradationPct    float64        `json:"degradation_pct"`
	OOSMeanPF         float64        `json:"oos_mean_pf"`
	OOSMaxMaxDD       float64        `json:"oos_max_max_dd"`
	OOSMeanMaxDD      float64        `json:"oos_mean_max_dd"`
	OOSMeanSharpe     float64        `json:"oos_mean_sharpe"`
	OOSTotalTrades    int            `json:"oos_total_trades"`
	OOSWinRate        float64        `json:"oos_win_rate"`
	ProfitableWindows int            `json:"profitable_windows"`
	Verdict           string         `json:"verdict"`
	Windows           []WindowDetail `json:"windows"`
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

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func main() {
	ctx := context.Background()

	symbol := "NEAR-USDT-SWAP"
	file := "/tmp/om_candles_4y/NEAR-USDT-SWAP-1H.json"

	fmt.Printf("=== Walk-Forward Analysis: GenBreakout / %s ===\n", symbol)
	fmt.Println("Parametros:")
	fmt.Println("  EntryLookback:   40")
	fmt.Println("  ATRMult:         2.0")
	fmt.Println("  MinVolumeZScore: 0.5")
	fmt.Println("  TimeStopBars:    48")
	fmt.Println("  ScaleOutR:       1.0")
	fmt.Println("  BreakevenR:      1.2")
	fmt.Println("  AllowShort:      false")
	fmt.Println()

	candles, err := loadCandles(file)
	if err != nil {
		fmt.Printf("ERRO carregando dados: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Carregados %d barras (%.1f anos)\n\n", len(candles), float64(len(candles))/8760)

	buildStrat := func() backtest.Strategy {
		return &backtest.GeneralizedBreakoutStrategy{
			Cfg: backtest.GeneralizedBreakoutConfig{
				EntryLookback:   40,
				ATRMult:         2.0,
				MinVolumeZScore: 0.5,
				TimeStopBars:    48,
				ScaleOutR:       1.0,
				BreakevenR:      1.2,
				AllowShort:      false,
				MinATRPct:       0.3,
				PullbackEMA:     21,
				TrendEMA:        200,
			},
			Symbol: symbol,
		}
	}

	// Configuracao de custos stress: FeeRate=0.05% + Slippage=0.02% por lado
	opts := backtest.DefaultOptions("1h")
	opts.FeeRate = 0.0005  // 0.05%
	opts.Slippage = 0.0002 // 0.02%
	fmt.Printf("Custos stress: FeeRate=%.4f (%.2f%%), Slippage=%.4f (%.2f%%)\n\n",
		opts.FeeRate, opts.FeeRate*100, opts.Slippage, opts.Slippage*100)

	// Janelas: IS=70%, OOS=30%, step ~90 dias
	totalBars := len(candles)
	windowBars := 8760 // ~365 dias
	stepBars := 2160   // ~90 dias
	isBars := int(float64(windowBars) * 0.70)

	if totalBars < windowBars*2 {
		windowBars = totalBars / 2
		isBars = int(float64(windowBars) * 0.70)
		stepBars = windowBars / 4
	}

	var windows []WindowDetail
	windowNum := 0

	for start := 0; start+windowBars <= totalBars; start += stepBars {
		select {
		case <-ctx.Done():
			fmt.Printf("Contexto cancelado\n")
			os.Exit(1)
		default:
		}

		windowNum++
		isSlice := candles[start : start+isBars]
		oosSlice := candles[start+isBars : start+windowBars]

		strat := buildStrat()
		isPlan := strat.Plan(isSlice)
		isOutcome, _ := backtest.Run(isSlice, isPlan, opts)

		strat2 := buildStrat()
		oosPlan := strat2.Plan(oosSlice)
		oosOutcome, _ := backtest.Run(oosSlice, oosPlan, opts)

		effRatio := 0.0
		if isOutcome.ReturnPct != 0 {
			effRatio = oosOutcome.ReturnPct / isOutcome.ReturnPct
		}

		oosWinRate := oosOutcome.WinRatePct

		wd := WindowDetail{
			WindowNum:       windowNum,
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
			OOSWinRate:      round2(oosWinRate),
			EfficiencyRatio: round2(effRatio),
		}
		windows = append(windows, wd)

		fmt.Printf("[Janela %d] IS: %s a %s | OOS: %s a %s\n",
			windowNum, wd.Start, time.UnixMilli(isSlice[len(isSlice)-1].Timestamp).UTC().Format("2006-01-02"),
			time.UnixMilli(oosSlice[0].Timestamp).UTC().Format("2006-01-02"), wd.End)
		fmt.Printf("  IS  -> Ret=%.2f%% PF=%.2f DD=%.2f%% Trades=%d\n",
			wd.ISReturn, wd.ISPF, wd.ISMaxDD, wd.ISTrades)
		fmt.Printf("  OOS -> Ret=%.2f%% PF=%.2f DD=%.2f%% Trades=%d WinRate=%.1f%%\n",
			wd.OOSReturn, wd.OOSPF, wd.OOSMaxDD, wd.OOSTrades, wd.OOSWinRate)
		fmt.Println()
	}

	if len(windows) < 3 {
		fmt.Printf("ERRO: apenas %d janelas geradas (minimo 3)\n", len(windows))
		os.Exit(1)
	}

	// Agregacao
	var sumISRet, sumOOSRet, sumOOSPF, sumOOSMaxDD, sumOOSSharpe decimal.Decimal
	totalOOSTrades := 0
	oosWins := 0
	oosProfitable := 0
	maxOOSMaxDD := 0.0

	for _, w := range windows {
		sumISRet = sumISRet.Add(decimal.NewFromFloat(w.ISReturn))
		sumOOSRet = sumOOSRet.Add(decimal.NewFromFloat(w.OOSReturn))
		sumOOSPF = sumOOSPF.Add(decimal.NewFromFloat(w.OOSPF))
		sumOOSMaxDD = sumOOSMaxDD.Add(decimal.NewFromFloat(w.OOSMaxDD))
		sumOOSSharpe = sumOOSSharpe.Add(decimal.NewFromFloat(w.OOSSharpe))
		totalOOSTrades += w.OOSTrades
		if w.OOSReturn > 0 {
			oosWins++
			oosProfitable++
		}
		if w.OOSMaxDD > maxOOSMaxDD {
			maxOOSMaxDD = w.OOSMaxDD
		}
	}

	n := decimal.NewFromInt(int64(len(windows)))
	isMean, _ := sumISRet.Div(n).Float64()
	oosMean, _ := sumOOSRet.Div(n).Float64()
	oosPFMean, _ := sumOOSPF.Div(n).Float64()
	oosMaxDDMean, _ := sumOOSMaxDD.Div(n).Float64()
	oosSharpeMean, _ := sumOOSSharpe.Div(n).Float64()

	// Retorno anualizado OOS (cada janela OOS tem ~110 dias = 0.3 anos)
	oosDaysPerWindow := float64(windowBars-isBars) / 24.0
	oosYearsPerWindow := oosDaysPerWindow / 365.0
	oosAnnualReturn := oosMean / oosYearsPerWindow

	oosWinRatePct := float64(oosWins) / float64(len(windows)) * 100

	degradationPct := 0.0
	if isMean > 0 {
		degradationPct = (1 - oosMean/isMean) * 100
	} else if oosMean < 0 {
		degradationPct = 100
	}

	// Veredicto
	degradationAbs := math.Abs(degradationPct)
	verdict := "FAIL"
	if oosPFMean > 1.0 && degradationAbs < 50 && totalOOSTrades > 30 {
		verdict = "PASS"
	} else if oosPFMean > 0.9 && degradationAbs < 70 {
		verdict = "MARGINAL"
	}

	result := WFAResult{
		Name:              "GenBreakout/NEAR",
		Symbol:            symbol,
		Params: map[string]any{
			"EntryLookback":   40,
			"ATRMult":         2.0,
			"MinVolumeZScore": 0.5,
			"TimeStopBars":    48,
			"ScaleOutR":       1.0,
			"BreakevenR":      1.2,
			"AllowShort":      false,
		},
		TotalWindows:      len(windows),
		ISMeanReturn:      round2(isMean),
		OOSMeanReturn:     round2(oosMean),
		OOSAnnualReturn:   round2(oosAnnualReturn),
		DegradationPct:    round2(degradationPct),
		OOSMeanPF:         round2(oosPFMean),
		OOSMaxMaxDD:       round2(maxOOSMaxDD),
		OOSMeanMaxDD:      round2(oosMaxDDMean),
		OOSMeanSharpe:     round2(oosSharpeMean),
		OOSTotalTrades:    totalOOSTrades,
		OOSWinRate:        round2(oosWinRatePct),
		ProfitableWindows: oosProfitable,
		Verdict:           verdict,
		Windows:           windows,
	}

	// Salvar resultados brutos
	outData, _ := json.MarshalIndent(result, "", "  ")
	if err := os.WriteFile("/tmp/wfa_near_results.json", outData, 0644); err != nil {
		fmt.Printf("ERRO salvando resultados: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Resultados brutos salvos em /tmp/wfa_near_results.json")

	// Resumo
	fmt.Println("\n=== RESULTADO AGREGADO OOS ===")
	fmt.Printf("Janelas totais:          %d\n", len(windows))
	fmt.Printf("Retorno medio IS:        %.2f%%\n", isMean)
	fmt.Printf("Retorno medio OOS:       %.2f%%\n", oosMean)
	fmt.Printf("Retorno anualizado OOS:  %.2f%%\n", oosAnnualReturn)
	fmt.Printf("PF medio OOS:            %.2f\n", oosPFMean)
	fmt.Printf("MaxDD maximo OOS:        %.2f%%\n", maxOOSMaxDD)
	fmt.Printf("MaxDD medio OOS:         %.2f%%\n", oosMaxDDMean)
	fmt.Printf("Sharpe medio OOS:        %.2f\n", oosSharpeMean)
	fmt.Printf("Trades totais OOS:       %d\n", totalOOSTrades)
	fmt.Printf("Janelas lucrativas:      %d/%d\n", oosProfitable, len(windows))
	fmt.Printf("Degradação IS->OOS:      %.1f%%\n", degradationPct)
	fmt.Printf("VEREDITO:                %s\n", verdict)
}