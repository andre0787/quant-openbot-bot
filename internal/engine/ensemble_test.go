package engine

import (
	"testing"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

func TestDefaultEnsembleWeights(t *testing.T) {
	weights := DefaultEnsembleWeights()

	if len(weights) != 3 {
		t.Fatalf("expected 3 regime mappings, got %d", len(weights))
	}

	for regime, ws := range weights {
		if err := ValidateEnsembleWeights(ws); err != nil {
			t.Errorf("regime %s: invalid default weights: %v", string(regime), err)
		}
	}
}

func TestValidateEnsembleWeights_Valid(t *testing.T) {
	weights := []models.StrategyWeight{
		{Name: "a", Weight: decimal.RequireFromString("0.5")},
		{Name: "b", Weight: decimal.RequireFromString("0.3")},
		{Name: "c", Weight: decimal.RequireFromString("0.2")},
	}
	if err := ValidateEnsembleWeights(weights); err != nil {
		t.Fatalf("valid weights rejected: %v", err)
	}
}

func TestValidateEnsembleWeights_SumNotOne(t *testing.T) {
	weights := []models.StrategyWeight{
		{Name: "a", Weight: decimal.RequireFromString("0.5")},
		{Name: "b", Weight: decimal.RequireFromString("0.3")},
	}
	if err := ValidateEnsembleWeights(weights); err == nil {
		t.Fatal("expected error for weights summing to 0.8")
	}
}

func TestValidateEnsembleWeights_NegativeWeight(t *testing.T) {
	weights := []models.StrategyWeight{
		{Name: "a", Weight: decimal.RequireFromString("-0.1")},
		{Name: "b", Weight: decimal.RequireFromString("1.1")},
	}
	if err := ValidateEnsembleWeights(weights); err == nil {
		t.Fatal("expected error for negative weight")
	}
}

func TestValidateEnsembleWeights_EmptyName(t *testing.T) {
	weights := []models.StrategyWeight{
		{Name: "", Weight: decimal.RequireFromString("1.0")},
	}
	if err := ValidateEnsembleWeights(weights); err == nil {
		t.Fatal("expected error for empty strategy name")
	}
}

func TestValidateEnsembleWeights_EmptyList(t *testing.T) {
	if err := ValidateEnsembleWeights(nil); err == nil {
		t.Fatal("expected error for empty weight list")
	}
}

func TestValidateEnsembleWeights_WithinEpsilon(t *testing.T) {
	// Sum = 0.9995, within epsilon of 0.001
	weights := []models.StrategyWeight{
		{Name: "a", Weight: decimal.RequireFromString("0.4995")},
		{Name: "b", Weight: decimal.RequireFromString("0.5")},
	}
	if err := ValidateEnsembleWeights(weights); err != nil {
		t.Fatalf("weights within epsilon should be valid: %v", err)
	}
}

func TestEnsembleAllocator_Allocate_DefensiveStorm(t *testing.T) {
	alloc := NewEnsembleAllocator(nil)
	equity := decimal.NewFromInt(10000)

	allocations, err := alloc.Allocate(risk.RegimeDefensiveStorm, equity)
	if err != nil {
		t.Fatalf("allocation failed: %v", err)
	}

	if len(allocations) != 3 {
		t.Fatalf("expected 3 allocations, got %d", len(allocations))
	}

	// Verify total equals equity.
	total := decimal.Zero
	for _, a := range allocations {
		total = total.Add(a.NotionalUSD)
	}
	if !total.Equal(equity) {
		t.Errorf("total allocation %s != equity %s", total.String(), equity.String())
	}

	// Verify defensive has highest weight for donchian_conservative.
	found := false
	for _, a := range allocations {
		if a.Name == "donchian_conservative" {
			found = true
			expected := equity.Mul(decimal.RequireFromString("0.70"))
			if !a.NotionalUSD.Equal(expected) {
				t.Errorf("donchian_conservative: expected %s, got %s", expected.String(), a.NotionalUSD.String())
			}
		}
	}
	if !found {
		t.Error("donchian_conservative not found in allocations")
	}
}

func TestEnsembleAllocator_Allocate_ZeroEquity(t *testing.T) {
	alloc := NewEnsembleAllocator(nil)

	_, err := alloc.Allocate(risk.RegimeNeutralStandard, decimal.Zero)
	if err == nil {
		t.Fatal("expected error for zero equity")
	}
}

func TestEnsembleAllocator_Allocate_NegativeEquity(t *testing.T) {
	alloc := NewEnsembleAllocator(nil)

	_, err := alloc.Allocate(risk.RegimeNeutralStandard, decimal.NewFromInt(-100))
	if err == nil {
		t.Fatal("expected error for negative equity")
	}
}

func TestEnsembleAllocator_Allocate_UnknownRegimeFallback(t *testing.T) {
	alloc := NewEnsembleAllocator(nil)
	equity := decimal.NewFromInt(5000)

	// Use an unknown regime type; should fall back to NEUTRAL_STANDARD.
	allocations, err := alloc.Allocate(risk.DynamicRegimeType("UNKNOWN_REGIME"), equity)
	if err != nil {
		t.Fatalf("unknown regime should fall back, not error: %v", err)
	}

	if len(allocations) != 3 {
		t.Fatalf("expected 3 fallback allocations, got %d", len(allocations))
	}

	// Verify it matches neutral standard weights.
	total := decimal.Zero
	for _, a := range allocations {
		total = total.Add(a.NotionalUSD)
	}
	if !total.Equal(equity) {
		t.Errorf("fallback total %s != equity %s", total.String(), equity.String())
	}
}

func TestEnsembleAllocator_CustomWeights(t *testing.T) {
	custom := map[risk.DynamicRegimeType][]models.StrategyWeight{
		risk.RegimeNeutralStandard: {
			{Name: "custom_a", Weight: decimal.RequireFromString("0.6")},
			{Name: "custom_b", Weight: decimal.RequireFromString("0.4")},
		},
	}
	alloc := NewEnsembleAllocator(custom)
	equity := decimal.NewFromInt(1000)

	allocations, err := alloc.Allocate(risk.RegimeNeutralStandard, equity)
	if err != nil {
		t.Fatalf("custom allocation failed: %v", err)
	}

	if len(allocations) != 2 {
		t.Fatalf("expected 2 custom allocations, got %d", len(allocations))
	}

	expectedA := decimal.NewFromInt(600)
	if !allocations[0].NotionalUSD.Equal(expectedA) {
		t.Errorf("custom_a: expected %s, got %s", expectedA.String(), allocations[0].NotionalUSD.String())
	}
}

func TestEnsembleAllocator_AllRegimes(t *testing.T) {
	alloc := NewEnsembleAllocator(nil)
	equity := decimal.NewFromInt(10000)

	regimes := []risk.DynamicRegimeType{
		risk.RegimeDefensiveStorm,
		risk.RegimeNeutralStandard,
		risk.RegimeExpansionHighConv,
	}

	for _, regime := range regimes {
		allocations, err := alloc.Allocate(regime, equity)
		if err != nil {
			t.Errorf("regime %s: allocation failed: %v", string(regime), err)
			continue
		}

		total := decimal.Zero
		for _, a := range allocations {
			total = total.Add(a.NotionalUSD)
		}
		if !total.Equal(equity) {
			t.Errorf("regime %s: total %s != equity %s", string(regime), total.String(), equity.String())
		}
	}
}