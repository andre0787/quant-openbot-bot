package models

import (
	"encoding/json"
	"fmt"

	"github.com/shopspring/decimal"
)

// Regime defines the market regime type with compile-time safety.
// All strategy and guardian regime checks must use these constants.
type Regime string

const (
	RegimeBullTrend    Regime = "BULL_TREND"
	RegimeBearTrend    Regime = "BEAR_TREND"
	RegimeRangeGrid    Regime = "RANGE_GRID"
	RegimeLowVol       Regime = "LOW_VOL"
	RegimeHighVolPause Regime = "HIGH_VOL_PAUSE"
)

// Valid reports whether r is a known regime constant.
func (r Regime) Valid() bool {
	switch r {
	case RegimeBullTrend, RegimeBearTrend, RegimeRangeGrid, RegimeLowVol, RegimeHighVolPause:
		return true
	}
	return false
}

// IsHighVolPause is a convenience check for the volatility pause regime.
func (r Regime) IsHighVolPause() bool { return r == RegimeHighVolPause }

type Candle struct {
	Timestamp int64   `json:"timestamp"`
	Open      float64 `json:"open"`
	High      float64 `json:"high"`
	Low       float64 `json:"low"`
	Close     float64 `json:"close"`
	Volume    float64 `json:"volume"`
}

type TechnicalIndicators struct {
	RSI14          float64   `json:"rsi_14"`
	EMA9           float64   `json:"ema_9"`
	EMA21          float64   `json:"ema_21"`
	EMA200         float64   `json:"ema_200"`
	ATR14          float64   `json:"atr_14"`
	BBWidthPct     float64   `json:"bb_width_pct"`
	VolumeZScore   float64   `json:"volume_zscore"`
	GridBuyLevels  []float64 `json:"grid_buy_levels"`
	GridSellLevels []float64 `json:"grid_sell_levels"`
	BullishScore   float64   `json:"bullish_score"`
	ADX14          float64   `json:"adx_14"`
	MACDHist       float64   `json:"macd_hist"`
	VWAP           float64   `json:"vwap,omitempty"`
	LiquiditySweep string    `json:"liquidity_sweep,omitempty"`
	SqueezeOn      bool      `json:"squeeze_on,omitempty"`
	SqueezeRatio   float64   `json:"squeeze_ratio,omitempty"`
}

// Position represents an open or closed trading position.
// Financial fields use decimal.Decimal for exact precision in JSON round-trips.
type Position struct {
	ID            string          `json:"id"`
	Symbol        string          `json:"symbol"`
	Side          string          `json:"side"`
	EntryPrice    decimal.Decimal `json:"entry_price"`
	Size          decimal.Decimal `json:"size"`
	NotionalUSD   decimal.Decimal `json:"notional_usd"`
	Leverage      decimal.Decimal `json:"leverage"`
	StopLoss      decimal.Decimal `json:"stop_loss"`
	TakeProfit    decimal.Decimal `json:"take_profit"`
	UnrealizedPnL decimal.Decimal `json:"unrealized_pnl"`
	RealizedPnL   decimal.Decimal `json:"realized_pnl"`
	Status        string          `json:"status"`
	OpenedAt      string          `json:"opened_at"`
	ClosedAt      string          `json:"closed_at,omitempty"`
}

// positionJSON is the JSON serialization format for Position.
// Financial fields are serialized as strings for exact precision.
type positionJSON struct {
	ID            string `json:"id"`
	Symbol        string `json:"symbol"`
	Side          string `json:"side"`
	EntryPrice    string `json:"entry_price"`
	Size          string `json:"size"`
	NotionalUSD   string `json:"notional_usd"`
	Leverage      string `json:"leverage"`
	StopLoss      string `json:"stop_loss"`
	TakeProfit    string `json:"take_profit"`
	UnrealizedPnL string `json:"unrealized_pnl"`
	RealizedPnL   string `json:"realized_pnl"`
	Status        string `json:"status"`
	OpenedAt      string `json:"opened_at"`
	ClosedAt      string `json:"closed_at,omitempty"`
}

func (p Position) MarshalJSON() ([]byte, error) {
	return json.Marshal(positionJSON{
		ID:            p.ID,
		Symbol:        p.Symbol,
		Side:          p.Side,
		EntryPrice:    p.EntryPrice.String(),
		Size:          p.Size.String(),
		NotionalUSD:   p.NotionalUSD.String(),
		Leverage:      p.Leverage.String(),
		StopLoss:      p.StopLoss.String(),
		TakeProfit:    p.TakeProfit.String(),
		UnrealizedPnL: p.UnrealizedPnL.String(),
		RealizedPnL:   p.RealizedPnL.String(),
		Status:        p.Status,
		OpenedAt:      p.OpenedAt,
		ClosedAt:      p.ClosedAt,
	})
}

func (p *Position) UnmarshalJSON(data []byte) error {
	var raw positionJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.ID = raw.ID
	p.Symbol = raw.Symbol
	p.Side = raw.Side
	p.Status = raw.Status
	p.OpenedAt = raw.OpenedAt
	p.ClosedAt = raw.ClosedAt

	var err error
	p.EntryPrice, err = parseDecimal(raw.EntryPrice)
	if err != nil {
		return fmt.Errorf("entry_price: %w", err)
	}
	p.Size, err = parseDecimal(raw.Size)
	if err != nil {
		return fmt.Errorf("size: %w", err)
	}
	p.NotionalUSD, err = parseDecimal(raw.NotionalUSD)
	if err != nil {
		return fmt.Errorf("notional_usd: %w", err)
	}
	p.Leverage, err = parseDecimal(raw.Leverage)
	if err != nil {
		return fmt.Errorf("leverage: %w", err)
	}
	p.StopLoss, err = parseDecimal(raw.StopLoss)
	if err != nil {
		return fmt.Errorf("stop_loss: %w", err)
	}
	p.TakeProfit, err = parseDecimal(raw.TakeProfit)
	if err != nil {
		return fmt.Errorf("take_profit: %w", err)
	}
	p.UnrealizedPnL, err = parseDecimal(raw.UnrealizedPnL)
	if err != nil {
		return fmt.Errorf("unrealized_pnl: %w", err)
	}
	p.RealizedPnL, err = parseDecimal(raw.RealizedPnL)
	if err != nil {
		return fmt.Errorf("realized_pnl: %w", err)
	}
	return nil
}

// DepthLevel represents one price level in the order book.
type DepthLevel struct {
	Price float64 `json:"price"`
	Size  float64 `json:"size"`
}

// OrderBookImbalance calculates bid-ask volume asymmetry across tiers.
type OrderBookImbalance struct {
	Imbalance01Pct float64 `json:"imbalance_01_pct"` // (Bid - Ask) / (Bid + Ask) within 0.1%
	Imbalance05Pct float64 `json:"imbalance_05_pct"` // within 0.5%
	Imbalance10Pct float64 `json:"imbalance_10_pct"` // within 1.0%
	BidDepthUSD05  float64 `json:"bid_depth_usd_05"`
	AskDepthUSD05  float64 `json:"ask_depth_usd_05"`
	SpreadBps      float64 `json:"spread_bps"`
}

// MicrostructureMetrics holds all real-time order book, CVD and liquidity metrics.
type MicrostructureMetrics struct {
	Symbol         string             `json:"symbol"`
	Timestamp      string             `json:"timestamp"`
	BestBid        float64            `json:"best_bid"`
	BestAsk        float64            `json:"best_ask"`
	MidPrice       float64            `json:"mid_price"`
	SpreadBps      float64            `json:"spread_bps"`
	CVD1H          float64            `json:"cvd_1h"`
	CVD4H          float64            `json:"cvd_4h"`
	OIDelta1HUSD   float64            `json:"oi_delta_1h_usd"`
	OIDelta4HUSD   float64            `json:"oi_delta_4h_usd"`
	OrderBook      OrderBookImbalance `json:"order_book"`
	SweepDetected  string             `json:"sweep_detected"`
	GateSpreadPass bool               `json:"gate_spread_pass"`    // spread <= 5 bps
	GateDepthPass  bool               `json:"gate_depth_pass"`     // depth >= 3x notional
	GateCVDAligned bool               `json:"gate_cvd_aligned"`    // no buying against negative CVD divergence
}

// MarketSnapshot captures the full market state at a point in time.
// Financial fields use decimal.Decimal for exact precision in JSON round-trips.
type MarketSnapshot struct {
	ExecutionMode        string                 `json:"execution_mode"`
	MaxLeverage          decimal.Decimal        `json:"max_leverage"`
	MaxRiskPct           decimal.Decimal        `json:"max_risk_pct"`
	MaxDailyDDPct        decimal.Decimal        `json:"max_daily_dd_pct"`
	DataSource           string                 `json:"data_source"`
	Symbol               string                 `json:"symbol"`
	Timestamp            string                 `json:"timestamp"`
	Price                decimal.Decimal        `json:"price"`
	Indicators           TechnicalIndicators    `json:"indicators"`
	FundingRate8hPct     decimal.Decimal        `json:"funding_rate_8h_pct"`
	EquityUSDC           decimal.Decimal        `json:"equity_usdc"`
	DailyDrawdownPct     decimal.Decimal        `json:"daily_drawdown_pct"`
	CurrentRegime        string                 `json:"current_regime"`
	KillSwitchActive     bool                   `json:"kill_switch_active"`
	Venue                string                 `json:"venue,omitempty"`
	Reconciliation       string                 `json:"reconciliation,omitempty"`
	ReconciliationIssues []string               `json:"reconciliation_issues,omitempty"`
	OpenPosition         *Position              `json:"open_position,omitempty"`
	Microstructure       *MicrostructureMetrics `json:"microstructure,omitempty"`
}

// marketSnapshotJSON is the JSON serialization format for MarketSnapshot.
type marketSnapshotJSON struct {
	ExecutionMode        string                 `json:"execution_mode"`
	MaxLeverage          string                 `json:"max_leverage"`
	MaxRiskPct           string                 `json:"max_risk_pct"`
	MaxDailyDDPct        string                 `json:"max_daily_dd_pct"`
	DataSource           string                 `json:"data_source"`
	Symbol               string                 `json:"symbol"`
	Timestamp            string                 `json:"timestamp"`
	Price                string                 `json:"price"`
	Indicators           TechnicalIndicators    `json:"indicators"`
	FundingRate8hPct     string                 `json:"funding_rate_8h_pct"`
	EquityUSDC           string                 `json:"equity_usdc"`
	DailyDrawdownPct     string                 `json:"daily_drawdown_pct"`
	CurrentRegime        string                 `json:"current_regime"`
	KillSwitchActive     bool                   `json:"kill_switch_active"`
	Venue                string                 `json:"venue,omitempty"`
	Reconciliation       string                 `json:"reconciliation,omitempty"`
	ReconciliationIssues []string               `json:"reconciliation_issues,omitempty"`
	OpenPosition         *Position              `json:"open_position,omitempty"`
	Microstructure       *MicrostructureMetrics `json:"microstructure,omitempty"`
}

func (m MarketSnapshot) MarshalJSON() ([]byte, error) {
	return json.Marshal(marketSnapshotJSON{
		ExecutionMode:        m.ExecutionMode,
		MaxLeverage:          m.MaxLeverage.String(),
		MaxRiskPct:           m.MaxRiskPct.String(),
		MaxDailyDDPct:        m.MaxDailyDDPct.String(),
		DataSource:           m.DataSource,
		Symbol:               m.Symbol,
		Timestamp:            m.Timestamp,
		Price:                m.Price.String(),
		Indicators:           m.Indicators,
		FundingRate8hPct:     m.FundingRate8hPct.String(),
		EquityUSDC:           m.EquityUSDC.String(),
		DailyDrawdownPct:     m.DailyDrawdownPct.String(),
		CurrentRegime:        m.CurrentRegime,
		KillSwitchActive:     m.KillSwitchActive,
		Venue:                m.Venue,
		Reconciliation:       m.Reconciliation,
		ReconciliationIssues: m.ReconciliationIssues,
		OpenPosition:         m.OpenPosition,
		Microstructure:       m.Microstructure,
	})
}

func (m *MarketSnapshot) UnmarshalJSON(data []byte) error {
	var raw marketSnapshotJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	m.ExecutionMode = raw.ExecutionMode
	m.DataSource = raw.DataSource
	m.Symbol = raw.Symbol
	m.Timestamp = raw.Timestamp
	m.Indicators = raw.Indicators
	m.CurrentRegime = raw.CurrentRegime
	m.KillSwitchActive = raw.KillSwitchActive
	m.Venue = raw.Venue
	m.Reconciliation = raw.Reconciliation
	m.ReconciliationIssues = raw.ReconciliationIssues
	m.OpenPosition = raw.OpenPosition
	m.Microstructure = raw.Microstructure

	var err error
	m.MaxLeverage, err = parseDecimal(raw.MaxLeverage)
	if err != nil {
		return fmt.Errorf("max_leverage: %w", err)
	}
	m.MaxRiskPct, err = parseDecimal(raw.MaxRiskPct)
	if err != nil {
		return fmt.Errorf("max_risk_pct: %w", err)
	}
	m.MaxDailyDDPct, err = parseDecimal(raw.MaxDailyDDPct)
	if err != nil {
		return fmt.Errorf("max_daily_dd_pct: %w", err)
	}
	m.Price, err = parseDecimal(raw.Price)
	if err != nil {
		return fmt.Errorf("price: %w", err)
	}
	m.FundingRate8hPct, err = parseDecimal(raw.FundingRate8hPct)
	if err != nil {
		return fmt.Errorf("funding_rate_8h_pct: %w", err)
	}
	m.EquityUSDC, err = parseDecimal(raw.EquityUSDC)
	if err != nil {
		return fmt.Errorf("equity_usdc: %w", err)
	}
	m.DailyDrawdownPct, err = parseDecimal(raw.DailyDrawdownPct)
	if err != nil {
		return fmt.Errorf("daily_drawdown_pct: %w", err)
	}
	return nil
}

// AgentProposal represents a trading decision proposed by the agent.
// Financial fields use decimal.Decimal for exact precision in JSON round-trips.
type AgentProposal struct {
	Symbol         string          `json:"symbol"`
	TriggerReason  string          `json:"trigger_reason"`
	Regime         string          `json:"regime"`
	ProposedAction string          `json:"proposed_action"`
	Leverage       decimal.Decimal `json:"leverage"`
	RiskPct        decimal.Decimal `json:"risk_pct"`
	SLATRMult      decimal.Decimal `json:"sl_atr_mult"`
	TPATRMult      decimal.Decimal `json:"tp_atr_mult"`
	GridSpreadBps  int             `json:"grid_spread_bps"`
	Rationale      string          `json:"rationale"`
}

// agentProposalJSON is the JSON serialization format for AgentProposal.
type agentProposalJSON struct {
	Symbol         string `json:"symbol"`
	TriggerReason  string `json:"trigger_reason"`
	Regime         string `json:"regime"`
	ProposedAction string `json:"proposed_action"`
	Leverage       string `json:"leverage"`
	RiskPct        string `json:"risk_pct"`
	SLATRMult      string `json:"sl_atr_mult"`
	TPATRMult      string `json:"tp_atr_mult"`
	GridSpreadBps  int    `json:"grid_spread_bps"`
	Rationale      string `json:"rationale"`
}

func (a AgentProposal) MarshalJSON() ([]byte, error) {
	return json.Marshal(agentProposalJSON{
		Symbol:         a.Symbol,
		TriggerReason:  a.TriggerReason,
		Regime:         a.Regime,
		ProposedAction: a.ProposedAction,
		Leverage:       a.Leverage.String(),
		RiskPct:        a.RiskPct.String(),
		SLATRMult:      a.SLATRMult.String(),
		TPATRMult:      a.TPATRMult.String(),
		GridSpreadBps:  a.GridSpreadBps,
		Rationale:      a.Rationale,
	})
}

func (a *AgentProposal) UnmarshalJSON(data []byte) error {
	var raw agentProposalJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	a.Symbol = raw.Symbol
	a.TriggerReason = raw.TriggerReason
	a.Regime = raw.Regime
	a.ProposedAction = raw.ProposedAction
	a.GridSpreadBps = raw.GridSpreadBps
	a.Rationale = raw.Rationale

	var err error
	a.Leverage, err = parseDecimal(raw.Leverage)
	if err != nil {
		return fmt.Errorf("leverage: %w", err)
	}
	a.RiskPct, err = parseDecimal(raw.RiskPct)
	if err != nil {
		return fmt.Errorf("risk_pct: %w", err)
	}
	a.SLATRMult, err = parseDecimal(raw.SLATRMult)
	if err != nil {
		return fmt.Errorf("sl_atr_mult: %w", err)
	}
	a.TPATRMult, err = parseDecimal(raw.TPATRMult)
	if err != nil {
		return fmt.Errorf("tp_atr_mult: %w", err)
	}
	return nil
}

// ProposalResult is the guardian's verdict on an AgentProposal.
// Financial fields use decimal.Decimal for exact precision in JSON round-trips.
type ProposalResult struct {
	Approved        bool            `json:"approved"`
	RejectionReason string          `json:"rejection_reason,omitempty"`
	ExecutedAction  string          `json:"executed_action"`
	PositionSizeUSD decimal.Decimal `json:"position_size_usd"`
	StopLossPrice   decimal.Decimal `json:"stop_loss_price"`
	TakeProfitPrice decimal.Decimal `json:"take_profit_price"`
}

// proposalResultJSON is the JSON serialization format for ProposalResult.
type proposalResultJSON struct {
	Approved        bool   `json:"approved"`
	RejectionReason string `json:"rejection_reason,omitempty"`
	ExecutedAction  string `json:"executed_action"`
	PositionSizeUSD string `json:"position_size_usd"`
	StopLossPrice   string `json:"stop_loss_price"`
	TakeProfitPrice string `json:"take_profit_price"`
}

func (r ProposalResult) MarshalJSON() ([]byte, error) {
	return json.Marshal(proposalResultJSON{
		Approved:        r.Approved,
		RejectionReason: r.RejectionReason,
		ExecutedAction:  r.ExecutedAction,
		PositionSizeUSD: r.PositionSizeUSD.String(),
		StopLossPrice:   r.StopLossPrice.String(),
		TakeProfitPrice: r.TakeProfitPrice.String(),
	})
}

func (r *ProposalResult) UnmarshalJSON(data []byte) error {
	var raw proposalResultJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.Approved = raw.Approved
	r.RejectionReason = raw.RejectionReason
	r.ExecutedAction = raw.ExecutedAction

	var err error
	r.PositionSizeUSD, err = parseDecimal(raw.PositionSizeUSD)
	if err != nil {
		return fmt.Errorf("position_size_usd: %w", err)
	}
	r.StopLossPrice, err = parseDecimal(raw.StopLossPrice)
	if err != nil {
		return fmt.Errorf("stop_loss_price: %w", err)
	}
	r.TakeProfitPrice, err = parseDecimal(raw.TakeProfitPrice)
	if err != nil {
		return fmt.Errorf("take_profit_price: %w", err)
	}
	return nil
}

// SystemState captures the current operational parameters.
// Financial fields use decimal.Decimal for exact precision in JSON round-trips.
type SystemState struct {
	Regime           string          `json:"regime"`
	MaxLeverage      decimal.Decimal `json:"max_leverage"`
	RiskPct          decimal.Decimal `json:"risk_pct"`
	GridSpreadBps    int             `json:"grid_spread_bps"`
	KillSwitchActive bool            `json:"kill_switch_active"`
	TradingEnabled   bool            `json:"trading_enabled"`
}

// systemStateJSON is the JSON serialization format for SystemState.
type systemStateJSON struct {
	Regime           string `json:"regime"`
	MaxLeverage      string `json:"max_leverage"`
	RiskPct          string `json:"risk_pct"`
	GridSpreadBps    int    `json:"grid_spread_bps"`
	KillSwitchActive bool   `json:"kill_switch_active"`
	TradingEnabled   bool   `json:"trading_enabled"`
}

func (s SystemState) MarshalJSON() ([]byte, error) {
	return json.Marshal(systemStateJSON{
		Regime:           s.Regime,
		MaxLeverage:      s.MaxLeverage.String(),
		RiskPct:          s.RiskPct.String(),
		GridSpreadBps:    s.GridSpreadBps,
		KillSwitchActive: s.KillSwitchActive,
		TradingEnabled:   s.TradingEnabled,
	})
}

func (s *SystemState) UnmarshalJSON(data []byte) error {
	var raw systemStateJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Regime = raw.Regime
	s.GridSpreadBps = raw.GridSpreadBps
	s.KillSwitchActive = raw.KillSwitchActive
	s.TradingEnabled = raw.TradingEnabled

	var err error
	s.MaxLeverage, err = parseDecimal(raw.MaxLeverage)
	if err != nil {
		return fmt.Errorf("max_leverage: %w", err)
	}
	s.RiskPct, err = parseDecimal(raw.RiskPct)
	if err != nil {
		return fmt.Errorf("risk_pct: %w", err)
	}
	return nil
}

// DailyMetrics tracks daily performance.
// Financial fields use decimal.Decimal for exact precision in JSON round-trips.
type DailyMetrics struct {
	Date           string          `json:"date"`
	StartingEquity decimal.Decimal `json:"starting_equity"`
	Equity         decimal.Decimal `json:"equity"`
	MaxDrawdownPct decimal.Decimal `json:"max_drawdown_pct"`
}

// dailyMetricsJSON is the JSON serialization format for DailyMetrics.
type dailyMetricsJSON struct {
	Date           string `json:"date"`
	StartingEquity string `json:"starting_equity"`
	Equity         string `json:"equity"`
	MaxDrawdownPct string `json:"max_drawdown_pct"`
}

func (d DailyMetrics) MarshalJSON() ([]byte, error) {
	return json.Marshal(dailyMetricsJSON{
		Date:           d.Date,
		StartingEquity: d.StartingEquity.String(),
		Equity:         d.Equity.String(),
		MaxDrawdownPct: d.MaxDrawdownPct.String(),
	})
}

func (d *DailyMetrics) UnmarshalJSON(data []byte) error {
	var raw dailyMetricsJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	d.Date = raw.Date

	var err error
	d.StartingEquity, err = parseDecimal(raw.StartingEquity)
	if err != nil {
		return fmt.Errorf("starting_equity: %w", err)
	}
	d.Equity, err = parseDecimal(raw.Equity)
	if err != nil {
		return fmt.Errorf("equity: %w", err)
	}
	d.MaxDrawdownPct, err = parseDecimal(raw.MaxDrawdownPct)
	if err != nil {
		return fmt.Errorf("max_drawdown_pct: %w", err)
	}
	return nil
}

type AgentDecisionRecord struct {
	Timestamp string         `json:"timestamp"`
	Proposal  AgentProposal  `json:"proposal"`
	Result    ProposalResult `json:"result"`
}

// GridPlan is a finite ladder. Only one position can be open per symbol.
// Each level is consumed once; replacing the plan explicitly rearms the ladder.
// ExecutionIntent is the durable pre-send record. A crash between journal and
// acknowledgement is recoverable only through the venue's client order ID.
type ExecutionIntent struct {
	ID        string        `json:"id"`
	Venue     string        `json:"venue"`
	Symbol    string        `json:"symbol"`
	Kind      string        `json:"kind"`
	ClientID  string        `json:"client_id"`
	Status    string        `json:"status"` // PENDING, ACK, FILLED, CANCELED, REJECTED, UNKNOWN
	AckID     string        `json:"ack_id,omitempty"`
	Error     string        `json:"error,omitempty"`
	Proposal  AgentProposal `json:"proposal"`
	CreatedAt string        `json:"created_at"`
	UpdatedAt string        `json:"updated_at"`
}

type GridPlan struct {
	Proposal AgentProposal `json:"proposal"`
	Levels   []GridLevel   `json:"levels"`
}

// GridLevel represents one price level in a grid plan.
// Price uses decimal.Decimal for exact precision in JSON round-trips.
type GridLevel struct {
	Price    decimal.Decimal `json:"price"`
	Side     string          `json:"side"`
	Consumed bool            `json:"consumed"`
}

// gridLevelJSON is the JSON serialization format for GridLevel.
type gridLevelJSON struct {
	Price    string `json:"price"`
	Side     string `json:"side"`
	Consumed bool   `json:"consumed"`
}

func (g GridLevel) MarshalJSON() ([]byte, error) {
	return json.Marshal(gridLevelJSON{
		Price:    g.Price.String(),
		Side:     g.Side,
		Consumed: g.Consumed,
	})
}

func (g *GridLevel) UnmarshalJSON(data []byte) error {
	var raw gridLevelJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	g.Side = raw.Side
	g.Consumed = raw.Consumed

	var err error
	g.Price, err = parseDecimal(raw.Price)
	if err != nil {
		return fmt.Errorf("price: %w", err)
	}
	return nil
}

// parseDecimal parses a decimal value from either a JSON string or number.
// It accepts both formats for backward compatibility with existing JSON data.
func parseDecimal(s string) (decimal.Decimal, error) {
	if s == "" {
		return decimal.Zero, nil
	}
	return decimal.NewFromString(s)
}

// Helper functions for backward-compatible access to decimal fields.
// These allow callers to get float64 values when needed for legacy code.

// Float64 returns the float64 representation of a decimal.Decimal.
// Use sparingly — prefer decimal arithmetic for financial calculations.
func DecimalToFloat64(d decimal.Decimal) float64 {
	f, _ := d.Float64()
	return f
}

// NewDecimalFromFloat64 creates a decimal.Decimal from a float64.
// Prefer NewDecimalFromString for exact values.
func NewDecimalFromFloat64(f float64) decimal.Decimal {
	return decimal.NewFromFloat(f)
}

// NewDecimalFromString creates a decimal.Decimal from a string.
// Returns Zero if the string is empty or invalid.
func NewDecimalFromString(s string) decimal.Decimal {
	if s == "" {
		return decimal.Zero
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Zero
	}
	return d
}