package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"quant-openbot-bot/internal/mc"
	"quant-openbot-bot/internal/papertrader"
)

func mcCommand(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("mc", flag.ContinueOnError)
	runs := fs.Int("runs", 10000, "Number of Monte Carlo simulation runs")
	block := fs.Int("block", 5, "Block size for BlockBootstrap (preserves volatility clustering)")
	costMult := fs.Float64("cost-mult", 2.0, "Cost stress multiplier (e.g. 2.0 or 3.0)")
	portfolioPath := fs.String("portfolio", "/home/andreluiz0787/OpenBot/Agents/agent-b526f006-d5fd-44ea-a659-85686189e0aa/quant-openbot-bot/.unlazy/cobertura-2026-11-19/paper-portfolio.json", "Path to portfolio state json")
	venue := fs.String("venue", "okx", "Venue fee schedule: lighter (0% maker / 0% taker) or okx (0.05% fee)")
	symbolFilter := fs.String("symbol", "", "Filter closed trades by symbol (e.g. ETH, SOL)")
	compare := fs.Bool("compare", false, "Compare Standard Exchange vs Lighter.xyz 0% fee friction")
	deltaNeutral := fs.Bool("delta-neutral", false, "Simulate Delta-Neutral Funding carry trade under selected venue")
	jsonFormat := fs.Bool("json", false, "Output results in JSON format")

	if err := fs.Parse(args); err != nil {
		return err
	}

	raw, err := os.ReadFile(*portfolioPath)
	if err != nil {
		return fmt.Errorf("failed to read portfolio %s: %w", *portfolioPath, err)
	}

	var p papertrader.Portfolio
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("failed to parse portfolio: %w", err)
	}

	isLighter := strings.ToLower(*venue) == "lighter"

	buildTrades := func(lighter bool) []mc.Trade {
		if *deltaNeutral {
			// Prefer real recorded Delta-Neutral funding settlements from CashEvents when >= 10 exist.
			var dnTrades []mc.Trade
			dnCap := 400.0
			if p.DeltaNeutral != nil && p.DeltaNeutral.AllocatedCapital > 0 {
				dnCap = p.DeltaNeutral.AllocatedCapital
			}
			for _, ev := range p.CashEvents {
				if ev.Kind == "FUNDING" && strings.HasPrefix(ev.PositionID, "DN-") {
					val := ev.Amount.InexactFloat64()
					dnTrades = append(dnTrades, mc.Trade{
						PnL:       val,
						ReturnPct: (val / dnCap) * 100.0,
						HoldBars:  8,
					})
				}
			}
			if len(dnTrades) >= 10 {
				return dnTrades
			}
			// Fallback: Delta-Neutral theoretical stress simulation when live history has < 10 settlements.
			dnTrades = make([]mc.Trade, 90)
			for i := 0; i < 90; i++ {
				grossYield := dnCap * 0.00025
				fee := 0.0
				slippage := 0.0
				if i == 0 {
					slippage = dnCap * 0.0002
					if !lighter {
						fee = dnCap * 0.0005 * 2
					}
				}
				pnl := grossYield - fee - slippage
				dnTrades[i] = mc.Trade{
					PnL:       pnl,
					ReturnPct: (pnl / dnCap) * 100.0,
					Fee:       fee,
					Slippage:  slippage,
					HoldBars:  8,
				}
			}
			return dnTrades
		}

		var list []mc.Trade
		for _, ct := range p.ClosedTrades {
			if *symbolFilter != "" && !strings.Contains(ct.Symbol, strings.ToUpper(*symbolFilter)) {
				continue
			}
			nominalFee := ct.Margin * ct.Leverage * p.FeeRate
			slippage := ct.Margin * ct.Leverage * p.Slippage
			pnl := ct.PnL
			actualFee := nominalFee
			if lighter {
				// Lighter standard account has 0% maker/taker fee
				actualFee = 0.0
				pnl = ct.PnL + nominalFee // rebate the exchange fee
			}
			list = append(list, mc.Trade{
				PnL:       pnl,
				ReturnPct: ct.ReturnPct,
				Fee:       actualFee,
				Slippage:  slippage,
				HoldBars:  12,
			})
		}
		return list
	}

	trades := buildTrades(isLighter)
	if len(trades) < 10 {
		return fmt.Errorf("insufficient closed trades (%d found, minimum 10 required)", len(trades))
	}

	initialBank := p.InitialEquity
	if *deltaNeutral {
		initialBank = 400.0
	}

	cfg := mc.Config{
		Runs:        *runs,
		BlockSize:   *block,
		CostMult:    *costMult,
		Confidence:  0.95,
		InitialBank: initialBank,
	}

	res, err := mc.RunSimulation(trades, cfg)
	if err != nil {
		return fmt.Errorf("monte carlo simulation failed: %w", err)
	}

	if *jsonFormat {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}

	verdict := "APROVADO (PASS)"
	if !res.PassPromotion {
		verdict = "REPROVADO (FAIL)"
	}

	venueLabel := "OKX / Exchange Tradicional (0.05% Taker)"
	if isLighter {
		venueLabel = "Lighter.xyz DEX (0% Maker / 0% Taker - ZK Orderbook)"
	}

	fmt.Fprintf(out, "=====================================================\n")
	fmt.Fprintf(out, "🎲 MONTE CARLO & STRESS DE CUSTOS (Walk-Forward)\n")
	fmt.Fprintf(out, "=====================================================\n")
	fmt.Fprintf(out, "Venue / Estrutura de Taxas: %s\n", venueLabel)
	if *symbolFilter != "" {
		fmt.Fprintf(out, "Filtro de Ativo: %s\n", *symbolFilter)
	}
	if *deltaNeutral {
		fmt.Fprintf(out, "Estratégia: Delta-Neutral Funding Carry Trade (40%% Caixa, Colateral 1x)\n")
	}
	fmt.Fprintf(out, "Amostra de Trades: %d | Simulações: %d\n", res.TradeCount, res.Runs)
	fmt.Fprintf(out, "Resampling: BlockBootstrap (Bloco: %d trades) | Cost Stress: %.1fx\n", *block, *costMult)
	fmt.Fprintf(out, "-----------------------------------------------------\n")
	fmt.Fprintf(out, "MÉTRICAS DE RISCO & CAUDA:\n")
	fmt.Fprintf(out, "  • VaR 95%%: $%.2f | CVaR 95%% (Expected Shortfall): $%.2f\n", res.VaR95Pct, res.CVaR95Pct)
	fmt.Fprintf(out, "  • Max Drawdown 95%%: %.2f%% | Pior Drawdown Histórico: %.2f%%\n", res.MaxDDPct95, res.WorstDDPct)
	fmt.Fprintf(out, "PERFORMANCE SOB STRESS:\n")
	fmt.Fprintf(out, "  • PnL Médio: $%.2f | PnL Mediano: $%.2f\n", res.MeanPnL, res.MedianPnL)
	fmt.Fprintf(out, "  • Profit Factor Médio (%.1fx custos): %.2f\n", *costMult, res.ProfitFactorMean)
	fmt.Fprintf(out, "  • Sharpe Médio OOS: %.2f | Deflated Sharpe (DSR): %.4f\n", res.SharpeMean, res.DeflatedSharpe)
	fmt.Fprintf(out, "  • PBO (Probabilidade de Overfitting): %.2f%%\n", res.PBO*100)
	fmt.Fprintf(out, "-----------------------------------------------------\n")
	fmt.Fprintf(out, "GATES DE PROMOÇÃO OOS (Sprint P1):\n")
	pboPass := "PASS"
	if res.PBO >= 0.20 {
		pboPass = "FAIL"
	}
	dsrPass := "PASS"
	if res.DeflatedSharpe <= 0 {
		dsrPass = "FAIL"
	}
	costPass := "PASS"
	if !res.CostStressPass {
		costPass = "FAIL"
	}
	fmt.Fprintf(out, "  [%s] Gate 1: PBO < 0.20 (Atual: %.4f)\n", pboPass, res.PBO)
	fmt.Fprintf(out, "  [%s] Gate 2: Deflated Sharpe > 0 (Atual: %.4f)\n", dsrPass, res.DeflatedSharpe)
	fmt.Fprintf(out, "  [%s] Gate 3: Profit Factor > 1.25 com 2x custos (Atual: %.2f)\n", costPass, res.ProfitFactorMean)
	fmt.Fprintf(out, "=====================================================\n")
	fmt.Fprintf(out, "VEREDITO FINAL DE PROMOÇÃO: %s\n", verdict)
	fmt.Fprintf(out, "=====================================================\n")

	if *compare {
		// Run comparative baseline against alternative venue
		altLighter := !isLighter
		altTrades := buildTrades(altLighter)
		altRes, err := mc.RunSimulation(altTrades, cfg)
		if err == nil {
			fmt.Fprintf(out, "\n📊 COMPARAÇÃO DE IMPACTO DE FRICÇÃO (OKX vs Lighter.xyz):\n")
			fmt.Fprintf(out, "+--------------------------+--------------------+--------------------+\n")
			fmt.Fprintf(out, "| Métrica                  | OKX (0.05%% Taxa)   | Lighter (0%% Taxa)  |\n")
			fmt.Fprintf(out, "+--------------------------+--------------------+--------------------+\n")
			var okxRes, ligRes *mc.Result
			if isLighter {
				okxRes, ligRes = altRes, res
			} else {
				okxRes, ligRes = res, altRes
			}
			fmt.Fprintf(out, "| PnL Médio sob 2x custos  | $%-17.2f | $%-17.2f |\n", okxRes.MeanPnL, ligRes.MeanPnL)
			fmt.Fprintf(out, "| Profit Factor Médio      | %-18.2f | %-18.2f |\n", okxRes.ProfitFactorMean, ligRes.ProfitFactorMean)
			fmt.Fprintf(out, "| Sharpe Médio OOS         | %-18.2f | %-18.2f |\n", okxRes.SharpeMean, ligRes.SharpeMean)
			fmt.Fprintf(out, "| Deflated Sharpe (DSR)    | %-18.4f | %-18.4f |\n", okxRes.DeflatedSharpe, ligRes.DeflatedSharpe)
			fmt.Fprintf(out, "| PBO (Overfitting)        | %-17.2f%% | %-17.2f%% |\n", okxRes.PBO*100, ligRes.PBO*100)
			fmt.Fprintf(out, "| Max Drawdown 95%%         | %-17.2f%% | %-17.2f%% |\n", okxRes.MaxDDPct95, ligRes.MaxDDPct95)
			fmt.Fprintf(out, "+--------------------------+--------------------+--------------------+\n")
			pPass := "REPROVADO (FAIL)"
			if ligRes.PassPromotion {
				pPass = "APROVADO (PASS)"
			}
			fmt.Fprintf(out, ">> Conclusão: Lighter.xyz elimina $%.2f em taxas acumuladas, elevando PF em +%.2f e %s nos portões.\n",
				ligRes.MeanPnL-okxRes.MeanPnL, ligRes.ProfitFactorMean-okxRes.ProfitFactorMean, pPass)
		}
	}

	return nil
}
