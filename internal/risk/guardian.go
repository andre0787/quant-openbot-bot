package risk

import (
	"context"
	"math"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"

	"github.com/shopspring/decimal"
)

var (
	dZero      = decimal.Zero
	dOne       = decimal.NewFromInt(1)
	dHundred   = decimal.NewFromInt(100)
	dEpsilon   = decimal.RequireFromString("0.000001")
	dHalf      = decimal.RequireFromString("0.5")
	dFriction  = decimal.RequireFromString("0.0014")
	dMinSpread = decimal.NewFromInt(10)
	dMaxSpread = decimal.NewFromInt(1000)
)

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func reject(reason string) models.ProposalResult {
	return models.ProposalResult{RejectionReason: reason}
}
// DefaultFrictionPct is the baseline total friction (fees + spread + slippage + funding)
// used when no venue-specific override is provided. 0.14% = 0.0014.
const DefaultFrictionPct = 0.0014

// VenueFriction maps venue names to their estimated total friction percentage.
// Values should be calibrated per venue based on maker/taker fees, typical spread,
// modeled slippage and expected funding for the holding period.
var VenueFriction = map[string]float64{
	"paper":           0.0014, // Binance Futures paper: 0.05% taker + ~0.02% spread + slippage
	"okx-demo":        0.0012, // OKX V5: 0.02% maker + ~0.01% spread + slippage
	"lighter-testnet": 0.0010, // Lighter: 0% maker + minimal spread (DEX)
}

// FrictionForVenue returns the total friction percentage for a given venue,
// falling back to DefaultFrictionPct if the venue is unknown.
func FrictionForVenue(venue string) float64 {
	if f, ok := VenueFriction[venue]; ok && f > 0 {
		return f
	}
	return DefaultFrictionPct
}

// Evaluate validates a proposal against the Hard Risk Guardian rules.
// The ctx parameter enables future cancellation during shutdown; it is
// currently reserved and not actively checked.
func Evaluate(ctx context.Context, cfg config.Config, state models.SystemState, metrics models.DailyMetrics, snap models.MarketSnapshot, prop models.AgentProposal) models.ProposalResult {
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

	// Decimal arithmetic for stop/target calculation
	dPrice := dec(snap.Price)
	dATR := dec(snap.Indicators.ATR14)
	dSLMult := dec(prop.SLATRMult)
	dTPMult := dec(prop.TPATRMult)

	d := dATR.Mul(dSLMult)
	tp := dATR.Mul(dTPMult)
	stop := dPrice.Sub(d)
	target := dPrice.Add(tp)
	if prop.ProposedAction == "OPEN_SHORT" {
		stop = dPrice.Add(d)
		target = dPrice.Sub(tp)
	}

	// Cost-Aware Gate: expected return must be at least 2.5x total estimated friction.
	// Friction is venue-specific; falls back to DefaultFrictionPct if venue is unknown.
	friction := FrictionForVenue(snap.Venue)
	dVenueFriction := dec(friction)
	expectedReturn := tp.Div(dPrice)
	if !CostAwareGate(number(expectedReturn), number(dVenueFriction)) {
		return reject("cost aware: expected return < 2.5x friction")
	}

	// Volatility targeting & Drawdown Throttling
	maxDailyDD := math.Min(cfg.MaxDailyDDPct, config.MaxDailyDrawdownPct)
	throttle := DrawdownThrottling(metrics.MaxDrawdownPct, maxDailyDD)
	effectiveRiskPct := prop.RiskPct * throttle
	if effectiveRiskPct <= 0 {
		return reject("drawdown throttling blocked risk")
	}

	// Decimal notional calculation: min(equity * effectiveRiskPct / 100 / (d/price), equity * leverage)
	dEquity := dec(snap.EquityUSDC)
	dEffRisk := dec(effectiveRiskPct)
	dLeverage := dec(prop.Leverage)

	riskNotional := dEquity.Mul(dEffRisk).Div(dHundred).Div(d.Div(dPrice))
	levNotional := dEquity.Mul(dLeverage)
	notional := riskNotional
	if levNotional.LessThan(riskNotional) {
		notional = levNotional
	}

	nStop := number(stop)
	nTarget := number(target)
	nNotional := number(notional)

	if !finite(nStop) || !finite(nTarget) || !finite(nNotional) || nStop <= 0 || nTarget <= 0 || nNotional <= 0 {
		return reject("invalid calculated order")
	}
	return models.ProposalResult{Approved: true, ExecutedAction: prop.ProposedAction, PositionSizeUSD: nNotional, StopLossPrice: nStop, TakeProfitPrice: nTarget}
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
	dEquity := dec(equity)
	dMaxPct := dec(maxMarginPct)

	if dEquity.LessThanOrEqual(dZero) || dMaxPct.LessThanOrEqual(dZero) {
		return false
	}
	limitRatio := dMaxPct
	if limitRatio.GreaterThan(dOne) {
		limitRatio = limitRatio.Div(dHundred)
	}
	total := dec(currentAllocatedMargin).Add(dec(proposedMargin))
	limit := dEquity.Mul(limitRatio).Add(dEpsilon)
	return total.LessThanOrEqual(limit)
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
	dEquity := dec(equity)
	dDCA := dec(maxDCAMarginPct)
	dStruct := dec(maxPerStructurePct)

	if dEquity.LessThanOrEqual(dZero) || dDCA.LessThanOrEqual(dZero) || dStruct.LessThanOrEqual(dZero) {
		return false
	}
	dcaLimitRatio := dDCA
	if dcaLimitRatio.GreaterThan(dOne) {
		dcaLimitRatio = dcaLimitRatio.Div(dHundred)
	}
	structLimitRatio := dStruct
	if structLimitRatio.GreaterThan(dOne) {
		structLimitRatio = structLimitRatio.Div(dHundred)
	}

	dProposed := dec(proposedMargin)
	dCurrent := dec(currentDCAMargin)

	// 1. Structure sizing limit (max 3.5% per trade structure)
	structLimit := dEquity.Mul(structLimitRatio).Add(dEpsilon)
	if dProposed.GreaterThan(structLimit) {
		return false
	}

	// 2. Aggregate DCA margin ceiling (max 7.0%)
	dcaLimit := dEquity.Mul(dcaLimitRatio).Add(dEpsilon)
	if dCurrent.Add(dProposed).GreaterThan(dcaLimit) {
		return false
	}

	return true
}