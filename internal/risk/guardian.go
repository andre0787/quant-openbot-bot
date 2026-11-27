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
	// Validate finite values from config (still float64) and decimal fields
	for _, v := range []float64{cfg.MaxLeverage, cfg.MaxRiskPct, cfg.MaxDailyDDPct, snap.Indicators.ATR14} {
		if !finite(v) {
			return reject("non-finite value")
		}
	}
	// Validate decimal fields are finite
	for _, d := range []decimal.Decimal{metrics.MaxDrawdownPct, snap.EquityUSDC, snap.Price, prop.Leverage, prop.RiskPct, prop.SLATRMult, prop.TPATRMult} {
		f, _ := d.Float64()
		if !finite(f) {
			return reject("non-finite value")
		}
	}
	if cfg.MaxLeverage <= 0 || cfg.MaxRiskPct <= 0 || cfg.MaxDailyDDPct <= 0 || metrics.MaxDrawdownPct.LessThan(dZero) {
		return reject("invalid limits or metrics")
	}
	maxDailyDDThreshold := decimal.NewFromFloat(math.Min(cfg.MaxDailyDDPct, config.MaxDailyDrawdownPct))
	if metrics.MaxDrawdownPct.GreaterThanOrEqual(maxDailyDDThreshold) {
		return reject("daily drawdown limit reached")
	}
	prop.Leverage = ClampLeverageDecimal(cfg, prop.Leverage)
	if prop.Leverage.LessThanOrEqual(dZero) {
		return reject("leverage limit")
	}
	maxRiskThreshold := decimal.NewFromFloat(math.Min(cfg.MaxRiskPct, config.MaxRiskPct))
	if prop.RiskPct.LessThanOrEqual(dZero) || prop.RiskPct.GreaterThan(maxRiskThreshold) {
		return reject("risk limit")
	}
	switch prop.ProposedAction {
	case "HOLD", "CLOSE_ALL":
		return models.ProposalResult{Approved: true, ExecutedAction: prop.ProposedAction}
	case "SET_GRID":
		if prop.Regime != "RANGE_GRID" || prop.GridSpreadBps < 10 || prop.GridSpreadBps > 1000 || prop.SLATRMult.LessThan(dHalf) || prop.TPATRMult.LessThan(prop.SLATRMult) || prop.Symbol != snap.Symbol || snap.Price.LessThanOrEqual(dZero) || snap.Indicators.ATR14 <= 0 || snap.EquityUSDC.LessThanOrEqual(dZero) {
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
	if prop.Symbol == "" || prop.Symbol != snap.Symbol || snap.EquityUSDC.LessThanOrEqual(dZero) || snap.Price.LessThanOrEqual(dZero) || snap.Indicators.ATR14 <= 0 {
		return reject("invalid market or equity")
	}
	if prop.SLATRMult.LessThan(dHalf) || prop.TPATRMult.LessThan(prop.SLATRMult) {
		return reject("invalid stops")
	}

	// Decimal arithmetic for stop/target calculation — fields are already decimal.Decimal
	dPrice := snap.Price
	dATR := dec(snap.Indicators.ATR14)
	dSLMult := prop.SLATRMult
	dTPMult := prop.TPATRMult

	d := dATR.Mul(dSLMult)
	tp := dATR.Mul(dTPMult)
	stop := dPrice.Sub(d)
	target := dPrice.Add(tp)
	if prop.ProposedAction == "OPEN_SHORT" {
		stop = dPrice.Add(d)
		target = dPrice.Sub(tp)
	}

	// Cost-Aware Gate: expected return must be at least 2.5x total estimated friction.
	friction := FrictionForVenue(snap.Venue)
	dVenueFriction := dec(friction)
	expectedReturn := tp.Div(dPrice)
	if !CostAwareGate(number(expectedReturn), number(dVenueFriction)) {
		return reject("cost aware: expected return < 2.5x friction")
	}

	// Volatility targeting & Drawdown Throttling
	maxDailyDD := math.Min(cfg.MaxDailyDDPct, config.MaxDailyDrawdownPct)
	throttle := DrawdownThrottling(number(metrics.MaxDrawdownPct), maxDailyDD)
	effectiveRiskPct := prop.RiskPct.Mul(decimal.NewFromFloat(throttle))
	if effectiveRiskPct.LessThanOrEqual(dZero) {
		return reject("drawdown throttling blocked risk")
	}

	// Decimal notional calculation: min(equity * effectiveRiskPct / 100 / (d/price), equity * leverage)
	dEquity := snap.EquityUSDC
	dLeverage := prop.Leverage

	riskNotional := dEquity.Mul(effectiveRiskPct).Div(dHundred).Div(d.Div(dPrice))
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
	return models.ProposalResult{Approved: true, ExecutedAction: prop.ProposedAction, PositionSizeUSD: notional, StopLossPrice: stop, TakeProfitPrice: target}
}

// ClampLeverage applies both the configured ceiling and the absolute ceiling.
func ClampLeverage(cfg config.Config, proposed float64) float64 {
	if !finite(proposed) {
		return proposed
	}
	return math.Min(proposed, math.Min(cfg.MaxLeverage, config.MaxLeverage))
}

// ClampLeverageDecimal applies both the configured ceiling and the absolute ceiling using decimal arithmetic.
func ClampLeverageDecimal(cfg config.Config, proposed decimal.Decimal) decimal.Decimal {
	f, _ := proposed.Float64()
	if !finite(f) {
		return proposed
	}
	ceiling := decimal.NewFromFloat(math.Min(cfg.MaxLeverage, config.MaxLeverage))
	if proposed.GreaterThan(ceiling) {
		return ceiling
	}
	return proposed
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