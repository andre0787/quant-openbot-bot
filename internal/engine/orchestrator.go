package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/exchange"
	"quant-openbot-bot/internal/indicators"
	"quant-openbot-bot/internal/microstructure"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/venues"
)

// VenueManager is the narrow execution surface used by the engine. It returns
// confirmed fills only; acknowledgements are never positions.
type VenueManager interface {
	Name() string
	Account(ctx context.Context) (venues.Account, error)
	Reconcile(ctx context.Context, symbol string) (venues.Report, error)
	Status() (venues.Report, string)
	Preflight(ctx context.Context, symbol string) error
	Equity(ctx context.Context) (float64, error)
	Open(ctx context.Context, snap models.MarketSnapshot, p models.AgentProposal, result models.ProposalResult) (models.Position, error)
	CloseAll(ctx context.Context, symbol string) (float64, error)
	CancelAll(ctx context.Context, symbol string) error
	// ScaleOut sends a reduce-only order for a fraction of the local position.
	// Used for partial profit-taking at predefined targets.
	ScaleOut(ctx context.Context, symbol string, fraction float64, targetPrice float64) error
	// CheckTimeStops returns positions whose holding period exceeds the configured
	// maximum. The caller decides whether to close; this method only signals.
	CheckTimeStops(ctx context.Context, symbol string) ([]models.Position, error)
}

// MarketFeed is the read-only market surface shared by paper and venues.
type MarketFeed interface {
	FetchCandles(context.Context, string, int) ([]models.Candle, error)
	FetchFundingRate(context.Context, string) float64
	CalcUnrealizedPnL(models.Position, float64) float64
}

type Orchestrator struct {
	mu               sync.Mutex
	Config           config.Config
	Store            *storage.Store
	Adapter          exchange.Adapter
	Market           MarketFeed
	Venue            VenueManager
	Now              func() time.Time
	LastRegimeUpdate time.Time
	last             models.MarketSnapshot
	lastMarketAt     time.Time
	regimeController *risk.DynamicMarginRegimeController
	orderBookCh      <-chan models.OrderBookSnapshot
	lastBookSnap     *models.OrderBookSnapshot
	reconciler       *StateReconciler
	lastReconcileAt  time.Time
}

func (o *Orchestrator) utcNow() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

func New(c config.Config, s *storage.Store, a exchange.Adapter) *Orchestrator {
	return &Orchestrator{Config: c, Store: s, Adapter: a, regimeController: risk.NewDynamicMarginRegimeController()}
}

// NewWithVenue selects an authenticated venue for execution while keeping the
// paper accounting rules. Market data must come from the same venue.
func NewWithVenue(c config.Config, s *storage.Store, market MarketFeed, v VenueManager) *Orchestrator {
	o := &Orchestrator{Config: c, Store: s, Adapter: exchange.NewPaperAdapter(), Market: market, Venue: v, regimeController: risk.NewDynamicMarginRegimeController()}
	// Initialize StateReconciler for production fail-closed reconciliation.
	// The VenueManager satisfies ReconcileVenue via its Name/Account/CloseAll methods.
	if rv, ok := v.(ReconcileVenue); ok {
		o.reconciler = NewStateReconciler(rv, s, c.Symbol)
	}
	return o
}

// StartOrderBook initiates L2 orderbook subscription if the venue supports it.
// It is safe to call multiple times; subsequent calls are no-ops.
// The caller must cancel ctx to stop the websocket goroutine.
func (o *Orchestrator) StartOrderBook(ctx context.Context) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.orderBookCh != nil {
		return
	}
	// Check if VenueManager's underlying venue implements OrderBookSubscriber.
	// VenueManager is an interface; we need to check the concrete type or
	// expose the underlying venues.Venue. For now, we check via a helper interface.
	type bookSource interface {
		SubscribeOrderBook(context.Context, string) (<-chan models.OrderBookSnapshot, error)
	}
	// The execution.Manager wraps venues.Venue but doesn't expose SubscribeOrderBook.
	// We check if Venue itself implements it through a secondary interface.
	type venueAccessor interface {
		Venue() venues.Venue
	}
	var sub bookSource
	if bs, ok := o.Venue.(bookSource); ok {
		sub = bs
	} else if va, ok := o.Venue.(venueAccessor); ok {
		if bs, ok := va.Venue().(bookSource); ok {
			sub = bs
		}
	}
	if sub == nil {
		return
	}
	ch, err := sub.SubscribeOrderBook(ctx, o.Config.Symbol)
	if err != nil {
		log.Printf("orderbook subscription failed for %s: %v", o.Config.Symbol, err)
		return
	}
	o.orderBookCh = ch
	log.Printf("L2 orderbook subscription started for %s", o.Config.Symbol)
}

func (o *Orchestrator) feed() MarketFeed {
	if o.Market != nil {
		return o.Market
	}
	return o.Adapter
}
func (o *Orchestrator) Snapshot() models.MarketSnapshot {
	o.mu.Lock()
	defer o.mu.Unlock()
	snap := o.last
	if snap.OpenPosition != nil {
		p := *snap.OpenPosition
		snap.OpenPosition = &p
	}
	snap.Indicators.GridBuyLevels = append([]float64(nil), snap.Indicators.GridBuyLevels...)
	snap.Indicators.GridSellLevels = append([]float64(nil), snap.Indicators.GridSellLevels...)
	return snap
}
func (o *Orchestrator) closePosition(p *models.Position, price float64) error {
	if p == nil {
		return nil
	}
	fill := price * 0.9998
	if p.Side == "SHORT" {
		fill = price * 1.0002
	}
	gross := o.Adapter.CalcUnrealizedPnL(*p, fill)
	dFill := decimal.NewFromFloat(fill)
	dFee := p.Size.Mul(dFill).Mul(decimal.RequireFromString("0.0005"))
	p.RealizedPnL = p.RealizedPnL.Add(decimal.NewFromFloat(gross)).Sub(dFee)
	p.UnrealizedPnL = decimal.Zero
	p.Status = "CLOSED"
	p.ClosedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return o.Store.CommitPosition(*p, gross-dFee.InexactFloat64())
}
func (o *Orchestrator) Step(ctx context.Context) (models.MarketSnapshot, bool, string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	candles, err := o.feed().FetchCandles(ctx, o.Config.Symbol, 250)
	if err != nil {
		return models.MarketSnapshot{}, false, "", err
	}
	if len(candles) < 201 {
		return models.MarketSnapshot{}, false, "", errors.New("insufficient candles")
	}
	price := candles[len(candles)-1].Close
	if price <= 0 || math.IsNaN(price) || math.IsInf(price, 0) {
		return models.MarketSnapshot{}, false, "", errors.New("invalid price")
	}
	candleTime := time.UnixMilli(candles[len(candles)-1].Timestamp)
	if candleTime.After(time.Now().Add(time.Minute)) || time.Since(candleTime) > 30*time.Minute {
		return models.MarketSnapshot{}, false, "", errors.New("stale market candle")
	}
	source := "live"
	if a, ok := o.feed().(interface{ LastFeedSynthetic() bool }); ok && a.LastFeedSynthetic() {
		source = "synthetic"
	}
	state, err := o.Store.GetState()
	if err != nil {
		return models.MarketSnapshot{}, false, "", err
	}
	metrics, err := o.Store.GetTodayMetrics()
	if err != nil {
		return models.MarketSnapshot{}, false, "", err
	}
	pos, err := o.Store.GetOpenPosition(o.Config.Symbol)
	if err != nil {
		return models.MarketSnapshot{}, false, "", err
	}
	ind := indicators.ComputeAll(candles, state.GridSpreadBps)
	equity := metrics.Equity
	recon := ""
	var reconIssues []string
	// StateReconciler: periodic fail-closed reconciliation (every 30s in live mode).
	if o.reconciler != nil && source == "live" && o.utcNow().Sub(o.lastReconcileAt) >= 30*time.Second {
		rpt, rErr := o.reconciler.Reconcile(ctx)
		o.lastReconcileAt = o.utcNow()
		if rErr != nil {
			reconIssues = append(reconIssues, "state_reconciler_error: "+rErr.Error())
			recon = "HALTED"
		} else if rpt != nil {
			recon = rpt.Status
			for _, d := range rpt.Divergences {
				reconIssues = append(reconIssues, string(d.Type)+": "+d.Description)
			}
			if rpt.Halted {
				state.KillSwitchActive = true
				reconIssues = append(reconIssues, "safety_halt: "+rpt.HaltReason)
			}
		}
	}
	if o.Venue != nil && source == "live" {
		acct, aerr := o.Venue.Account(ctx)
		if aerr == nil {
			equity = decimal.NewFromFloat(acct.Equity)
			if err = o.Store.SyncEquity(equity.InexactFloat64()); err != nil {
				return models.MarketSnapshot{}, false, "", err
			}
			metrics, err = o.Store.GetTodayMetrics()
			if err != nil {
				return models.MarketSnapshot{}, false, "", err
			}
			if pos != nil {
				var vp *venues.Position
				for i := range acct.Positions {
					if acct.Positions[i].Symbol == o.Config.Symbol && acct.Positions[i].Size > 0 {
						vp = &acct.Positions[i]
						break
					}
				}
				if vp == nil {
					// The venue protection or liquidation closed it; mirror the
					// closure locally at the current mark instead of re-sending.
					if err = o.closePosition(pos, price); err != nil {
						return models.MarketSnapshot{}, false, "", err
					}
					pos = nil
					metrics, err = o.Store.GetTodayMetrics()
					if err != nil {
						return models.MarketSnapshot{}, false, "", err
					}
					equity = metrics.Equity
				} else {
					pos.UnrealizedPnL = decimal.NewFromFloat(vp.UnrealizedPnL)
					if vp.EntryPrice > 0 {
						pos.EntryPrice = decimal.NewFromFloat(vp.EntryPrice)
					}
					if vp.Size > 0 {
						pos.Size = decimal.NewFromFloat(vp.Size)
						pos.NotionalUSD = pos.Size.Mul(pos.EntryPrice)
					}
					if err = o.Store.UpsertPosition(*pos); err != nil {
						return models.MarketSnapshot{}, false, "", err
					}
				}
			}
		} else {
			reconIssues = append(reconIssues, "venue account unavailable")
		}
		rep, recErr := o.Venue.Reconcile(ctx, o.Config.Symbol)
		if recErr != nil {
			reconIssues = append(reconIssues, "reconcile error: "+recErr.Error())
		}
		recon = rep.Status
		reconIssues = append(reconIssues, rep.Issues...)
		if recon == "" {
			recon = "DRIFT"
		}
	} else if pos != nil && source == "live" {
		pos.UnrealizedPnL = decimal.NewFromFloat(o.Adapter.CalcUnrealizedPnL(*pos, price))
		equity = equity.Add(pos.UnrealizedPnL)
		dPrice := decimal.NewFromFloat(price)
		hit := (pos.Side == "LONG" && (dPrice.LessThanOrEqual(pos.StopLoss) || dPrice.GreaterThanOrEqual(pos.TakeProfit))) || (pos.Side == "SHORT" && (dPrice.GreaterThanOrEqual(pos.StopLoss) || dPrice.LessThanOrEqual(pos.TakeProfit)))
		if hit {
			if err = o.closePosition(pos, price); err != nil {
				return models.MarketSnapshot{}, false, "", err
			}
			pos = nil
			metrics, err = o.Store.GetTodayMetrics()
			if err != nil {
				return models.MarketSnapshot{}, false, "", err
			}
			equity = metrics.Equity
		} else if err = o.Store.UpsertPosition(*pos); err != nil {
			return models.MarketSnapshot{}, false, "", err
		}
	}
	// Time-Stop: fechar posições estagnadas que excederam MaxHoldingHours.
	// O executor apenas sinaliza; o orchestrator decide fechar via CloseAll.
	if o.Venue != nil && source == "live" {
		expired, tsErr := o.Venue.CheckTimeStops(ctx, o.Config.Symbol)
		if tsErr != nil {
			log.Printf("time-stop check failed: %v", tsErr)
		}
		for _, ep := range expired {
			log.Printf("time-stop triggered for %s %s (opened: %s)", ep.Symbol, ep.Side, ep.OpenedAt)
			closedPrice, closeErr := o.Venue.CloseAll(ctx, o.Config.Symbol)
			if closeErr != nil {
				log.Printf("time-stop close failed: %v", closeErr)
				continue
			}
			pos = nil
			o.last.OpenPosition = nil
			o.last.Price = decimal.NewFromFloat(closedPrice)
			metrics, err = o.Store.GetTodayMetrics()
			if err != nil {
				return models.MarketSnapshot{}, false, "", err
			}
			equity = metrics.Equity
			log.Printf("time-stop closed at %.2f, equity updated to %s", closedPrice, equity.String())
		}
	}

	// Scale-Out: realizar lucro parcial (50%) quando preço atinge 1.5R.
	// O executor atualiza a posição local e move o stop para breakeven.
	if o.Venue != nil && source == "live" && pos != nil {
		dEntry := pos.EntryPrice
		dSL := pos.StopLoss
		dTP := pos.TakeProfit
		if dSL.IsPositive() && dTP.IsPositive() {
			riskPerUnit := dEntry.Sub(dSL).Abs()
			if riskPerUnit.IsPositive() {
				targetReturn := riskPerUnit.Mul(decimal.NewFromFloat(1.5))
				dPrice := decimal.NewFromFloat(price)
				var currentReturn decimal.Decimal
				if pos.Side == "LONG" {
					currentReturn = dPrice.Sub(dEntry)
				} else {
					currentReturn = dEntry.Sub(dPrice)
				}
				if currentReturn.GreaterThanOrEqual(targetReturn) {
					log.Printf("scale-out triggered: %s >= %s (1.5R) for %s %s",
						currentReturn.String(), targetReturn.String(), pos.Symbol, pos.Side)
					if soErr := o.Venue.ScaleOut(ctx, o.Config.Symbol, 0.5, price); soErr != nil {
						log.Printf("scale-out failed: %v", soErr)
					} else {
						// Recarregar posição atualizada pelo executor (size reduzido, stop em breakeven)
						pos, err = o.Store.GetOpenPosition(o.Config.Symbol)
						if err != nil {
							return models.MarketSnapshot{}, false, "", err
						}
						log.Printf("scale-out completed, position updated")
					}
				}
			}
		}
	}

	if source == "live" {
		if err = o.Store.ObserveEquity(equity.InexactFloat64()); err != nil {
			return models.MarketSnapshot{}, false, "", err
		}
		metrics, err = o.Store.GetTodayMetrics()
		if err != nil {
			return models.MarketSnapshot{}, false, "", err
		}
		maxDailyDDThreshold := decimal.NewFromFloat(math.Min(o.Config.MaxDailyDDPct, config.MaxDailyDrawdownPct))
		if metrics.MaxDrawdownPct.GreaterThanOrEqual(maxDailyDDThreshold) {
			if err = o.Store.SetDailyLock(); err != nil {
				return models.MarketSnapshot{}, false, "", err
			}
			state.KillSwitchActive = true
			if o.Venue != nil && pos != nil {
				if _, err = o.Venue.CloseAll(ctx, o.Config.Symbol); err != nil {
					return models.MarketSnapshot{}, false, "", err
				}
				pos, err = o.Store.GetOpenPosition(o.Config.Symbol)
				if err != nil {
					return models.MarketSnapshot{}, false, "", err
				}
				metrics, err = o.Store.GetTodayMetrics()
				if err != nil {
					return models.MarketSnapshot{}, false, "", err
				}
				equity = metrics.Equity
			} else if pos != nil {
				if err = o.closePosition(pos, price); err != nil {
					return models.MarketSnapshot{}, false, "", err
				}
				pos = nil
				metrics, err = o.Store.GetTodayMetrics()
				if err != nil {
					return models.MarketSnapshot{}, false, "", err
				}
				equity = metrics.Equity
			}
		}
	}
	now := o.utcNow()
	mode := "paper"
	if o.Venue != nil {
		mode = o.Venue.Name()
	}
	snap := models.MarketSnapshot{ExecutionMode: mode, MaxLeverage: decimal.NewFromFloat(math.Min(o.Config.MaxLeverage, config.MaxLeverage)), MaxRiskPct: decimal.NewFromFloat(math.Min(o.Config.MaxRiskPct, config.MaxRiskPct)), MaxDailyDDPct: decimal.NewFromFloat(math.Min(o.Config.MaxDailyDDPct, config.MaxDailyDrawdownPct)), Symbol: o.Config.Symbol, Timestamp: now.Format(time.RFC3339Nano), Price: decimal.NewFromFloat(price), Indicators: ind, EquityUSDC: equity, DailyDrawdownPct: metrics.MaxDrawdownPct, CurrentRegime: state.Regime, KillSwitchActive: state.KillSwitchActive, OpenPosition: pos, DataSource: source, Reconciliation: recon, ReconciliationIssues: reconIssues}
	if o.Venue != nil {
		snap.Venue = o.Venue.Name()
	}
	// Microstructure: consume latest L2 orderbook snapshot if available.
	// Non-blocking read: if no new data, keep the last known snapshot.
	// If websocket fails or venue doesn't support it, snap.Microstructure stays
	// nil and the Guardian gracefully skips the microstructure gate (fail-closed).
	if o.orderBookCh != nil {
		select {
		case bookSnap, ok := <-o.orderBookCh:
			if ok {
				o.lastBookSnap = &bookSnap
			}
		default:
		}
	}
	if o.lastBookSnap != nil && len(o.lastBookSnap.Bids) > 0 && len(o.lastBookSnap.Asks) > 0 {
		bestBid := o.lastBookSnap.Bids[0].Price
		bestAsk := o.lastBookSnap.Asks[0].Price
		midPrice := (bestBid + bestAsk) / 2.0
		imbalance := microstructure.ComputeBookImbalance(o.lastBookSnap.Bids, o.lastBookSnap.Asks, midPrice)
		cvd1H, cvd4H := microstructure.CalculateCVD(candles)
		snap.Microstructure = &models.MicrostructureMetrics{
			Symbol:    o.Config.Symbol,
			Timestamp: o.lastBookSnap.Timestamp.UTC().Format(time.RFC3339Nano),
			BestBid:   bestBid,
			BestAsk:   bestAsk,
			MidPrice:  midPrice,
			SpreadBps: imbalance.SpreadBps,
			CVD1H:     cvd1H,
			CVD4H:     cvd4H,
			OrderBook: imbalance,
		}
	}
	if source == "live" {
		snap.FundingRate8hPct = decimal.NewFromFloat(o.feed().FetchFundingRate(ctx, o.Config.Symbol))
		o.lastMarketAt = now
	}
	// Dynamic regime detection: evaluate current market state using indicators.
	// This is additive — it does not replace CurrentRegime (agent-proposed) but
	// provides an independent auto-detected regime for ensemble allocation.
	if o.regimeController != nil {
		fundingF, _ := snap.FundingRate8hPct.Float64()
		regimeInput := risk.MarketRegimeInput{
			ADX14:          ind.ADX14,
			ATR14:          ind.ATR14,
			ATRPercentile:  50.0, // Default percentile; full series needed for accurate calc.
			FundingRatePct: fundingF,
			VolumeZScore:   ind.VolumeZScore,
			EMA9:           ind.EMA9,
			EMA21:          ind.EMA21,
			EMA200:         ind.EMA200,
			IsHighVol:      snap.CurrentRegime == "HIGH_VOL_PAUSE",
		}
		alloc := o.regimeController.EvaluateRegime(regimeInput)
		snap.DynamicRegime = string(alloc.Regime)
	}
	o.last = snap
	if source == "live" && o.Venue == nil {
		if err := o.stepGrid(ctx); err != nil {
			return snap, false, "", err
		}
		snap = o.last
	}
	reason := ""
	if source == "live" {
		switch {
		case ind.RSI14 < 28:
			reason = "RSI_LOW"
		case ind.RSI14 > 72:
			reason = "RSI_HIGH"
		case ind.VolumeZScore > 2:
			reason = "VOLUME_SPIKE"
		case now.Sub(o.LastRegimeUpdate) >= 30*time.Minute:
			reason = "PERIODIC"
		}
	}
	return snap, reason != "", reason, nil
}
func (o *Orchestrator) ApplyProposal(p models.AgentProposal) (models.ProposalResult, error) {
	return o.ApplyProposalWithContext(context.Background(), p)
}

func (o *Orchestrator) ApplyProposalWithContext(ctx context.Context, p models.AgentProposal) (models.ProposalResult, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.applyProposal(ctx, p, false)
}
func (o *Orchestrator) applyProposal(ctx context.Context, p models.AgentProposal, gridEntry bool) (models.ProposalResult, error) {
	p.Leverage = risk.ClampLeverageDecimal(o.Config, p.Leverage)
	state, err := o.Store.GetState()
	if err != nil {
		return models.ProposalResult{}, err
	}
	metrics, err := o.Store.GetTodayMetrics()
	if err != nil {
		return models.ProposalResult{}, err
	}
	if err := o.refreshSnapshot(); err != nil {
		return models.ProposalResult{}, err
	}
	result := risk.Evaluate(ctx, o.Config, state, metrics, o.last, p)
	if o.last.DataSource != "live" || time.Since(o.lastMarketAt) > time.Minute {
		result = models.ProposalResult{RejectionReason: "live market data unavailable or stale"}
	}
	if result.Approved && p.ProposedAction == "SET_GRID" && o.Venue != nil {
		result = models.ProposalResult{RejectionReason: "grid execution is paper-only until venue orders are reconciled per level"}
	}
	if result.Approved && p.ProposedAction == "SET_GRID" && o.Venue == nil {
		if existing, e := o.Store.GetOpenPosition(p.Symbol); e != nil {
			return models.ProposalResult{}, e
		} else if existing != nil {
			result = models.ProposalResult{RejectionReason: "position already open"}
		} else {
			priceF, _ := o.last.Price.Float64()
			buys, sells := indicators.CalculateGridLevels(priceF, p.GridSpreadBps, 5)
			grid := &models.GridPlan{Proposal: p}
			for i := range buys {
				grid.Levels = append(grid.Levels, models.GridLevel{Price: decimal.NewFromFloat(buys[i]), Side: "LONG"}, models.GridLevel{Price: decimal.NewFromFloat(sells[i]), Side: "SHORT"})
			}
			if err := o.Store.SaveGrid(grid); err != nil {
				return models.ProposalResult{}, err
			}
		}
	}
	if result.Approved && !gridEntry && p.ProposedAction != "SET_GRID" && p.ProposedAction != "HOLD" {
		if err := o.Store.SaveGrid(nil); err != nil {
			return models.ProposalResult{}, err
		}
	}
	if result.Approved && (p.ProposedAction == "OPEN_LONG" || p.ProposedAction == "OPEN_SHORT") {
		existing, e := o.Store.GetOpenPosition(p.Symbol)
		if e != nil {
			return models.ProposalResult{}, e
		}
		if existing != nil {
			result = models.ProposalResult{RejectionReason: "position already open"}
		} else {
			side := "LONG"
			if p.ProposedAction == "OPEN_SHORT" {
				side = "SHORT"
			}
			// Reserve the risk budget for entry/exit fees and adverse simulated slippage.
			dEntry := o.last.Price.Mul(decimal.RequireFromString("1.0002"))
			dExit := result.StopLossPrice.Mul(decimal.RequireFromString("0.9998"))
			if side == "SHORT" {
				dEntry = o.last.Price.Mul(decimal.RequireFromString("0.9998"))
				dExit = result.StopLossPrice.Mul(decimal.RequireFromString("1.0002"))
			}
			dLossPerUnit := dEntry.Sub(dExit).Abs().Add(dEntry.Add(dExit).Mul(decimal.RequireFromString("0.0005")))
			lossF, _ := dLossPerUnit.Float64()
			if lossF <= 0 || math.IsInf(lossF, 0) || math.IsNaN(lossF) {
				result = models.ProposalResult{RejectionReason: "invalid stop risk"}
			} else {
				dMaxNotional := o.last.EquityUSDC.Mul(p.RiskPct).Div(decimal.NewFromInt(100)).Div(dLossPerUnit).Mul(dEntry)
				if result.PositionSizeUSD.GreaterThan(dMaxNotional) {
					result.PositionSizeUSD = dMaxNotional
				}
			}
			if !result.Approved {
				return result, nil
			}
			if o.Venue != nil {
				var pos models.Position
				e := o.Venue.Preflight(ctx, p.Symbol)
				if e == nil {
					pos, e = o.Venue.Open(ctx, o.last, p, result)
				}
				if e != nil {
					result = models.ProposalResult{RejectionReason: "venue: " + e.Error()}
				} else {
					result.PositionSizeUSD = pos.NotionalUSD
					result.ExecutedAction = p.ProposedAction
					o.last.OpenPosition = &pos
				}
			} else {
				priceF, _ := o.last.Price.Float64()
				sizeF, _ := result.PositionSizeUSD.Float64()
				levF, _ := p.Leverage.Float64()
				slF, _ := result.StopLossPrice.Float64()
				tpF, _ := result.TakeProfitPrice.Float64()
				pos, e := o.Adapter.ExecuteOrder(p.Symbol, side, priceF, sizeF, levF, slF, tpF)
				if e != nil {
					result = models.ProposalResult{RejectionReason: e.Error()}
				} else if e = o.Store.CommitPosition(pos, pos.RealizedPnL.InexactFloat64()); e != nil {
					return models.ProposalResult{}, e
				}
			}
		}
	}
	if result.Approved && p.ProposedAction == "CLOSE_ALL" {
		if o.Venue != nil {
			mark, e := o.Venue.CloseAll(ctx, p.Symbol)
			if e != nil {
				result = models.ProposalResult{RejectionReason: "venue close: " + e.Error()}
			} else {
				o.last.Price = decimal.NewFromFloat(mark)
				o.last.OpenPosition = nil
				result.ExecutedAction = "CLOSE_ALL"
			}
		} else {
			pos, e := o.Store.GetOpenPosition(p.Symbol)
			if e != nil {
				return models.ProposalResult{}, e
			}
			closePriceF, _ := o.last.Price.Float64()
				if e = o.closePosition(pos, closePriceF); e != nil {
				return models.ProposalResult{}, e
			}
		}
	}
	if result.Approved {
		if p.ProposedAction != "CLOSE_ALL" {
			levF, _ := p.Leverage.Float64()
			riskF, _ := p.RiskPct.Float64()
			if err = o.Store.UpdateState(p.Regime, levF, riskF, p.GridSpreadBps); err != nil {
				return models.ProposalResult{}, err
			}
		}
		if err := o.refreshSnapshot(); err != nil {
			return models.ProposalResult{}, err
		}
		o.LastRegimeUpdate = o.utcNow()
	}
	if err = o.Store.RecordDecision(models.AgentDecisionRecord{Timestamp: o.utcNow().Format(time.RFC3339Nano), Proposal: p, Result: result}); err != nil {
		return models.ProposalResult{}, fmt.Errorf("record decision: %w", err)
	}
	return result, nil
}
func (o *Orchestrator) Kill() error {
	return o.KillWithContext(context.Background())
}

func (o *Orchestrator) KillWithContext(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.Store.SetKillSwitch(true); err != nil {
		return err
	}
	o.last.KillSwitchActive = true
	if err := o.Store.SaveGrid(nil); err != nil {
		return err
	}
	if o.Venue != nil {
		pos, err := o.Store.GetOpenPosition(o.Config.Symbol)
		if err != nil {
			return err
		}
		if pos != nil {
			if _, err := o.Venue.CloseAll(ctx, o.Config.Symbol); err != nil {
				return err
			}
			o.last.OpenPosition = nil
		} else if err := o.Venue.CancelAll(ctx, o.Config.Symbol); err != nil {
			return err
		}
		return nil
	}
	pos, err := o.Store.GetOpenPosition(o.Config.Symbol)
	if err != nil || pos == nil {
		return err
	}
	if o.last.DataSource != "live" || o.utcNow().Sub(o.lastMarketAt) > time.Minute {
		return errors.New("kill switch active; cannot close position without a fresh live price")
	}
	closePriceF, _ := o.last.Price.Float64()
	if err := o.closePosition(pos, closePriceF); err != nil {
		return err
	}
	o.last.OpenPosition = nil
	metrics, err := o.Store.GetTodayMetrics()
	if err != nil {
		return err
	}
	o.last.EquityUSDC = metrics.Equity
	o.last.DailyDrawdownPct = metrics.MaxDrawdownPct
	return nil
}

// refreshSnapshot prevents back-to-back proposals from sizing against old cash.
// The market price and timestamp retain the age of the last successful fetch.
func (o *Orchestrator) refreshSnapshot() error {
	state, err := o.Store.GetState()
	if err != nil {
		return err
	}
	metrics, err := o.Store.GetTodayMetrics()
	if err != nil {
		return err
	}
	pos, err := o.Store.GetOpenPosition(o.Config.Symbol)
	if err != nil {
		return err
	}
	equity := metrics.Equity
	if pos != nil && o.last.DataSource == "live" {
		if o.Venue == nil {
			// Venue equity already includes unrealized PnL.
			priceF, _ := o.last.Price.Float64()
			unrealizedF := o.Adapter.CalcUnrealizedPnL(*pos, priceF)
			pos.UnrealizedPnL = decimal.NewFromFloat(unrealizedF)
			equity = equity.Add(decimal.NewFromFloat(unrealizedF))
		}
	}
	o.last.OpenPosition = pos
	o.last.EquityUSDC = equity
	o.last.CurrentRegime = state.Regime
	o.last.KillSwitchActive = state.KillSwitchActive
	o.last.DailyDrawdownPct = metrics.MaxDrawdownPct
	return nil
}
