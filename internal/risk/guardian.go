package risk

import (
	"math"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
)

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func reject(reason string) models.ProposalResult {
	return models.ProposalResult{RejectionReason: reason}
}
func Evaluate(cfg config.Config, state models.SystemState, metrics models.DailyMetrics, snap models.MarketSnapshot, prop models.AgentProposal) models.ProposalResult {
	if prop.ProposedAction == "CLOSE_ALL" {
		if prop.Symbol == "" || prop.Symbol != snap.Symbol {
			return reject("invalid close symbol")
		}
		return models.ProposalResult{Approved: true, ExecutedAction: "CLOSE_ALL"}
	}
	if state.KillSwitchActive || !state.TradingEnabled {
		return reject("trading disabled")
	}
	for _, v := range []float64{cfg.MaxLeverage, cfg.MaxRiskPct, cfg.MaxDailyDDPct, metrics.MaxDrawdownPct, snap.EquityUSDC, snap.Price, snap.Indicators.ATR14, prop.Leverage, prop.RiskPct, prop.SLATRMult, prop.TPATRMult} {
		if !finite(v) {
			return reject("non-finite value")
		}
	}
	if cfg.MaxLeverage <= 0 || cfg.MaxRiskPct <= 0 || cfg.MaxDailyDDPct <= 0 || metrics.MaxDrawdownPct < 0 {
		return reject("invalid limits or metrics")
	}
	if metrics.MaxDrawdownPct >= math.Min(cfg.MaxDailyDDPct, config.MaxDailyDrawdownPct) {
		return reject("daily drawdown limit reached")
	}
	prop.Leverage = ClampLeverage(cfg, prop.Leverage)
	if prop.Leverage <= 0 {
		return reject("leverage limit")
	}
	if prop.RiskPct <= 0 || prop.RiskPct > math.Min(cfg.MaxRiskPct, config.MaxRiskPct) {
		return reject("risk limit")
	}
	switch prop.ProposedAction {
	case "HOLD", "CLOSE_ALL":
		return models.ProposalResult{Approved: true, ExecutedAction: prop.ProposedAction}
	case "SET_GRID":
		if prop.Regime != "RANGE_GRID" || prop.GridSpreadBps < 10 || prop.GridSpreadBps > 1000 || prop.SLATRMult < 0.5 || prop.TPATRMult < prop.SLATRMult || prop.Symbol != snap.Symbol || snap.Price <= 0 || snap.Indicators.ATR14 <= 0 || snap.EquityUSDC <= 0 {
			return reject("invalid grid parameters")
		}
		return models.ProposalResult{Approved: true, ExecutedAction: "SET_GRID"}
	case "OPEN_LONG", "OPEN_SHORT":
		if prop.Regime == "HIGH_VOL_PAUSE" || state.Regime == "HIGH_VOL_PAUSE" {
			return reject("volatility pause")
		}
	default:
		return reject("unsupported action")
	}
	if prop.Symbol == "" || prop.Symbol != snap.Symbol || snap.EquityUSDC <= 0 || snap.Price <= 0 || snap.Indicators.ATR14 <= 0 {
		return reject("invalid market or equity")
	}
	if prop.SLATRMult < 0.5 || prop.TPATRMult < prop.SLATRMult {
		return reject("invalid stops")
	}
	d := snap.Indicators.ATR14 * prop.SLATRMult
	tp := snap.Indicators.ATR14 * prop.TPATRMult
	stop, target := snap.Price-d, snap.Price+tp
	if prop.ProposedAction == "OPEN_SHORT" {
		stop, target = snap.Price+d, snap.Price-tp
	}

	// Cost-Aware Gate: expected return must be at least 2.5x total estimated friction (0.14%)
	expectedReturn := tp / snap.Price
	if !CostAwareGate(expectedReturn, 0.0014) {
		return reject("cost aware: expected return < 2.5x friction")
	}

	// Volatility targeting & Drawdown Throttling
	maxDailyDD := math.Min(cfg.MaxDailyDDPct, config.MaxDailyDrawdownPct)
	throttle := DrawdownThrottling(metrics.MaxDrawdownPct, maxDailyDD)
	effectiveRiskPct := prop.RiskPct * throttle
	if effectiveRiskPct <= 0 {
		return reject("drawdown throttling blocked risk")
	}

	notional := math.Min(snap.EquityUSDC*effectiveRiskPct/100/(d/snap.Price), snap.EquityUSDC*prop.Leverage)
	if !finite(stop) || !finite(target) || !finite(notional) || stop <= 0 || target <= 0 || notional <= 0 {
		return reject("invalid calculated order")
	}
	return models.ProposalResult{Approved: true, ExecutedAction: prop.ProposedAction, PositionSizeUSD: notional, StopLossPrice: stop, TakeProfitPrice: target}
}

// ClampLeverage applies both the configured ceiling and the absolute ceiling.
func ClampLeverage(cfg config.Config, proposed float64) float64 {
	if !finite(proposed) {
		return proposed
	}
	return math.Min(proposed, math.Min(cfg.MaxLeverage, config.MaxLeverage))
}

// MaxMarginAllocationGate verifies that total allocated margin does not exceed maxMarginPct of equity.
func MaxMarginAllocationGate(currentAllocatedMargin, proposedMargin, equity, maxMarginPct float64) bool {
	if equity <= 0 || maxMarginPct <= 0 {
		return false
	}
	limitRatio := maxMarginPct
	if limitRatio > 1.0 {
		limitRatio = limitRatio / 100.0
	}
	return (currentAllocatedMargin + proposedMargin) <= (equity*limitRatio + 1e-6)
}

// ApprovedDCASymbols contains the 5 homologated crypto assets approved for Structured DCA.
var ApprovedDCASymbols = []string{
	"SOL-USDT-SWAP",
	"NEAR-USDT-SWAP",
	"BTC-USDT-SWAP",
	"ETH-USDT-SWAP",
	"SUI-USDT-SWAP",
}

// IsApprovedDCASymbol checks if a symbol is authorized for the Structured DCA strategy.
func IsApprovedDCASymbol(symbol string) bool {
	for _, s := range ApprovedDCASymbols {
		if s == symbol {
			return true
		}
	}
	return false
}

// DCAMarginGate enforces the strict 7.0% DCA margin budget ceiling and 3.5% per structure limit.
func DCAMarginGate(currentDCAMargin, proposedMargin, equity, maxDCAMarginPct, maxPerStructurePct float64) bool {
	if equity <= 0 || maxDCAMarginPct <= 0 || maxPerStructurePct <= 0 {
		return false
	}
	dcaLimitRatio := maxDCAMarginPct
	if dcaLimitRatio > 1.0 {
		dcaLimitRatio = dcaLimitRatio / 100.0
	}
	structLimitRatio := maxPerStructurePct
	if structLimitRatio > 1.0 {
		structLimitRatio = structLimitRatio / 100.0
	}

	// 1. Structure sizing limit (max 3.5% per trade structure)
	if proposedMargin > (equity*structLimitRatio + 1e-6) {
		return false
	}

	// 2. Aggregate DCA margin ceiling (max 7.0%)
	if (currentDCAMargin + proposedMargin) > (equity*dcaLimitRatio + 1e-6) {
		return false
	}

	return true
}
