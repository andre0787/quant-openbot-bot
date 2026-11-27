package monitor

import (
	"slices"
	"time"

	"github.com/shopspring/decimal"
	"quant-openbot-bot/internal/indicators"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

var officialSymbols = []string{
	"BTC-USDT-SWAP", "ETH-USDT-SWAP", "SOL-USDT-SWAP", "SUI-USDT-SWAP", "UNI-USDT-SWAP",
	"LINK-USDT-SWAP", "ARB-USDT-SWAP", "HYPE-USDT-SWAP", "XAU-USDT-SWAP", "TSLA-USDT-SWAP",
	"NVDA-USDT-SWAP", "NEAR-USDT-SWAP", "AAPL-USDT-SWAP", "INJ-USDT-SWAP", "PYTH-USDT-SWAP",
}

func OfficialSymbols() []string   { return slices.Clone(officialSymbols) }
func Approved(symbol string) bool { return slices.Contains(officialSymbols, symbol) }

func AssetClass(symbol string) string {
	switch symbol {
	case "TSLA-USDT-SWAP", "NVDA-USDT-SWAP", "AAPL-USDT-SWAP":
		return "Ações e índices"
	case "XAU-USDT-SWAP":
		return "Commodities"
	default:
		return "Cripto"
	}
}

type Quote struct {
	BidSize *decimal.Decimal `json:"bid_size,omitempty"`
	AskSize *decimal.Decimal `json:"ask_size,omitempty"`
	Bid     decimal.Decimal  `json:"bid"`
	Ask     decimal.Decimal  `json:"ask"`
	At      time.Time        `json:"at"`
}

func (q Quote) Valid(now time.Time) bool {
	return q.Bid.IsPositive() && q.Ask.GreaterThanOrEqual(q.Bid) &&
		!q.At.After(now) && now.Sub(q.At) <= Interval
}

type InstrumentSpec struct {
	FundingIntervalHours float64          `json:"funding_interval_hours,omitempty"`
	Tick                 decimal.Decimal  `json:"tick"`
	Lot                  decimal.Decimal  `json:"lot"`
	MinSize              decimal.Decimal  `json:"min_size"`
	Funding              *decimal.Decimal `json:"funding_rate,omitempty"`
}

func (s InstrumentSpec) Valid(q Quote, now time.Time) bool {
	return q.Valid(now) && s.Tick.IsPositive() && s.Lot.IsPositive() && s.MinSize.IsPositive() &&
		s.Funding != nil && (s.Funding.IsZero() || (s.FundingIntervalHours >= 1 && s.FundingIntervalHours <= 24)) && s.Funding.Abs().LessThan(decimal.NewFromFloat(0.01)) &&
		q.Ask.Sub(q.Bid).LessThanOrEqual(q.Bid.Mul(decimal.NewFromFloat(0.005))) &&
		q.Bid.Mod(s.Tick).IsZero() && q.Ask.Mod(s.Tick).IsZero()
}

type Clock interface{ Now() time.Time }
type UTCClock struct{}

func (UTCClock) Now() time.Time { return time.Now().UTC() }

type FundingSettlement struct {
	At    time.Time       `json:"at"`
	Rate  decimal.Decimal `json:"rate"`
	Price decimal.Decimal `json:"price"`
}

func (s *Snapshot) SetMarketRegime() {
	for _, asset := range s.Assets {
		if asset.Symbol != "BTC-USDT-SWAP" {
			continue
		}
		for _, r := range asset.Readings {
			if r.Timeframe != "4H" || r.Status != "Avaliado" {
				continue
			}
			input := risk.MarketRegimeInput{ADX14: r.ADX, ATR14: r.ATR14, ATRPercentile: r.ATRPercentile,
				IsHighVol: r.Regime == "HIGH_VOL_PAUSE", VolumeZScore: r.VolumeZScore, TrendAligned: r.TrendAligned,
				EMA200: r.EMA200}
			if asset.Spec.Funding != nil {
				input.FundingRatePct = asset.Spec.Funding.Mul(decimal.NewFromInt(100)).InexactFloat64()
			}
			allocation := risk.NewDynamicMarginRegimeController().EvaluateRegime(input)
			s.MarginRegime = &allocation
		}
	}
}

func setRegime(r *Reading, bars []models.Candle) {
	atr := indicators.CalculateATR(bars, 14)
	adx, plus, minus := indicators.CalculateADX(bars, 14)
	rsi := indicators.CalculateRSI(bars, 14)
	lastClose := bars[len(bars)-1].Close
	r.ATR14 = atr
	r.ATRFraction = atr / lastClose
	r.ADX = adx
	r.RSI14 = rsi
	r.VolumeZScore = indicators.CalculateVolumeZScore(bars, 20)
	closes := make([]float64, len(bars))
	for i, bar := range bars {
		closes[i] = bar.Close
	}
	fast, medium, slow := indicators.CalculateEMA(closes, 9), indicators.CalculateEMA(closes, 21), indicators.CalculateEMA(closes, 200)
	r.EMA200 = slow
	r.CloseAboveEMA200 = slow > 0 && lastClose > slow
	r.BullishTrend = fast > medium && medium > slow && lastClose > slow
	r.TrendAligned = (fast > medium && medium > slow) || (fast < medium && medium < slow)
	r.ATRPercentile = computeATRPercentile(bars, atr)
	switch {
	case r.ATRFraction >= 0.05:
		r.Regime = "HIGH_VOL_PAUSE"
	case r.ATRFraction < 0.003:
		r.Regime = "LOW_VOL"
	case adx < 18:
		r.Regime = "RANGE_GRID"
	case plus >= minus:
		r.Regime = "BULL_TREND"
	default:
		r.Regime = "BEAR_TREND"
	}
}

func computeATRPercentile(bars []models.Candle, currentATR float64) float64 {
	if currentATR <= 0 || len(bars) < 30 {
		return 50.0
	}
	start := len(bars) - 200
	if start < 15 {
		start = 15
	}
	below, total := 0, 0
	for i := start; i <= len(bars); i++ {
		a := indicators.CalculateATR(bars[:i], 14)
		if a > 0 {
			total++
			if a <= currentATR {
				below++
			}
		}
	}
	if total == 0 {
		return 50.0
	}
	return float64(below) / float64(total) * 100.0
}
