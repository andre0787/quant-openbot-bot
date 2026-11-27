package papertrader

import (
	"quant-openbot-bot/internal/monitor"
	"quant-openbot-bot/internal/risk"
	"time"
)

var OfficialSymbols = monitor.OfficialSymbols()

var OfficialDCASymbols = []string{
	"SOL-USDT-SWAP",
	"NEAR-USDT-SWAP",
	"BTC-USDT-SWAP",
	"ETH-USDT-SWAP",
	"SUI-USDT-SWAP",
}

type Position struct {
	AccruedFunding     float64   `json:"accrued_funding,omitempty"`
	EntrySpread        float64   `json:"entry_spread,omitempty"`
	TickSize           float64   `json:"tick_size,omitempty"`
	LotSize            float64   `json:"lot_size,omitempty"`
	MinSize            float64   `json:"min_size,omitempty"`
	FundingCostReserve float64   `json:"funding_cost_reserve,omitempty"`
	LastFundingAt      time.Time `json:"last_funding_at,omitempty"`
	ID                 string    `json:"id"`
	Symbol             string    `json:"symbol"`
	Class              string    `json:"class"`
	Timeframe          string    `json:"timeframe"`
	StrategyKey        string    `json:"strategy_key,omitempty"`
	Strategy           string    `json:"strategy"`
	Side               string    `json:"side"` // "LONG" or "SHORT"
	EntryTime          time.Time `json:"entry_time"`
	EntryPrice         float64   `json:"entry_price"`
	StopLoss           float64   `json:"stop_loss"`
	InitialStopLoss    float64   `json:"initial_stop_loss"`
	TakeProfit         float64   `json:"take_profit"`
	BreakevenTriggered bool      `json:"breakeven_triggered"`
	BreakevenPrice     float64   `json:"breakeven_price"`
	Margin             float64   `json:"margin"`
	Leverage           float64   `json:"leverage"`
	Notional           float64   `json:"notional"`
	Size               float64   `json:"size"`
	CurrentPrice       float64   `json:"current_price"`
	UnrealizedPnL      float64   `json:"unrealized_pnl"`
	UnrealizedPnLPct   float64   `json:"unrealized_pnl_pct"`
	PeakPrice          float64   `json:"peak_price"`
	ScaleOutDone       bool      `json:"scale_out_done,omitempty"`
	Target1Price       float64   `json:"target_1_price,omitempty"`
	MaxHoldingHours    int       `json:"max_holding_hours,omitempty"`
	ATRAtEntry         float64   `json:"atr_at_entry,omitempty"`
}

type ClosedTrade struct {
	Partial    bool      `json:"partial,omitempty"`
	PositionID string    `json:"position_id,omitempty"`
	Fees       float64   `json:"fees,omitempty"`
	ID         string    `json:"id"`
	Symbol     string    `json:"symbol"`
	Class      string    `json:"class"`
	Timeframe  string    `json:"timeframe"`
	Strategy   string    `json:"strategy"`
	Side       string    `json:"side"`
	EntryTime  time.Time `json:"entry_time"`
	ExitTime   time.Time `json:"exit_time"`
	EntryPrice float64   `json:"entry_price"`
	ExitPrice  float64   `json:"exit_price"`
	Margin     float64   `json:"margin"`
	Leverage   float64   `json:"leverage"`
	PnL        float64   `json:"pnl"`
	ReturnPct  float64   `json:"return_pct"`
	Reason     string    `json:"reason"` // "STOP_LOSS", "TAKE_PROFIT", "REVERSAL"
}

type DailyStats struct {
	Date           string  `json:"date"` // YYYY-MM-DD
	StartingEquity float64 `json:"starting_equity"`
	RealizedPnL    float64 `json:"realized_pnl"`
	TradesCount    int     `json:"trades_count"`
	Wins           int     `json:"wins"`
	Losses         int     `json:"losses"`
}

type ReplayExitPolicy struct {
	AnyStrategyReversal bool
	ETHNeutral          bool
}

type PairPosition struct {
	ID                 string    `json:"id"`
	PairID             string    `json:"pair_id"`
	SymbolA            string    `json:"symbol_a"`
	SymbolB            string    `json:"symbol_b"`
	Dir                int       `json:"dir"` // +1 Long A/Short B, -1 Short A/Long B
	Beta               float64   `json:"beta"`
	EntryZ             float64   `json:"entry_z"`
	CurrentZ           float64   `json:"current_z"`
	EntryTime          time.Time `json:"entry_time"`
	LastFundingA       time.Time `json:"last_funding_a,omitempty"`
	LastFundingB       time.Time `json:"last_funding_b,omitempty"`
	SideA              string    `json:"side_a"`
	SideB              string    `json:"side_b"`
	EntryPriceA        float64   `json:"entry_price_a"`
	EntryPriceB        float64   `json:"entry_price_b"`
	CurrentPriceA      float64   `json:"current_price_a"`
	CurrentPriceB      float64   `json:"current_price_b"`
	SizeA              float64   `json:"size_a"`
	SizeB              float64   `json:"size_b"`
	TickSizeA          float64   `json:"tick_size_a,omitempty"`
	TickSizeB          float64   `json:"tick_size_b,omitempty"`
	AccruedFunding     float64   `json:"accrued_funding,omitempty"`
	Margin             float64   `json:"margin"`
	Leverage           float64   `json:"leverage"`
	Notional           float64   `json:"notional"`
	UnrealizedPnL      float64   `json:"unrealized_pnl"`
	UnrealizedPnLPct   float64   `json:"unrealized_pnl_pct"`
	MaxHoldingHours    int       `json:"max_holding_hours"`
}

type Portfolio struct {
	PortfolioMode            string                        `json:"portfolio_mode,omitempty"`
	LastRotationRebalance    time.Time                     `json:"last_rotation_rebalance,omitempty"`
	PairPositions            map[string]*PairPosition      `json:"pair_positions,omitempty"`
	ReplayETHLeverageCeiling float64                       `json:"-"` // in-memory diagnostic only
	OutboxOrder              []string                      `json:"outbox_order,omitempty"`
	LegacyDaily              *DailyStats                   `json:"legacy_daily,omitempty"`
	MarketMargin             *risk.DynamicMarginAllocation `json:"market_margin,omitempty"`
	RequiresReconciliation   bool                          `json:"requires_reconciliation,omitempty"`
	SchemaVersion            int                           `json:"schema_version"`
	MigratedBooks            map[string]Reconciliation     `json:"migrated_books,omitempty"`
	ReplayExitPolicy         ReplayExitPolicy              `json:"-"`
	CashEvents               []CashEvent                   `json:"cash_events,omitempty"`
	StopCooldown             time.Duration                 `json:"stop_cooldown_ns,omitempty"`
	StopCooldownUntil        map[string]time.Time          `json:"stop_cooldown_until,omitempty"`
	ETHLeverageCap           float64                       `json:"eth_leverage_cap,omitempty"`
	Outbox                   map[string]Notification       `json:"outbox,omitempty"`
	NotificationIDs          map[string]bool               `json:"notification_ids,omitempty"`
	DayEquityPeak            float64                       `json:"day_equity_peak,omitempty"`
	KillSwitch               bool                          `json:"kill_switch,omitempty"`
	ConsumedSignals          map[string]time.Time          `json:"consumed_signals,omitempty"`
	InitialEquity            float64                       `json:"initial_equity"`
	CurrentEquity            float64                       `json:"current_equity"`
	CashBalance              float64                       `json:"cash_balance"`
	AllocatedMargin          float64                       `json:"allocated_margin"`
	MaxMarginPct             float64                       `json:"max_margin_pct"`
	TrendMarginPct           float64                       `json:"trend_margin_pct,omitempty"`
	DCAMarginPct             float64                       `json:"dca_margin_pct,omitempty"`
	AllocatedDCAMargin       float64                       `json:"allocated_dca_margin,omitempty"`
	DCASymbols               []string                      `json:"dca_symbols,omitempty"`
	MaxParallel              int                           `json:"max_parallel"`
	MarginPerTrade           float64                       `json:"margin_per_trade"`
	FeeRate                  float64                       `json:"fee_rate"`
	Slippage                 float64                       `json:"slippage"`
	Positions                map[string]*Position          `json:"positions"`
	ClosedTrades             []ClosedTrade                 `json:"closed_trades"`
	DailyStats               DailyStats                    `json:"daily_stats"`
	UpdatedAt                time.Time                     `json:"updated_at"`
	ActiveRegimeMode         string                        `json:"active_regime_mode,omitempty"`
	CurrentMarginCapPct      float64                       `json:"current_margin_cap_pct,omitempty"`
	MinFreeCashPct           float64                       `json:"min_free_cash_pct,omitempty"`
	DeltaNeutral             *DeltaNeutralPosition         `json:"delta_neutral,omitempty"`
}

type DeltaNeutralLeg struct {
	Symbol           string    `json:"symbol"`
	WeightPct        float64   `json:"weight_pct"`
	AllocatedCapital float64   `json:"allocated_capital"`
	SpotLegUSD       float64   `json:"spot_leg_usd"`
	PerpLegUSD       float64   `json:"perp_leg_usd"`
	EstimatedAPR     float64   `json:"estimated_apr"`
	Delta            float64   `json:"delta"`
	LastFundingAt    time.Time `json:"last_funding_at,omitempty"`
}

type DeltaNeutralPosition struct {
	ID               string            `json:"id"`
	Symbol           string            `json:"symbol"`
	SpotSymbol       string            `json:"spot_symbol"`
	PerpSymbol       string            `json:"perp_symbol"`
	AllocatedCapital float64           `json:"allocated_capital"`
	SpotLegUSD       float64           `json:"spot_leg_usd"`
	PerpLegUSD       float64           `json:"perp_leg_usd"`
	EntryPrice       float64           `json:"entry_price"`
	SpotQuantity     float64           `json:"spot_quantity"`
	PerpQuantity     float64           `json:"perp_quantity"`
	Delta            float64           `json:"delta"`
	FundingRate8hPct float64           `json:"funding_rate_8h_pct"`
	EstimatedAPR     float64           `json:"estimated_apr"`
	AccumulatedYield float64           `json:"accumulated_yield"`
	Status           string            `json:"status"` // "ACTIVE", "PAUSED", "CLOSED"
	Legs             []DeltaNeutralLeg `json:"legs,omitempty"`
	LastFundingAt    time.Time         `json:"last_funding_at,omitempty"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

type NotificationType string

const (
	NotifyOpen      NotificationType = "OPEN"
	NotifyBreakeven NotificationType = "BREAKEVEN"
	NotifyScaleOut  NotificationType = "SCALE_OUT"
	NotifyClose     NotificationType = "CLOSE"
	NotifyDaily     NotificationType = "DAILY"
)

type Notification struct {
	ID       string           `json:"id,omitempty"`
	Type     NotificationType `json:"type"`
	Message  string           `json:"message"`
	Position *Position        `json:"position,omitempty"`
	Trade    *ClosedTrade     `json:"trade,omitempty"`
}
