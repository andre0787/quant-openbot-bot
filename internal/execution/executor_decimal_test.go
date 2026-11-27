package execution

import (
	"github.com/shopspring/decimal"
	"math"
	"testing"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/venues"
)

// TestUnrealizedDecimalPrecision validates PnL calculation precision with decimal arithmetic.
func TestUnrealizedDecimalPrecision(t *testing.T) {
	// LONG position: entry=100000.50, price=100150.75, size=2.5
	pos := models.Position{Side: "LONG", EntryPrice: decimal.RequireFromString("100000.50"), Size: decimal.RequireFromString("2.5")}
	pnl := unrealized(pos, 100150.75)
	expected := (100150.75 - 100000.50) * 2.5 // 375.625
	if math.Abs(pnl-expected) > 0.001 {
		t.Fatalf("LONG PnL precision: expected %f, got %f", expected, pnl)
	}

	// SHORT position: same values should negate
	posShort := models.Position{Side: "SHORT", EntryPrice: decimal.RequireFromString("100000.50"), Size: decimal.RequireFromString("2.5")}
	pnlShort := unrealized(posShort, 100150.75)
	if math.Abs(pnlShort+expected) > 0.001 {
		t.Fatalf("SHORT PnL precision: expected %f, got %f", -expected, pnlShort)
	}

	// Micro-precision test: very small price difference
	posMicro := models.Position{Side: "LONG", EntryPrice: decimal.RequireFromString("50000.000001"), Size: decimal.RequireFromString("1.0")}
	pnlMicro := unrealized(posMicro, 50000.000002)
	if pnlMicro <= 0 || pnlMicro > 0.00001 {
		t.Fatalf("micro PnL should be positive and tiny, got %f", pnlMicro)
	}

	// Large notional precision
	posLarge := models.Position{Side: "LONG", EntryPrice: decimal.RequireFromString("99999.99"), Size: decimal.NewFromInt(100)}
	pnlLarge := unrealized(posLarge, 100000.01)
	expectedLarge := (100000.01 - 99999.99) * 100.0 // 2.0
	if math.Abs(pnlLarge-expectedLarge) > 0.01 {
		t.Fatalf("large notional PnL: expected ~%f, got %f", expectedLarge, pnlLarge)
	}
}

// TestMatchesDecimalPrecision validates size matching tolerance with decimal comparison.
func TestMatchesDecimalPrecision(t *testing.T) {
	intent := models.ExecutionIntent{Proposal: models.AgentProposal{ProposedAction: "OPEN_LONG"}}

	// Exact match
	order := venues.Order{FilledSize: 1.0}
	pos := venues.Position{Side: "LONG", Size: 1.0}
	if !matches(pos, intent, order) {
		t.Fatal("exact size should match")
	}

	// Within 1% tolerance
	posTol := venues.Position{Side: "LONG", Size: 1.005}
	if !matches(posTol, intent, order) {
		t.Fatal("size within 1% tolerance should match")
	}

	// Beyond 1% tolerance
	posOver := venues.Position{Side: "LONG", Size: 1.02}
	if matches(posOver, intent, order) {
		t.Fatal("size beyond 1% tolerance should not match")
	}

	// Wrong side
	posWrong := venues.Position{Side: "SHORT", Size: 1.0}
	if matches(posWrong, intent, order) {
		t.Fatal("wrong side should not match")
	}

	// Zero fill size skips tolerance check
	orderZero := venues.Order{FilledSize: 0}
	if !matches(pos, intent, orderZero) {
		t.Fatal("zero fill should match any size")
	}
}

// TestFiniteEdgeCases validates finite() helper behavior.
func TestFiniteEdgeCases(t *testing.T) {
	if finite(math.NaN()) {
		t.Fatal("NaN should not be finite")
	}
	if finite(math.Inf(1)) {
		t.Fatal("+Inf should not be finite")
	}
	if finite(math.Inf(-1)) {
		t.Fatal("-Inf should not be finite")
	}
	if !finite(0) {
		t.Fatal("0 should be finite")
	}
	if !finite(1e-18) {
		t.Fatal("tiny value should be finite")
	}
	if !finite(1e308) {
		t.Fatal("large value should be finite")
	}
}