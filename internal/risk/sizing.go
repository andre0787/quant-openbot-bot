package risk

import (
	"math"
)

// KellyFraction calculates fractional Kelly sizing: f* = (p*(b+1) - 1) / b,
// clamped to [0, maxFraction]. By rule, maxFraction <= 0.25.
func KellyFraction(winRate, payoffRatio, maxFraction float64) float64 {
	if winRate <= 0 || winRate >= 1.0 || payoffRatio <= 0 {
		return 0.0
	}
	if maxFraction <= 0 || maxFraction > 0.25 {
		maxFraction = 0.25
	}
	f := (winRate*(payoffRatio+1.0) - 1.0) / payoffRatio
	if f <= 0 {
		return 0.0
	}
	return math.Min(f, maxFraction)
}

// VolatilityTargetSize computes position size inversely proportional to ATR.
func VolatilityTargetSize(equity, targetVolPct, currentATRPct float64) float64 {
	if equity <= 0 || targetVolPct <= 0 || currentATRPct <= 0 {
		return 0.0
	}
	scalar := targetVolPct / currentATRPct
	return equity * scalar
}

// DrawdownThrottling reduces allowed risk proportionally to accumulated daily drawdown.
// As daily drawdown approaches maxDailyDD, the throttle factor scales down from 1.0 to 0.0.
func DrawdownThrottling(currentDDPct, maxDailyDDPct float64) float64 {
	if maxDailyDDPct <= 0 || currentDDPct < 0 {
		return 0.0
	}
	if currentDDPct >= maxDailyDDPct {
		return 0.0
	}
	return (maxDailyDDPct - currentDDPct) / maxDailyDDPct
}

// CostAwareGate validates if the expected return of an operation is at least
// 2.5x total estimated friction (fees, spread, slippage, and funding).
func CostAwareGate(expectedReturnPct, totalFrictionPct float64) bool {
	if expectedReturnPct <= 0 || totalFrictionPct <= 0 {
		return false
	}
	return expectedReturnPct >= 2.5*totalFrictionPct
}
