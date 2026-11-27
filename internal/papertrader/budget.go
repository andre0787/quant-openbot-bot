package papertrader

import (
	"strings"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/monitor"
)

func correlationBucket(symbol string) string {
	switch monitor.AssetClass(symbol) {
	case "Ações e índices":
		return "us-equity"
	case "Commodities":
		return "gold"
	default:
		return "crypto-beta"
	}
}

func (p *Portfolio) positionBudget(c CandidateSignal, throttle float64) decimal.Decimal {
	equity := dec(p.CurrentEquity)
	available := equity.Mul(dec(0.0075)).Mul(dec(throttle))
	global := equity.Mul(dec(0.03))
	class := equity.Mul(dec(0.0225))
	correlated := equity.Mul(dec(0.015))
	asset := equity.Mul(dec(0.0075))
	for _, pos := range p.Positions {
		if !positive(pos.Size) || !positive(pos.EntryPrice) || !positive(pos.StopLoss) {
			return decimal.Zero
		}
		stressPrice := dec(pos.StopLoss).Sub(dec(pos.EntrySpread).Mul(direction(pos.Side)))
		if !stressPrice.IsPositive() {
			return decimal.Zero
		}
		stop := exitPriceAt(number(stressPrice), p.Slippage, pos.TickSize, pos.Side)
		loss := decimal.Max(decimal.Zero, roundTripFees(pos, stop, p.FeeRate).Add(dec(pos.Notional).Mul(dec(pos.FundingCostReserve))).Sub(markedPnL(pos, stop)))
		global = global.Sub(loss)
		if monitor.AssetClass(pos.Symbol) == monitor.AssetClass(c.Symbol) {
			class = class.Sub(loss)
		}
		if correlationBucket(pos.Symbol) == correlationBucket(c.Symbol) {
			correlated = correlated.Sub(loss)
		}
		if pos.Symbol == c.Symbol {
			asset = asset.Sub(loss)
		}
	}
	return decimal.Min(available, global, class, correlated, asset)
}

func (p *Portfolio) throttle() float64 {
	if !positive(p.DayEquityPeak) || !positive(p.CurrentEquity) {
		return 0
	}
	dd := number(dec(p.DayEquityPeak).Sub(dec(p.CurrentEquity)).Div(dec(p.DayEquityPeak)).Mul(hundred))
	if dd >= config.MaxDailyDrawdownPct {
		p.KillSwitch = true
	}
	if p.KillSwitch {
		return 0
	}
	threshold := config.MaxDailyDrawdownPct * 0.70
	if dd <= threshold {
		return 1
	}
	return (config.MaxDailyDrawdownPct - dd) / (config.MaxDailyDrawdownPct - threshold)
}

func (p *Portfolio) fractionKelly(c CandidateSignal) (decimal.Decimal, bool) {
	var wins, losses int64
	gains, costs := decimal.Zero, decimal.Zero
	results := make(map[string]decimal.Decimal)
	for _, event := range p.CashEvents {
		if event.Kind == "FUNDING" && !event.At.After(c.ClosedAt) {
			results[event.PositionID] = results[event.PositionID].Add(event.Amount)
		}
	}
	for _, trade := range p.ClosedTrades {
		if trade.Symbol != c.Symbol || !strings.EqualFold(trade.Timeframe, c.Timeframe) ||
			strategyKey(trade.Strategy) != strategyKey(c.Strategy) || trade.ExitTime.After(c.ClosedAt) {
			continue
		}
		id := trade.PositionID
		if id == "" {
			id = trade.ID
		}
		results[id] = results[id].Add(dec(trade.PnL))
		if trade.Partial {
			continue
		}
		pnl := results[id]
		if pnl.IsPositive() {
			wins++
			gains = gains.Add(pnl)
		} else if pnl.IsNegative() {
			losses++
			costs = costs.Add(pnl.Abs())
		}
	}
	if wins+losses < 30 || wins == 0 || losses == 0 {
		return decimal.Zero, false
	}
	winRate := decimal.NewFromInt(wins).Div(decimal.NewFromInt(wins + losses))
	payoff := gains.Div(decimal.NewFromInt(wins)).Div(costs.Div(decimal.NewFromInt(losses)))
	return decimal.Max(decimal.Zero, winRate.Sub(one.Sub(winRate).Div(payoff))).Mul(dec(0.25)), true
}
