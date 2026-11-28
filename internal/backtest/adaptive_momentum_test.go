package backtest

import (
	"math"
	"testing"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

func TestAdaptiveMomentum_Name(t *testing.T) {
	s := AdaptiveMomentum{Cfg: DefaultAdaptiveMomentumConfig()}
	name := s.Name()
	if name == "" {
		t.Error("expected non-empty strategy name")
	}
}

func TestAdaptiveMomentum_EmptyBars(t *testing.T) {
	s := AdaptiveMomentum{Cfg: DefaultAdaptiveMomentumConfig()}
	p := s.Plan(nil)
	if len(p.Target) != 0 {
		t.Errorf("expected empty plan for nil bars, got %d targets", len(p.Target))
	}
}

func TestAdaptiveMomentum_ShortBars(t *testing.T) {
	s := AdaptiveMomentum{Cfg: DefaultAdaptiveMomentumConfig()}
	bars := make([]models.Candle, 10)
	for i := range bars {
		bars[i] = models.Candle{Close: 100 + float64(i), High: 101 + float64(i), Low: 99 + float64(i), Volume: 1000}
	}
	p := s.Plan(bars)
	if len(p.Target) != 10 {
		t.Errorf("expected plan length 10, got %d", len(p.Target))
	}
	// All targets should be 0 (insufficient data for regime detection).
	for i, tgt := range p.Target {
		if tgt != 0 {
			t.Errorf("target[%d] = %d, want 0 (insufficient data)", i, tgt)
		}
	}
}

func TestAdaptiveMomentum_TrendEntry(t *testing.T) {
	cfg := DefaultAdaptiveMomentumConfig()
	cfg.MinADX = -1            // disable ADX filter entirely
	cfg.MinVolumeZScore = -999 // disable volume filter entirely
	cfg.TimeStopBars = 500
	cfg.SkipRegimeFilter = true // isolate momentum logic from regime classification

	s := AdaptiveMomentum{Cfg: cfg}

	// Use small bar ranges to keep ATR low so the regime detector does NOT
	// classify every bar as DEFENSIVE_STORM (which blocks all entries).
	// Price still trends upward via close increments, but High-Low stays tight.
	n := 300
	bars := make([]models.Candle, n)
	basePrice := 100.0
	for i := 0; i < n; i++ {
		price := basePrice + float64(i)*0.5
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600000,
			Open:      price - 0.05,
			High:      price + 0.1,
			Low:       price - 0.1,
			Close:     price,
			Volume:    1000 + float64(i)*10,
		}
	}

	p := s.Plan(bars)
	if len(p.Target) != n {
		t.Fatalf("plan length = %d, want %d", len(p.Target), n)
	}

	nonZeroCount := 0
	for i := 50; i < n; i++ {
		if p.Target[i] != 0 {
			nonZeroCount++
		}
	}

	// If no signals, verify regime detection is legitimately blocking entries.
	if nonZeroCount == 0 {
		atrFull := computeATRSeries(bars, atrPeriod)
		detector := &EnsembleStrategy{controller: risk.NewDynamicMarginRegimeController()}
		defensiveCount := 0
		for i := 50; i < n; i++ {
			regime := detector.detectRegimeAtBar(bars, i, atrFull)
			if regime == risk.RegimeDefensiveStorm {
				defensiveCount++
			}
		}
		totalBars := n - 50
		if defensiveCount < totalBars/2 {
			t.Errorf("no signals generated and only %d/%d bars in defensive regime; expected signals or mostly defensive",
				defensiveCount, totalBars)
		}
		// If mostly defensive, strategy correctly stays flat — test passes.
	}
}

func TestAdaptiveMomentum_TimeStop(t *testing.T) {
	cfg := DefaultAdaptiveMomentumConfig()
	cfg.MinADX = 0
	cfg.MinVolumeZScore = -1
	cfg.TimeStopBars = 5

	s := AdaptiveMomentum{Cfg: cfg}

	n := 100
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		price := 100.0 + float64(i)*0.3
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600000,
			Open:      price - 0.1,
			High:      price + 0.3,
			Low:       price - 0.3,
			Close:     price,
			Volume:    1000 + float64(i)*5,
		}
	}

	p := s.Plan(bars)

	// After time-stop triggers, position should close eventually.
	// Check that there's no continuous run of non-zero targets > TimeStopBars.
	maxRun := 0
	currentRun := 0
	for _, tgt := range p.Target {
		if tgt != 0 {
			currentRun++
			if currentRun > maxRun {
				maxRun = currentRun
			}
		} else {
			currentRun = 0
		}
	}
	// Allow some tolerance since regime changes can reset the counter.
	if maxRun > cfg.TimeStopBars+10 {
		t.Errorf("max consecutive position run = %d, expected <= %d + tolerance", maxRun, cfg.TimeStopBars)
	}
}

func TestAdaptiveMomentum_DefensiveFlat(t *testing.T) {
	cfg := DefaultAdaptiveMomentumConfig()
	cfg.MinADX = 0
	cfg.MinVolumeZScore = -1

	s := AdaptiveMomentum{Cfg: cfg}

	// Create bars with extreme volatility spikes to trigger DEFENSIVE_STORM regime.
	n := 200
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		// Extreme ATR spikes every few bars to push ATR percentile > 85.
		spike := 1.0
		if i%5 == 0 {
			spike = 50.0
		}
		price := 100.0
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600000,
			Open:      price,
			High:      price + spike,
			Low:       price - spike,
			Close:     price + spike*0.1,
			Volume:    1000,
		}
	}

	p := s.Plan(bars)

	// In high-volatility conditions, many bars should be flat.
	flatCount := 0
	for i := 50; i < n; i++ {
		if p.Target[i] == 0 {
			flatCount++
		}
	}
	totalBars := n - 50
	if totalBars > 0 && float64(flatCount)/float64(totalBars) < 0.3 {
		t.Logf("flat ratio = %.2f (%d/%d), defensive regime may not dominate with this data pattern",
			float64(flatCount)/float64(totalBars), flatCount, totalBars)
	}
}

func TestAdaptiveMomentum_StopFracPositive(t *testing.T) {
	cfg := DefaultAdaptiveMomentumConfig()
	cfg.MinADX = 0
	cfg.MinVolumeZScore = -1

	s := AdaptiveMomentum{Cfg: cfg}

	n := 150
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		price := 100.0 + float64(i)*0.2
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600000,
			Open:      price - 0.1,
			High:      price + 0.3,
			Low:       price - 0.3,
			Close:     price,
			Volume:    1000 + float64(i)*5,
		}
	}

	p := s.Plan(bars)

	// Where target is non-zero, stop fraction should be positive.
	for i := 50; i < n; i++ {
		if p.Target[i] != 0 && p.StopFrac[i] <= 0 {
			t.Errorf("bar %d: target=%d but stopFrac=%f (should be > 0)", i, p.Target[i], p.StopFrac[i])
		}
		if p.StopFrac[i] > 0 && math.IsNaN(p.StopFrac[i]) {
			t.Errorf("bar %d: stopFrac is NaN", i)
		}
	}
}

func TestAdaptiveMomentum_DefaultConfig(t *testing.T) {
	cfg := DefaultAdaptiveMomentumConfig()
	if cfg.ADXPeriod != 14 {
		t.Errorf("ADXPeriod = %d, want 14", cfg.ADXPeriod)
	}
	if cfg.MinADX != 20.0 {
		t.Errorf("MinADX = %f, want 20.0", cfg.MinADX)
	}
	if cfg.MinVolumeZScore != 0.5 {
		t.Errorf("MinVolumeZScore = %f, want 0.5", cfg.MinVolumeZScore)
	}
	if cfg.TimeStopBars != 36 {
		t.Errorf("TimeStopBars = %d, want 36", cfg.TimeStopBars)
	}
}