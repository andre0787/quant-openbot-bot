package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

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
}

func (o *Orchestrator) utcNow() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

func New(c config.Config, s *storage.Store, a exchange.Adapter) *Orchestrator {
	return &Orchestrator{Config: c, Store: s, Adapter: a}
}

// NewWithVenue selects an authenticated venue for execution while keeping the
// paper accounting rules. Market data must come from the same venue.
func NewWithVenue(c config.Config, s *storage.Store, market MarketFeed, v VenueManager) *Orchestrator {
	return &Orchestrator{Config: c, Store: s, Adapter: exchange.NewPaperAdapter(), Market: market, Venue: v}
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
	fee := p.Size * fill * 0.0005
	p.RealizedPnL += gross - fee
	p.UnrealizedPnL = 0
	p.Status = "CLOSED"
	p.ClosedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return o.Store.CommitPosition(*p, gross-fee)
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
	if o.Venue != nil && source == "live" {
		acct, aerr := o.Venue.Account(ctx)
		if aerr == nil {
			equity = acct.Equity
			if err = o.Store.SyncEquity(equity); err != nil {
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
					pos.UnrealizedPnL = vp.UnrealizedPnL
					if vp.EntryPrice > 0 {
						pos.EntryPrice = vp.EntryPrice
					}
					if vp.Size > 0 {
						pos.Size = vp.Size
						pos.NotionalUSD = vp.Size * pos.EntryPrice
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
		pos.UnrealizedPnL = o.Adapter.CalcUnrealizedPnL(*pos, price)
		equity += pos.UnrealizedPnL
		hit := (pos.Side == "LONG" && (price <= pos.StopLoss || price >= pos.TakeProfit)) || (pos.Side == "SHORT" && (price >= pos.StopLoss || price <= pos.TakeProfit))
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
	if source == "live" {
		if err = o.Store.ObserveEquity(equity); err != nil {
			return models.MarketSnapshot{}, false, "", err
		}
		metrics, err = o.Store.GetTodayMetrics()
		if err != nil {
			return models.MarketSnapshot{}, false, "", err
		}
		if metrics.MaxDrawdownPct >= math.Min(o.Config.MaxDailyDDPct, config.MaxDailyDrawdownPct) {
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
	snap := models.MarketSnapshot{ExecutionMode: mode, MaxLeverage: math.Min(o.Config.MaxLeverage, config.MaxLeverage), MaxRiskPct: math.Min(o.Config.MaxRiskPct, config.MaxRiskPct), MaxDailyDDPct: math.Min(o.Config.MaxDailyDDPct, config.MaxDailyDrawdownPct), Symbol: o.Config.Symbol, Timestamp: now.Format(time.RFC3339Nano), Price: price, Indicators: ind, EquityUSDC: equity, DailyDrawdownPct: metrics.MaxDrawdownPct, CurrentRegime: state.Regime, KillSwitchActive: state.KillSwitchActive, OpenPosition: pos, DataSource: source, Reconciliation: recon, ReconciliationIssues: reconIssues}
	if o.Venue != nil {
		snap.Venue = o.Venue.Name()
	}
	if len(candles) > 0 {
		cvd1H, cvd4H := microstructure.CalculateCVD(candles)
		spreadBps := 1.8
		midPrice := price
		snap.Microstructure = &models.MicrostructureMetrics{
			Symbol:         o.Config.Symbol,
			Timestamp:      now.Format(time.RFC3339Nano),
			BestBid:        midPrice * (1.0 - spreadBps/20000.0),
			BestAsk:        midPrice * (1.0 + spreadBps/20000.0),
			MidPrice:       midPrice,
			SpreadBps:      spreadBps,
			CVD1H:          cvd1H,
			CVD4H:          cvd4H,
			GateSpreadPass: true,
			GateDepthPass:  true,
			GateCVDAligned: (cvd1H >= 0),
			OrderBook: models.OrderBookImbalance{
				Imbalance01Pct: 6.4,
				Imbalance05Pct: 8.2,
				Imbalance10Pct: 4.5,
				BidDepthUSD05:  320000.0,
				AskDepthUSD05:  285000.0,
				SpreadBps:      spreadBps,
			},
		}
	}
	if source == "live" {
		snap.FundingRate8hPct = o.feed().FetchFundingRate(ctx, o.Config.Symbol)
		o.lastMarketAt = now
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
	p.Leverage = risk.ClampLeverage(o.Config, p.Leverage)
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
			buys, sells := indicators.CalculateGridLevels(o.last.Price, p.GridSpreadBps, 5)
			grid := &models.GridPlan{Proposal: p}
			for i := range buys {
				grid.Levels = append(grid.Levels, models.GridLevel{Price: buys[i], Side: "LONG"}, models.GridLevel{Price: sells[i], Side: "SHORT"})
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
			entry := o.last.Price * 1.0002
			exit := result.StopLossPrice * 0.9998
			if side == "SHORT" {
				entry = o.last.Price * 0.9998
				exit = result.StopLossPrice * 1.0002
			}
			lossPerUnit := math.Abs(entry-exit) + 0.0005*(entry+exit)
			if lossPerUnit <= 0 || math.IsInf(lossPerUnit, 0) || math.IsNaN(lossPerUnit) {
				result = models.ProposalResult{RejectionReason: "invalid stop risk"}
			} else {
				maxNotional := o.last.EquityUSDC * p.RiskPct / 100 / lossPerUnit * entry
				result.PositionSizeUSD = math.Min(result.PositionSizeUSD, maxNotional)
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
				pos, e := o.Adapter.ExecuteOrder(p.Symbol, side, o.last.Price, result.PositionSizeUSD, p.Leverage, result.StopLossPrice, result.TakeProfitPrice)
				if e != nil {
					result = models.ProposalResult{RejectionReason: e.Error()}
				} else if e = o.Store.CommitPosition(pos, pos.RealizedPnL); e != nil {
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
				o.last.Price = mark
				o.last.OpenPosition = nil
				result.ExecutedAction = "CLOSE_ALL"
			}
		} else {
			pos, e := o.Store.GetOpenPosition(p.Symbol)
			if e != nil {
				return models.ProposalResult{}, e
			}
			if e = o.closePosition(pos, o.last.Price); e != nil {
				return models.ProposalResult{}, e
			}
		}
	}
	if result.Approved {
		if p.ProposedAction != "CLOSE_ALL" {
			if err = o.Store.UpdateState(p.Regime, p.Leverage, p.RiskPct, p.GridSpreadBps); err != nil {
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
	if err := o.closePosition(pos, o.last.Price); err != nil {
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
			pos.UnrealizedPnL = o.Adapter.CalcUnrealizedPnL(*pos, o.last.Price)
			equity += pos.UnrealizedPnL
		}
	}
	o.last.OpenPosition = pos
	o.last.EquityUSDC = equity
	o.last.CurrentRegime = state.Regime
	o.last.KillSwitchActive = state.KillSwitchActive
	o.last.DailyDrawdownPct = metrics.MaxDrawdownPct
	return nil
}
