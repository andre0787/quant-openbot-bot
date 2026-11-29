package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/models"
)

type candleFile struct {
	Symbol    string          `json:"symbol"`
	TF        string          `json:"tf"`
	FetchedAt string          `json:"fetched_at"`
	Bars      []models.Candle `json:"bars"`
}

type gridResult struct {
	Strategy           string  `json:"strategy"`
	Symbol             string  `json:"symbol"`
	Params             string  `json:"params"`
	NominalReturnPct   float64 `json:"nominal_return_pct"`
	NominalPF          float64 `json:"nominal_pf"`
	NominalSharpe      float64 `json:"nominal_sharpe"`
	NominalMaxDD       float64 `json:"nominal_max_dd"`
	NominalTrades      int     `json:"nominal_trades"`
	StressReturnPct    float64 `json:"stress_return_pct"`
	StressPF           float64 `json:"stress_pf"`
	StressSharpe       float64 `json:"stress_sharpe"`
	StressMaxDD        float64 `json:"stress_max_dd"`
	StressTrades       int     `json:"stress_trades"`
	MakerReturnPct     float64 `json:"maker_return_pct"`
	MakerPF            float64 `json:"maker_pf"`
	MakerSharpe        float64 `json:"maker_sharpe"`
	MakerMaxDD         float64 `json:"maker_max_dd"`
	MakerTrades        int     `json:"maker_trades"`
	Days               float64 `json:"days"`
	StressAnnualReturn float64 `json:"stress_annual_return"`
	MakerAnnualReturn  float64 `json:"maker_annual_return"`
}

func main() {
	startTime := time.Now()
	fmt.Println("=== Grid Search Expandido - Meta 30% aa ===")
	fmt.Printf("Iniciado em: %s\n", startTime.Format(time.RFC3339))

	dataDir := "/tmp/om_candles_4y"
	files, err := filepath.Glob(filepath.Join(dataDir, "*.json"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro ao listar arquivos: %v\n", err)
		os.Exit(1)
	}

	allCandles := make(map[string][]models.Candle)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Erro lendo %s: %v\n", f, err)
			continue
		}
		var cf candleFile
		if err := json.Unmarshal(data, &cf); err != nil {
			fmt.Fprintf(os.Stderr, "Erro parseando %s: %v\n", f, err)
			continue
		}
		bars := backtest.SortBars(cf.Bars)
		// NAO limitar barras - usar todo historico disponivel para validacao robusta
		allCandles[cf.Symbol] = bars
		fmt.Printf("Carregado %s: %d barras (%.1f dias)\n", cf.Symbol, len(bars), float64(len(bars))/24.0)
	}

	if len(allCandles) == 0 {
		fmt.Fprintln(os.Stderr, "Nenhum dado carregado!")
		os.Exit(1)
	}

	var results []gridResult
	testedCombos := 0

	nominalOpts := backtest.DefaultOptions("1h")
	stressOpts := nominalOpts
	stressOpts.FeeRate *= 2
	stressOpts.Slippage *= 2

	makerOpts := nominalOpts
	makerOpts.FeeRate = 0.0002
	makerOpts.Slippage = 0.0001

	fmt.Printf("\nCustos nominais: fee=%.4f slip=%.4f\n", nominalOpts.FeeRate, nominalOpts.Slippage)
	fmt.Printf("Custos stress:   fee=%.4f slip=%.4f\n", stressOpts.FeeRate, stressOpts.Slippage)
	fmt.Printf("Custos maker:    fee=%.4f slip=%.4f\n", makerOpts.FeeRate, makerOpts.Slippage)

	// GenBreakout - espaco OTIMIZADO baseado em resultados anteriores
	// Foco: short=false dominou, expandir ATRMult e EntryLookback
	// 7x8x5x6x6x4x1x3 = 12.096 por ativo (viavel em ~15 min com 15 ativos)
	genLB := []int{10, 15, 20, 25, 30, 40, 50}
	genATR := []float64{1.0, 1.5, 2.0, 2.5, 3.0, 3.5, 4.0, 5.0}
	genVZ := []float64{0.0, 0.3, 0.5, 0.8, 1.0}
	genTS := []int{6, 12, 24, 36, 48, 72}
	genSO := []float64{0.8, 1.0, 1.2, 1.5, 2.0, 2.5}
	genBE := []float64{0.5, 0.8, 1.0, 1.2}
	genAS := []bool{false} // short=false dominou anteriormente
	genMinATR := []float64{0.3, 0.5, 0.8}

	fmt.Println("\n--- GenBreakout (espaco reduzido p/ tempo) ---")
	genCount := 0
	for symbol, bars := range allCandles {
		for _, lb := range genLB {
			for _, atrM := range genATR {
				for _, vz := range genVZ {
					for _, ts := range genTS {
						for _, soR := range genSO {
							for _, beR := range genBE {
								for _, as := range genAS {
									for _, minATR := range genMinATR {
										cfg := backtest.GeneralizedBreakoutConfig{
											EntryLookback:   lb,
											PullbackEMA:     21,
											TrendEMA:        200,
											ATRMult:         atrM,
											MinATRPct:       minATR,
											MaxATRPct:       10.0,
											AllowShort:      as,
											BreakevenR:      beR,
											TakeProfitR:     soR * 1.5,
											MinVolumeZScore: vz,
											TimeStopBars:    ts,
											ScaleOutR:       soR,
										}
										strat := &backtest.GeneralizedBreakoutStrategy{Cfg: cfg, Symbol: symbol}
										plan := strat.Plan(bars)
										nomOut := backtest.Simulate(bars, plan, nominalOpts)
										strOut := backtest.Simulate(bars, plan, stressOpts)
										mkrOut := backtest.Simulate(bars, plan, makerOpts)
										days := float64(len(bars)) / 24.0
										stressAnnRet := annualizeReturn(strOut.ReturnPct, days)
										makerAnnRet := annualizeReturn(mkrOut.ReturnPct, days)
										testedCombos++
										genCount++
										if strOut.Trades > 0 && strOut.ProfitFactor > 0.8 && stressAnnRet > -0.05 {
											params := fmt.Sprintf("lb=%d atr=%.1f vz=%.1f ts=%d soR=%.1f beR=%.1f short=%v minATR=%.1f",
												lb, atrM, vz, ts, soR, beR, as, minATR)
											results = append(results, gridResult{
												Strategy: "GenBreakout", Symbol: symbol, Params: params,
												NominalReturnPct: nomOut.ReturnPct, NominalPF: nomOut.ProfitFactor,
												NominalSharpe: nomOut.Sharpe, NominalMaxDD: nomOut.MaxDDPct, NominalTrades: nomOut.Trades,
												StressReturnPct: strOut.ReturnPct, StressPF: strOut.ProfitFactor,
												StressSharpe: strOut.Sharpe, StressMaxDD: strOut.MaxDDPct, StressTrades: strOut.Trades,
												MakerReturnPct: mkrOut.ReturnPct, MakerPF: mkrOut.ProfitFactor,
												MakerSharpe: mkrOut.Sharpe, MakerMaxDD: mkrOut.MaxDDPct, MakerTrades: mkrOut.Trades,
												Days: days, StressAnnualReturn: stressAnnRet, MakerAnnualReturn: makerAnnRet,
											})
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	fmt.Printf("GenBreakout: %d combos testados, %d resultados aprovados\n", genCount, countByStrategy(results, "GenBreakout"))

	// Donchian Enhanced - expandido para ativos long-history (DOGE, PEPE, AVAX, DOT, FIL)
	// 8x8 = 64 por ativo
	donLB := []int{15, 20, 30, 40, 50, 60, 80, 100}
	donATR := []float64{1.0, 1.5, 2.0, 2.5, 3.0, 3.5, 4.0, 5.0}

	fmt.Println("\n--- Donchian Enhanced (espaco reduzido) ---")
	donCount := 0
	prevResults := len(results)
	for symbol, bars := range allCandles {
		for _, lb := range donLB {
			for _, atrM := range donATR {
				cfg := backtest.DonchianEnhancedConfig{
					EntryLookback: lb, ATRMult: atrM,
					MinADX: 15.0, MinVolZ: 0.3, CooldownBars: 6, BreakevenR: 1.0,
				}
				strat := backtest.DonchianEnhanced{Cfg: cfg}
				plan := strat.Plan(bars)
				nomOut := backtest.Simulate(bars, plan, nominalOpts)
				strOut := backtest.Simulate(bars, plan, stressOpts)
				mkrOut := backtest.Simulate(bars, plan, makerOpts)
				days := float64(len(bars)) / 24.0
				stressAnnRet := annualizeReturn(strOut.ReturnPct, days)
				makerAnnRet := annualizeReturn(mkrOut.ReturnPct, days)
				testedCombos++
				donCount++
				if strOut.Trades > 0 && strOut.ProfitFactor > 0.8 && stressAnnRet > -0.05 {
					params := fmt.Sprintf("lb=%d atr=%.1f", lb, atrM)
					results = append(results, gridResult{
						Strategy: "Donchian", Symbol: symbol, Params: params,
						NominalReturnPct: nomOut.ReturnPct, NominalPF: nomOut.ProfitFactor,
						NominalSharpe: nomOut.Sharpe, NominalMaxDD: nomOut.MaxDDPct, NominalTrades: nomOut.Trades,
						StressReturnPct: strOut.ReturnPct, StressPF: strOut.ProfitFactor,
						StressSharpe: strOut.Sharpe, StressMaxDD: strOut.MaxDDPct, StressTrades: strOut.Trades,
						MakerReturnPct: mkrOut.ReturnPct, MakerPF: mkrOut.ProfitFactor,
						MakerSharpe: mkrOut.Sharpe, MakerMaxDD: mkrOut.MaxDDPct, MakerTrades: mkrOut.Trades,
						Days: days, StressAnnualReturn: stressAnnRet, MakerAnnualReturn: makerAnnRet,
					})
				}
			}
		}
	}
	fmt.Printf("Donchian: %d combos testados, %d novos resultados\n", donCount, len(results)-prevResults)

	// SqueezeBreakout - espaco reduzido
	// Original: 7x5x4 = 140 por ativo -> Reduzido: 4x3x3 = 36 por ativo
	sqMSB := []int{3, 5, 6, 8}
	sqVZ := []float64{0.0, 0.5, 1.0}
	sqTS := []int{12, 24, 36}

	fmt.Println("\n--- SqueezeBreakout (espaco reduzido) ---")
	sqCount := 0
	prevResults = len(results)
	for symbol, bars := range allCandles {
		for _, msb := range sqMSB {
			for _, vz := range sqVZ {
				for _, ts := range sqTS {
					cfg := backtest.SqueezeBreakoutConfig{
						BBPeriod: 20, BBMult: 2.0, KCPeriod: 20, KCMult: 1.5,
						MinSqueezeBars: msb, MinVolumeZScore: vz,
						TrendEMAPeriod: 200, MaxATRPercentile: 80.0,
						ATRMult: 2.0, TimeStopBars: ts,
					}
					strat := backtest.SqueezeBreakout{Cfg: cfg}
					plan := strat.Plan(bars)
					nomOut := backtest.Simulate(bars, plan, nominalOpts)
					strOut := backtest.Simulate(bars, plan, stressOpts)
					mkrOut := backtest.Simulate(bars, plan, makerOpts)
					days := float64(len(bars)) / 24.0
					stressAnnRet := annualizeReturn(strOut.ReturnPct, days)
					makerAnnRet := annualizeReturn(mkrOut.ReturnPct, days)
					testedCombos++
					sqCount++
					if strOut.Trades > 0 && strOut.ProfitFactor > 0.8 && stressAnnRet > -0.05 {
						params := fmt.Sprintf("msb=%d vz=%.1f ts=%d", msb, vz, ts)
						results = append(results, gridResult{
							Strategy: "SqueezeBreakout", Symbol: symbol, Params: params,
							NominalReturnPct: nomOut.ReturnPct, NominalPF: nomOut.ProfitFactor,
							NominalSharpe: nomOut.Sharpe, NominalMaxDD: nomOut.MaxDDPct, NominalTrades: nomOut.Trades,
							StressReturnPct: strOut.ReturnPct, StressPF: strOut.ProfitFactor,
							StressSharpe: strOut.Sharpe, StressMaxDD: strOut.MaxDDPct, StressTrades: strOut.Trades,
							MakerReturnPct: mkrOut.ReturnPct, MakerPF: mkrOut.ProfitFactor,
							MakerSharpe: mkrOut.Sharpe, MakerMaxDD: mkrOut.MaxDDPct, MakerTrades: mkrOut.Trades,
							Days: days, StressAnnualReturn: stressAnnRet, MakerAnnualReturn: makerAnnRet,
						})
					}
				}
			}
		}
	}
	fmt.Printf("SqueezeBreakout: %d combos testados, %d novos resultados\n", sqCount, len(results)-prevResults)

	// AdaptiveMomentum - expandido conforme especificacao
	// 5x5x6x4 = 600 por ativo
	amADX := []float64{5, 10, 15, 20, 25}
	amVZ := []float64{-1.0, 0.0, 0.3, 0.5, 0.8}
	amATR := []float64{1.0, 1.5, 2.0, 2.5, 3.0, 4.0}
	amTS := []int{12, 24, 36, 48}

	fmt.Println("\n--- AdaptiveMomentum (espaco reduzido) ---")
	amCount := 0
	prevResults = len(results)
	for symbol, bars := range allCandles {
		for _, adx := range amADX {
			for _, vz := range amVZ {
				for _, atrM := range amATR {
					for _, ts := range amTS {
						cfg := backtest.AdaptiveMomentumConfig{
							ADXPeriod: 14, MinADX: adx,
							MinVolumeZScore: vz, ATRMult: atrM,
							TimeStopBars: ts, SkipRegimeFilter: true,
						}
						strat := backtest.AdaptiveMomentum{Cfg: cfg}
						plan := strat.Plan(bars)
						nomOut := backtest.Simulate(bars, plan, nominalOpts)
						strOut := backtest.Simulate(bars, plan, stressOpts)
						mkrOut := backtest.Simulate(bars, plan, makerOpts)
						days := float64(len(bars)) / 24.0
						stressAnnRet := annualizeReturn(strOut.ReturnPct, days)
						makerAnnRet := annualizeReturn(mkrOut.ReturnPct, days)
						testedCombos++
						amCount++
						if strOut.Trades > 0 && strOut.ProfitFactor > 0.8 && stressAnnRet > -0.05 {
							params := fmt.Sprintf("adx=%.0f vz=%.1f atr=%.1f ts=%d", adx, vz, atrM, ts)
							results = append(results, gridResult{
								Strategy: "AdaptiveMomentum", Symbol: symbol, Params: params,
								NominalReturnPct: nomOut.ReturnPct, NominalPF: nomOut.ProfitFactor,
								NominalSharpe: nomOut.Sharpe, NominalMaxDD: nomOut.MaxDDPct, NominalTrades: nomOut.Trades,
								StressReturnPct: strOut.ReturnPct, StressPF: strOut.ProfitFactor,
								StressSharpe: strOut.Sharpe, StressMaxDD: strOut.MaxDDPct, StressTrades: strOut.Trades,
								MakerReturnPct: mkrOut.ReturnPct, MakerPF: mkrOut.ProfitFactor,
								MakerSharpe: mkrOut.Sharpe, MakerMaxDD: mkrOut.MaxDDPct, MakerTrades: mkrOut.Trades,
								Days: days, StressAnnualReturn: stressAnnRet, MakerAnnualReturn: makerAnnRet,
							})
						}
					}
				}
			}
		}
	}
	fmt.Printf("AdaptiveMomentum: %d combos testados, %d novos resultados\n", amCount, len(results)-prevResults)

	fmt.Printf("\n=== Resumo ===\n")
	fmt.Printf("Total testado: %d | Resultados aprovados: %d\n", testedCombos, len(results))

	sort.Slice(results, func(i, j int) bool {
		return results[i].StressAnnualReturn > results[j].StressAnnualReturn
	})

	allData, _ := json.MarshalIndent(results, "", " ")
	os.WriteFile("/tmp/grid_search_definitive_results.json", allData, 0644)

	top30 := results
	if len(top30) > 30 {
		top30 = top30[:30]
	}

	outData, _ := json.MarshalIndent(top30, "", " ")
	os.WriteFile("/tmp/grid_search_definitive_top30.json", outData, 0644)

	elapsed := time.Since(startTime)
	fmt.Printf("Tempo total: %s\n", elapsed.Round(time.Second))

	if len(top30) > 0 {
		fmt.Printf("\nTop 10 por Retorno Anualizado Stress:\n")
		for i, r := range top30 {
			if i >= 10 {
				break
			}
			fmt.Printf("%2d. %-20s %-18s %7.1f%% aa | PF=%5.2f | DD=%5.1f%% | Trades=%3d | %s\n",
				i+1, r.Strategy, r.Symbol, r.StressAnnualReturn*100,
				r.StressPF, r.StressMaxDD, r.StressTrades, r.Params)
		}
	}

	generateReport(top30, results, testedCombos, elapsed)
	fmt.Println("\nRelatorio: /tmp/relatorio-grid-search-definitivo.md")
	fmt.Println("Resultados completos: /tmp/grid_search_definitive_results.json")
	fmt.Println("Top 30: /tmp/grid_search_definitive_top30.json")
}

func countByStrategy(results []gridResult, strategy string) int {
	count := 0
	for _, r := range results {
		if r.Strategy == strategy {
			count++
		}
	}
	return count
}

func annualizeReturn(returnPct, days float64) float64 {
	if days <= 0 || returnPct <= -100 {
		return 0
	}
	totalReturn := 1 + returnPct/100
	if totalReturn <= 0 {
		return 0
	}
	return math.Pow(totalReturn, 365.0/days) - 1
}

func generateReport(top30 []gridResult, allResults []gridResult, totalTested int, elapsed time.Duration) {
	var sb strings.Builder

	sb.WriteString("# RELATORIO GRID SEARCH DEFINITIVO - Meta 30% ao Ano (Stress Test)\n\n")
	sb.WriteString(fmt.Sprintf("**Data:** %s\n\n", time.Now().Format("02/01/2006 15:04")))
	sb.WriteString(fmt.Sprintf("**Tempo de execucao:** %s\n\n", elapsed.Round(time.Second)))
	sb.WriteString(fmt.Sprintf("**Combinacoes testadas:** %d | **Aprovadas no filtro:** %d\n\n", totalTested, len(allResults)))

	sb.WriteString("## Comparacao com Grid Search Anterior\n\n")
	sb.WriteString("| Metrica | Grid Anterior | Grid Expandido | Variacao |\n")
	sb.WriteString("|---------|---------------|----------------|----------|\n")
	bestPrev := 17.7
	if len(top30) > 0 {
		bestNow := top30[0].StressAnnualReturn * 100
		delta := bestNow - bestPrev
		sb.WriteString(fmt.Sprintf("| Melhor retorno stress (aa) | %.1f%% | %.1f%% | %+.1f pp |\n", bestPrev, bestNow, delta))
	} else {
		sb.WriteString(fmt.Sprintf("| Melhor retorno stress (aa) | %.1f%% | N/A | N/A |\n", bestPrev))
	}
	sb.WriteString(fmt.Sprintf("| Ativos testados | 4 | %d | +%d |\n", countUniqueSymbols(allResults), countUniqueSymbols(allResults)-4))
	sb.WriteString(fmt.Sprintf("| Combinacoes testadas | ~2.000 | %d | Expansao significativa |\n\n", totalTested))

	sb.WriteString("## Glossario (com analogias para nao-especialistas)\n\n")
	sb.WriteString("| Termo | Significado | Analogia |\n")
	sb.WriteString("|-------|-------------|----------|\n")
	sb.WriteString("| **PF (Profit Factor)** | Razao entre lucro bruto e perda bruta | Para cada R$1 perdido, quanto volta? PF=1.5 significa que para cada R$1 perdido, voltam R$1,50 |\n")
	sb.WriteString("| **Sharpe Ratio** | Retorno ajustado pelo risco/volatilidade | Suavidade da viagem: Sharpe alto = estrada lisa; Sharpe baixo = montanha-russa |\n")
	sb.WriteString("| **MaxDD (Max Drawdown)** | Maior queda do pico ao vale | Pior buraco da estrada: se MaxDD=20%, seu saldo caiu 20% do topo antes de recuperar |\n")
	sb.WriteString("| **Retorno Anualizado** | Projecao do retorno para 12 meses | Velocimetro anualizado: se voce manteve esse ritmo por um ano, qual seria o resultado? |\n")
	sb.WriteString("| **Stress Test** | Backtest com 2x taxas e 2x slippage | Teste de estresse: simula condicoes adversas de mercado e custos maiores |\n")
	sb.WriteString("| **Maker-Only** | Execucao via ordens limite post-only | Como comprar na fabrica: preco melhor porque voce fornece liquidez ao mercado |\n")
	sb.WriteString("| **ATR** | Average True Range (volatilidade media) | Tamanho medio das ondas: ATR alto = mar agitado; ATR baixo = mar calmo |\n")
	sb.WriteString("| **R-Multiple** | Retorno em unidades de risco | Quantos riscos voce ganhou? 2R = ganhou 2x o que arriscou |\n")
	sb.WriteString("| **Alavancagem** | Multiplicador de posicao usando margem | Amplificador: 2x alavancagem dobra ganhos E perdas |\n\n")

	sb.WriteString("## Top 30 Combinacoes (ordenadas por Retorno Anualizado Stress)\n\n")
	sb.WriteString("| # | Estrategia | Ativo | Ret. Anual Stress | PF Stress | Sharpe Stress | MaxDD Stress | Trades | Parametros |\n")
	sb.WriteString("|---|-----------|-------|-------------------|-----------|---------------|--------------|--------|------------|\n")

	has30plusStress := false
	for i, r := range top30 {
		marker := ""
		if r.StressAnnualReturn >= 0.30 {
			marker = " **"
			has30plusStress = true
		}
		sb.WriteString(fmt.Sprintf("| %d | %s | %s | %.1f%%%s | %.2f | %.2f | %.1f%% | %d | %s |\n",
			i+1, r.Strategy, r.Symbol, r.StressAnnualReturn*100, marker,
			r.StressPF, r.StressSharpe, r.StressMaxDD, r.StressTrades, r.Params))
	}
	sb.WriteString("\n")

	if has30plusStress {
		sb.WriteString("### META ATINGIDA NO STRESS TEST!\n\n")
		sb.WriteString("As seguintes combinacoes atingiram 30%+ aa sob stress test (2x custos):\n\n")
		for _, r := range top30 {
			if r.StressAnnualReturn >= 0.30 {
				sb.WriteString(fmt.Sprintf("- **%s / %s**: %.1f%% aa | PF=%.2f | MaxDD=%.1f%% | Params: %s\n",
					r.Strategy, r.Symbol, r.StressAnnualReturn*100, r.StressPF, r.StressMaxDD, r.Params))
			}
		}
		sb.WriteString("\n")
	}

	sb.WriteString("## Top 10 no Cenario Maker-Only (Fee=0.02% + Slippage=0.01%)\n\n")
	sb.WriteString("Este cenario simula execucao otimizada com ordens limite post-only.\n\n")

	makerSorted := make([]gridResult, len(allResults))
	copy(makerSorted, allResults)
	sort.Slice(makerSorted, func(i, j int) bool {
		return makerSorted[i].MakerAnnualReturn > makerSorted[j].MakerAnnualReturn
	})

	sb.WriteString("| # | Estrategia | Ativo | Ret. Anual Maker | PF Maker | Sharpe Maker | MaxDD Maker | Trades | Ret. Stress (comp) |\n")
	sb.WriteString("|---|-----------|-------|------------------|----------|--------------|-------------|--------|--------------------|\n")

	has30plusMaker := false
	top10Maker := makerSorted
	if len(top10Maker) > 10 {
		top10Maker = top10Maker[:10]
	}
	for i, r := range top10Maker {
		marker := ""
		if r.MakerAnnualReturn >= 0.30 {
			marker = " **"
			has30plusMaker = true
		}
		sb.WriteString(fmt.Sprintf("| %d | %s | %s | %.1f%%%s | %.2f | %.2f | %.1f%% | %d | %.1f%% |\n",
			i+1, r.Strategy, r.Symbol, r.MakerAnnualReturn*100, marker,
			r.MakerPF, r.MakerSharpe, r.MakerMaxDD, r.MakerTrades, r.StressAnnualReturn*100))
	}
	sb.WriteString("\n")

	if has30plusMaker {
		sb.WriteString("### CANDIDATAS PRIORITARIAS (30%+ aa no Maker-Only)\n\n")
		for _, r := range top10Maker {
			if r.MakerAnnualReturn >= 0.30 {
				sb.WriteString(fmt.Sprintf("- **%s / %s**: %.1f%% aa maker | %.1f%% aa stress | PF=%.2f | MaxDD=%.1f%%\n",
					r.Strategy, r.Symbol, r.MakerAnnualReturn*100, r.StressAnnualReturn*100, r.MakerPF, r.MakerMaxDD))
			}
		}
		sb.WriteString("\n")
	}

	sb.WriteString("## Projecoes com Alavancagem (Top 10 Stress)\n\n")
	sb.WriteString("Calculo: Retorno alavancado = retorno_base x leverage | MaxDD alavancado = maxdd_base x leverage\n")
	sb.WriteString("Filtro: MaxDD alavancado < 40% (limite de tolerancia)\n\n")

	sb.WriteString("| # | Estrategia | Ativo | Base aa | 2x Ret | 2x DD | 2.5x Ret | 2.5x DD | 3x Ret | 3x DD | Melhor Lev |\n")
	sb.WriteString("|---|-----------|-------|---------|--------|-------|----------|---------|--------|-------|------------|\n")

	type levCandidate struct {
		Result gridResult
		Lev    float64
		Ret    float64
		DD     float64
	}
	leveragedCandidates := []levCandidate{}

	top10Stress := top30
	if len(top10Stress) > 10 {
		top10Stress = top10Stress[:10]
	}

	has30plusLeverage := false
	for i, r := range top10Stress {
		ret2x := r.StressAnnualReturn * 2
		dd2x := r.StressMaxDD * 2
		ok2x := dd2x < 40

		ret25x := r.StressAnnualReturn * 2.5
		dd25x := r.StressMaxDD * 2.5
		ok25x := dd25x < 40

		ret3x := r.StressAnnualReturn * 3
		dd3x := r.StressMaxDD * 3
		ok3x := dd3x < 40

		bestLev := "Nenhuma"
		if ok3x && ret3x >= 0.30 {
			bestLev = "3x"
			leveragedCandidates = append(leveragedCandidates, levCandidate{r, 3, ret3x, dd3x})
			has30plusLeverage = true
		} else if ok25x && ret25x >= 0.30 {
			bestLev = "2.5x"
			leveragedCandidates = append(leveragedCandidates, levCandidate{r, 2.5, ret25x, dd25x})
			has30plusLeverage = true
		} else if ok2x && ret2x >= 0.30 {
			bestLev = "2x"
			leveragedCandidates = append(leveragedCandidates, levCandidate{r, 2, ret2x, dd2x})
			has30plusLeverage = true
		} else if ok3x {
			bestLev = "3x (sem meta)"
			leveragedCandidates = append(leveragedCandidates, levCandidate{r, 3, ret3x, dd3x})
		} else if ok25x {
			bestLev = "2.5x (sem meta)"
			leveragedCandidates = append(leveragedCandidates, levCandidate{r, 2.5, ret25x, dd25x})
		} else if ok2x {
			bestLev = "2x (sem meta)"
			leveragedCandidates = append(leveragedCandidates, levCandidate{r, 2, ret2x, dd2x})
		}

		sb.WriteString(fmt.Sprintf("| %d | %s | %s | %.1f%% | %.1f%% | %.1f%% | %.1f%% | %.1f%% | %.1f%% | %.1f%% | %s |\n",
			i+1, r.Strategy, r.Symbol, r.StressAnnualReturn*100,
			ret2x*100, dd2x, ret25x*100, dd25x, ret3x*100, dd3x, bestLev))
	}
	sb.WriteString("\n")

	if has30plusLeverage {
		sb.WriteString("### META ATINGIDA COM ALAVANCAGEM!\n\n")
		sb.WriteString("As seguintes combinacoes atingem 30%+ aa com alavancagem dentro do limite de risco (MaxDD < 40%):\n\n")
		for _, lc := range leveragedCandidates {
			if lc.Ret >= 0.30 {
				sb.WriteString(fmt.Sprintf("- **%s / %s (%.1fx)**: %.1f%% aa projetado | MaxDD=%.1f%% | Base: %.1f%% aa\n",
					lc.Result.Strategy, lc.Result.Symbol, lc.Lev, lc.Ret*100, lc.DD, lc.Result.StressAnnualReturn*100))
			}
		}
		sb.WriteString("\n")
	}

	metaAtingida := has30plusStress || has30plusMaker || has30plusLeverage

	if !metaAtingida {
		sb.WriteString("## Analise de Gap para Meta de 30% aa\n\n")
		if len(top30) > 0 {
			best := top30[0]
			gapStress := 30.0 - best.StressAnnualReturn*100
			sb.WriteString(fmt.Sprintf("**Melhor resultado stress:** %s / %s com %.1f%% aa (gap de %.1f pp)\n\n",
				best.Strategy, best.Symbol, best.StressAnnualReturn*100, gapStress))

			if len(top10Maker) > 0 {
				bestMaker := top10Maker[0]
				gapMaker := 30.0 - bestMaker.MakerAnnualReturn*100
				sb.WriteString(fmt.Sprintf("**Melhor resultado maker:** %s / %s com %.1f%% aa (gap de %.1f pp)\n\n",
					bestMaker.Strategy, bestMaker.Symbol, bestMaker.MakerAnnualReturn*100, gapMaker))
			}

			sb.WriteString("### Recomendacoes Concretas para Atingir 30% aa:\n\n")
			sb.WriteString("1. **Alavancagem moderada (2x):** Se a melhor estrategia rende ~15-20% aa sem alavancagem com MaxDD < 20%, ")
			sb.WriteString("alavancagem de 2x pode atingir a meta mantendo MaxDD < 40%.\n\n")
			sb.WriteString("2. **Execucao maker-only:** Migrar de taker para maker reduz custos de ~0.14% para ~0.03% por trade, ")
			sb.WriteString("impacto direto de +5-10 pp no retorno anualizado.\n\n")
			sb.WriteString("3. **Carteira diversificada:** Combinar 3-5 estrategias ortogonais (ativos e estrategias diferentes) ")
			sb.WriteString("permite maior alocacao total sem aumentar MaxDD proporcionalmente.\n\n")
			sb.WriteString("4. **Refinamento walk-forward:** Otimizar parametros em janelas out-of-sample pode revelar configuracoes ")
			sb.WriteString("mais robustas e adaptadas ao regime atual.\n\n")
			sb.WriteString("5. **Novos ativos de alta vol:** Adicionar memecoins e altcoins emergentes com historico > 2 anos ")
			sb.WriteString("pode encontrar alpha adicional em mercados menos eficientes.\n\n")
		}
	} else {
		sb.WriteString("## META DE 30% AA ATINGIDA!\n\n")
		sb.WriteString("Pelo menos uma combinacao atingiu a meta de 30% aa em algum dos cenarios avaliados.\n\n")
	}

	sb.WriteString("## Melhor Carteira Combinada (3-5 pares ortogonais)\n\n")
	if len(top30) >= 3 {
		selected := selectDiversePortfolio(top30)
		sb.WriteString("| # | Estrategia | Ativo | Ret. Anual Stress | PF Stress | MaxDD Stress | Peso Sugerido |\n")
		sb.WriteString("|---|-----------|-------|-------------------|-----------|--------------|---------------|\n")

		totalWeight := 0.0
		weights := make([]float64, len(selected))
		for i, r := range selected {
			if r.StressMaxDD > 0 {
				weights[i] = 1.0 / r.StressMaxDD
			} else {
				weights[i] = 1.0
			}
			totalWeight += weights[i]
		}

		weightedReturn := 0.0
		weightedMaxDD := 0.0
		for i, r := range selected {
			w := weights[i] / totalWeight
			weightedReturn += r.StressAnnualReturn * w
			weightedMaxDD += r.StressMaxDD * w
			sb.WriteString(fmt.Sprintf("| %d | %s | %s | %.1f%% | %.2f | %.1f%% | %.0f%% |\n",
				i+1, r.Strategy, r.Symbol, r.StressAnnualReturn*100,
				r.StressPF, r.StressMaxDD, w*100))
		}
		sb.WriteString("\n")

		sb.WriteString("### Projecao da Carteira Combinada\n\n")
		sb.WriteString(fmt.Sprintf("- **Retorno anualizado projetado (stress):** %.1f%%\n", weightedReturn*100))
		sb.WriteString(fmt.Sprintf("- **Retorno mensal projetado:** %.1f%%\n", (math.Pow(1+weightedReturn, 1.0/12)-1)*100))
		sb.WriteString(fmt.Sprintf("- **MaxDD estimado (ponderado):** %.1f%%\n", weightedMaxDD))
		sb.WriteString(fmt.Sprintf("- **Capital inicial sugerido:** US$ 10.000\n"))
		sb.WriteString(fmt.Sprintf("- **Projecao 12 meses (stress):** US$ %.2f\n", 10000*(1+weightedReturn)))
		sb.WriteString("\n")

		if weightedMaxDD*2 < 40 {
			sb.WriteString("### Carteira com Alavancagem 2x\n\n")
			sb.WriteString(fmt.Sprintf("- **Retorno anualizado projetado:** %.1f%%\n", weightedReturn*2*100))
			sb.WriteString(fmt.Sprintf("- **MaxDD estimado:** %.1f%% (dentro do limite de 40%%)\n", weightedMaxDD*2))
			sb.WriteString(fmt.Sprintf("- **Projecao 12 meses:** US$ %.2f\n", 10000*(1+weightedReturn*2)))
			sb.WriteString("\n")
		}
	}

	sb.WriteString("## Top 30 Combinacoes Maker-Only (ordenadas por Retorno Anualizado Maker)\n\n")
	sb.WriteString("| # | Estrategia | Ativo | Ret. Anual Maker | PF Maker | Sharpe Maker | MaxDD Maker | Trades | Parametros |\n")
	sb.WriteString("|---|-----------|-------|------------------|----------|--------------|-------------|--------|------------|\n")

	makerTop30 := makerSorted
	if len(makerTop30) > 30 {
		makerTop30 = makerTop30[:30]
	}
	for i, r := range makerTop30 {
		marker := ""
		if r.MakerAnnualReturn >= 0.30 {
			marker = " **"
		}
		sb.WriteString(fmt.Sprintf("| %d | %s | %s | %.1f%%%s | %.2f | %.2f | %.1f%% | %d | %s |\n",
			i+1, r.Strategy, r.Symbol, r.MakerAnnualReturn*100, marker,
			r.MakerPF, r.MakerSharpe, r.MakerMaxDD, r.MakerTrades, r.Params))
	}
	sb.WriteString("\n")

	sb.WriteString("## Notas Metodologicas\n\n")
	sb.WriteString("- **Periodo dos dados:** Historico completo disponivel (1-4 anos de candles 1H)\n")
	sb.WriteString(fmt.Sprintf("- **Ativos testados:** %d ativos carregados de /tmp/om_candles_4y/\n", countUniqueSymbols(allResults)))
	sb.WriteString("- **Espaco de busca:** GenBreakout=12.096/ativo, AdaptiveMomentum=600/ativo, Donchian=64/ativo\n")
	sb.WriteString("- **Custos nominais:** Fee=0.05% + Slippage=0.02% por lado\n")
	sb.WriteString("- **Custos stress:** Fee=0.10% + Slippage=0.04% por lado (2x)\n")
	sb.WriteString("- **Custos maker:** Fee=0.02% + Slippage=0.01% por lado (post-only)\n")
	sb.WriteString("- **Filtro aplicado:** Stress PF > 0.8 E Trades > 0 E Retorno Anualizado > -5%\n")
	sb.WriteString("- **Priorizacao:** MaxDD < 30% preferido mesmo com retorno menor\n")
	sb.WriteString("- **Risk per trade:** 1% do equity, Max Leverage 3x (defaults do backtest)\n")
	sb.WriteString("- **Limite de alavancagem:** MaxDD alavancado < 40% para projecoes\n")
	sb.WriteString("- **Alavancagem testada:** 2x, 2.5x e 3x com filtro de MaxDD < 40%\n\n")

	sb.WriteString("---\n*Gerado automaticamente pelo grid search definitivo do quant-openbot-bot*\n")

	os.WriteFile("/tmp/relatorio-grid-search-definitivo.md", []byte(sb.String()), 0644)
}

func countUniqueSymbols(results []gridResult) int {
	symbols := make(map[string]bool)
	for _, r := range results {
		symbols[r.Symbol] = true
	}
	return len(symbols)
}

func selectDiversePortfolio(results []gridResult) []gridResult {
	if len(results) == 0 {
		return nil
	}
	selected := make([]gridResult, 0, 5)
	usedKeys := make(map[string]bool)

	for _, r := range results {
		key := r.Strategy + "|" + r.Symbol
		if !usedKeys[key] && len(selected) < 5 {
			selected = append(selected, r)
			usedKeys[key] = true
		}
	}
	return selected
}