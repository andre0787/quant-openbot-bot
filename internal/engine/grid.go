package engine

import (
	"context"

	"quant-openbot-bot/internal/models"
)

// stepGrid uses the same guardian and cash accounting as direct proposals.
// Inventory is serialized: pending levels wait while a position is open.
func (o *Orchestrator) stepGrid(ctx context.Context) error {
	grid, err := o.Store.Grid()
	if err != nil || grid == nil {
		return err
	}
	if o.last.KillSwitchActive {
		return o.Store.SaveGrid(nil)
	}
	pos, err := o.Store.GetOpenPosition(o.Config.Symbol)
	if err != nil || pos != nil {
		return err
	}
	for i, level := range grid.Levels {
		if level.Consumed {
			continue
		}
		hit := level.Side == "LONG" && o.last.Price.LessThanOrEqual(level.Price) || level.Side == "SHORT" && o.last.Price.GreaterThanOrEqual(level.Price)
		if !hit {
			continue
		}
		// Consume before dispatch: a crash cannot automatically replay an order.
		// The durable audit records whether the subsequent proposal was accepted.
		grid.Levels[i].Consumed = true
		if err := o.Store.SaveGrid(grid); err != nil {
			return err
		}
		p := grid.Proposal
		p.TriggerReason = "GRID_LEVEL"
		p.ProposedAction = "OPEN_LONG"
		if level.Side == "SHORT" {
			p.ProposedAction = "OPEN_SHORT"
		}
		r, err := o.applyProposal(ctx, p, true)
		if err != nil {
			return err
		}
		if r.Approved {
			pos, err = o.Store.GetOpenPosition(p.Symbol)
			if err != nil {
				return err
			}
			o.last.OpenPosition = pos
			m, err := o.Store.GetTodayMetrics()
			if err != nil {
				return err
			}
			o.last.EquityUSDC = m.Equity
		}
		return nil
	}
	return nil
}

// Grid returns a detached, persisted view suitable for the dashboard.
func (o *Orchestrator) Grid() (*models.GridPlan, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.Store.Grid()
}
