package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"quant-openbot-bot/internal/audit"
)

func auditCommand(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	engineURL := fs.String("engine-url", "http://127.0.0.1:8080", "Engine API URL")
	mainState := fs.String("main-state", "/home/andreluiz0787/OpenBot/Agents/agent-b526f006-d5fd-44ea-a659-85686189e0aa/quant-openbot-bot/.unlazy/cobertura-2026-11-19/paper-portfolio.json", "Main portfolio state file")
	ethState := fs.String("eth-state", "/home/andreluiz0787/OpenBot/Agents/agent-b526f006-d5fd-44ea-a659-85686189e0aa/quant-openbot-bot/.unlazy/cobertura-2026-11-19/paper-portfolio-eth.json", "ETH portfolio state file")
	htmlOut := fs.String("html-out", "/home/andreluiz0787/OpenBot/Shared/public_dashboard/auditoria_independente.html", "Path to write HTML report")
	jsonFormat := fs.Bool("json", false, "Output JSON instead of summary text")

	if err := fs.Parse(args); err != nil {
		return err
	}

	aud := audit.NewAuditor(*engineURL, *mainState, *ethState)
	rep, err := aud.RunFullAudit(ctx)
	if err != nil {
		return fmt.Errorf("falha ao executar auditoria: %w", err)
	}

	if *htmlOut != "" {
		htmlContent := audit.GenerateHTML(rep)
		if err := os.WriteFile(*htmlOut, []byte(htmlContent), 0644); err != nil {
			return fmt.Errorf("falha ao salvar dashboard html em %s: %w", *htmlOut, err)
		}
	}

	if *jsonFormat {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}

	fmt.Fprintf(out, "=== LAUDO PERICIAL: %s ===\n", rep.GlobalVerdict)
	fmt.Fprintf(out, "Auditor: %s\n", rep.AuditorAgent)
	fmt.Fprintf(out, "Função: %s\n", rep.AuditorRole)
	fmt.Fprintf(out, "Data/Hora UTC: %s\n", rep.AuditTimestamp.Format("2006-01-02 15:04:05 UTC"))
	fmt.Fprintf(out, "Daemon Engine: %s\n", rep.DaemonHealth)
	fmt.Fprintf(out, "Posições Auditadas: %d (Nocional Total: $%.2f | Margem: $%.2f)\n", rep.PortfolioAudited, rep.TotalOpenNotional, rep.TotalMarginLocked)
	fmt.Fprintf(out, "Síntese: %s\n", rep.Summary)
	if *htmlOut != "" {
		fmt.Fprintf(out, "Dashboard HTML atualizado em: %s\n", *htmlOut)
	}

	return nil
}
