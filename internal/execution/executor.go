// Package execution connects the deterministic engine to a venue without ever
// converting an acknowledgement into a position. A durable intent is written
// before every send, and the position is recorded only from a queried fill.
package execution

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/venues"
)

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
	if !finite(acct.Equity) || acct.Equity <= 0 {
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
	pos, err := m.adopt(intent, order, p.Leverage, result.StopLossPrice, result.TakeProfitPrice)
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

func (m *Manager) adopt(intent models.ExecutionIntent, order venues.Order, leverage, sl, tp float64) (models.Position, error) {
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
	now := m.now().UTC()
	pos := models.Position{
		ID: intent.ID, Symbol: intent.Symbol, Side: side,
		EntryPrice: order.AveragePrice, Size: order.FilledSize,
		NotionalUSD: order.FilledSize * order.AveragePrice, Leverage: leverage,
		StopLoss: sl, TakeProfit: tp, RealizedPnL: -math.Abs(order.Fee),
		Status: "OPEN", OpenedAt: now.Format(time.RFC3339Nano),
	}
	if err := m.Store.CommitPosition(pos, pos.RealizedPnL); err != nil {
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
	mark := local.EntryPrice
	acct, err := m.Venue.Account(ctx)
	if err != nil {
		return 0, err
	}
	for _, p := range acct.Positions {
		if p.Symbol == symbol && p.Side == local.Side && p.MarkPrice > 0 {
			mark = p.MarkPrice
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
	if mark <= 0 && local.EntryPrice > 0 {
		mark = local.EntryPrice
	}
	pnl := unrealized(*local, mark)
	local.RealizedPnL += pnl
	local.UnrealizedPnL = 0
	local.Status = "CLOSED"
	local.ClosedAt = m.now().UTC().Format(time.RFC3339Nano)
	if err := m.Store.CommitPosition(*local, pnl); err != nil {
		return 0, err
	}
	return mark, nil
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
func protective(ctx context.Context, v venues.Venue, symbol string) (float64, float64) {
	var sl, tp float64
	orders, err := v.OpenOrders(ctx, symbol)
	if err != nil {
		return 0, 0
	}
	for _, o := range orders {
		if o.StopPrice > 0 {
			sl = o.StopPrice
		}
		if o.TakeProfitPrice > 0 {
			tp = o.TakeProfitPrice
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
	if order.FilledSize > 0 && math.Abs(p.Size-order.FilledSize) > math.Max(order.FilledSize*0.01, 1e-9) {
		return false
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
	pnl := (price - p.EntryPrice) * p.Size
	if p.Side == "SHORT" {
		pnl = -pnl
	}
	return pnl
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
