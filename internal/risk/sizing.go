package risk

import (
	"github.com/shopspring/decimal"
)

var (
	zero         = decimal.Zero
	one          = decimal.NewFromInt(1)
	twoPointFive = decimal.RequireFromString("2.5")
	maxKelly     = decimal.RequireFromString("0.25")
)

// KellyFraction calculates fractional Kelly sizing: f* = (p*(b+1) - 1) / b,
// clamped to [0, maxFraction]. By rule, maxFraction <= 0.25.
func KellyFraction(winRate, payoffRatio, maxFraction float64) float64 {
	dWin := dec(winRate)
	dPayoff := dec(payoffRatio)
	dMax := dec(maxFraction)

	if dWin.LessThanOrEqual(zero) || dWin.GreaterThanOrEqual(one) || dPayoff.LessThanOrEqual(zero) {
		return 0.0
	}
	if dMax.LessThanOrEqual(zero) || dMax.GreaterThan(maxKelly) {
		dMax = maxKelly
	}
	// f = (winRate * (payoffRatio + 1) - 1) / payoffRatio
	numerator := dWin.Mul(dPayoff.Add(one)).Sub(one)
	f := numerator.Div(dPayoff)
	if f.LessThanOrEqual(zero) {
		return 0.0
	}
	if f.GreaterThan(dMax) {
		return number(dMax)
	}
	return number(f)
}

// VolatilityTargetSize computes position size inversely proportional to ATR.
func VolatilityTargetSize(equity, targetVolPct, currentATRPct float64) float64 {
	dEquity := dec(equity)
	dTarget := dec(targetVolPct)
	dATR := dec(currentATRPct)

	if dEquity.LessThanOrEqual(zero) || dTarget.LessThanOrEqual(zero) || dATR.LessThanOrEqual(zero) {
		return 0.0
	}
	scalar := dTarget.Div(dATR)
	return number(dEquity.Mul(scalar))
}

// DrawdownThrottling reduces allowed risk proportionally to accumulated daily drawdown.
// As daily drawdown approaches maxDailyDD, the throttle factor scales down from 1.0 to 0.0.
func DrawdownThrottling(currentDDPct, maxDailyDDPct float64) float64 {
	dCurrent := dec(currentDDPct)
	dMax := dec(maxDailyDDPct)

	if dMax.LessThanOrEqual(zero) || dCurrent.LessThan(zero) {
		return 0.0
	}
	if dCurrent.GreaterThanOrEqual(dMax) {
		return 0.0
	}
	return number(dMax.Sub(dCurrent).Div(dMax))
}

// CostAwareGate validates if the expected return of an operation is at least
// 2.5x total estimated friction (fees, spread, slippage, and funding).
func CostAwareGate(expectedReturnPct, totalFrictionPct float64) bool {
	dReturn := dec(expectedReturnPct)
	dFriction := dec(totalFrictionPct)

	if dReturn.LessThanOrEqual(zero) || dFriction.LessThanOrEqual(zero) {
		return false
	}
	return dReturn.GreaterThanOrEqual(twoPointFive.Mul(dFriction))
}