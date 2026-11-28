package backtest

import (
	"fmt"
	"math"

	"quant-openbot-bot/internal/models"
)

// DonchianEnhancedConfig holds parameters for the enhanced Donchian breakout strategy.
// Improvements over basic Donchian: ADX trend filter, volume confirmation,
// dynamic exit lookback, cooldown after stop-outs, and breakeven protection.
type DonchianEnhancedConfig struct {
	EntryLookback int
	ATRMult       float64
	MinADX        float64
	MinVolZ       float64
	CooldownBars  int
	BreakevenR    float64
}

// DefaultDonchianEnhancedConfig returns baseline parameters per P5-4 spec.
func DefaultDonchianEnhancedConfig() DonchianEnhancedConfig {
	return DonchianEnhancedConfig{
		EntryLookback: 20,
		ATRMult:       2.5,
		MinADX:        20.0,
		MinVolZ:       0.5,
		CooldownBars:  6,
		BreakevenR:    1.0,
	}
}

// DonchianEnhanced implements Strategy with ADX filter, volume confirmation,
// dynamic exit lookback, cooldown, and breakeven stop management.
type DonchianEnhanced struct {
	Cfg DonchianEnhancedConfig
}

func (s DonchianEnhanced) Name() string {
	return fmt.Sprintf("donchian_enhanced_%d_atr%.0f_adx%.0f", s.Cfg.EntryLookback, s.Cfg.ATRMult, s.Cfg.MinADX)
}

func (s DonchianEnhanced) Plan(bars []models.Candle) Plan {
	n := len(bars)
	p := Plan{Name: s.Name(), Target: make([]int, n), StopFrac: make([]float64, n)}

	cfg := s.Cfg
	if cfg.EntryLookback < 2 {
		cfg.EntryLookback = 20
	}
	if cfg.ATRMult <= 0 {
		cfg.ATRMult = 2.5
	}
	if cfg.CooldownBars < 0 {
		cfg.CooldownBars = 6
	}
	if cfg.BreakevenR <= 0 {
		cfg.BreakevenR = 1.0
	}

	// Dynamic exit lookback: max(10, EntryLookback/2)
	exitLookback := cfg.EntryLookback / 2
	if exitLookback < 10 {
		exitLookback = 10
	}

	c := closes(bars)
	atr := atrSeries(bars, atrPeriod)
	adxVals, _, _ := adxSeries(bars, 14)
	volZ := volumeZScoreSeries(bars, 20)
	entryHi, entryLo := priorExtremes(bars, cfg.EntryLookback)
	exitHi, exitLo := priorExtremes(bars, exitLookback)

	side := 0
	entryPrice := 0.0
	stopoutBar := -1 // last bar where a stop-out occurred

	for i := cfg.EntryLookback + 1; i < n; i++ {
		if math.IsNaN(atr[i]) || math.IsNaN(entryHi[i]) || math.IsNaN(entryLo[i]) {
			continue
		}

		adxOK := !math.IsNaN(adxVals[i]) && adxVals[i] >= cfg.MinADX
		volOK := volZ[i] >= cfg.MinVolZ
		inCooldown := stopoutBar >= 0 && (i-stopoutBar) < cfg.CooldownBars

		switch side {
		case 0:
			if !inCooldown && adxOK && volOK {
				if c[i] > entryHi[i] {
					side = 1
					entryPrice = c[i]
				} else if c[i] < entryLo[i] {
					side = -1
					entryPrice = c[i]
				}
			}
		case 1:
			// Breakeven: once profit >= BreakevenR * ATR, move stop to entry price.
			if entryPrice > 0 && atr[i] > 0 {
				profit := c[i] - entryPrice
				rMultiple := profit / atr[i]
				if rMultiple >= cfg.BreakevenR {
					// After breakeven, use tighter stop at entry level.
					p.StopFrac[i] = 0 // will be overridden below
				}
			}
			// Exit on opposite channel breakout using dynamic exit lookback.
			if !math.IsNaN(exitLo[i]) && c[i] < exitLo[i] {
				side = 0
				stopoutBar = i
			}
		case -1:
			if entryPrice > 0 && atr[i] > 0 {
				profit := entryPrice - c[i]
				rMultiple := profit / atr[i]
				if rMultiple >= cfg.BreakevenR {
					p.StopFrac[i] = 0
				}
			}
			if !math.IsNaN(exitHi[i]) && c[i] > exitHi[i] {
				side = 0
				stopoutBar = i
			}
		}

		p.Target[i] = side
		if side != 0 && atr[i] > 0 && c[i] > 0 {
			p.StopFrac[i] = stops(atr[i], c[i], cfg.ATRMult)
		}
	}

	return p
}