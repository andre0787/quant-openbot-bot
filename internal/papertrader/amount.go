package papertrader

import (
	"math"

	"github.com/shopspring/decimal"
)

var one = decimal.NewFromInt(1)
var hundred = decimal.NewFromInt(100)

func dec(value float64) decimal.Decimal    { return decimal.NewFromFloat(value) }
func number(value decimal.Decimal) float64 { return value.InexactFloat64() }

func positive(value float64) bool {
	return value > 0 && !math.IsInf(value, 0)
}

func direction(side string) decimal.Decimal {
	if side == "SHORT" {
		return one.Neg()
	}
	return one
}

func markedPnL(pos *Position, price float64) decimal.Decimal {
	return dec(price).Sub(dec(pos.EntryPrice)).Mul(dec(pos.Size)).Mul(direction(pos.Side))
}

func tickPrice(price, tick decimal.Decimal, roundUp bool) decimal.Decimal {
	if !tick.IsPositive() {
		return price
	}
	integer, remainder := price.QuoRem(tick, 0)
	if roundUp && remainder.IsPositive() {
		integer = integer.Add(one)
	}
	return integer.Mul(tick)
}

func slipped(price, rate float64, side string) float64 {
	return number(dec(price).Mul(one.Sub(dec(rate).Mul(direction(side)))))
}

func exitPriceAt(price, rate, tick float64, side string) float64 {
	raw := dec(price).Mul(one.Sub(dec(rate).Mul(direction(side))))
	return number(tickPrice(raw, dec(tick), side == "SHORT"))
}

func roundTripFees(pos *Position, price, rate float64) decimal.Decimal {
	return dec(pos.Notional).Add(dec(price).Mul(dec(pos.Size))).Mul(dec(rate))
}

func breakEven(pos *Position, fee, slippage float64) float64 {
	sign := direction(pos.Side)
	tick := dec(pos.TickSize)
	fundingPerUnit := dec(pos.AccruedFunding).Div(dec(pos.Size))
	neededFill := dec(pos.EntryPrice).Mul(one.Add(dec(fee).Mul(sign))).
		Sub(fundingPerUnit.Mul(sign)).
		Div(one.Sub(dec(fee).Mul(sign)))
	neededFill = tickPrice(neededFill, tick, pos.Side == "LONG")
	mark := neededFill.Div(one.Sub(dec(slippage).Mul(sign)))
	return number(tickPrice(mark, tick, pos.Side == "LONG"))
}

func (p *Portfolio) markEquity() {
	equity := dec(p.CashBalance).Add(dec(p.AllocatedMargin))
	if dn := p.DeltaNeutral; dn != nil && dn.Status == "ACTIVE" {
		equity = equity.Add(dec(dn.AllocatedCapital))
	}
	for _, pos := range p.Positions {
		equity = equity.Add(dec(pos.UnrealizedPnL))
	}
	for _, pair := range p.PairPositions {
		equity = equity.Add(dec(pair.UnrealizedPnL))
	}
	p.CurrentEquity = number(equity)
}

func (p *Portfolio) EstimateExitPnL(pos *Position, price float64) float64 {
	fill := exitPriceAt(price, p.Slippage, pos.TickSize, pos.Side)
	return number(markedPnL(pos, fill).Sub(roundTripFees(pos, fill, p.FeeRate)))
}
