package backtest

import (
	"context"
	"math"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
)

// GeneralizedBreakoutConfig holds adaptive parameters for the SOL Especialista
// breakout logic applied to any asset. The alpha thesis: assets with high
// intraday volatility, concentrated liquidity and strong trend persistence
// (Hurst > 0.6) exhibit post-breakout expansion that can be captured by a
// Donchian-20 breakout confirmed by EMA21 pullback and EMA200 trend filter.
//
// Parameters adapt per asset via InstrumentProfile so the same logic works
// across different volatility and liquidity regimes without manual tuning.
type GeneralizedBreakoutConfig struct {
	// EntryLookback is the Donchian channel lookback for breakout detection.
	// Adaptive: scaled by asset volatility (higher vol -> shorter lookback).
	EntryLookback int
	// PullbackEMA is the fast EMA used for pullback confirmation on entry.
	PullbackEMA int
	// TrendEMA is the slow EMA used as trend filter (price must be above for
	// longs, below for shorts).
	TrendEMA int
	// ATRMult is the stop distance as a multiple of ATR(14).
	ATRMult float64
	// MinATRPct filters out quiet markets (ATR/price % below this threshold).
	MinATRPct float64
	// MaxATRPct filters out extreme volatility spikes.
	MaxATRPct float64
	// AllowShort enables short entries when price is below trend.
	AllowShort bool
	// BreakevenR is the R-multiple at which stop moves to breakeven.
	BreakevenR float64
	// TakeProfitR is the R-multiple for full exit.
	TakeProfitR float64
}

// InstrumentProfile describes an asset's characteristics for adaptive
// parameter scaling. Built from historical data or configured manually.
type InstrumentProfile struct {
	// Symbol is the instrument identifier (e.g. "SOL-USDT-SWAP").
	Symbol string
	// AvgATRPct is the average ATR(14)/price percentage over the sample.
	// Higher values indicate more volatile instruments.
	AvgATRPct float64
	// SpreadBps is the typical spread in basis points. Higher spread assets
	// need wider stops and larger breakout confirmation.
	SpreadBps float64
	// TrendPersistence measures how often the asset trends vs ranges.
	// Values > 0.6 suggest trend-following suitability. Estimated from
	// Hurst exponent or ADX persistence.
	TrendPersistence float64
}

// DefaultGeneralizedBreakoutConfig returns the baseline configuration derived
// from the SOL Especialista strategy parameters.
func DefaultGeneralizedBreakoutConfig() GeneralizedBreakoutConfig {
	return GeneralizedBreakoutConfig{
		EntryLookback: 20,
		PullbackEMA:   21,
		TrendEMA:      200,
		ATRMult:       3.0,
		MinATRPct:     0.5,
		MaxATRPct:     8.0,
		AllowShort:    true,
		BreakevenR:    1.1,
		TakeProfitR:   2.0,
	}
}

// AdaptConfig scales the base configuration using the instrument profile.
// Higher volatility assets get shorter lookbacks and wider stops; higher
// spread assets get wider breakout confirmation thresholds.
func AdaptConfig(base GeneralizedBreakoutConfig, profile InstrumentProfile) GeneralizedBreakoutConfig {
	cfg := base

	// Scale entry lookback inversely with volatility: volatile assets break
	// out faster, so a shorter channel catches more valid signals.
	if profile.AvgATRPct > 0 {
		volScale := 2.0 / (profile.AvgATRPct + 1.0)
		adjusted := int(math.Round(float64(cfg.EntryLookback) * volScale))
		if adjusted < 10 {
			adjusted = 10
		}
		if adjusted > 40 {
			adjusted = 40
		}
		cfg.EntryLookback = adjusted
	}

	// Widen stop for high-spread assets to avoid noise stops.
	if profile.SpreadBps > 5 {
		spreadAdj := profile.SpreadBps / 10.0
		cfg.ATRMult = math.Max(cfg.ATRMult, 3.0+spreadAdj*0.5)
	}

	// Raise minimum ATR threshold for noisy assets.
	if profile.SpreadBps > 10 {
		cfg.MinATRPct = math.Max(cfg.MinATRPct, profile.SpreadBps/20.0)
	}

	return cfg
}

// ComputeInstrumentProfile estimates an instrument's profile from historical
// bars. Uses decimal arithmetic for financial calculations per AGENTS.md.
func ComputeInstrumentProfile(ctx context.Context, symbol string, bars []models.Candle) InstrumentProfile {
	profile := InstrumentProfile{Symbol: symbol}
	if len(bars) < 20 {
		return profile
	}

	// Compute average ATR percentage using decimal for precision.
	var sumATRPct decimal.Decimal
	count := 0
	atrVals := atrSeries(bars, 14)
	for i := range bars {
		if ctx.Err() != nil {
			return profile
		}
		if math.IsNaN(atrVals[i]) || bars[i].Close <= 0 {
			continue
		}
		price := decimal.NewFromFloat(bars[i].Close)
		atr := decimal.NewFromFloat(atrVals[i])
		pct := atr.Div(price).Mul(decimal.NewFromInt(100))
		sumATRPct = sumATRPct.Add(pct)
		count++
	}
	if count > 0 {
		avgPct, _ := sumATRPct.Div(decimal.NewFromInt(int64(count))).Float64()
		profile.AvgATRPct = avgPct
	}

	// Estimate trend persistence from ADX: fraction of bars with ADX > 25.
	adxVals, _, _ := adxSeries(bars, 14)
	trendBars := 0
	totalBars := 0
	for i := range adxVals {
		if math.IsNaN(adxVals[i]) {
			continue
		}
		totalBars++
		if adxVals[i] > 25 {
			trendBars++
		}
	}
	if totalBars > 0 {
		profile.TrendPersistence = float64(trendBars) / float64(totalBars)
	}

	return profile
}

// GeneralizedBreakoutSignals generates target signals using the SOL Especialista
// logic adapted for any instrument. The entry conditions are:
//
// LONG: Close > 20-bar highest high AND (pullback to EMA21 confirmed OR direct
// breakout) AND Close > EMA200 AND ATR% within bounds.
//
// SHORT: Mirror of LONG when AllowShort is true.
//
// Exit: opposite channel breakout or trend flip.
//
// All financial comparisons use decimal arithmetic internally; the output
// Target/Stop/Score arrays remain float64 for compatibility with the existing
// portfolio simulator pipeline.
func GeneralizedBreakoutSignals(ctx context.Context, symbol string, bars []models.Candle, cfg GeneralizedBreakoutConfig) SymbolSignals {
	out := PrepareSignals(symbol, bars)
	n := len(bars)
	out.Target = make([]int, n)
	out.Score = make([]float64, n)
	out.Stop = make([]float64, n)

	if cfg.EntryLookback < 2 {
		cfg.EntryLookback = 20
	}
	if cfg.PullbackEMA < 2 {
		cfg.PullbackEMA = 21
	}
	if cfg.TrendEMA < 2 {
		cfg.TrendEMA = 200
	}
	if cfg.ATRMult <= 0 {
		cfg.ATRMult = 3.0
	}
	if cfg.MaxATRPct <= 0 {
		cfg.MaxATRPct = 8.0
	}

	cl := closes(bars)
	atr := atrSeries(bars, 14)
	trendEMA := emaSeries(cl, cfg.TrendEMA)
	pullbackEMA := emaSeries(cl, cfg.PullbackEMA)

	// Pre-compute ATR percentage and prior extremes.
	atrPct := make([]float64, n)
	for i := range bars {
		atrPct[i] = atrFraction(cl[i], atr[i]) * 100
	}

	prevHigh, prevLow := priorExtremes(bars, cfg.EntryLookback)

	side := 0
	for i := range bars {
		if ctx.Err() != nil {
			break
		}
		if i < cfg.EntryLookback || math.IsNaN(trendEMA[i]) || math.IsNaN(pullbackEMA[i]) ||
			math.IsNaN(prevHigh[i]) || math.IsNaN(atr[i]) {
			continue
		}

		// Use decimal for financial threshold comparisons.
		priceDec := decimal.NewFromFloat(cl[i])
		trendDec := decimal.NewFromFloat(trendEMA[i])
		pullbackDec := decimal.NewFromFloat(pullbackEMA[i])
		prevCloseDec := decimal.NewFromFloat(cl[i-1])

		aboveTrend := priceDec.GreaterThan(trendDec)
		belowTrend := priceDec.LessThan(trendDec)
		volOK := atrPct[i] >= cfg.MinATRPct && atrPct[i] <= cfg.MaxATRPct

		longOK := volOK && aboveTrend
		shortOK := cfg.AllowShort && volOK && belowTrend

		// Pullback confirmation: price touched EMA21 and bounced.
		lowDec := decimal.NewFromFloat(bars[i].Low)
		highDec := decimal.NewFromFloat(bars[i].High)
		longPullback := lowDec.LessThanOrEqual(pullbackDec) && priceDec.GreaterThan(pullbackDec) && priceDec.GreaterThan(prevCloseDec)
		shortPullback := highDec.GreaterThanOrEqual(pullbackDec) && priceDec.LessThan(pullbackDec) && priceDec.LessThan(prevCloseDec)

		// Direct breakout.
		prevHighDec := decimal.NewFromFloat(prevHigh[i])
		prevLowDec := decimal.NewFromFloat(prevLow[i])
		longBreakout := priceDec.GreaterThan(prevHighDec)
		shortBreakout := priceDec.LessThan(prevLowDec)

		switch side {
		case 0:
			if longOK && (longBreakout || longPullback) {
				side = 1
			} else if shortOK && (shortBreakout || shortPullback) {
				side = -1
			}
		case 1:
			// Exit on trend flip or opposite breakout.
			if !aboveTrend || priceDec.LessThan(prevLowDec) {
				side = 0
				if shortOK && shortBreakout {
					side = -1
				}
			}
		case -1:
			if !belowTrend || priceDec.GreaterThan(prevHighDec) {
				side = 0
				if longOK && longBreakout {
					side = 1
				}
			}
		}

		out.Target[i] = side
		if side != 0 {
			out.Stop[i] = clampStopFrac(atrFraction(cl[i], atr[i]) * cfg.ATRMult)
			// Score: breakout strength normalized by volatility.
			atrPctSafe := math.Max(atrPct[i]/100, 1e-9)
			if side > 0 {
				out.Score[i] = (cl[i]/prevHigh[i] - 1) / atrPctSafe
			} else {
				out.Score[i] = (1 - cl[i]/prevLow[i]) / atrPctSafe
			}
		}
	}
	return out
}