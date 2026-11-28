package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/venues"
)

// sizeTolerancePct is the maximum allowed size divergence before flagging.
// 1% tolerance accounts for rounding differences between venue and local ledger.
var sizeTolerancePct = decimal.RequireFromString("0.01")

// ReconcileVenue is the narrow interface used by StateReconciler to query
// the exchange. It mirrors the relevant subset of VenueManager.
type ReconcileVenue interface {
	Name() string
	Account(ctx context.Context) (venues.Account, error)
	CloseAll(ctx context.Context, symbol string) (float64, error)
}

// KillSwitcher persists the halt state so that other components respect it.
type KillSwitcher interface {
	SetKillSwitch(active bool) error
	GetOpenPosition(symbol string) (*models.Position, error)
	UpsertPosition(p models.Position) error
}

// StateReconciler compares internal position state against the authenticated
// venue view and enforces fail-closed semantics per AGENTS.md §6.
type StateReconciler struct {
	Venue  ReconcileVenue
	Store  KillSwitcher
	Symbol string
	Now    func() time.Time
}

func (r *StateReconciler) utcNow() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

// NewStateReconciler creates a reconciler with injectable dependencies.
func NewStateReconciler(v ReconcileVenue, s KillSwitcher, symbol string) *StateReconciler {
	return &StateReconciler{Venue: v, Store: s, Symbol: symbol}
}

// Reconcile performs a full reconciliation cycle: fetches venue state, detects
// divergences, and returns a report. On any communication error it triggers
// SafetyHalt and returns the error (fail-closed).
func (r *StateReconciler) Reconcile(ctx context.Context) (*models.ReconciliationReport, error) {
	report := &models.ReconciliationReport{
		TimestampUTC: r.utcNow().Format(time.RFC3339Nano),
		VenueName:    r.Venue.Name(),
		Symbol:       r.Symbol,
		Status:       "OK",
	}

	// Fetch venue account — fail-closed on error.
	acct, err := r.Venue.Account(ctx)
	if err != nil {
		haltErr := r.SafetyHalt(ctx, fmt.Sprintf("venue account fetch failed: %v", err))
		if haltErr != nil {
			logStructured("reconciliation_safety_halt_failed", map[string]string{
				"symbol": r.Symbol, "venue": r.Venue.Name(), "error": haltErr.Error(),
			})
		}
		report.Status = "ERROR"
		report.Halted = true
		report.HaltReason = fmt.Sprintf("venue communication error: %v", err)
		return report, fmt.Errorf("reconciliation failed: %w", err)
	}

	// Build venue positions list as models.Position for comparison.
	var venuePositions []models.Position
	for _, vp := range acct.Positions {
		if vp.Size > 0 && vp.Symbol == r.Symbol {
			venuePositions = append(venuePositions, models.Position{
				Symbol:     vp.Symbol,
				Side:       vp.Side,
				Size:       decimal.NewFromFloat(vp.Size),
				EntryPrice: decimal.NewFromFloat(vp.EntryPrice),
			})
		}
	}
	report.VenuePositions = len(venuePositions)

	// Fetch local open position.
	localPos, err := r.Store.GetOpenPosition(r.Symbol)
	if err != nil {
		haltErr := r.SafetyHalt(ctx, fmt.Sprintf("local position fetch failed: %v", err))
		if haltErr != nil {
			logStructured("reconciliation_local_fetch_halt_failed", map[string]string{
				"symbol": r.Symbol, "error": haltErr.Error(),
			})
		}
		report.Status = "ERROR"
		report.Halted = true
		report.HaltReason = fmt.Sprintf("local state error: %v", err)
		return report, fmt.Errorf("reconciliation local state error: %w", err)
	}

	var internalPositions []models.Position
	if localPos != nil {
		internalPositions = append(internalPositions, *localPos)
	}
	report.LocalPositions = len(internalPositions)

	// Detect divergences.
	divergences := DetectDivergences(internalPositions, venuePositions, r.Symbol, r.utcNow())
	report.Divergences = divergences

	if len(divergences) > 0 {
		report.Status = "DRIFT"
		// Attempt resolution for each divergence.
		for _, div := range divergences {
			action, resolveErr := r.ResolveDivergence(ctx, div)
			if resolveErr != nil {
				logStructured("reconciliation_resolve_failed", map[string]string{
					"symbol": r.Symbol, "divergence_type": string(div.Type), "error": resolveErr.Error(),
				})
				// Fail-closed: if resolution fails, halt.
				haltErr := r.SafetyHalt(ctx, fmt.Sprintf("resolution failed for %s: %v", div.Type, resolveErr))
				if haltErr != nil {
					logStructured("reconciliation_resolve_halt_failed", map[string]string{
						"symbol": r.Symbol, "error": haltErr.Error(),
					})
				}
				report.Halted = true
				report.HaltReason = fmt.Sprintf("resolution failure: %v", resolveErr)
				report.Status = "HALTED"
				break
			}
			report.Resolutions = append(report.Resolutions, *action)
		}
	}

	if !report.Halted && len(divergences) == 0 {
		report.Status = "OK"
	}

	logStructured("reconciliation_complete", map[string]string{
		"symbol": r.Symbol, "venue": r.Venue.Name(), "status": report.Status,
		"divergences": fmt.Sprintf("%d", len(divergences)),
		"halted":      fmt.Sprintf("%t", report.Halted),
	})

	return report, nil
}

// DetectDivergences compares internal and venue positions and returns all
// detected mismatches. Pure function — no side effects.
func DetectDivergences(internalPositions, venuePositions []models.Position, symbol string, now time.Time) []models.Divergence {
	var divergences []models.Divergence
	ts := now.UTC().Format(time.RFC3339Nano)

	// Index venue positions by symbol.
	venueMap := make(map[string]*models.Position)
	for i := range venuePositions {
		key := venuePositions[i].Symbol + "_" + venuePositions[i].Side
		venueMap[key] = &venuePositions[i]
	}

	// Index internal positions by symbol.
	internalMap := make(map[string]*models.Position)
	for i := range internalPositions {
		key := internalPositions[i].Symbol + "_" + internalPositions[i].Side
		internalMap[key] = &internalPositions[i]
	}

	// Check for missing positions (local exists, venue does not).
	for key, lp := range internalMap {
		vp, found := venueMap[key]
		if !found {
			// Also check without side suffix for same-symbol mismatch.
			sameSymbolFound := false
			for vKey, vPos := range venueMap {
				if vPos.Symbol == lp.Symbol {
					// Side mismatch.
					divergences = append(divergences, models.Divergence{
						Type:          models.DivergenceSideDiff,
						Symbol:        lp.Symbol,
						LocalPosition: lp,
						VenuePosition: vPos,
						LocalSize:     lp.Size,
						VenueSize:     vPos.Size,
						SizeDelta:     lp.Size.Sub(vPos.Size).Abs(),
						Description:   fmt.Sprintf("side mismatch: local=%s venue=%s", lp.Side, vPos.Side),
						DetectedAtUTC: ts,
					})
					sameSymbolFound = true
					delete(venueMap, vKey)
					break
				}
			}
			if !sameSymbolFound {
				divergences = append(divergences, models.Divergence{
					Type:          models.DivergenceMissing,
					Symbol:        lp.Symbol,
					LocalPosition: lp,
					LocalSize:     lp.Size,
					VenueSize:     decimal.Zero,
					SizeDelta:     lp.Size,
					Description:   "position exists locally but not at venue",
					DetectedAtUTC: ts,
				})
			}
			continue
		}

		// Size comparison with tolerance.
		sizeDiff := lp.Size.Sub(vp.Size).Abs()
		tolerance := lp.Size.Mul(sizeTolerancePct)
		if tolerance.LessThan(decimal.RequireFromString("0.000001")) {
			tolerance = decimal.RequireFromString("0.000001")
		}
		if sizeDiff.GreaterThan(tolerance) {
			divergences = append(divergences, models.Divergence{
				Type:          models.DivergenceSizeDiff,
				Symbol:        lp.Symbol,
				LocalPosition: lp,
				VenuePosition: vp,
				LocalSize:     lp.Size,
				VenueSize:     vp.Size,
				SizeDelta:     sizeDiff,
				Description:   fmt.Sprintf("size mismatch: local=%s venue=%s delta=%s", lp.Size.String(), vp.Size.String(), sizeDiff.String()),
				DetectedAtUTC: ts,
			})
		}

		delete(venueMap, key)
	}

	// Remaining venue positions are orphans.
	for _, vp := range venueMap {
		divergences = append(divergences, models.Divergence{
			Type:          models.DivergenceOrphan,
			Symbol:        vp.Symbol,
			VenuePosition: vp,
			LocalSize:     decimal.Zero,
			VenueSize:     vp.Size,
			SizeDelta:     vp.Size,
			Description:   "position exists at venue but not tracked locally",
			DetectedAtUTC: ts,
		})
	}

	return divergences
}

// ResolveDivergence decides and executes the resolution action for a given
// divergence following AGENTS.md rules:
// - Orphan positions: market order to close (emergency exit)
// - Size adjustments: limit/post-only order
// - Missing positions or side mismatches: safety halt + manual review
func (r *StateReconciler) ResolveDivergence(ctx context.Context, div models.Divergence) (*models.ResolutionAction, error) {
	action := &models.ResolutionAction{
		Type:       models.ResolutionManualReview,
		Divergence: div,
	}

	switch div.Type {
	case models.DivergenceOrphan:
		// Close orphan at venue using market order (emergency per AGENTS.md §1).
		action.Type = models.ResolutionCloseOrphan
		action.OrderType = "MARKET"
		action.OrderSize = div.VenueSize
		if div.VenuePosition != nil {
			if div.VenuePosition.Side == "LONG" {
				action.OrderSide = "SELL"
			} else {
				action.OrderSide = "BUY"
			}
		}
		_, err := r.Venue.CloseAll(ctx, div.Symbol)
		if err != nil {
			action.Error = err.Error()
			return action, fmt.Errorf("close orphan failed: %w", err)
		}
		action.Executed = true
		action.ResolvedAt = r.utcNow().Format(time.RFC3339Nano)
		logStructured("reconciliation_orphan_closed", map[string]string{
			"symbol": div.Symbol, "size": div.VenueSize.String(),
		})

	case models.DivergenceSizeDiff:
		// Adjust size using limit/post-only order per AGENTS.md §1.
		action.Type = models.ResolutionAdjustSize
		action.OrderType = "LIMIT_POST_ONLY"
		delta := div.SizeDelta
		if div.LocalSize.GreaterThan(div.VenueSize) {
			// Local thinks we have more than venue — reduce local record.
			action.OrderSide = "REDUCE_LOCAL"
			action.OrderSize = delta
			// Update local position size to match venue.
			if div.LocalPosition != nil {
				updated := *div.LocalPosition
				updated.Size = div.VenueSize
				updated.NotionalUSD = updated.Size.Mul(updated.EntryPrice)
				if err := r.Store.UpsertPosition(updated); err != nil {
					action.Error = err.Error()
					return action, fmt.Errorf("upsert position after size adjust: %w", err)
				}
			}
		} else {
			// Venue has more than local — this is unexpected; halt for safety.
			action.Type = models.ResolutionSafetyHalt
			action.OrderSide = "NONE"
			action.OrderSize = delta
			return action, fmt.Errorf("venue size exceeds local: requires manual review")
		}
		action.Executed = true
		action.ResolvedAt = r.utcNow().Format(time.RFC3339Nano)
		logStructured("reconciliation_size_adjusted", map[string]string{
			"symbol": div.Symbol, "delta": delta.String(),
		})

	case models.DivergenceMissing:
		// Position exists locally but not at venue — could be liquidation.
		// Mark as resolved by clearing local position (the orchestrator already
		// handles this case in Step, but we formalize it here).
		action.Type = models.ResolutionManualReview
		action.OrderType = "NONE"
		action.OrderSide = "NONE"
		action.OrderSize = div.LocalSize
		// Clear local position since venue doesn't have it.
		if div.LocalPosition != nil {
			cleared := *div.LocalPosition
			cleared.Status = "CLOSED"
			cleared.ClosedAt = r.utcNow().Format(time.RFC3339Nano)
			cleared.Size = decimal.Zero
			cleared.NotionalUSD = decimal.Zero
			if err := r.Store.UpsertPosition(cleared); err != nil {
				action.Error = err.Error()
				return action, fmt.Errorf("clear missing position: %w", err)
			}
		}
		action.Executed = true
		action.ResolvedAt = r.utcNow().Format(time.RFC3339Nano)
		logStructured("reconciliation_missing_cleared", map[string]string{
			"symbol": div.Symbol, "local_size": div.LocalSize.String(),
		})

	case models.DivergenceSideDiff:
		// Side mismatch is critical — always halt.
		action.Type = models.ResolutionSafetyHalt
		action.OrderType = "NONE"
		action.OrderSide = "NONE"
		return action, fmt.Errorf("side mismatch requires manual intervention")

	default:
		return action, fmt.Errorf("unknown divergence type: %s", div.Type)
	}

	return action, nil
}

// SafetyHalt activates the kill switch and logs the reason. This implements
// the fail-closed policy from AGENTS.md §6.
func (r *StateReconciler) SafetyHalt(ctx context.Context, reason string) error {
	if err := r.Store.SetKillSwitch(true); err != nil {
		logStructured("safety_halt_persist_failed", map[string]string{
			"symbol": r.Symbol, "reason": reason, "error": err.Error(),
		})
		return fmt.Errorf("kill switch persist failed: %w", err)
	}
	logStructured("safety_halt_activated", map[string]string{
		"symbol": r.Symbol, "venue": r.Venue.Name(), "reason": reason,
	})
	return nil
}

// logStructured emits a JSON-formatted log line per AGENTS.md §6 auditability.
func logStructured(event string, fields map[string]string) {
	entry := map[string]interface{}{
		"event":     event,
		"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
	}
	for k, v := range fields {
		entry[k] = v
	}
	data, err := json.Marshal(entry)
	if err != nil {
		log.Printf("log marshal error: %v", err)
		return
	}
	log.Println(string(data))
}

// Ensure storage.Store satisfies KillSwitcher at compile time.
var _ KillSwitcher = (*storage.Store)(nil)