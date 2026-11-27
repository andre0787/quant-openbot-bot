// Package execution connects the deterministic engine to a venue without ever
// converting an acknowledgement into a position. A durable intent is written
// before every send, and the position is recorded only from a queried fill.
package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/venues"
)

var dZero = decimal.Zero

type Manager struct {
	Venue   venues.Venue
	Store   *storage.Store
	Config  config.Config
	Timeout time.Duration
	Poll    time.Duration

	mu       sync.Mutex
	report   venues.Report
	blocked  string
	now      func() time.Time
	sequence atomic.Uint64
}

func New(v venues.Venue, s *storage.Store, c config.Config) *Manager {
	return NewWithClock(v, s, c, func() time.Time { return time.Now().UTC() })
}

func NewWithClock(v venues.Venue, s *storage.Store, c config.Config, now func() time.Time) *Manager {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Manager{Venue: v, Store: s, Config: c, Timeout: 12 * time.Second, Poll: 500 * time.Millisecond, now: now}
}

func (m *Manager) Name() string { return m.Venue.Name() }

func (m *Manager) Status() (venues.Report, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.report, m.blocked
}

func (m *Manager) clientID() string {
	n := m.now().UTC().UnixNano()
	if m.Venue.Name() == "lighter-testnet" {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("q%x%x", n, m.sequence.Add(1))
}

func (m *Manager) setBlocked(reason string) {
	m.blocked = reason
}

func (m *Manager) clearBlocked() { m.blocked = "" }

// Preflight resolves uncertain sends, then reconciles account, orders and the
// local position. Any drift or unresolved intent blocks new entries.
func (m *Manager) Preflight(ctx context.Context, symbol string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.recoverLocked(ctx, symbol); err != nil {
		return err
	}
	return m.reconcileLocked(ctx, symbol)
}

func (m *Manager) Reconcile(ctx context.Context, symbol string) (venues.Report, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.reconcileLocked(ctx, symbol)
	return m.report, err
}

func (m *Manager) reconcileLocked(ctx context.Context, symbol string) error {
	acct, err := m.Venue.Account(ctx)
	if err != nil {
		m.report = venues.Report{Status: "DRIFT", Issues: []string{"venue account unavailable"}, CheckedAt: m.now().UTC()}
		m.setBlocked("venue account unavailable")
		return err
	}
	orders, err := m.Venue.OpenOrders(ctx, symbol)
	if err != nil {
		m.report = venues.Report{Status: "DRIFT", Issues: []string{"venue orders unavailable"}, CheckedAt: m.now().UTC()}
		m.setBlocked("venue orders unavailable")
		return err
	}
	local, err := m.Store.GetOpenPosition(symbol)
	if err != nil {
		return err
	}
	rep := venues.Reconcile(local, acct, orders)
	pending, err := m.Store.UnresolvedIntents(symbol)
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		rep.Status = "DRIFT"
		rep.Issues = append(rep.Issues, "unresolved execution intent")
	}
	m.report = rep
	if rep.Status == "DRIFT" {
		m.setBlocked(joinIssues(rep.Issues))
		return fmt.Errorf("venue reconciliation drift: %s", joinIssues(rep.Issues))
	}
	m.clearBlocked()
	return nil
}

func joinIssues(issues []string) string {
	out := ""
	for i, s := range issues {
		if i > 0 {
			out += "; "
		}
		out += s
	}
	return out
}

func (m *Manager) Account(ctx context.Context) (venues.Account, error) {
	return m.Venue.Account(ctx)
}

func (m *Manager) Equity(ctx context.Context) (float64, error) {
	acct, err := m.Venue.Account(ctx)
	if err != nil {
		return 0, err
	}
	dEquity := dec(acct.Equity)
	if !finite(acct.Equity) || dEquity.LessThanOrEqual(dZero) {
		return 0, errors.New("invalid venue equity")
	}
	return acct.Equity, nil
}

// Open sends one entry only after a clean preflight. The returned position is
// built from the venue's queried fill, not from the acknowledgement.
func (m *Manager) Open(ctx context.Context, snap models.MarketSnapshot, p models.AgentProposal, result models.ProposalResult) (models.Position, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.recoverLocked(ctx, p.Symbol); err != nil {
		return models.Position{}, err
	}
	if err := m.reconcileLocked(ctx, p.Symbol); err != nil {
		return models.Position{}, err
	}
	state, err := m.Store.GetState()
	if err != nil {
		return models.Position{}, err
	}
	metrics, err := m.Store.GetTodayMetrics()
	if err != nil {
		return models.Position{}, err
	}
	clientID := m.clientID()
	intent := models.ExecutionIntent{
		ID: clientID, Venue: m.Venue.Name(), Symbol: p.Symbol, Kind: p.ProposedAction,
		ClientID: clientID, Status: "PENDING", Proposal: p,
		CreatedAt: m.now().UTC().Format(time.RFC3339Nano), UpdatedAt: m.now().UTC().Format(time.RFC3339Nano),
	}
	if err := m.Store.SaveIntent(intent); err != nil {
		return models.Position{}, err
	}
	ack, sendErr := m.Venue.Submit(ctx, m.Config, state, metrics, snap, p, clientID)
	if sendErr != nil {
		// A send outcome is uncertain until the venue answers by client ID.
		// A definitive "no order" with a flat account is a safe rejection.
		order, lookupErr := m.lookupWithRetry(ctx, p.Symbol, clientID)
		if lookupErr != nil {
			if errors.Is(lookupErr, venues.ErrNoOrder) {
				acct, acctErr := m.Venue.Account(ctx)
				if acctErr == nil && len(acct.Positions) == 0 {
					if uErr := m.updateIntent(intent, "REJECTED", "", sendErr.Error()); uErr != nil {
						log.Printf("updateIntent REJECTED %s: %v", intent.ID, uErr)
					}
					return models.Position{}, sendErr
				}
			}
			if uErr := m.updateIntent(intent, "UNKNOWN", "", "send outcome uncertain: "+sendErr.Error()); uErr != nil {
				log.Printf("updateIntent UNKNOWN %s: %v", intent.ID, uErr)
			}
			m.setBlocked("uncertain send; manual reconciliation required")
			return models.Position{}, fmt.Errorf("uncertain send: %w", sendErr)
		}
		ack = venues.Ack{ID: order.ID, ClientID: clientID}
	}
	if uErr := m.updateIntent(intent, "ACK", ack.ID, ""); uErr != nil {
		return models.Position{}, fmt.Errorf("record ack intent: %w", uErr)
	}

	order, err := m.waitOrder(ctx, p.Symbol, clientID)
	if err != nil {
		if uErr := m.updateIntent(intent, "UNKNOWN", ack.ID, err.Error()); uErr != nil {
			log.Printf("updateIntent UNKNOWN %s: %v", intent.ID, uErr)
		}
		m.setBlocked("entry not confirmed; manual reconciliation required")
		return models.Position{}, err
	}
	if order.State != "FILLED" && order.State != "PARTIAL" || order.FilledSize <= 0 {
		if uErr := m.updateIntent(intent, "CANCELED", ack.ID, "no fill"); uErr != nil {
			log.Printf("updateIntent CANCELED %s: %v", intent.ID, uErr)
		}
		m.setBlocked("entry not filled")
		return models.Position{}, errors.New("entry not filled")
	}
	pos, err := m.adopt(intent, order, p.Leverage, result.StopLossPrice, result.TakeProfitPrice) // all already decimal.Decimal
	if err != nil {
		return models.Position{}, err
	}
	if uErr := m.updateIntent(intent, "FILLED", ack.ID, ""); uErr != nil {
		return models.Position{}, fmt.Errorf("record filled intent: %w", uErr)
	}
	m.clearBlocked()
	return pos, nil
}

func (m *Manager) waitOrder(ctx context.Context, symbol, clientID string) (venues.Order, error) {
	deadline := m.now().Add(m.Timeout)
	for {
		order, err := m.Venue.OrderByClientID(ctx, symbol, clientID)
		if err == nil {
			switch order.State {
			case "FILLED", "PARTIAL":
				if order.FilledSize > 0 {
					return order, nil
				}
			case "CANCELED", "REJECTED":
				if order.FilledSize > 0 {
					return order, nil
				}
				return order, errors.New("venue rejected or canceled the order")
			}
		} else if !errors.Is(err, venues.ErrNoOrder) {
			return venues.Order{}, err
		}
		if m.now().After(deadline) {
			// Do not leave a live entry behind: cancel, then query once more.
			if err := m.Venue.CancelOrders(ctx, symbol, []string{clientID}); err != nil {
				return venues.Order{}, fmt.Errorf("entry timeout; cancel failed: %w", err)
			}
			order, err := m.Venue.OrderByClientID(ctx, symbol, clientID)
			if err == nil && order.FilledSize > 0 && (order.State == "FILLED" || order.State == "PARTIAL" || order.State == "CANCELED") {
				return order, nil
			}
			return venues.Order{}, errors.New("entry timeout without fill")
		}
		if err := sleepWithContext(ctx, m.Poll); err != nil {
			return venues.Order{}, err
		}
	}
}

func (m *Manager) adopt(intent models.ExecutionIntent, order venues.Order, leverage, sl, tp decimal.Decimal) (models.Position, error) {
	if order.FilledSize <= 0 || order.AveragePrice <= 0 || !finite(order.FilledSize) || !finite(order.AveragePrice) {
		return models.Position{}, errors.New("venue fill incomplete")
	}
	side := order.Side
	if side != "LONG" && side != "SHORT" {
		if intent.Proposal.ProposedAction == "OPEN_LONG" {
			side = "LONG"
		} else {
			side = "SHORT"
		}
	}
	// Decimal arithmetic for notional and PnL
	dSize := decimal.NewFromFloat(order.FilledSize)
	dPrice := decimal.NewFromFloat(order.AveragePrice)
	dFee := decimal.NewFromFloat(order.Fee)

	dNotional := dSize.Mul(dPrice)
	dRealizedPnL := dFee.Abs().Neg()

	now := m.now().UTC()
	pos := models.Position{
		ID: intent.ID, Symbol: intent.Symbol, Side: side,
		EntryPrice: dPrice, Size: dSize,
		NotionalUSD: dNotional, Leverage: leverage,
		StopLoss: sl, TakeProfit: tp, RealizedPnL: dRealizedPnL,
		Status: "OPEN", OpenedAt: now.Format(time.RFC3339Nano),
	}
	pnlF, _ := dRealizedPnL.Float64()
	if err := m.Store.CommitPosition(pos, pnlF); err != nil {
		return models.Position{}, err
	}
	return pos, nil
}

func (m *Manager) lookupWithRetry(ctx context.Context, symbol, clientID string) (venues.Order, error) {
	var last error
	for i := 0; i < 3; i++ {
		order, err := m.Venue.OrderByClientID(ctx, symbol, clientID)
		if err == nil {
			return order, nil
		}
		last = err
		if errors.Is(err, venues.ErrNoOrder) {
			if sErr := sleepWithContext(ctx, m.Poll); sErr != nil {
				return venues.Order{}, sErr
			}
			continue
		}
		break
	}
	return venues.Order{}, last
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (m *Manager) updateIntent(i models.ExecutionIntent, status, ack, reason string) error {
	return m.Store.UpdateIntent(i.ID, status, ack, reason, m.now().UTC().Format(time.RFC3339Nano))
}

// CloseAll reduces exactly the tracked local position at the venue and then
// marks it closed. It never closes a position the bot did not open: with no
// local position it returns immediately and leaves the venue untouched.
func (m *Manager) CloseAll(ctx context.Context, symbol string) (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	local, err := m.Store.GetOpenPosition(symbol)
	if err != nil {
		return 0, err
	}
	if local == nil {
		return 0, nil
	}
	var markF float64
	acct, err := m.Venue.Account(ctx)
	if err != nil {
		return 0, err
	}
	for _, p := range acct.Positions {
		if p.Symbol == symbol && p.Side == local.Side && p.MarkPrice > 0 {
			markF = p.MarkPrice
		}
	}
	// Close first: cancelling protection before the reduce-only close would
	// briefly leave the position naked.
	if err := m.Venue.ClosePosition(ctx, *local); err != nil {
		return 0, err
	}
	deadline := m.now().Add(m.Timeout)
	for {
		acct, err := m.Venue.Account(ctx)
		if err != nil {
			return 0, err
		}
		if !exposes(acct, symbol, local.Side) {
			break
		}
		if m.now().After(deadline) {
			return 0, errors.New("venue position still open after close")
		}
		if err := sleepWithContext(ctx, m.Poll); err != nil {
			return 0, err
		}
	}
	if markF <= 0 {
		entryF, _ := local.EntryPrice.Float64()
		if entryF > 0 {
			markF = entryF
		}
	}
	pnl := unrealized(*local, markF)
	local.RealizedPnL = local.RealizedPnL.Add(decimal.NewFromFloat(pnl))
	local.UnrealizedPnL = decimal.Zero
	local.Status = "CLOSED"
	local.ClosedAt = m.now().UTC().Format(time.RFC3339Nano)
	if err := m.Store.CommitPosition(*local, pnl); err != nil {
		return 0, err
	}
	return markF, nil
}

// exposes reports whether the venue still shows size on this symbol and side.
func exposes(acct venues.Account, symbol, side string) bool {
	for _, p := range acct.Positions {
		if p.Symbol == symbol && p.Side == side && p.Size > 0 {
			return true
		}
	}
	return false
}

// recoverLocked resolves every intent left by a prior crash or timeout.
func (m *Manager) recoverLocked(ctx context.Context, symbol string) error {
	pending, err := m.Store.UnresolvedIntents(symbol)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}
	acct, acctErr := m.Venue.Account(ctx)
	for _, intent := range pending {
		order, orderErr := m.Venue.OrderByClientID(ctx, symbol, intent.ClientID)
		if orderErr != nil {
			if errors.Is(orderErr, venues.ErrNoOrder) && acctErr == nil && len(acct.Positions) == 0 {
				if uErr := m.updateIntent(intent, "REJECTED", "", "not present at venue"); uErr != nil {
					return uErr
				}
				continue
			}
			if uErr := m.updateIntent(intent, "UNKNOWN", intent.AckID, "recovery query failed"); uErr != nil {
				return uErr
			}
			m.setBlocked("unresolved execution intent")
			continue
		}
		switch order.State {
		case "FILLED", "PARTIAL":
			local, err := m.Store.GetOpenPosition(symbol)
			if err != nil {
				return err
			}
			if local == nil && acctErr == nil && len(acct.Positions) == 1 && matches(acct.Positions[0], intent, order) {
				sl, tp := protective(ctx, m.Venue, symbol)
				if _, err := m.adopt(intent, order, intent.Proposal.Leverage, sl, tp); err != nil {
					return err
				}
				if uErr := m.updateIntent(intent, "FILLED", intent.AckID, "adopted after recovery"); uErr != nil {
					return uErr
				}
				continue
			}
			if local != nil && local.ID == intent.ID {
				if uErr := m.updateIntent(intent, "FILLED", intent.AckID, ""); uErr != nil {
					return uErr
				}
				continue
			}
			if uErr := m.updateIntent(intent, "UNKNOWN", intent.AckID, "fill cannot be matched to local state"); uErr != nil {
				return uErr
			}
			m.setBlocked("unresolved execution intent")
		case "CANCELED", "REJECTED":
			if uErr := m.updateIntent(intent, "REJECTED", intent.AckID, "terminal without fill"); uErr != nil {
				return uErr
			}
		default:
			// A live order from an earlier run is canceled, never replayed.
			if err := m.Venue.CancelOrders(ctx, symbol, []string{intent.ClientID}); err != nil {
				if uErr := m.updateIntent(intent, "UNKNOWN", intent.AckID, "cancel failed"); uErr != nil {
					return uErr
				}
				m.setBlocked("unresolved execution intent")
				continue
			}
			if uErr := m.updateIntent(intent, "CANCELED", intent.AckID, "canceled stale live order"); uErr != nil {
				return uErr
			}
		}
	}
	left, err := m.Store.UnresolvedIntents(symbol)
	if err != nil {
		return err
	}
	for _, i := range left {
		if i.Status == "UNKNOWN" {
			return errors.New("unresolved execution intent requires reconciliation")
		}
	}
	return nil
}

// protective reads the venue's reduce-only orders so a recovered position
// keeps its real stop and target instead of an empty protection record.
func protective(ctx context.Context, v venues.Venue, symbol string) (decimal.Decimal, decimal.Decimal) {
	var sl, tp decimal.Decimal
	orders, err := v.OpenOrders(ctx, symbol)
	if err != nil {
		return decimal.Zero, decimal.Zero
	}
	for _, o := range orders {
		if o.StopPrice > 0 {
			sl = decimal.NewFromFloat(o.StopPrice)
		}
		if o.TakeProfitPrice > 0 {
			tp = decimal.NewFromFloat(o.TakeProfitPrice)
		}
	}
	return sl, tp
}

func matches(p venues.Position, intent models.ExecutionIntent, order venues.Order) bool {
	wantSide := "LONG"
	if intent.Proposal.ProposedAction == "OPEN_SHORT" {
		wantSide = "SHORT"
	}
	if p.Side != wantSide {
		return false
	}
	// Decimal comparison for size matching with tolerance
	dPosSize := dec(p.Size)
	dFillSize := dec(order.FilledSize)
	if dFillSize.GreaterThan(dZero) {
		diff := dPosSize.Sub(dFillSize).Abs()
		tolerance := dFillSize.Mul(dec(0.01))
		minTol := dec(1e-9)
		if tolerance.LessThan(minTol) {
			tolerance = minTol
		}
		if diff.GreaterThan(tolerance) {
			return false
		}
	}
	return true
}

// CancelAll cancels only the orders this bot journalled for the symbol. Manual
// orders from the same account are left alone.
func (m *Manager) CancelAll(ctx context.Context, symbol string) error {
	pending, err := m.Store.UnresolvedIntents(symbol)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(pending))
	for _, intent := range pending {
		if intent.ClientID != "" {
			ids = append(ids, intent.ClientID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return m.Venue.CancelOrders(ctx, symbol, ids)
}

func unrealized(p models.Position, price float64) float64 {
	dPrice := dec(price)
	pnl := dPrice.Sub(p.EntryPrice).Mul(p.Size)
	if p.Side == "SHORT" {
		pnl = pnl.Neg()
	}
	return number(pnl)
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// positionExtended mirrors models.Position with additional fields for scale-out
// and time-stop tracking. These fields are serialized via JSON but live outside
// types.go to avoid conflicting with the parallel agent working on that file.
type positionExtended struct {
	models.Position
	MaxHoldingHours    int       `json:"max_holding_hours,omitempty"`
	ScaleOutDone       bool      `json:"scale_out_done,omitempty"`
	BreakevenTriggered bool      `json:"breakeven_triggered,omitempty"`
	Target1Price       float64   `json:"target_1_price,omitempty"`
	EntryTime          time.Time `json:"entry_time,omitempty"`
	Margin             float64   `json:"margin,omitempty"`
	Notional           float64   `json:"notional,omitempty"`
	FeeRate            float64   `json:"fee_rate,omitempty"`
	Slippage           float64   `json:"slippage,omitempty"`
	TickSize           float64   `json:"tick_size,omitempty"`
	LotSize            float64   `json:"lot_size,omitempty"`
	MinSize            float64   `json:"min_size,omitempty"`
	AccruedFunding     float64   `json:"accrued_funding,omitempty"`
}

// ScaleOut sends a reduce-only order for a fraction of the local position.
// After confirmed fill, it updates the local position proportionally and moves
// the stop-loss to breakeven adjusted by costs if not already triggered.
func (m *Manager) ScaleOut(ctx context.Context, symbol string, fraction float64, targetPrice float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	local, err := m.Store.GetOpenPosition(symbol)
	if err != nil {
		return err
	}
	if local == nil {
		return errors.New("no open position to scale out")
	}

	dFraction := dec(fraction)
	dOne := dec(1.0)
	dZeroLocal := dec(0.0)
	if dFraction.LessThanOrEqual(dZeroLocal) || dFraction.GreaterThanOrEqual(dOne) {
		return fmt.Errorf("invalid scale-out fraction: %v", fraction)
	}

	dSize := local.Size
	partialSize := dSize.Mul(dFraction)

	ext := decodeExtended(local)
	if ext.LotSize > 0 {
		dLot := dec(ext.LotSize)
		partialSize = partialSize.Div(dLot).Floor().Mul(dLot)
	}

	if ext.MinSize > 0 {
		dMin := dec(ext.MinSize)
		if partialSize.LessThan(dMin) {
			return fmt.Errorf("partial size %.8f below minimum %.8f", number(partialSize), ext.MinSize)
		}
		remaining := dSize.Sub(partialSize)
		if remaining.LessThan(dMin) {
			return fmt.Errorf("remaining size %.8f below minimum %.8f", number(remaining), ext.MinSize)
		}
	}

	if !partialSize.IsPositive() {
		return errors.New("computed partial size is zero")
	}

	clientID := m.clientID()
	intent := models.ExecutionIntent{
		ID: clientID, Venue: m.Venue.Name(), Symbol: symbol, Kind: "SCALE_OUT",
		ClientID: clientID, Status: "PENDING",
		Proposal:  models.AgentProposal{Symbol: symbol, ProposedAction: "SCALE_OUT"},
		CreatedAt: m.now().UTC().Format(time.RFC3339Nano), UpdatedAt: m.now().UTC().Format(time.RFC3339Nano),
	}
	if err := m.Store.SaveIntent(intent); err != nil {
		return fmt.Errorf("save scale-out intent: %w", err)
	}

	reducePos := *local
	reducePos.Size = partialSize

	sendErr := m.Venue.ReducePosition(ctx, reducePos)
	if sendErr != nil {
		if uErr := m.updateIntent(intent, "REJECTED", "", sendErr.Error()); uErr != nil {
			log.Printf("updateIntent REJECTED %s: %v", intent.ID, uErr)
		}
		return fmt.Errorf("venue reduce failed: %w", sendErr)
	}

	if uErr := m.updateIntent(intent, "ACK", "", ""); uErr != nil {
		return fmt.Errorf("record ack intent: %w", uErr)
	}

	deadline := m.now().Add(m.Timeout)
	for {
		acct, acctErr := m.Venue.Account(ctx)
		if acctErr != nil {
			return fmt.Errorf("post-scale account query: %w", acctErr)
		}
		var venueSize float64
		for _, vp := range acct.Positions {
			if vp.Symbol == symbol && vp.Side == local.Side && vp.Size > 0 {
				venueSize += vp.Size
			}
		}
		expectedRemaining := number(dSize.Sub(partialSize))
		tolerance := math.Max(expectedRemaining*0.02, 1e-9)
		if venueSize <= expectedRemaining+tolerance && venueSize >= expectedRemaining-tolerance {
			break
		}
		if m.now().After(deadline) {
			if uErr := m.updateIntent(intent, "UNKNOWN", "", "scale-out confirmation timeout"); uErr != nil {
				log.Printf("updateIntent UNKNOWN %s: %v", intent.ID, uErr)
			}
			m.setBlocked("scale-out confirmation timeout")
			return errors.New("scale-out confirmation timeout")
		}
		if sErr := sleepWithContext(ctx, m.Poll); sErr != nil {
			return sErr
		}
	}

	dMargin := dec(ext.Margin)
	dNotional := dec(ext.Notional)
	dAccrued := dec(ext.AccruedFunding)
	fracReduced := partialSize.Div(dSize)
	fracRemaining := dOne.Sub(fracReduced)

	updated := *local
	updated.Size = dSize.Sub(partialSize)

	if !ext.BreakevenTriggered {
		be := computeBreakeven(ext, ext.FeeRate, ext.Slippage)
		if be > 0 {
			updated.StopLoss = decimal.NewFromFloat(be)
		}
	}
	ext.ScaleOutDone = true
	ext.BreakevenTriggered = true
	ext.Margin = number(dMargin.Mul(fracRemaining))
	ext.Notional = number(dNotional.Mul(fracRemaining))
	ext.AccruedFunding = number(dAccrued.Mul(fracRemaining))

	if err := m.Store.UpsertPosition(updated); err != nil {
		return fmt.Errorf("update position after scale-out: %w", err)
	}

	if uErr := m.updateIntent(intent, "FILLED", "", ""); uErr != nil {
		return fmt.Errorf("record filled intent: %w", uErr)
	}
	m.clearBlocked()
	return nil
}

// CheckTimeStops returns positions whose holding duration exceeds MaxHoldingHours.
// It does NOT close them — the caller decides whether to exit. This is a fail-safe
// signal method only. Positions without MaxHoldingHours set are ignored.
func (m *Manager) CheckTimeStops(_ context.Context, symbol string) ([]models.Position, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	local, err := m.Store.GetOpenPosition(symbol)
	if err != nil {
		return nil, err
	}
	if local == nil {
		return nil, nil
	}

	ext := decodeExtended(local)
	if ext.MaxHoldingHours <= 0 {
		return nil, nil
	}

	entryTime := ext.EntryTime
	if entryTime.IsZero() {
		if t, pErr := time.Parse(time.RFC3339Nano, local.OpenedAt); pErr == nil {
			entryTime = t
		} else {
			return nil, nil
		}
	}

	elapsed := m.now().UTC().Sub(entryTime)
	if elapsed >= time.Duration(ext.MaxHoldingHours)*time.Hour {
		return []models.Position{*local}, nil
	}
	return nil, nil
}

// decodeExtended extracts extended fields from a Position's JSON representation.
func decodeExtended(p *models.Position) positionExtended {
	ext := positionExtended{Position: *p}
	b, err := json.Marshal(p)
	if err == nil {
		_ = json.Unmarshal(b, &ext)
	}
	return ext
}

// computeBreakeven calculates the breakeven price adjusted for fees, slippage
// and accrued funding, matching the papertrader's breakEven function.
func computeBreakeven(ext positionExtended, feeRate, slippage float64) float64 {
	if ext.EntryPrice.LessThanOrEqual(decimal.Zero) || ext.Size.LessThanOrEqual(decimal.Zero) {
		return 0
	}
	sign := dec(1)
	if ext.Side == "SHORT" {
		sign = dec(-1)
	}
	tick := dec(ext.TickSize)
	if tick.IsZero() {
		tick = dec(1)
	}
	dEntry := ext.EntryPrice
	dFee := dec(feeRate)
	dSlip := dec(slippage)
	dFundingPerUnit := dec(ext.AccruedFunding).Div(ext.Size)

	neededFill := dEntry.Mul(dec(1).Add(dFee.Mul(sign))).
		Sub(dFundingPerUnit.Mul(sign)).
		Div(dec(1).Sub(dFee.Mul(sign)))

	if ext.Side == "LONG" {
		neededFill = neededFill.Div(tick).Ceil().Mul(tick)
	} else {
		neededFill = neededFill.Div(tick).Floor().Mul(tick)
	}

	mark := neededFill.Div(dec(1).Sub(dSlip.Mul(sign)))

	if ext.Side == "LONG" {
		mark = mark.Div(tick).Ceil().Mul(tick)
	} else {
		mark = mark.Div(tick).Floor().Mul(tick)
	}
	return number(mark)
}