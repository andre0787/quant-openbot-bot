package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMCCommand(t *testing.T) {
	tmpDir := t.TempDir()
	portfolioPath := filepath.Join(tmpDir, "portfolio.json")

	content := `{
		"initial_equity": 1000,
		"fee_rate": 0.0005,
		"slippage": 0.0002,
		"closed_trades": [
			{"pnl": 5.0, "return_pct": 5.0, "margin": 10, "leverage": 2},
			{"pnl": -2.0, "return_pct": -2.0, "margin": 10, "leverage": 2},
			{"pnl": 8.0, "return_pct": 8.0, "margin": 10, "leverage": 2},
			{"pnl": -1.5, "return_pct": -1.5, "margin": 10, "leverage": 2},
			{"pnl": 12.0, "return_pct": 12.0, "margin": 10, "leverage": 2},
			{"pnl": -3.0, "return_pct": -3.0, "margin": 10, "leverage": 2},
			{"pnl": 6.0, "return_pct": 6.0, "margin": 10, "leverage": 2},
			{"pnl": 4.5, "return_pct": 4.5, "margin": 10, "leverage": 2},
			{"pnl": -1.0, "return_pct": -1.0, "margin": 10, "leverage": 2},
			{"pnl": 7.0, "return_pct": 7.0, "margin": 10, "leverage": 2},
			{"pnl": 9.0, "return_pct": 9.0, "margin": 10, "leverage": 2}
		]
	}`

	if err := os.WriteFile(portfolioPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write temp portfolio: %v", err)
	}

	var buf bytes.Buffer
	args := []string{"-portfolio", portfolioPath, "-runs", "100", "-block", "3", "-cost-mult", "2.0"}
	if err := mcCommand(context.Background(), args, &buf); err != nil {
		t.Fatalf("mcCommand failed: %v", err)
	}

	out := buf.String()
	if len(out) == 0 {
		t.Fatalf("expected non-empty output from mcCommand")
	}
}

func TestMCCommandLighterAndCompare(t *testing.T) {
	tmpDir := t.TempDir()
	portfolioPath := filepath.Join(tmpDir, "portfolio.json")

	content := `{
		"initial_equity": 1000,
		"fee_rate": 0.0005,
		"slippage": 0.0002,
		"closed_trades": [
			{"symbol": "ETH-USDT-SWAP", "pnl": 5.0, "return_pct": 5.0, "margin": 10, "leverage": 2},
			{"symbol": "ETH-USDT-SWAP", "pnl": -2.0, "return_pct": -2.0, "margin": 10, "leverage": 2},
			{"symbol": "SOL-USDT-SWAP", "pnl": 8.0, "return_pct": 8.0, "margin": 10, "leverage": 2},
			{"symbol": "SOL-USDT-SWAP", "pnl": -1.5, "return_pct": -1.5, "margin": 10, "leverage": 2},
			{"symbol": "BTC-USDT-SWAP", "pnl": 12.0, "return_pct": 12.0, "margin": 10, "leverage": 2},
			{"symbol": "BTC-USDT-SWAP", "pnl": -3.0, "return_pct": -3.0, "margin": 10, "leverage": 2},
			{"symbol": "ETH-USDT-SWAP", "pnl": 6.0, "return_pct": 6.0, "margin": 10, "leverage": 2},
			{"symbol": "SOL-USDT-SWAP", "pnl": 4.5, "return_pct": 4.5, "margin": 10, "leverage": 2},
			{"symbol": "ETH-USDT-SWAP", "pnl": -1.0, "return_pct": -1.0, "margin": 10, "leverage": 2},
			{"symbol": "SOL-USDT-SWAP", "pnl": 7.0, "return_pct": 7.0, "margin": 10, "leverage": 2},
			{"symbol": "ETH-USDT-SWAP", "pnl": 9.0, "return_pct": 9.0, "margin": 10, "leverage": 2}
		]
	}`

	if err := os.WriteFile(portfolioPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write temp portfolio: %v", err)
	}

	var buf bytes.Buffer
	args := []string{"-portfolio", portfolioPath, "-runs", "100", "-block", "3", "-cost-mult", "2.0", "-venue", "lighter", "-compare"}
	if err := mcCommand(context.Background(), args, &buf); err != nil {
		t.Fatalf("mcCommand failed: %v", err)
	}

	var dnBuf bytes.Buffer
	dnArgs := []string{"-portfolio", portfolioPath, "-runs", "100", "-block", "3", "-cost-mult", "2.0", "-venue", "lighter", "-delta-neutral"}
	if err := mcCommand(context.Background(), dnArgs, &dnBuf); err != nil {
		t.Fatalf("mcCommand delta-neutral failed: %v", err)
	}
}
