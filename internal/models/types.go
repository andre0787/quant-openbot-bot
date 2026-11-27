package models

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
	GridBuyLevels       []float64 `json:"grid_buy_levels"`
	GridSellLevels      []float64 `json:"grid_sell_levels"`
	BullishScore        float64   `json:"bullish_score"`
	ADX14               float64   `json:"adx_14"`
	MACDHist            float64   `json:"macd_hist"`
	VWAP                float64   `json:"vwap,omitempty"`
	LiquiditySweep      string    `json:"liquidity_sweep,omitempty"`
	SqueezeOn           bool      `json:"squeeze_on,omitempty"`
	SqueezeRatio        float64   `json:"squeeze_ratio,omitempty"`
}

type Position struct {
	ID            string  `json:"id"`
	Symbol        string  `json:"symbol"`
	Side          string  `json:"side"`
	EntryPrice    float64 `json:"entry_price"`
	Size          float64 `json:"size"`
	NotionalUSD   float64 `json:"notional_usd"`
	Leverage      float64 `json:"leverage"`
	StopLoss      float64 `json:"stop_loss"`
	TakeProfit    float64 `json:"take_profit"`
	UnrealizedPnL float64 `json:"unrealized_pnl"`
	RealizedPnL   float64 `json:"realized_pnl"`
	Status        string  `json:"status"`
	OpenedAt      string  `json:"opened_at"`
	ClosedAt      string  `json:"closed_at,omitempty"`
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
	Symbol            string             `json:"symbol"`
	Timestamp         string             `json:"timestamp"`
	BestBid           float64            `json:"best_bid"`
	BestAsk           float64            `json:"best_ask"`
	MidPrice          float64            `json:"mid_price"`
	SpreadBps         float64            `json:"spread_bps"`
	CVD1H             float64            `json:"cvd_1h"`
	CVD4H             float64            `json:"cvd_4h"`
	OIDelta1HUSD      float64            `json:"oi_delta_1h_usd"`
	OIDelta4HUSD      float64            `json:"oi_delta_4h_usd"`
	OrderBook         OrderBookImbalance `json:"order_book"`
	SweepDetected     string             `json:"sweep_detected"`
	GateSpreadPass    bool               `json:"gate_spread_pass"`    // spread <= 5 bps
	GateDepthPass     bool               `json:"gate_depth_pass"`     // depth >= 3x notional
	GateCVDAligned    bool               `json:"gate_cvd_aligned"`    // no buying against negative CVD divergence
}

type MarketSnapshot struct {
	ExecutionMode        string                 `json:"execution_mode"`
	MaxLeverage          float64                `json:"max_leverage"`
	MaxRiskPct           float64                `json:"max_risk_pct"`
	MaxDailyDDPct        float64                `json:"max_daily_dd_pct"`
	DataSource           string                 `json:"data_source"`
	Symbol               string                 `json:"symbol"`
	Timestamp            string                 `json:"timestamp"`
	Price                float64                `json:"price"`
	Indicators           TechnicalIndicators    `json:"indicators"`
	FundingRate8hPct     float64                `json:"funding_rate_8h_pct"`
	EquityUSDC           float64                `json:"equity_usdc"`
	DailyDrawdownPct     float64                `json:"daily_drawdown_pct"`
	CurrentRegime        string                 `json:"current_regime"`
	KillSwitchActive     bool                   `json:"kill_switch_active"`
	Venue                string                 `json:"venue,omitempty"`
	Reconciliation       string                 `json:"reconciliation,omitempty"`
	ReconciliationIssues []string               `json:"reconciliation_issues,omitempty"`
	OpenPosition         *Position              `json:"open_position,omitempty"`
	Microstructure       *MicrostructureMetrics `json:"microstructure,omitempty"`
}

type AgentProposal struct {
	Symbol         string  `json:"symbol"`
	TriggerReason  string  `json:"trigger_reason"`
	Regime         string  `json:"regime"`
	ProposedAction string  `json:"proposed_action"`
	Leverage       float64 `json:"leverage"`
	RiskPct        float64 `json:"risk_pct"`
	SLATRMult      float64 `json:"sl_atr_mult"`
	TPATRMult      float64 `json:"tp_atr_mult"`
	GridSpreadBps  int     `json:"grid_spread_bps"`
	Rationale      string  `json:"rationale"`
}

type ProposalResult struct {
	Approved        bool    `json:"approved"`
	RejectionReason string  `json:"rejection_reason,omitempty"`
	ExecutedAction  string  `json:"executed_action"`
	PositionSizeUSD float64 `json:"position_size_usd"`
	StopLossPrice   float64 `json:"stop_loss_price"`
	TakeProfitPrice float64 `json:"take_profit_price"`
}

type SystemState struct {
	Regime           string  `json:"regime"`
	MaxLeverage      float64 `json:"max_leverage"`
	RiskPct          float64 `json:"risk_pct"`
	GridSpreadBps    int     `json:"grid_spread_bps"`
	KillSwitchActive bool    `json:"kill_switch_active"`
	TradingEnabled   bool    `json:"trading_enabled"`
}

type DailyMetrics struct {
	Date           string  `json:"date"`
	StartingEquity float64 `json:"starting_equity"`
	Equity         float64 `json:"equity"`
	MaxDrawdownPct float64 `json:"max_drawdown_pct"`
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
type GridLevel struct {
	Price    float64 `json:"price"`
	Side     string  `json:"side"`
	Consumed bool    `json:"consumed"`
}
