package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/monitor"
	"quant-openbot-bot/internal/papertrader"
)

func papertradeCommand(ctx context.Context, args []string, out io.Writer) error {
	return papertradeCommandWithClock(ctx, args, out, monitor.UTCClock{})
}

func papertradeCommandWithClock(ctx context.Context, args []string, out io.Writer, clock monitor.Clock) (finalErr error) {
	if len(args) < 1 {
		return errors.New("use: quant-cli papertrade [sync|status|history|close|outbox|ack|adjust|migrate|reset]")
	}

	action := args[0]
	fs := flag.NewFlagSet("papertrade "+action, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	statePath := fs.String("state", papertrader.DefaultStatePath(), "caminho do arquivo de estado do portfolio")
	monitorURL := fs.String("monitor", "http://127.0.0.1:8080/api/v1/monitor", "endpoint do monitor OKX")
	retryPending := fs.Bool("retry-pending", false, "reentrega pendências com ID estável para consumidores com ACK")
	asJSON := fs.Bool("json", false, "retorna saída em JSON estruturado")
	includeDaily := fs.Bool("daily", false, "inclui relatório de fechamento diário")
	symbols := fs.String("symbols", "", "filtra sinais por símbolos (vírgula), ex.: ETH-USDT-SWAP")
	strategies := fs.String("strategy", "", "filtra sinais por nome de estratégia (vírgula), ex.: ETH Alavancado")
	mode := fs.String("mode", "", "modo de carteira: standard ou alpha-3book")
	onlyProfitable := fs.Bool("only-profitable", false, "encerra apenas posicoes com PnL positivo")
	sources := fs.String("sources", "", "livros de origem no formato nome=arquivo, separados por vírgula")
	independent := fs.Bool("disjoint-capital", false, "confirma que o capital dos livros é independente")
	amount := fs.String("amount", "", "valor decimal assinado da movimentação documentada")
	ack := fs.String("id", "", "identificador da notificação entregue")
	reason := fs.String("reason", "", "motivo do encerramento")

	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	if *retryPending && (action != "sync" || !*asJSON) {
		return errors.New("--retry-pending exige sync --json")
	}

	switch action {
	case "sync", "close", "reset", "ack", "migrate", "adjust":
		unlock, err := papertrader.LockPortfolio(ctx, *statePath)
		if err != nil {
			return fmt.Errorf("travando portfolio: %w", err)
		}
		defer func() { finalErr = errors.Join(finalErr, unlock()) }()
	}

	switch action {
	case "migrate":
		if !*independent {
			return errors.New("migração exige --disjoint-capital após conferir a origem dos saldos")
		}
		files := make(map[string]string)
		for _, item := range strings.Split(*sources, ",") {
			name, path, found := strings.Cut(item, "=")
			if !found || path == "" || files[name] != "" {
				return fmt.Errorf("origem de migração inválida: %q", item)
			}
			files[name] = path
		}
		merged, err := papertrader.MigrateIndependentFiles(*statePath, files, clock.Now())
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(struct {
			papertrader.Reconciliation
			RequiresReconciliation bool                                  `json:"requires_reconciliation"`
			Origins                map[string]papertrader.Reconciliation `json:"source_reconciliations"`
		}{merged.Reconcile(), merged.RequiresReconciliation, merged.MigratedBooks})
	case "adjust":
		now := clock.Now().UTC()
		p, err := papertrader.LoadPortfolioAt(*statePath, now)
		if err != nil {
			return err
		}
		value, err := decimal.NewFromString(*amount)
		if err != nil {
			return err
		}
		if err := p.ApplyAdjustment(*ack, *reason, value, now); err != nil {
			return err
		}
		return papertrader.SavePortfolioAt(*statePath, p, now)
	case "history":
		p, err := papertrader.LoadPortfolioAt(*statePath, clock.Now())
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(p.History())
	case "outbox":
		p, err := papertrader.LoadPortfolioAt(*statePath, clock.Now())
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(p.PendingNotifications())
	case "ack":
		now := clock.Now().UTC()
		p, err := papertrader.LoadPortfolioAt(*statePath, now)
		if err != nil {
			return err
		}
		if err := p.AckNotification(*ack); err != nil {
			return err
		}
		return papertrader.SavePortfolioAt(*statePath, p, now)
	case "status":
		p, err := papertrader.LoadPortfolioAt(*statePath, clock.Now())
		if err != nil {
			return fmt.Errorf("carregando portfolio: %w", err)
		}
		if *asJSON {
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			return enc.Encode(p)
		}
		fmt.Fprintln(out, papertrader.FormatDailyReport(p))
		fmt.Fprintf(out, "\nPosições ativas (%d/%d):\n", len(p.Positions), p.MaxParallel)
		if len(p.Positions) == 0 {
			fmt.Fprintln(out, "Nenhuma posição aberta no momento.")
		}
		for _, pos := range p.Positions {
			fmt.Fprintf(out, "• %s (%s) %s @ $%.4f | Stop: $%.4f | BE: $%.4f (BE ativado: %t) | TP: $%.4f | PnL: $%.2f (%.2f%%)\n",
				pos.Symbol, pos.Timeframe, pos.Side, pos.EntryPrice, pos.StopLoss, pos.BreakevenPrice, pos.BreakevenTriggered, pos.TakeProfit, pos.UnrealizedPnL, pos.UnrealizedPnLPct)
		}
		return nil

	case "reset":
		p := papertrader.NewPortfolioAt(clock.Now())
		if err := papertrader.SavePortfolioAt(*statePath, p, clock.Now()); err != nil {
			return fmt.Errorf("resetando portfolio: %w", err)
		}
		fmt.Fprintln(out, "Portfolio resetado com sucesso para US$ 1000.00 de patrimônio inicial.")
		return nil

	case "close":
		p, err := papertrader.LoadPortfolioAt(*statePath, clock.Now())
		if err != nil {
			return fmt.Errorf("carregando portfolio: %w", err)
		}

		snap, err := papertrader.FetchSnapshot(ctx, *monitorURL)
		if err != nil {
			return fmt.Errorf("obtendo snapshot do monitor: %w", err)
		}

		requested := splitSymbols(*symbols)
		var targetSymbols []string
		for key, position := range p.Positions {
			if len(requested) == 0 || slices.Contains(requested, position.Symbol) || slices.Contains(requested, strings.ToUpper(key)) {
				targetSymbols = append(targetSymbols, key)
			}
		}

		now := clock.Now().UTC()
		sort.Strings(targetSymbols)
		var receipts bytes.Buffer
		var closedTrades []papertrader.ClosedTrade
		var manualNotifications []papertrader.Notification
		for _, sym := range targetSymbols {
			pos, exists := p.Positions[sym]
			if !exists {
				continue
			}
			quote := snap.Quotes[pos.Symbol]
			if !quote.Valid(now) {
				return fmt.Errorf("cotação de proteção indisponível para %s", sym)
			}
			price := quote.Bid.InexactFloat64()
			if pos.Side == "SHORT" {
				price = quote.Ask.InexactFloat64()
			}
			if *onlyProfitable && p.EstimateExitPnL(pos, price) <= 0 {
				fmt.Fprintf(&receipts, "• %s (%s): PnL estimado não positivo.\n", sym, pos.Side)
				continue
			}

			closeReason := *reason
			if closeReason == "" {
				closeReason = "Encerramento Manual a Mercado"
			}
			ct, err := p.ClosePosition(sym, price, closeReason, now)
			if err != nil {
				return fmt.Errorf("fechando %s: %w", sym, err)
			}
			closedTrades = append(closedTrades, *ct)
			manualNotifications = append(manualNotifications, p.CloseNotification(*ct))
			fmt.Fprintf(&receipts, "✅ Fechada: %s (%s) @ $%.4f -> $%.4f | PnL: $%.2f (%.2f%%) | Motivo: %s\n",
				ct.Symbol, ct.Side, ct.EntryPrice, ct.ExitPrice, ct.PnL, ct.ReturnPct, ct.Reason)
		}

		p.QueueNotifications(manualNotifications)
		if err := papertrader.SavePortfolioAt(*statePath, p, clock.Now()); err != nil {
			return fmt.Errorf("salvando portfolio: %w", err)
		}

		fmt.Fprintf(&receipts, "\nResumo pós-fechamento:\n")
		fmt.Fprintf(&receipts, "• Total de posições encerradas: %d\n", len(closedTrades))
		fmt.Fprintf(&receipts, "• Saldo em caixa: $%.2f | Margem alocada: $%.2f | Patrimônio líquido: $%.2f\n",
			p.CashBalance, p.AllocatedMargin, p.CurrentEquity)
		fmt.Fprintf(&receipts, "• Posições restantes: %d/%d\n", len(p.Positions), p.MaxParallel)
		_, err = io.Copy(out, &receipts)
		return err

	case "sync":
		var p *papertrader.Portfolio
		var err error
		if strings.EqualFold(*mode, "alpha-3book") {
			if _, statErr := os.Stat(*statePath); os.IsNotExist(statErr) {
				p = papertrader.NewAlpha3BookPortfolioAt(clock.Now())
			} else {
				p, err = papertrader.LoadPortfolioAt(*statePath, clock.Now())
			}
		} else {
			p, err = papertrader.LoadPortfolioAt(*statePath, clock.Now())
		}
		if err != nil {
			return fmt.Errorf("carregando portfolio: %w", err)
		}

		snap, err := papertrader.FetchSnapshot(ctx, *monitorURL)
		if err != nil {
			return fmt.Errorf("obtendo snapshot do monitor: %w", err)
		}

		var notifs []papertrader.Notification
		if strings.EqualFold(*mode, "alpha-3book") || p.PortfolioMode == "alpha-3book" {
			notifs, err = papertrader.SyncAlpha3Book(ctx, snap, p, clock.Now().UTC())
		} else {
			notifs, err = papertrader.SyncPaper(ctx, snap, p, clock.Now().UTC(), splitSymbols(*symbols), splitSymbols(*strategies))
		}
		if err != nil {
			return fmt.Errorf("sincronizando operacoes: %w", err)
		}

		if *includeDaily {
			notifs = append(notifs, papertrader.Notification{
				Type:    papertrader.NotifyDaily,
				Message: papertrader.FormatDailyReport(p),
			})
		}

		notifs = p.QueueNotifications(notifs)
		if *retryPending {
			notifs = p.PendingNotifications()
		}
		if err := papertrader.SavePortfolioAt(*statePath, p, clock.Now()); err != nil {
			return fmt.Errorf("salvando portfolio: %w", err)
		}

		if *asJSON {
			res := struct {
				Notifications []papertrader.Notification `json:"notifications"`
				Portfolio     *papertrader.Portfolio     `json:"portfolio"`
			}{
				Notifications: notifs,
				Portfolio:     p,
			}
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			return enc.Encode(res)
		}

		if len(notifs) == 0 {
			fmt.Fprintln(out, "NO_NOTIFICATIONS")
			return nil
		}

		for i, n := range notifs {
			if i > 0 {
				fmt.Fprintln(out, "---")
			}
			fmt.Fprintln(out, n.Message)
		}
		return nil

	default:
		return fmt.Errorf("comando papertrade desconhecido: %s", action)
	}
}
