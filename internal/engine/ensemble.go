package engine

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

// weightEpsilon is the tolerance for weight sum validation.
var weightEpsilon = decimal.RequireFromString("0.001")

// DefaultEnsembleWeights returns the default strategy weight mappings per DynamicRegimeType.
// Weights define how capital is distributed among strategies within each regime:
//   - DEFENSIVE_STORM: 70% conservative/Donchian, 20% grid/DCA, 10% breakout
//   - NEUTRAL_STANDARD: 40% trend-following, 30% mean-reversion/grid, 30% breakout
//   - EXPANSION_HIGH_CONVICTION: 60% trend-following/breakout, 25% momentum, 15% grid
func DefaultEnsembleWeights() map[risk.DynamicRegimeType][]models.StrategyWeight {
	return map[risk.DynamicRegimeType][]models.StrategyWeight{
		risk.RegimeDefensiveStorm: {
			{Name: "donchian_conservative", Weight: decimal.RequireFromString("0.70")},
			{Name: "grid_dca", Weight: decimal.RequireFromString("0.20")},
			{Name: "breakout", Weight: decimal.RequireFromString("0.10")},
		},
		risk.RegimeNeutralStandard: {
			{Name: "trend_following", Weight: decimal.RequireFromString("0.40")},
			{Name: "mean_reversion_grid", Weight: decimal.RequireFromString("0.30")},
			{Name: "breakout", Weight: decimal.RequireFromString("0.30")},
		},
		risk.RegimeExpansionHighConv: {
			{Name: "trend_breakout", Weight: decimal.RequireFromString("0.60")},
			{Name: "momentum", Weight: decimal.RequireFromString("0.25")},
			{Name: "grid", Weight: decimal.RequireFromString("0.15")},
		},
	}
}

// EnsembleAllocator distributes equity across strategies based on the detected regime.
type EnsembleAllocator struct {
	weights map[risk.DynamicRegimeType][]models.StrategyWeight
}

// NewEnsembleAllocator creates an allocator with the given weight mappings.
// If weights is nil, DefaultEnsembleWeights() is used.
func NewEnsembleAllocator(weights map[risk.DynamicRegimeType][]models.StrategyWeight) *EnsembleAllocator {
	if weights == nil {
		weights = DefaultEnsembleWeights()
	}
	return &EnsembleAllocator{weights: weights}
}

// Allocate computes the notional USD budget for each strategy given a regime and total equity.
// Returns allocations proportional to the regime's configured weights.
// Falls back to NEUTRAL_STANDARD weights if the regime is unknown.
func (a *EnsembleAllocator) Allocate(regime risk.DynamicRegimeType, equity decimal.Decimal) ([]models.StrategyAllocation, error) {
	if equity.LessThanOrEqual(decimal.Zero) {
		return nil, errors.New("equity must be positive")
	}

	strategyWeights, ok := a.weights[regime]
	if !ok {
		// Fail-safe: fall back to neutral regime for unknown regimes.
		strategyWeights, ok = a.weights[risk.RegimeNeutralStandard]
		if !ok {
			return nil, fmt.Errorf("no weights configured for regime %s or fallback", string(regime))
		}
	}

	if err := ValidateEnsembleWeights(strategyWeights); err != nil {
		return nil, fmt.Errorf("invalid weights for regime %s: %w", string(regime), err)
	}

	allocations := make([]models.StrategyAllocation, len(strategyWeights))
	for i, sw := range strategyWeights {
		notional := equity.Mul(sw.Weight)
		allocations[i] = models.StrategyAllocation{
			Name:        sw.Name,
			NotionalUSD: notional,
			Weight:      sw.Weight,
		}
	}
	return allocations, nil
}

// ValidateEnsembleWeights ensures weights sum to approximately 1.0 (within epsilon)
// and all individual weights are non-negative.
func ValidateEnsembleWeights(weights []models.StrategyWeight) error {
	if len(weights) == 0 {
		return errors.New("empty weight list")
	}

	sum := decimal.Zero
	one := decimal.NewFromInt(1)

	for _, w := range weights {
		if w.Weight.IsNegative() {
			return fmt.Errorf("negative weight for strategy %s: %s", w.Name, w.Weight.String())
		}
		if w.Name == "" {
			return errors.New("strategy name must not be empty")
		}
		sum = sum.Add(w.Weight)
	}

	diff := sum.Sub(one).Abs()
	if diff.GreaterThan(weightEpsilon) {
		return fmt.Errorf("weights sum to %s, expected ~1.0 (epsilon %s)", sum.String(), weightEpsilon.String())
	}

	return nil
}