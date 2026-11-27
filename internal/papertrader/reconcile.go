package papertrader

import (
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/monitor"
)

type CashEvent struct {
	Reason     string          `json:"reason,omitempty"`
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	At         time.Time       `json:"at"`
	PositionID string          `json:"position_id,omitempty"`
	Amount     decimal.Decimal `json:"amount"`
}

type Reconciliation struct {
	ClosedNet           decimal.Decimal `json:"closed_net"`
	Fees                decimal.Decimal `json:"known_fees"`
	Funding             decimal.Decimal `json:"funding"`
	Adjustments         decimal.Decimal `json:"adjustments"`
	DeltaNeutralCapital decimal.Decimal `json:"delta_neutral_capital"`
	DeltaNeutralYield   decimal.Decimal `json:"delta_neutral_yield"`
	CashDifference      decimal.Decimal `json:"unexplained_cash_difference"`
	MarginDifference    decimal.Decimal `json:"margin_difference"`
}

func (p *Portfolio) Reconcile() Reconciliation {
	var result Reconciliation
	for _, trade := range p.ClosedTrades {
		result.ClosedNet = result.ClosedNet.Add(dec(trade.PnL))
		result.Fees = result.Fees.Add(dec(trade.Fees))
	}
	for _, event := range p.CashEvents {
		switch event.Kind {
		case "FUNDING":
			result.Funding = result.Funding.Add(event.Amount)
		case "ADJUSTMENT":
			result.Adjustments = result.Adjustments.Add(event.Amount)
		}
	}
	if dn := p.DeltaNeutral; dn != nil && dn.Status == "ACTIVE" {
		result.DeltaNeutralCapital = dec(dn.AllocatedCapital)
		result.DeltaNeutralYield = dec(dn.AccumulatedYield)
	}
	margin := decimal.Zero
	for _, pos := range p.Positions {
		margin = margin.Add(dec(pos.Margin))
	}
	for _, pair := range p.PairPositions {
		margin = margin.Add(dec(pair.Margin))
	}
	expected := dec(p.InitialEquity).Add(result.ClosedNet).Add(result.Funding).Add(result.Adjustments).
		Sub(result.DeltaNeutralCapital).Sub(margin)
	result.CashDifference = dec(p.CashBalance).Sub(expected).Round(8)
	result.MarginDifference = dec(p.AllocatedMargin).Sub(margin).Round(8)
	return result
}

func materiallyUnreconciled(r Reconciliation) bool {
	return r.CashDifference.Abs().GreaterThan(dec(0.01)) || r.MarginDifference.Abs().GreaterThan(dec(0.01))
}

func (p *Portfolio) updateReconciliationFlag() {
	p.RequiresReconciliation = materiallyUnreconciled(p.Reconcile())
	for _, origin := range p.MigratedBooks {
		p.RequiresReconciliation = p.RequiresReconciliation || materiallyUnreconciled(origin)
	}
}

func (p *Portfolio) applyFunding(pos *Position, settlements []monitor.FundingSettlement, at time.Time) {
	after := pos.EntryTime
	if pos.LastFundingAt.After(after) {
		after = pos.LastFundingAt
	}
	for _, event := range settlements {
		if !event.At.After(after) || event.At.After(at) || !event.Price.IsPositive() {
			continue
		}
		amount := dec(pos.Size).Mul(event.Price).Mul(event.Rate).Mul(direction(pos.Side)).Neg()
		p.CashEvents = append(p.CashEvents, CashEvent{
			ID:   pos.ID + "/funding/" + event.At.UTC().Format(time.RFC3339Nano),
			Kind: "FUNDING", At: event.At.UTC(), PositionID: pos.ID, Amount: amount,
		})
		p.CashBalance = number(dec(p.CashBalance).Add(amount))
		pos.AccruedFunding = number(dec(pos.AccruedFunding).Add(amount))
		if event.At.UTC().Format("2006-01-02") == p.DailyStats.Date {
			p.DailyStats.RealizedPnL = number(dec(p.DailyStats.RealizedPnL).Add(amount))
		}
		pos.LastFundingAt = event.At.UTC()
		after = event.At
	}
}

func (p *Portfolio) applyDeltaNeutralFunding(settlements map[string][]monitor.FundingSettlement, now time.Time) {
	dn := p.DeltaNeutral
	if dn == nil || dn.Status != "ACTIVE" || len(settlements) == 0 {
		return
	}
	seenIDs := make(map[string]bool, len(p.CashEvents))
	for _, ev := range p.CashEvents {
		seenIDs[ev.ID] = true
	}
	settleLeg := func(perpSym string, perpLegUSD float64, lastAt time.Time) time.Time {
		if perpSym == "" || perpLegUSD <= 0 {
			return lastAt
		}
		if !strings.Contains(perpSym, "-") {
			perpSym = perpSym + "-USDT-SWAP"
		}
		after := lastAt
		if after.IsZero() {
			after = dn.CreatedAt
		}
		for _, event := range settlements[perpSym] {
			if (!after.IsZero() && !event.At.After(after)) || event.At.After(now) || !event.Price.IsPositive() {
				continue
			}
			id := dn.ID + "/" + perpSym + "/funding/" + event.At.UTC().Format(time.RFC3339Nano)
			if seenIDs[id] {
				if event.At.After(after) {
					after = event.At.UTC()
				}
				continue
			}
			// Short 1x perp receives positive funding rate on perp leg USD notional.
			amount := dec(perpLegUSD).Mul(event.Rate)
			p.CashEvents = append(p.CashEvents, CashEvent{
				ID: id, Kind: "FUNDING", At: event.At.UTC(), PositionID: dn.ID, Amount: amount,
			})
			seenIDs[id] = true
			p.CashBalance = number(dec(p.CashBalance).Add(amount))
			dn.AccumulatedYield = number(dec(dn.AccumulatedYield).Add(amount))
			if event.At.UTC().Format("2006-01-02") == p.DailyStats.Date {
				p.DailyStats.RealizedPnL = number(dec(p.DailyStats.RealizedPnL).Add(amount))
			}
			dn.UpdatedAt = now.UTC()
			after = event.At.UTC()
		}
		return after
	}

	if len(dn.Legs) > 0 {
		for i := range dn.Legs {
			dn.Legs[i].LastFundingAt = settleLeg(dn.Legs[i].Symbol, dn.Legs[i].PerpLegUSD, dn.Legs[i].LastFundingAt)
		}
	} else {
		dn.LastFundingAt = settleLeg(dn.PerpSymbol, dn.PerpLegUSD, dn.LastFundingAt)
	}
}

type HistoryView struct {
	RequiresReconciliation bool                      `json:"requires_reconciliation"`
	Origins                map[string]Reconciliation `json:"source_reconciliations,omitempty"`
	Trades                 []ClosedTrade             `json:"closed_trades"`
	CashEvents             []CashEvent               `json:"cash_events"`
	Reconciliation         Reconciliation            `json:"reconciliation"`
	Daily                  DailyStats                `json:"daily_stats"`
}

func (p *Portfolio) History() HistoryView {
	return HistoryView{RequiresReconciliation: p.RequiresReconciliation, Origins: p.MigratedBooks, Trades: p.ClosedTrades, CashEvents: p.CashEvents, Reconciliation: p.Reconcile(), Daily: p.DailyStats}
}

func (p *Portfolio) ApplyAdjustment(id, reason string, amount decimal.Decimal, now time.Time) error {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(reason) == "" || amount.IsZero() || amount.Abs().GreaterThan(dec(1000000000)) {
		return fmt.Errorf("ajuste exige id, valor e referência documental")
	}
	for _, event := range p.CashEvents {
		if event.ID == id {
			if event.Kind == "ADJUSTMENT" && event.Amount.Equal(amount) && event.Reason == reason {
				return nil
			}
			return fmt.Errorf("identificador de ajuste já utilizado")
		}
	}
	p.CashEvents = append(p.CashEvents, CashEvent{ID: id, Kind: "ADJUSTMENT", Amount: amount, Reason: reason, At: now.UTC()})
	p.CashBalance = number(dec(p.CashBalance).Add(amount))
	p.rebuildDaily()
	p.markEquity()
	return nil
}
