package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"quant-openbot-bot/internal/papertrader"
)

func TestTerminalInteractiveAndBatch(t *testing.T) {
	tmpDir := t.TempDir()
	portfolioFile := filepath.Join(tmpDir, "portfolio.json")
	p := papertrader.NewPortfolio()
	if err := papertrader.SavePortfolio(portfolioFile, p); err != nil {
		t.Fatalf("failed to save temp portfolio: %v", err)
	}

	// 1. Test batch execution: help
	var outHelp bytes.Buffer
	err := terminalCommand(context.Background(), []string{"-exec", "help"}, nil, &outHelp)
	if err != nil {
		t.Fatalf("help command failed: %v", err)
	}
	if !strings.Contains(outHelp.String(), "Comandos disponíveis") {
		t.Fatalf("unexpected help output: %s", outHelp.String())
	}

	// 2. Test batch execution: risk
	var outRisk bytes.Buffer
	err = terminalCommand(context.Background(), []string{"-exec", "risk"}, nil, &outRisk)
	if err != nil {
		t.Fatalf("risk command failed: %v", err)
	}
	if !strings.Contains(outRisk.String(), "Hard Risk Guardian Invariants") {
		t.Fatalf("unexpected risk output: %s", outRisk.String())
	}

	// 3. Test batch execution: status
	var outStatus bytes.Buffer
	err = terminalCommand(context.Background(), []string{"-state", portfolioFile, "-exec", "status"}, nil, &outStatus)
	if err != nil {
		t.Fatalf("status command failed: %v", err)
	}
	if !strings.Contains(outStatus.String(), "Portfólio: Equity Total") {
		t.Fatalf("unexpected status output: %s", outStatus.String())
	}

	// 4. Test on-chain security evaluation
	good := EvaluateOnChainToken("SOL")
	if !good.Passed || good.HoneypotDetected {
		t.Fatalf("expected SOL to pass on-chain check: %+v", good)
	}

	badHoney := EvaluateOnChainToken("HONEY_TOKEN")
	if badHoney.Passed || !badHoney.HoneypotDetected {
		t.Fatalf("expected HONEY to be rejected: %+v", badHoney)
	}

	badLiq := EvaluateOnChainToken("LOWLIQ_COIN")
	if badLiq.Passed || badLiq.PoolLiquidityUSD >= 50000.0 {
		t.Fatalf("expected LOWLIQ to be rejected: %+v", badLiq)
	}

	// 5. Test Copy-trading feature & Hard Risk Guardian limits
	session := NewTerminalSession(portfolioFile)
	var outCopy bytes.Buffer
	err = session.handleCommand(context.Background(), "copytrade add 0xNevskyWallet AlphaTrader", &outCopy)
	if err != nil {
		t.Fatalf("copytrade add failed: %v", err)
	}
	if len(session.TrackedWallets) != 1 {
		t.Fatalf("expected 1 tracked wallet, got %d", len(session.TrackedWallets))
	}

	// Test eval copytrade within limits
	var outEval bytes.Buffer
	err = session.handleCommand(context.Background(), "copytrade eval 0xNevskyWallet BTC-USDT LONG 10.0", &outEval)
	if err != nil {
		t.Fatalf("copytrade eval valid failed: %v", err)
	}
	if !strings.Contains(outEval.String(), "Aprovado pelo Hard Risk Guardian") {
		t.Fatalf("unexpected eval output: %s", outEval.String())
	}

	// Test eval copytrade below min limit
	err = session.handleCommand(context.Background(), "copytrade eval 0xNevskyWallet BTC-USDT LONG 1.0", &outEval)
	if err == nil {
		t.Fatalf("expected copytrade below min to be rejected")
	}

	// 6. Test interactive loop input simulation
	input := strings.NewReader("help\nrisk\nonchain SOL\ncopytrade list\nexit\n")
	var outInteractive bytes.Buffer
	err = terminalCommand(context.Background(), []string{"-state", portfolioFile}, input, &outInteractive)
	if err != nil {
		t.Fatalf("interactive terminal session failed: %v", err)
	}
	if !strings.Contains(outInteractive.String(), "Sessão encerrada.") {
		t.Fatalf("expected session to end cleanly: %s", outInteractive.String())
	}
}
