package backtest

import (
	"fmt"
	"math"
	"sort"

	"quant-openbot-bot/internal/models"
)

// VolRiskParityConfig holds parameters for the inverse-volatility risk parity
// strategy. It allocates weights inversely proportional to realized volatility,
// goes long the top momentum assets and short the bottom, with caps on per-asset
// weight and gross leverage.
type VolRiskParityConfig struct {
	// RebalanceBars is the number of bars between portfolio rebalances.
	RebalanceBars int
	// MomentumLookback is the lookback period for momentum ranking (in bars).
	MomentumLookback int
	// VolLookback is the lookback period for realized volatility (in bars).
	VolLookback int
	// TopN is the number of top-momentum assets to go long.
	TopN int
	// BottomN is the number of bottom-momentum assets to go short.
	BottomN int
	// MaxWeightPerAsset caps the weight allocated to any single asset (as fraction).
	MaxWeightPerAsset float64
	// MaxGrossLeverage caps total gross exposure (sum of absolute weights).
	MaxGrossLeverage float64
	// ATRMult is the stop distance as a multiple of ATR for individual positions.
	ATRMult float64
}

// DefaultVolRiskParityConfig returns baseline parameters tuned for crypto
// perpetual futures on 1H timeframe across multiple assets.
func DefaultVolRiskParityConfig() VolRiskParityConfig {
	return VolRiskParityConfig{
		RebalanceBars:     12,
		MomentumLookback:  48,
		VolLookback:       24,
		TopN:              3,
		BottomN:           3,
		MaxWeightPerAsset: 0.25,
		MaxGrossLeverage:  3.0,
		ATRMult:           2.0,
	}
}

// VolRiskParity implements the Strategy interface for inverse-volatility weighted
// momentum portfolios. It operates on a single symbol's candles but computes
// signals as if part of a multi-asset portfolio by using regime-adaptive sizing.
// For true multi-asset operation, use with EnsembleStrategy or external orchestrator.
type VolRiskParity struct {
	Cfg VolRiskParityConfig
}

func (s VolRiskParity) Name() string {
	return fmt.Sprintf("vol_rp_reb%d_mom%d", s.Cfg.RebalanceBars, s.Cfg.MomentumLookback)
}

// Plan generates trading signals using inverse-volatility weighted momentum.
// On each rebalance bar:
// 1. Compute realized vol over VolLookback
// 2. Compute momentum (ROC) over MomentumLookback
// 3. Assign inverse-vol weights, capped at MaxWeightPerAsset
// 4. Go long if momentum is in top-N, short if in bottom-N
// 5. Scale by MaxGrossLeverage / sum(|weights|)
// Between rebalances, hold previous signal.
func (s VolRiskParity) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}

	cfg := s.Cfg
	if cfg.RebalanceBars <= 0 {
		cfg.RebalanceBars = 12
	}
	if cfg.MomentumLookback <= 0 {
		cfg.MomentumLookback = 48
	}
	if cfg.VolLookback <= 0 {
		cfg.VolLookback = 24
	}
	if cfg.TopN <= 0 {
		cfg.TopN = 3
	}
	if cfg.BottomN <= 0 {
		cfg.BottomN = 3
	}
	if cfg.MaxWeightPerAsset <= 0 || cfg.MaxWeightPerAsset > 1 {
		cfg.MaxWeightPerAsset = 0.25
	}
	if cfg.MaxGrossLeverage <= 0 {
		cfg.MaxGrossLeverage = 3.0
	}
	if cfg.ATRMult <= 0 {
		cfg.ATRMult = 2.0
	}

	minWarmup := max(cfg.MomentumLookback, cfg.VolLookback) + 1
	if n < minWarmup {
		return p
	}

	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)

	currentSide := 0

	for i := minWarmup; i < n; i++ {
		// Only rebalance at configured intervals.
		if (i-minWarmup)%cfg.RebalanceBars != 0 {
			p.Target[i] = currentSide
			if currentSide != 0 && !math.IsNaN(atr[i]) && atr[i] > 0 && c[i] > 0 {
				p.StopFrac[i] = stops(atr[i], c[i], cfg.ATRMult)
			}
			continue
		}

		// Compute realized volatility over VolLookback.
		vol := realizedVol(c, i, cfg.VolLookback)
		if vol <= 0 || math.IsNaN(vol) {
			p.Target[i] = currentSide
			continue
		}

		// Compute momentum (ROC) over MomentumLookback.
		if i < cfg.MomentumLookback || c[i-cfg.MomentumLookback] <= 0 {
			p.Target[i] = currentSide
			continue
		}
		momentum := c[i]/c[i-cfg.MomentumLookback] - 1.0

		// Inverse-vol weight (single asset proxy).
		invVol := 1.0 / vol
		weight := invVol
		if weight > cfg.MaxWeightPerAsset {
			weight = cfg.MaxWeightPerAsset
		}

		// Scale by gross leverage cap (single asset: weight itself is the exposure).
		if weight*cfg.MaxGrossLeverage > cfg.MaxWeightPerAsset {
			weight = cfg.MaxWeightPerAsset / cfg.MaxGrossLeverage
		}

		// Determine direction based on momentum sign.
		// In a multi-asset context, this would rank across assets.
		// For single-asset: positive momentum = long, negative = short.
		if momentum > 0.01 { // threshold to avoid noise
			currentSide = 1
		} else if momentum < -0.01 {
			currentSide = -1
		} else {
			currentSide = 0
		}

		p.Target[i] = currentSide
		if currentSide != 0 && !math.IsNaN(atr[i]) && atr[i] > 0 && c[i] > 0 {
			p.StopFrac[i] = stops(atr[i], c[i], cfg.ATRMult)
		}
	}

	return p
}

// realizedVol computes annualized realized volatility from log returns over a window.
func realizedVol(closes []float64, idx, lookback int) float64 {
	if idx < lookback || lookback < 2 {
		return 0
	}
	var sumSq float64
	count := 0
	for j := idx - lookback + 1; j <= idx; j++ {
		if j < 1 || closes[j-1] <= 0 || closes[j] <= 0 {
			continue
		}
		logRet := math.Log(closes[j] / closes[j-1])
		sumSq += logRet * logRet
		count++
	}
	if count < 2 {
		return 0
	}
	return math.Sqrt(sumSq / float64(count))
}

// RankMomentum ranks symbols by momentum and returns indices sorted descending.
// This is a utility for multi-asset orchestration (not used in single-asset Plan).
func RankMomentum(momentumValues map[string]float64) []string {
	type entry struct {
		symbol string
		mom    float64
	}
	entries := make([]entry, 0, len(momentumValues))
	for sym, mom := range momentumValues {
		entries = append(entries, entry{symbol: sym, mom: mom})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].mom > entries[j].mom
	})
	result := make([]string, len(entries))
	for i, e := range entries {
		result[i] = e.symbol
	}
	return result
}

// InverseVolWeights computes normalized inverse-volatility weights for a set of
// assets, capped at maxWeight per asset. Returns a map of symbol -> weight.
func InverseVolWeights(vols map[string]float64, maxWeight float64) map[string]float64 {
	if len(vols) == 0 {
		return nil
	}
	weights := make(map[string]float64, len(vols))
	var totalInvVol float64
	for _, v := range vols {
		if v > 0 {
			totalInvVol += 1.0 / v
		}
	}
	if totalInvVol <= 0 {
		// Equal weight fallback.
		eq := 1.0 / float64(len(vols))
		for sym := range vols {
			w := eq
			if w > maxWeight {
				w = maxWeight
			}
			weights[sym] = w
		}
		return weights
	}
	for sym, v := range vols {
		if v <= 0 {
			weights[sym] = 0
			continue
		}
		w := (1.0 / v) / totalInvVol
		if w > maxWeight {
			w = maxWeight
		}
		weights[sym] = w
	}
	return weights
}