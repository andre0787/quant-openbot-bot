// Package venues defines the neutral contract shared by the demo/testnet venue
// clients. An acknowledgement is never a fill: callers must query the order and
// reconcile the account before recording a position.
package venues

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
)

type Position struct {
	Symbol        string
	Side          string // LONG, SHORT
	Size          float64
	EntryPrice    float64
	MarkPrice     float64
	UnrealizedPnL float64
	Leverage      float64
}

type Account struct {
	Equity    float64
	Available float64
	Positions []Position
}

type Order struct {
	ID              string
	ClientID        string
	Symbol          string
	Side            string // LONG, SHORT
	State           string // PENDING, OPEN, PARTIAL, FILLED, CANCELED, REJECTED, UNKNOWN
	FilledSize      float64
	AveragePrice    float64
	Fee             float64
	ReduceOnly      bool
	StopPrice       float64
	TakeProfitPrice float64
	Type            string
}

type Ack struct {
	ID       string
	ClientID string
}

// Venue is deliberately narrow: every mutation is followed by an explicit query.
// Closing and cancelling are always scoped: the venue only reduces the exact
// position recorded locally and only cancels orders whose client IDs belong to
// this bot. Positions and orders opened by hand in the same account are never
// touched.
type Venue interface {
	Name() string
	Probe(context.Context) error
	Account(context.Context) (Account, error)
	OpenOrders(context.Context, string) ([]Order, error)
	OrderByClientID(context.Context, string, string) (Order, error)
	// Submit re-evaluates the deterministic guardian inside the venue client.
	Submit(context.Context, config.Config, models.SystemState, models.DailyMetrics, models.MarketSnapshot, models.AgentProposal, string) (Ack, error)
	// CancelOrders cancels only the given client order IDs. An empty list is a
	// no-op: it never falls back to cancelling every order of the instrument.
	CancelOrders(context.Context, string, []string) error
	// ClosePosition reduces exactly the local position size, never more, and
	// refuses when the venue shows less exposure than the local ledger.
	ClosePosition(context.Context, models.Position) error
	// ReducePosition sends a reduce-only order for a fraction of the local
	// position size. It is used for scale-out exits. The position passed must
	// have Size set to the exact amount to reduce (not the full position).
	// Refuses when the venue shows less exposure than the requested reduction.
	ReducePosition(context.Context, models.Position) error
}

type Report struct {
	Status    string `json:"status"` // OK, EMPTY, DRIFT
	Issues    []string
	CheckedAt time.Time
}

func (r Report) Healthy() bool { return r.Status == "OK" || r.Status == "EMPTY" }

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// Reconcile compares the local position with the authenticated venue view.
// It fails closed: any unexplained venue exposure or missing protection is a
// drift that blocks new entries but not liquidation.
func Reconcile(local *models.Position, acct Account, orders []Order) Report {
	rep := Report{Status: "OK", CheckedAt: time.Now().UTC()}
	if local == nil && len(acct.Positions) == 0 {
		rep.Status = "EMPTY"
		return rep
	}
	if local == nil {
		for _, p := range acct.Positions {
			if p.Size > 0 {
				rep.Issues = append(rep.Issues, "untracked venue position "+p.Symbol+" "+p.Side)
			}
		}
		if len(rep.Issues) > 0 {
			rep.Status = "DRIFT"
		}
		return rep
	}
	var match *Position
	for i := range acct.Positions {
		if acct.Positions[i].Symbol == local.Symbol && acct.Positions[i].Size > 0 {
			match = &acct.Positions[i]
			break
		}
	}
	if match == nil {
		rep.Status = "DRIFT"
		rep.Issues = append(rep.Issues, "local position missing at venue")
		return rep
	}
	if match.Side != local.Side {
		rep.Issues = append(rep.Issues, "position side mismatch")
	}
	localSizeF, _ := local.Size.Float64()
	tolerance := math.Max(localSizeF*0.01, 1e-9)
	if math.Abs(match.Size-localSizeF) > tolerance {
		rep.Issues = append(rep.Issues, "position size mismatch")
	}
	if !finite(match.EntryPrice) || match.EntryPrice <= 0 {
		rep.Issues = append(rep.Issues, "venue entry price unavailable")
	}
	needStop := local.StopLoss.GreaterThan(decimal.Zero)
	needTake := local.TakeProfit.GreaterThan(decimal.Zero)
	hasStop, hasTake := false, false
	for _, o := range orders {
		if o.ReduceOnly || o.StopPrice > 0 || o.TakeProfitPrice > 0 {
			if o.StopPrice > 0 {
				hasStop = true
			}
			if o.TakeProfitPrice > 0 {
				hasTake = true
			}
		}
	}
	if needStop && !hasStop {
		rep.Issues = append(rep.Issues, "missing venue stop-loss order")
	}
	if needTake && !hasTake {
		rep.Issues = append(rep.Issues, "missing venue take-profit order")
	}
	if len(rep.Issues) > 0 {
		rep.Status = "DRIFT"
	}
	return rep
}

var ErrNoOrder = errors.New("venue order not found")

// OrderBookSubscriber is an optional interface that venues may implement to
// provide real-time L2 orderbook data. The orchestrator type-asserts for this
// interface; venues that do not implement it leave snap.Microstructure nil,
// and the Guardian gracefully skips the microstructure gate (fail-closed).
type OrderBookSubscriber interface {
	// SubscribeOrderBook subscribes to real-time L2 orderbook updates for a symbol.
	// Returns a channel that receives snapshots; caller must cancel ctx to unsubscribe.
	// Implementations should handle reconnection internally.
	SubscribeOrderBook(ctx context.Context, symbol string) (<-chan models.OrderBookSnapshot, error)
}

// NormalizeState maps venue-specific order states to the shared vocabulary.
func NormalizeState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "live", "open", "pending", "in-progress", "partially_filled", "partial":
		if strings.Contains(strings.ToLower(raw), "partial") {
			return "PARTIAL"
		}
		return "OPEN"
	case "filled":
		return "FILLED"
	case "canceled", "cancelled", "mmp_canceled", "canceled-oco", "canceled-child", "canceled-expired", "canceled-post-only", "canceled-reduce-only":
		return "CANCELED"
	case "rejected", "failed":
		return "REJECTED"
	default:
		return "UNKNOWN"
	}
}
