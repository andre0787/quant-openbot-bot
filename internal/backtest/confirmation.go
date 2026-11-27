package backtest

// ConfirmBreakout requires the momentum composite to confirm a new breakout
// on the same candle. Exits follow the breakout channel. A later confirmation
// cannot retroactively open a position from an earlier candle.
func ConfirmBreakout(breakout, momentum SymbolSignals, threshold float64) SymbolSignals {
	result := breakout
	result.Target = make([]int, len(breakout.Target))
	for i := 1; i < len(result.Target); i++ {
		side := breakout.Target[i]
		if side == breakout.Target[i-1] {
			result.Target[i] = result.Target[i-1]
		} else if (side > 0 && momentum.Long[i] >= threshold) || (side < 0 && momentum.Short[i] >= threshold) {
			result.Target[i] = side
		}
	}
	return result
}
