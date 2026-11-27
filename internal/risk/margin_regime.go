package risk

import (
	"math"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
)

// DynamicRegimeType defines the three approved market regimes for deterministic capital allocation.
type DynamicRegimeType string

const (
	RegimeDefensiveStorm   DynamicRegimeType = "DEFENSIVE_STORM"
	RegimeNeutralStandard  DynamicRegimeType = "NEUTRAL_STANDARD"
	RegimeExpansionHighConv DynamicRegimeType = "EXPANSION_HIGH_CONVICTION"
)

// DynamicMarginAllocation represents the capital and risk distribution for an evaluated regime.
type DynamicMarginAllocation struct {
	Regime             DynamicRegimeType `json:"regime"`
	TotalMarginCapPct  float64           `json:"total_margin_cap_pct"`
	TrendMarginPct     float64           `json:"trend_margin_pct"`
	DCAMarginPct       float64           `json:"dca_margin_pct"`
	MinFreeCashPct     float64           `json:"min_free_cash_pct"`
	MaxRiskPerTradePct float64           `json:"max_risk_per_trade_pct"`
	Reason             string            `json:"reason"`
}

// MarketRegimeInput holds technical and market indicators evaluated by the regime controller.
type MarketRegimeInput struct {
	ADX14          float64 `json:"adx_14"`
	ATR14          float64 `json:"atr_14"`
	ATRPercentile  float64 `json:"atr_percentile"`
	FundingRatePct float64 `json:"funding_rate_pct"`
	VolumeZScore   float64 `json:"volume_zscore"`
	EMA9           float64 `json:"ema_9"`
	EMA21          float64 `json:"ema_21"`
	EMA200         float64 `json:"ema_200"`
	IsHighVol      bool    `json:"is_high_vol"`
	TrendAligned   bool    `json:"trend_aligned"`
}

// DynamicMarginRegimeController orchestrates adaptive margin allocation while adhering strictly to Hard Risk Guardian invariants.
type DynamicMarginRegimeController struct {
	DefensiveCapPct float64
	NeutralCapPct   float64
	ExpansionCapPct float64
	MaxRiskPerTrade float64
}

// NewDynamicMarginRegimeController constructs a controller configured with approved parameters.
func NewDynamicMarginRegimeController() *DynamicMarginRegimeController {
	return &DynamicMarginRegimeController{
		DefensiveCapPct: config.DynamicMarginDefensivePct,
		NeutralCapPct:   config.DynamicMarginNeutralPct,
		ExpansionCapPct: config.DynamicMarginExpansionPct,
		MaxRiskPerTrade: config.DynamicRiskPerTradePct,
	}
}

// EvaluateRegime deterministically evaluates market indicators and returns the approved margin allocation.
func (c *DynamicMarginRegimeController) EvaluateRegime(input MarketRegimeInput) DynamicMarginAllocation {
	// 1. Regime Tempestade / Risco Elevado (Defensivo):
	// Triggers: ATR14 > P85, |Funding| >= 0.05%, or ADX < 18
	isDefensive := false
	var defensiveReason string

	if input.ATRPercentile > 85.0 || input.IsHighVol {
		isDefensive = true
		defensiveReason = "Pico de Volatilidade / ATR > P85"
	} else if math.Abs(input.FundingRatePct) >= 0.05 {
		isDefensive = true
		defensiveReason = "Desequilíbrio de Funding (|F| >= 0.05%)"
	} else if input.ADX14 > 0 && input.ADX14 < 18.0 {
		isDefensive = true
		defensiveReason = "Mercado Lateral / Sem Tendência (ADX < 18)"
	}

	if isDefensive {
		return DynamicMarginAllocation{
			Regime:             RegimeDefensiveStorm,
			TotalMarginCapPct:  config.DynamicMarginDefensivePct, // 20.0% ($60 on $300)
			TrendMarginPct:     config.DynamicTrendDefensivePct,  // 15.0% ($45 on $300)
			DCAMarginPct:       config.DynamicDCADefensivePct,    // 5.0% ($15 on $300)
			MinFreeCashPct:     80.0,                             // 80.0% ($240 on $300)
			MaxRiskPerTradePct: config.DynamicRiskPerTradePct,    // 0.75% ($2.25 on $300)
			Reason:             "Contração Defensiva: " + defensiveReason + " • Teto 20% Margem, 80% Caixa Livre",
		}
	}

	// 2. Regime de Alta Convicção / Expansão:
	// Triggers: ADX >= 30, triple EMA alignment, Z_vol >= 1.5
	tripleAligned := input.TrendAligned
	if !tripleAligned && input.EMA200 > 0 && input.EMA21 > 0 && input.EMA9 > 0 {
		bullish := input.EMA9 > input.EMA21 && input.EMA21 > input.EMA200
		bearish := input.EMA9 < input.EMA21 && input.EMA21 < input.EMA200
		tripleAligned = bullish || bearish
	}

	if input.ADX14 >= 30.0 && tripleAligned && input.VolumeZScore >= 1.5 {
		return DynamicMarginAllocation{
			Regime:             RegimeExpansionHighConv,
			TotalMarginCapPct:  config.DynamicMarginExpansionPct, // 45.0% ($135 on $300)
			TrendMarginPct:     config.DynamicTrendExpansionPct,  // 32.0% ($96 on $300)
			DCAMarginPct:       config.DynamicDCAExpansionPct,    // 13.0% ($39 on $300)
			MinFreeCashPct:     55.0,                             // >= 55.0% ($165 on $300)
			MaxRiskPerTradePct: config.DynamicRiskPerTradePct,    // 0.75% ($2.25 on $300)
			Reason:             "Expansão de Alta Convicção: Tendência Forte (ADX >= 30), EMAs Alinhadas e Volume Expandido (Z >= 1.5) • Teto 45% Margem, >= 55% Caixa Livre",
		}
	}

	// 3. Regime Neutro / Padrão (Base Golden Ratio):
	// Margin base set at 35.0% ($105.00 on $300: 25% Trend [$75] + 10% DCA [$30]), preserving 65.0% ($195.00) in free cash.
	return DynamicMarginAllocation{
		Regime:             RegimeNeutralStandard,
		TotalMarginCapPct:  config.DynamicMarginNeutralPct, // 35.0% ($105 on $300)
		TrendMarginPct:     config.DynamicTrendNeutralPct,  // 25.0% ($75 on $300)
		DCAMarginPct:       config.DynamicDCANeutralPct,    // 10.0% ($30 on $300)
		MinFreeCashPct:     65.0,                           // 65.0% ($195 on $300)
		MaxRiskPerTradePct: config.DynamicRiskPerTradePct,  // 0.75% ($2.25 on $300)
		Reason:             "Regime Neutro / Padrão: Operação Balanceada Proporção Áurea 1/3 Margem e 2/3 Caixa • Teto 35% Margem (25% Trend + 10% DCA), 65% Caixa Livre",
	}
}

// EvaluateFromSnapshot extracts indicators from MarketSnapshot and applies EvaluateRegime.
func (c *DynamicMarginRegimeController) EvaluateFromSnapshot(snap models.MarketSnapshot, atrPercentile float64) DynamicMarginAllocation {
	fundingRateF, _ := snap.FundingRate8hPct.Float64()
	input := MarketRegimeInput{
		ADX14:          snap.Indicators.ADX14,
		ATR14:          snap.Indicators.ATR14,
		ATRPercentile:  atrPercentile,
		FundingRatePct: fundingRateF,
		VolumeZScore:   snap.Indicators.VolumeZScore,
		EMA9:           snap.Indicators.EMA9,
		EMA21:          snap.Indicators.EMA21,
		EMA200:         snap.Indicators.EMA200,
		IsHighVol:      snap.CurrentRegime == "HIGH_VOL_PAUSE",
	}
	return c.EvaluateRegime(input)
}

// DynamicMarginGate enforces that total allocated margin does not exceed the regime ceiling (never exceeding absolute 45.0%).
func DynamicMarginGate(currentAllocatedMargin, proposedMargin, equity float64, alloc DynamicMarginAllocation) bool {
	if equity <= 0 || alloc.TotalMarginCapPct <= 0 {
		return false
	}
	// Absolute Hard Risk Guardian ceiling: never exceed 45.0% under any circumstance
	capPct := math.Min(alloc.TotalMarginCapPct, config.DynamicMarginExpansionPct)
	limitRatio := capPct / 100.0
	return (currentAllocatedMargin + proposedMargin) <= (equity*limitRatio + 1e-6)
}

// DynamicDCAMarginGate enforces aggregate DCA margin budget and max 3.5% per structure limit.
func DynamicDCAMarginGate(currentDCAMargin, proposedMargin, equity float64, alloc DynamicMarginAllocation, maxPerStructurePct float64) bool {
	if equity <= 0 || alloc.DCAMarginPct <= 0 || maxPerStructurePct <= 0 {
		return false
	}
	// Absolute Hard Risk Guardian ceiling: never exceed 13.0% under any circumstance
	dcaCapPct := math.Min(alloc.DCAMarginPct, config.DynamicDCAExpansionPct)
	dcaLimitRatio := dcaCapPct / 100.0

	structLimitRatio := maxPerStructurePct
	if structLimitRatio > 1.0 {
		structLimitRatio = structLimitRatio / 100.0
	}

	// 1. Structure sizing limit (max 3.5% per trade structure)
	if proposedMargin > (equity*structLimitRatio + 1e-6) {
		return false
	}

	// 2. Aggregate DCA margin ceiling
	return (currentDCAMargin + proposedMargin) <= (equity*dcaLimitRatio + 1e-6)
}
