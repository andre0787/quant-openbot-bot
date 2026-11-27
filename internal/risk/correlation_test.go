package risk

import (
	"testing"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
)

func TestCorrelationGate_NoOpenPositions(t *testing.T) {
	// No open positions -> gate always passes regardless of limit.
	limit := decimal.NewFromInt(150) // $150
	if !CorrelationGate(nil, "BTC-USDT-SWAP", limit) {
		t.Fatal("gate should pass with no open positions")
	}
	if !CorrelationGate([]models.Position{}, "ETH-USDC", limit) {
		t.Fatal("gate should pass with empty position slice")
	}
}

func TestCorrelationGate_OneCorrelatedPositionBelowLimit(t *testing.T) {
	// One BTC position with $100 notional, limit $150 -> ETH is correlated (0.85) but under limit.
	positions := []models.Position{
		{Symbol: "BTC-USDT-SWAP", NotionalUSD: decimal.NewFromInt(100), Status: "OPEN"},
	}
	limit := decimal.NewFromInt(150)
	if !CorrelationGate(positions, "ETH-USDT-SWAP", limit) {
		t.Fatal("gate should pass when correlated exposure ($100) < limit ($150)")
	}
}

func TestCorrelationGate_MultipleCorrelatedExceedingLimit(t *testing.T) {
	// BTC $100 + SOL $80 = $180 correlated with ETH (all crypto L1, corr > 0.6). Limit $150 -> reject.
	positions := []models.Position{
		{Symbol: "BTC-USDT-SWAP", NotionalUSD: decimal.NewFromInt(100), Status: "OPEN"},
		{Symbol: "SOL-USDT-SWAP", NotionalUSD: decimal.NewFromInt(80), Status: "OPEN"},
	}
	limit := decimal.NewFromInt(150)
	if CorrelationGate(positions, "ETH-USDT-SWAP", limit) {
		t.Fatal("gate should reject when correlated exposure ($180) >= limit ($150)")
	}
}

func TestCorrelationGate_UncorrelatedPositionsDontCount(t *testing.T) {
	// XAU and AAPL have low correlation with BTC (< 0.6), so they don't count.
	positions := []models.Position{
		{Symbol: "XAU-USDT-SWAP", NotionalUSD: decimal.NewFromInt(500), Status: "OPEN"},
		{Symbol: "AAPL-USDT-SWAP", NotionalUSD: decimal.NewFromInt(300), Status: "OPEN"},
	}
	limit := decimal.NewFromInt(150)
	if !CorrelationGate(positions, "BTC-USDT-SWAP", limit) {
		t.Fatal("uncorrelated positions should not count toward correlated exposure limit")
	}
}

func TestCorrelationGate_ExactBoundary(t *testing.T) {
	// Correlated exposure exactly at limit -> reject (safety margin).
	positions := []models.Position{
		{Symbol: "BTC-USDT-SWAP", NotionalUSD: decimal.NewFromInt(150), Status: "OPEN"},
	}
	limit := decimal.NewFromInt(150)
	if CorrelationGate(positions, "ETH-USDT-SWAP", limit) {
		t.Fatal("gate should reject at exact boundary (exposure == limit)")
	}
}

func TestCorrelationGate_ClosedPositionsIgnored(t *testing.T) {
	// Closed positions should not count.
	positions := []models.Position{
		{Symbol: "BTC-USDT-SWAP", NotionalUSD: decimal.NewFromInt(500), Status: "CLOSED"},
	}
	limit := decimal.NewFromInt(150)
	if !CorrelationGate(positions, "ETH-USDT-SWAP", limit) {
		t.Fatal("closed positions should be ignored by correlation gate")
	}
}

func TestCorrelationGate_ZeroOrNegativeLimit(t *testing.T) {
	positions := []models.Position{}
	if CorrelationGate(positions, "BTC-USDT-SWAP", decimal.Zero) {
		t.Fatal("gate should reject with zero limit")
	}
	if CorrelationGate(positions, "BTC-USDT-SWAP", decimal.NewFromInt(-1)) {
		t.Fatal("gate should reject with negative limit")
	}
}

func TestLookupCorrelation_KnownPairs(t *testing.T) {
	tests := []struct {
		a, b     string
		minCorr  float64
		maxCorr  float64
	}{
		{"BTC-USDT-SWAP", "ETH-USDT-SWAP", 0.84, 0.86},   // specific override
		{"BTC-USDC", "SOL-USDC", 0.70, 0.80},              // intra-L1
		{"UNI-USDT-SWAP", "AAVE-USDT-SWAP", 0.70, 0.80},   // intra-DeFi
		{"DOGE-USDT-SWAP", "SHIB-USDT-SWAP", 0.75, 0.85},  // intra-meme
		{"AAPL-USDT-SWAP", "NVDA-USDT-SWAP", 0.45, 0.55},  // intra-stock
		{"BTC-USDT-SWAP", "XAU-USDT-SWAP", 0.15, 0.25},    // crypto-gold
		{"BTC-USDT-SWAP", "AAPL-USDT-SWAP", 0.25, 0.35},   // crypto-stock
		{"BTC-USDT-SWAP", "BTC-USDT-SWAP", 1.0, 1.0},       // same asset
	}
	for _, tc := range tests {
		c := LookupCorrelation(tc.a, tc.b)
		if c < tc.minCorr || c > tc.maxCorr {
			t.Errorf("LookupCorrelation(%s, %s) = %f, want [%f, %f]", tc.a, tc.b, c, tc.minCorr, tc.maxCorr)
		}
	}
}

func TestLookupCorrelation_UnknownPair(t *testing.T) {
	// Unknown symbols should return 0.0 (no assumed correlation).
	c := LookupCorrelation("UNKNOWN-A", "UNKNOWN-B")
	if c != 0.0 {
		t.Errorf("expected 0.0 for unknown pair, got %f", c)
	}
}