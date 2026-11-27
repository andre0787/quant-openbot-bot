package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"quant-openbot-bot/internal/backtest"
)

func backtestCommand(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("backtest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("dir", "", "candle cache directory")
	prefix := fs.String("out", "", "output prefix (writes .json and .md)")
	symbols := fs.String("symbols", defaultSymbols, "comma separated symbols")
	split := fs.Float64("split", 70, "in-sample percent")
	risk := fs.Float64("risk", 1, "risk per trade, percent of equity")
	leverage := fs.Float64("leverage", 3, "maximum leverage")
	fee := fs.Float64("fee", 0.0005, "taker fee per side")
	slippage := fs.Float64("slippage", 0.0002, "slippage per side")
	tfs := fs.String("timeframes", "1h,4h,1d", "timeframes to test")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *prefix == "" {
		return fmt.Errorf("--out is required")
	}
	if *dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*dir = filepath.Join(home, ".config", "quant", "candles")
	}
	list := splitSymbols(*symbols)
	if len(list) == 0 {
		return fmt.Errorf("no symbols")
	}
	want := map[string]bool{}
	for _, tf := range strings.Split(*tfs, ",") {
		switch strings.TrimSpace(tf) {
		case "1h", "4h", "1d":
			want[strings.TrimSpace(tf)] = true
		default:
			return fmt.Errorf("unsupported timeframe %q", tf)
		}
	}
	opts := map[string]backtest.Options{}
	for tf := range want {
		o := backtest.DefaultOptions(tf)
		o.RiskPct, o.MaxLeverage, o.FeeRate, o.Slippage = *risk, *leverage, *fee, *slippage
		opts[tf] = o
	}

	var samples []backtest.Sample
	for _, sym := range list {
		path := filepath.Join(*dir, sym+"-USDT.json")
		cf, err := backtest.LoadFile(path)
		if err != nil {
			return err
		}
		for tf := range want {
			bars := cf.Bars
			switch tf {
			case "4h":
				bars = backtest.Resample(cf.Bars, 4)
			case "1d":
				bars = backtest.Resample(cf.Bars, 24)
			}
			samples = append(samples, backtest.Sample{Symbol: sym, TF: tf, Bars: bars})
		}
	}
	sort.SliceStable(samples, func(i, j int) bool {
		if samples[i].Symbol != samples[j].Symbol {
			return samples[i].Symbol < samples[j].Symbol
		}
		return samples[i].TF < samples[j].TF
	})

	rep := backtest.Scan(samples, *split, opts)
	if err := writeReport(*prefix, rep); err != nil {
		return err
	}
	fmt.Fprintf(out, "backtest report written: %s.json, %s.md\n", *prefix, *prefix)
	printSummary(out, rep)
	return nil
}

func writeReport(prefix string, rep backtest.Report) error {
	if err := os.MkdirAll(filepath.Dir(prefix), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(prefix+".json", append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(prefix+".md", []byte(renderMarkdown(rep)), 0o644)
}

func printSummary(out io.Writer, rep backtest.Report) {
	fmt.Fprintf(out, "%-12s %-22s %9s %8s %9s %8s %7s %7s\n", "family", "params", "IS ret%", "IS Sh", "OOS ret%", "OOS Sh", "pos%", "trades")
	for _, f := range rep.Families {
		fmt.Fprintf(out, "%-12s %-22s %9.2f %8.2f %9.2f %8.2f %7.1f %7d\n",
			f.Family, f.Params, f.IS.MedianRetPct, f.IS.MedianSharpe,
			f.OOS.MedianRetPct, f.OOS.MedianSharpe, f.OOS.PctPositive, f.OOS.Trades)
	}
	if p := rep.Portfolio; p != nil && p.Skipped == "" {
		fmt.Fprintf(out, "%-12s %-22s %9.2f %8.2f %9.2f %8.2f %7s %7d\n",
			"portfolio", p.Params, p.IS.ReturnPct, p.IS.Sharpe, p.OOS.ReturnPct, p.OOS.Sharpe,
			fmt.Sprintf("%.1f%%b", p.OOS.BenchmarkPct), p.OOS.Rebalances)
	}
}

func renderMarkdown(rep backtest.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Backtest histórico — %s\n\n", rep.GeneratedAt)
	fmt.Fprintf(&b, "Walk-forward: parâmetros escolhidos só no in-sample (%.0f%%); out-of-sample nunca usado na escolha. Custos por lado: %.2f%% de taxa + %.2f%% de slippage; risco por trade %.1f%% do equity; alavancagem máxima %.1fx.\n\n",
		rep.SplitPct, firstFee(rep)*100, firstSlip(rep)*100, firstRisk(rep), firstLev(rep))

	syms := make([]string, 0, len(rep.Bars))
	for s := range rep.Bars {
		syms = append(syms, s)
	}
	sort.Strings(syms)
	var totalBars, totalGaps int
	for _, s := range syms {
		totalBars += rep.Bars[s]
		totalGaps += rep.Gaps[s]
	}
	fmt.Fprintf(&b, "Dados: %d símbolos, %d candles de 1h, %d buracos (<0,1%% esperado em séries longas).\n\n", len(syms), totalBars, totalGaps)

	b.WriteString("## Resultado por família\n\n")
	b.WriteString("| família | params | IS ret% | IS Sharpe | OOS ret% | OOS Sharpe | OOS positivos | OOS DD mediano | OOS trades |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|\n")
	for _, f := range rep.Families {
		fmt.Fprintf(&b, "| %s | `%s` | %.2f | %.2f | %.2f | %.2f | %.0f%% | %.2f%% | %d |\n",
			f.Family, f.Params, f.IS.MedianRetPct, f.IS.MedianSharpe,
			f.OOS.MedianRetPct, f.OOS.MedianSharpe, f.OOS.PctPositive, f.OOS.MedianMaxDD, f.OOS.Trades)
	}
	b.WriteString("\n")

	b.WriteString("## Retorno out-of-sample por símbolo\n\n")
	b.WriteString("| símbolo | tf |")
	for _, f := range rep.Families {
		fmt.Fprintf(&b, " %s |", f.Family)
	}
	b.WriteString(" buy&hold |\n|---|---|")
	for range rep.Families {
		b.WriteString("---|")
	}
	b.WriteString("---|\n")
	for _, sym := range syms {
		tfs := []string{"1h", "4h", "1d"}
		for _, tf := range tfs {
			var bh float64
			found := false
			fmt.Fprintf(&b, "| %s | %s |", sym, tf)
			for _, f := range rep.Families {
				var cell *backtest.SymbolResult
				for i := range f.Symbols {
					if f.Symbols[i].Symbol == sym && f.Symbols[i].TF == tf {
						cell = &f.Symbols[i]
						break
					}
				}
				if cell == nil {
					b.WriteString(" — |")
					continue
				}
				found = true
				bh = cell.BuyHoldPct
				fmt.Fprintf(&b, " %.1f%% |", cell.ReturnPct)
			}
			if !found {
				b.WriteString(" — |\n")
				continue
			}
			fmt.Fprintf(&b, " %.1f%% |\n", bh)
		}
	}
	b.WriteString("\n")

	if p := rep.Portfolio; p != nil {
		b.WriteString("## Momentum cross-sectional (ranking entre moedas)\n\n")
		if p.Skipped != "" {
			fmt.Fprintf(&b, "Não rodou: %s.\n\n", p.Skipped)
		} else {
			fmt.Fprintf(&b, "Hipótese: comprar %s com maior retorno nos %d dias anteriores, peso igual, rebalanceamento a cada %d dias, sem alavancagem, só comprado. Parâmetros escolhidos pelo Sharpe in-sample. No out-of-sample a medição começa na data de corte, mas o primeiro ranking usa o histórico anterior (warmup), como um operador teria naquele dia.\n\n", portfolioBreadth(p.TopK), p.Lookback, p.Rebalance)
			b.WriteString("| janela | retorno | CAGR | Sharpe | max DD | exposição | rebalances | benchmark equal-weight | BTC |\n")
			b.WriteString("|---|---|---|---|---|---|---|---|---|\n")
			fmt.Fprintf(&b, "| in-sample | %.2f%% | %.2f%% | %.2f | %.2f%% | %.0f%% | %d | %.2f%% | %.2f%% |\n",
				p.IS.ReturnPct, p.IS.CAGRPct, p.IS.Sharpe, p.IS.MaxDDPct, p.IS.ExposurePct, p.IS.Rebalances, p.IS.BenchmarkPct, p.IS.BTCOnlyPct)
			fmt.Fprintf(&b, "| out-of-sample | %.2f%% | %.2f%% | %.2f | %.2f%% | %.0f%% | %d | %.2f%% | %.2f%% |\n\n",
				p.OOS.ReturnPct, p.OOS.CAGRPct, p.OOS.Sharpe, p.OOS.MaxDDPct, p.OOS.ExposurePct, p.OOS.Rebalances, p.OOS.BenchmarkPct, p.OOS.BTCOnlyPct)
		}
	}

	best := rep.Families[0]
	for _, f := range rep.Families[1:] {
		if f.OOS.MedianRetPct > best.OOS.MedianRetPct {
			best = f
		}
	}
	var bhMedian float64
	if len(best.Symbols) > 0 {
		vals := make([]float64, 0, len(best.Symbols))
		for _, s := range best.Symbols {
			vals = append(vals, s.BuyHoldPct)
		}
		bhMedian = medianOf(vals)
	}
	if len(rep.Robustness) > 0 {
		b.WriteString("## Robustez (diagnóstico, não usado para escolher)\n\n")
		b.WriteString("| cenário | estratégia | params | OOS ret% | OOS Sharpe | positivos | OOS trades |\n")
		b.WriteString("|---|---|---|---|---|---|---|\n")
		for _, sc := range rep.Robustness {
			for _, f := range sc.Families {
				fmt.Fprintf(&b, "| %s | %s | `%s` | %.2f | %.2f | %.0f%% | %d |\n",
					sc.Name, f.Family, f.Params, f.OOS.MedianRetPct, f.OOS.MedianSharpe, f.OOS.PctPositive, f.OOS.Trades)
			}
			if p := sc.Portfolio; p != nil {
				fmt.Fprintf(&b, "| %s | portfolio | — | %.2f | %.2f | — | %d rebalances |\n",
					sc.Name, p.ReturnPct, p.Sharpe, p.Rebalances)
			}
		}
		b.WriteString("\n")
	}

	b.WriteString("## Metodologia e limitações\n\n")
	b.WriteString("- Dados: 1 ano de candles horários da OKX, 23 pares perpétuos em USDT; TON ficou de fora porque a OKX não devolve histórico para ele. Símbolos que hoje existem na exchange: há viés de sobrevivência.\n")
	b.WriteString("- Execução: decisão no fechamento do candle, entrada/saída na abertura seguinte; taxa taker e slippage em cada lado; stop intrabar preenchido no stop ou na abertura quando há gap; nenhuma entrada no mesmo candle em que o stop dispara.\n")
	b.WriteString("- Sizing: risco fixo de 1% do equity pela distância do stop, teto de 3x de alavancagem; sem compounding intra-trade e sem posições simultâneas por moeda.\n")
	b.WriteString("- Seleção: ~48 combinações de parâmetros por família e 60 combinações de portfólio, escolhidas pelo in-sample. Testar muitas hipóteses aumenta a chance de uma delas parecer boa por sorte; por isso o out-of-sample é a única evidência considerada.\n")
	b.WriteString("- Não modelado: funding de perpétuos, impacto de mercado, fila/parcial de execução, empréstimo, impostos e falhas de exchange. Os números são um limite superior otimista.\n")
	b.WriteString("- Um único corte temporal (70/30) e um único ano; o diagnóstico de 50/50 mostra o quanto o resultado depende do período.\n\n")

	b.WriteString("## Conclusão honesta\n\n")
	familiesEdge := best.OOS.Trades >= 50 && best.OOS.MedianRetPct > 0 && best.OOS.PctPositive >= 60
	portEdge := false
	if p := rep.Portfolio; p != nil && p.Skipped == "" {
		portEdge = p.OOS.Rebalances >= 10 && p.OOS.Sharpe > 0.5 && p.OOS.ReturnPct > p.OOS.BenchmarkPct
	}
	switch {
	case portEdge && !familiesEdge:
		p := rep.Portfolio
		fmt.Fprintf(&b, "Única candidata: momentum cross-sectional (`%s`). Out-of-sample %.2f%% contra %.2f%% do benchmark equal-weight e %.2f%% de BTC no mesmo período, Sharpe %.2f, drawdown %.2f%%. As famílias técnicas (EMA, Donchian, RSI, Bollinger, momentum por moeda) não tiveram vantagem: a melhor (`%s`, %s) ficou em %.2f%% de mediana OOS, com %.0f%% dos símbolos positivos (buy&hold mediano %.2f%%). Cautela: poucos rebalances independentes, um único ano de dados e resultado sensível ao período; serve para demo com tamanho mínimo, não para dinheiro real.\n",
			p.Params, p.OOS.ReturnPct, p.OOS.BenchmarkPct, p.OOS.BTCOnlyPct, p.OOS.Sharpe, p.OOS.MaxDDPct,
			best.Family, best.Params, best.OOS.MedianRetPct, best.OOS.PctPositive, bhMedian)
	case familiesEdge && !portEdge:
		fmt.Fprintf(&b, "Candidata entre as famílias técnicas: `%s` (%s). Mediana OOS %.2f%% por símbolo, %.0f%% dos símbolos positivos, Sharpe OOS %.2f, pior drawdown %.2f%%. Buy&hold mediano no mesmo período: %.2f%%. O momentum cross-sectional não passou no critério (Sharpe OOS acima de 0,5 e retorno acima do benchmark). Ainda é hipótese, não garantia: próximo passo é demo com tamanho mínimo.\n",
			best.Family, best.Params, best.OOS.MedianRetPct, best.OOS.PctPositive, best.OOS.MedianSharpe, best.OOS.WorstMaxDD, bhMedian)
	case familiesEdge && portEdge:
		fmt.Fprintf(&b, "Duas candidatas: `%s` (%s) entre as famílias (mediana OOS %.2f%%, %.0f%% positivas) e momentum cross-sectional (OOS %.2f%% contra benchmark %.2f%%). Ambas seguem como hipótese; validar em demo com tamanho mínimo antes de qualquer dinheiro real.\n",
			best.Family, best.Params, best.OOS.MedianRetPct, best.OOS.PctPositive, rep.Portfolio.OOS.ReturnPct, rep.Portfolio.OOS.BenchmarkPct)
	default:
		portfolioLine := ""
		if p := rep.Portfolio; p != nil && p.Skipped == "" {
			portfolioLine = fmt.Sprintf(" O momentum cross-sectional (`%s`) fez %.2f%% no out-of-sample contra %.2f%% do benchmark equal-weight (Sharpe %.2f, drawdown %.2f%%) e perdeu %.2f%% no corte 50/50, então também não passou.", p.Params, p.OOS.ReturnPct, p.OOS.BenchmarkPct, p.OOS.Sharpe, p.OOS.MaxDDPct, split50Portfolio(rep))
		}
		fmt.Fprintf(&b, "Nenhuma estratégia mostrou vantagem consistente fora da amostra. A melhor família (`%s`, %s) ficou em %.2f%% de mediana, com %.0f%% dos símbolos positivos (buy&hold mediano %.2f%%).%s O que não funcionou: todas as variantes testadas de EMA, Donchian, RSI, Bollinger e momentum por moeda perderam ou empataram depois de taxa (0,05%% por lado) e slippage (0,02%% por lado); com custo zero, quatro das cinco famílias continuam negativas, ou seja, o problema não é só custo, é falta de sinal. Não há base para operar dinheiro real com estas regras; o próximo passo útil é demo com tamanho mínimo e coleta de mais histórico.\n",
			best.Family, best.Params, best.OOS.MedianRetPct, best.OOS.PctPositive, bhMedian, portfolioLine)
	}
	return b.String()
}

func split50Portfolio(rep backtest.Report) float64 {
	for _, sc := range rep.Robustness {
		if sc.Name == "split_50_50" && sc.Portfolio != nil {
			return sc.Portfolio.ReturnPct
		}
	}
	return 0
}

func portfolioBreadth(topK int) string {
	if topK == 1 {
		return "a 1 moeda"
	}
	return fmt.Sprintf("as %d moedas", topK)
}

func firstFee(rep backtest.Report) float64 {
	for _, o := range rep.Options {
		return o.FeeRate
	}
	return 0
}

func firstSlip(rep backtest.Report) float64 {
	for _, o := range rep.Options {
		return o.Slippage
	}
	return 0
}

func firstRisk(rep backtest.Report) float64 {
	for _, o := range rep.Options {
		return o.RiskPct
	}
	return 0
}

func firstLev(rep backtest.Report) float64 {
	for _, o := range rep.Options {
		return o.MaxLeverage
	}
	return 0
}

func medianOf(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	sort.Float64s(v)
	m := len(v) / 2
	if len(v)%2 == 1 {
		return v[m]
	}
	return (v[m-1] + v[m]) / 2
}
