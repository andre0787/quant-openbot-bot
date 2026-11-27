package models

import (
	"encoding/json"
	"fmt"

	"github.com/shopspring/decimal"
)

// Regime defines the market regime type with compile-time safety.
type Regime string

const (
	RegimeBullTrend    Regime = "BULL_TREND"
	RegimeBearTrend    Regime = "BEAR_TREND"
	RegimeRangeGrid    Regime = "RANGE_GRID"
	RegimeLowVol       Regime = "LOW_VOL"
	RegimeHighVolPause Regime = "HIGH_VOL_PAUSE"
)

func (r Regime) Valid() bool {
	switch r {
	case RegimeBullTrend, RegimeBearTrend, RegimeRangeGrid, RegimeLowVol, RegimeHighVolPause:
		return true
	}
	return false
}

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

type positionJSON struct {
	ID            string          `json:"id"`
	Symbol        string          `json:"symbol"`
	Side          string          `json:"side"`
	EntryPrice    json.RawMessage `json:"entry_price"`
	Size          json.RawMessage `json:"size"`
	NotionalUSD   json.RawMessage `json:"notional_usd"`
	Leverage      json.RawMessage `json:"leverage"`
	StopLoss      json.RawMessage `json:"stop_loss"`
	TakeProfit    json.RawMessage `json:"take_profit"`
	UnrealizedPnL json.RawMessage `json:"unrealized_pnl"`
	RealizedPnL   json.RawMessage `json:"realized_pnl"`
	Status        string          `json:"status"`
	OpenedAt      string          `json:"opened_at"`
	ClosedAt      string          `json:"closed_at,omitempty"`
}

func (p Position) MarshalJSON() ([]byte, error) {
	return json.Marshal(positionJSON{
		ID: p.ID, Symbol: p.Symbol, Side: p.Side,
		EntryPrice: json.RawMessage(`"` + p.EntryPrice.String() + `"`),
		Size: json.RawMessage(`"` + p.Size.String() + `"`),
		NotionalUSD: json.RawMessage(`"` + p.NotionalUSD.String() + `"`),
		Leverage: json.RawMessage(`"` + p.Leverage.String() + `"`),
		StopLoss: json.RawMessage(`"` + p.StopLoss.String() + `"`),
		TakeProfit: json.RawMessage(`"` + p.TakeProfit.String() + `"`),
		UnrealizedPnL: json.RawMessage(`"` + p.UnrealizedPnL.String() + `"`),
		RealizedPnL: json.RawMessage(`"` + p.RealizedPnL.String() + `"`),
		Status: p.Status, OpenedAt: p.OpenedAt, ClosedAt: p.ClosedAt,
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
	if p.EntryPrice, err = parseDecimalRaw(raw.EntryPrice); err != nil {
		return fmt.Errorf("entry_price: %w", err)
	}
	if p.Size, err = parseDecimalRaw(raw.Size); err != nil {
		return fmt.Errorf("size: %w", err)
	}
	if p.NotionalUSD, err = parseDecimalRaw(raw.NotionalUSD); err != nil {
		return fmt.Errorf("notional_usd: %w", err)
	}
	if p.Leverage, err = parseDecimalRaw(raw.Leverage); err != nil {
		return fmt.Errorf("leverage: %w", err)
	}
	if p.StopLoss, err = parseDecimalRaw(raw.StopLoss); err != nil {
		return fmt.Errorf("stop_loss: %w", err)
	}
	if p.TakeProfit, err = parseDecimalRaw(raw.TakeProfit); err != nil {
		return fmt.Errorf("take_profit: %w", err)
	}
	if p.UnrealizedPnL, err = parseDecimalRaw(raw.UnrealizedPnL); err != nil {
		return fmt.Errorf("unrealized_pnl: %w", err)
	}
	if p.RealizedPnL, err = parseDecimalRaw(raw.RealizedPnL); err != nil {
		return fmt.Errorf("realized_pnl: %w", err)
	}
	return nil
}

type DepthLevel struct {
	Price float64 `json:"price"`
	Size  float64 `json:"size"`
}

type OrderBookImbalance struct {
	Imbalance01Pct float64 `json:"imbalance_01_pct"`
	Imbalance05Pct float64 `json:"imbalance_05_pct"`
	Imbalance10Pct float64 `json:"imbalance_10_pct"`
	BidDepthUSD05  float64 `json:"bid_depth_usd_05"`
	AskDepthUSD05  float64 `json:"ask_depth_usd_05"`
	SpreadBps      float64 `json:"spread_bps"`
}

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
	GateSpreadPass bool               `json:"gate_spread_pass"`
	GateDepthPass  bool               `json:"gate_depth_pass"`
	GateCVDAligned bool               `json:"gate_cvd_aligned"`
}

// MarketSnapshot captures the full market state at a point in time.
type MarketSnapshot struct {
	ExecutionMode      string                 `json:"execution_mode"`
	MaxLeverage        decimal.Decimal        `json:"max_leverage"`
	MaxRiskPct         decimal.Decimal        `json:"max_risk_pct"`
	MaxDailyDDPct      decimal.Decimal        `json:"max_daily_dd_pct"`
	DataSource         string                 `json:"data_source"`
	Symbol             string                 `json:"symbol"`
	Timestamp          string                 `json:"timestamp"`
	Price              decimal.Decimal        `json:"price"`
	Indicators         TechnicalIndicators    `json:"indicators"`
	FundingRate8hPct   decimal.Decimal        `json:"funding_rate_8h_pct"`
	EquityUSDC         decimal.Decimal        `json:"equity_usdc"`
	DailyDrawdownPct   decimal.Decimal        `json:"daily_drawdown_pct"`
	CurrentRegime      string                 `json:"current_regime"`
	KillSwitchActive   bool                   `json:"kill_switch_active"`
	Venue              string                 `json:"venue,omitempty"`
	Reconciliation     string                 `json:"reconciliation,omitempty"`
	ReconciliationIssues []string             `json:"reconciliation_issues,omitempty"`
	OpenPosition       *Position              `json:"open_position,omitempty"`
	Microstructure     *MicrostructureMetrics `json:"microstructure,omitempty"`
}

type marketSnapshotJSON struct {
	ExecutionMode      string                 `json:"execution_mode"`
	MaxLeverage        json.RawMessage        `json:"max_leverage"`
	MaxRiskPct         json.RawMessage        `json:"max_risk_pct"`
	MaxDailyDDPct      json.RawMessage        `json:"max_daily_dd_pct"`
	DataSource         string                 `json:"data_source"`
	Symbol             string                 `json:"symbol"`
	Timestamp          string                 `json:"timestamp"`
	Price              json.RawMessage        `json:"price"`
	Indicators         TechnicalIndicators    `json:"indicators"`
	FundingRate8hPct   json.RawMessage        `json:"funding_rate_8h_pct"`
	EquityUSDC         json.RawMessage        `json:"equity_usdc"`
	DailyDrawdownPct   json.RawMessage        `json:"daily_drawdown_pct"`
	CurrentRegime      string                 `json:"current_regime"`
	KillSwitchActive   bool                   `json:"kill_switch_active"`
	Venue              string                 `json:"venue,omitempty"`
	Reconciliation     string                 `json:"reconciliation,omitempty"`
	ReconciliationIssues []string             `json:"reconciliation_issues,omitempty"`
	OpenPosition       *Position              `json:"open_position,omitempty"`
	Microstructure     *MicrostructureMetrics `json:"microstructure,omitempty"`
}

func (m MarketSnapshot) MarshalJSON() ([]byte, error) {
	return json.Marshal(marketSnapshotJSON{
		ExecutionMode: m.ExecutionMode,
		MaxLeverage: json.RawMessage(`"` + m.MaxLeverage.String() + `"`),
		MaxRiskPct: json.RawMessage(`"` + m.MaxRiskPct.String() + `"`),
		MaxDailyDDPct: json.RawMessage(`"` + m.MaxDailyDDPct.String() + `"`),
		DataSource: m.DataSource, Symbol: m.Symbol, Timestamp: m.Timestamp,
		Price: json.RawMessage(`"` + m.Price.String() + `"`),
		Indicators: m.Indicators,
		FundingRate8hPct: json.RawMessage(`"` + m.FundingRate8hPct.String() + `"`),
		EquityUSDC: json.RawMessage(`"` + m.EquityUSDC.String() + `"`),
		DailyDrawdownPct: json.RawMessage(`"` + m.DailyDrawdownPct.String() + `"`),
		CurrentRegime: m.CurrentRegime, KillSwitchActive: m.KillSwitchActive,
		Venue: m.Venue, Reconciliation: m.Reconciliation,
		ReconciliationIssues: m.ReconciliationIssues,
		OpenPosition: m.OpenPosition, Microstructure: m.Microstructure,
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
	if m.MaxLeverage, err = parseDecimalRaw(raw.MaxLeverage); err != nil {
		return fmt.Errorf("max_leverage: %w", err)
	}
	if m.MaxRiskPct, err = parseDecimalRaw(raw.MaxRiskPct); err != nil {
		return fmt.Errorf("max_risk_pct: %w", err)
	}
	if m.MaxDailyDDPct, err = parseDecimalRaw(raw.MaxDailyDDPct); err != nil {
		return fmt.Errorf("max_daily_dd_pct: %w", err)
	}
	if m.Price, err = parseDecimalRaw(raw.Price); err != nil {
		return fmt.Errorf("price: %w", err)
	}
	if m.FundingRate8hPct, err = parseDecimalRaw(raw.FundingRate8hPct); err != nil {
		return fmt.Errorf("funding_rate_8h_pct: %w", err)
	}
	if m.EquityUSDC, err = parseDecimalRaw(raw.EquityUSDC); err != nil {
		return fmt.Errorf("equity_usdc: %w", err)
	}
	if m.DailyDrawdownPct, err = parseDecimalRaw(raw.DailyDrawdownPct); err != nil {
		return fmt.Errorf("daily_drawdown_pct: %w", err)
	}
	return nil
}

// AgentProposal represents a trading decision proposed by the agent.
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

type agentProposalJSON struct {
	Symbol         string          `json:"symbol"`
	TriggerReason  string          `json:"trigger_reason"`
	Regime         string          `json:"regime"`
	ProposedAction string          `json:"proposed_action"`
	Leverage       json.RawMessage `json:"leverage"`
	RiskPct        json.RawMessage `json:"risk_pct"`
	SLATRMult      json.RawMessage `json:"sl_atr_mult"`
	TPATRMult      json.RawMessage `json:"tp_atr_mult"`
	GridSpreadBps  int             `json:"grid_spread_bps"`
	Rationale      string          `json:"rationale"`
}

func (a AgentProposal) MarshalJSON() ([]byte, error) {
	return json.Marshal(agentProposalJSON{
		Symbol: a.Symbol, TriggerReason: a.TriggerReason,
		Regime: a.Regime, ProposedAction: a.ProposedAction,
		Leverage: json.RawMessage(`"` + a.Leverage.String() + `"`),
		RiskPct: json.RawMessage(`"` + a.RiskPct.String() + `"`),
		SLATRMult: json.RawMessage(`"` + a.SLATRMult.String() + `"`),
		TPATRMult: json.RawMessage(`"` + a.TPATRMult.String() + `"`),
		GridSpreadBps: a.GridSpreadBps, Rationale: a.Rationale,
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
	if a.Leverage, err = parseDecimalRaw(raw.Leverage); err != nil {
		return fmt.Errorf("leverage: %w", err)
	}
	if a.RiskPct, err = parseDecimalRaw(raw.RiskPct); err != nil {
		return fmt.Errorf("risk_pct: %w", err)
	}
	if a.SLATRMult, err = parseDecimalRaw(raw.SLATRMult); err != nil {
		return fmt.Errorf("sl_atr_mult: %w", err)
	}
	if a.TPATRMult, err = parseDecimalRaw(raw.TPATRMult); err != nil {
		return fmt.Errorf("tp_atr_mult: %w", err)
	}
	return nil
}

// ProposalResult is the guardian's verdict on an AgentProposal.
type ProposalResult struct {
	Approved        bool            `json:"approved"`
	RejectionReason string          `json:"rejection_reason,omitempty"`
	ExecutedAction  string          `json:"executed_action"`
	PositionSizeUSD decimal.Decimal `json:"position_size_usd"`
	StopLossPrice   decimal.Decimal `json:"stop_loss_price"`
	TakeProfitPrice decimal.Decimal `json:"take_profit_price"`
}

type proposalResultJSON struct {
	Approved        bool            `json:"approved"`
	RejectionReason string          `json:"rejection_reason,omitempty"`
	ExecutedAction  string          `json:"executed_action"`
	PositionSizeUSD json.RawMessage `json:"position_size_usd"`
	StopLossPrice   json.RawMessage `json:"stop_loss_price"`
	TakeProfitPrice json.RawMessage `json:"take_profit_price"`
}

func (r ProposalResult) MarshalJSON() ([]byte, error) {
	return json.Marshal(proposalResultJSON{
		Approved: r.Approved, RejectionReason: r.RejectionReason,
		ExecutedAction: r.ExecutedAction,
		PositionSizeUSD: json.RawMessage(`"` + r.PositionSizeUSD.String() + `"`),
		StopLossPrice: json.RawMessage(`"` + r.StopLossPrice.String() + `"`),
		TakeProfitPrice: json.RawMessage(`"` + r.TakeProfitPrice.String() + `"`),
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
	if r.PositionSizeUSD, err = parseDecimalRaw(raw.PositionSizeUSD); err != nil {
		return fmt.Errorf("position_size_usd: %w", err)
	}
	if r.StopLossPrice, err = parseDecimalRaw(raw.StopLossPrice); err != nil {
		return fmt.Errorf("stop_loss_price: %w", err)
	}
	if r.TakeProfitPrice, err = parseDecimalRaw(raw.TakeProfitPrice); err != nil {
		return fmt.Errorf("take_profit_price: %w", err)
	}
	return nil
}

// SystemState captures the current operational parameters.
type SystemState struct {
	Regime           string          `json:"regime"`
	MaxLeverage      decimal.Decimal `json:"max_leverage"`
	RiskPct          decimal.Decimal `json:"risk_pct"`
	GridSpreadBps    int             `json:"grid_spread_bps"`
	KillSwitchActive bool            `json:"kill_switch_active"`
	TradingEnabled   bool            `json:"trading_enabled"`
}

type systemStateJSON struct {
	Regime           string          `json:"regime"`
	MaxLeverage      json.RawMessage `json:"max_leverage"`
	RiskPct          json.RawMessage `json:"risk_pct"`
	GridSpreadBps    int             `json:"grid_spread_bps"`
	KillSwitchActive bool            `json:"kill_switch_active"`
	TradingEnabled   bool            `json:"trading_enabled"`
}

func (s SystemState) MarshalJSON() ([]byte, error) {
	return json.Marshal(systemStateJSON{
		Regime: s.Regime,
		MaxLeverage: json.RawMessage(`"` + s.MaxLeverage.String() + `"`),
		RiskPct: json.RawMessage(`"` + s.RiskPct.String() + `"`),
		GridSpreadBps: s.GridSpreadBps,
		KillSwitchActive: s.KillSwitchActive,
		TradingEnabled: s.TradingEnabled,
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
	if s.MaxLeverage, err = parseDecimalRaw(raw.MaxLeverage); err != nil {
		return fmt.Errorf("max_leverage: %w", err)
	}
	if s.RiskPct, err = parseDecimalRaw(raw.RiskPct); err != nil {
		return fmt.Errorf("risk_pct: %w", err)
	}
	return nil
}

// DailyMetrics tracks daily performance.
type DailyMetrics struct {
	Date           string          `json:"date"`
	StartingEquity decimal.Decimal `json:"starting_equity"`
	Equity         decimal.Decimal `json:"equity"`
	MaxDrawdownPct decimal.Decimal `json:"max_drawdown_pct"`
}

type dailyMetricsJSON struct {
	Date           string          `json:"date"`
	StartingEquity json.RawMessage `json:"starting_equity"`
	Equity         json.RawMessage `json:"equity"`
	MaxDrawdownPct json.RawMessage `json:"max_drawdown_pct"`
}

func (d DailyMetrics) MarshalJSON() ([]byte, error) {
	return json.Marshal(dailyMetricsJSON{
		Date: d.Date,
		StartingEquity: json.RawMessage(`"` + d.StartingEquity.String() + `"`),
		Equity: json.RawMessage(`"` + d.Equity.String() + `"`),
		MaxDrawdownPct: json.RawMessage(`"` + d.MaxDrawdownPct.String() + `"`),
	})
}

func (d *DailyMetrics) UnmarshalJSON(data []byte) error {
	var raw dailyMetricsJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	d.Date = raw.Date
	var err error
	if d.StartingEquity, err = parseDecimalRaw(raw.StartingEquity); err != nil {
		return fmt.Errorf("starting_equity: %w", err)
	}
	if d.Equity, err = parseDecimalRaw(raw.Equity); err != nil {
		return fmt.Errorf("equity: %w", err)
	}
	if d.MaxDrawdownPct, err = parseDecimalRaw(raw.MaxDrawdownPct); err != nil {
		return fmt.Errorf("max_drawdown_pct: %w", err)
	}
	return nil
}

type AgentDecisionRecord struct {
	Timestamp string         `json:"timestamp"`
	Proposal  AgentProposal  `json:"proposal"`
	Result    ProposalResult `json:"result"`
}

type ExecutionIntent struct {
	ID        string        `json:"id"`
	Venue     string        `json:"venue"`
	Symbol    string        `json:"symbol"`
	Kind      string        `json:"kind"`
	ClientID  string        `json:"client_id"`
	Status    string        `json:"status"`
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
type GridLevel struct {
	Price    decimal.Decimal `json:"price"`
	Side     string          `json:"side"`
	Consumed bool            `json:"consumed"`
}

type gridLevelJSON struct {
	Price    json.RawMessage `json:"price"`
	Side     string          `json:"side"`
	Consumed bool            `json:"consumed"`
}

func (g GridLevel) MarshalJSON() ([]byte, error) {
	return json.Marshal(gridLevelJSON{
		Price: json.RawMessage(`"` + g.Price.String() + `"`),
		Side: g.Side, Consumed: g.Consumed,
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
	if g.Price, err = parseDecimalRaw(raw.Price); err != nil {
		return fmt.Errorf("price: %w", err)
	}
	return nil
}

// parseDecimalRaw parses a decimal from a json.RawMessage that may be either
// a JSON string ("100.50") or a JSON number (100.50). This provides backward
// compatibility with existing JSON data that uses numeric format.
func parseDecimalRaw(raw json.RawMessage) (decimal.Decimal, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return decimal.Zero, nil
	}
	// Try string first
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s == "" {
			return decimal.Zero, nil
		}
		return decimal.NewFromString(s)
	}
	// Fall back to number
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		return decimal.NewFromFloat(f), nil
	}
	return decimal.Zero, fmt.Errorf("cannot parse decimal from %s", string(raw))
}

// Helper functions for backward-compatible access to decimal fields.

func DecimalToFloat64(d decimal.Decimal) float64 {
	f, _ := d.Float64()
	return f
}

func NewDecimalFromFloat64(f float64) decimal.Decimal {
	return decimal.NewFromFloat(f)
}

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