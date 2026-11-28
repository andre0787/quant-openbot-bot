package backtest

import (
	"math"
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestVWAPMeanReversion_Name(t *testing.T) {
	s := VWAPMeanReversion{Cfg: DefaultVWAPMeanReversionConfig()}
	name := s.Name()
	if name == "" {
		t.Error("expected non-empty strategy name")
	}
}

func TestVWAPMeanReversion_EmptyBars(t *testing.T) {
	s := VWAPMeanReversion{Cfg: DefaultVWAPMeanReversionConfig()}
	p := s.Plan(nil)
	if len(p.Target) != 0 {
		t.Errorf("expected empty plan for nil bars, got %d targets", len(p.Target))
	}
}

func TestVWAPMeanReversion_ShortBars(t *testing.T) {
	s := VWAPMeanReversion{Cfg: DefaultVWAPMeanReversionConfig()}
	bars := make([]models.Candle, 20)
	for i := range bars {
		bars[i] = models.Candle{Close: 100 + float64(i), High: 101 + float64(i), Low: 99 + float64(i), Volume: 1000}
	}
	p := s.Plan(bars)
	if len(p.Target) != 20 {
		t.Errorf("expected plan length 20, got %d", len(p.Target))
	}
	for i, tgt := range p.Target {
		if tgt != 0 {
			t.Errorf("target[%d] = %d, want 0 (insufficient data)", i, tgt)
		}
	}
}

func TestVWAPMeanReversion_LongEntry(t *testing.T) {
	cfg := DefaultVWAPMeanReversionConfig()
	cfg.MaxADX = 100         // disable ADX filter
	cfg.RSILow = 100         // accept any RSI for long
	cfg.StdDevMult = 0.5     // tighten band so dip triggers entry easily
	cfg.TimeStopBars = 100
	cfg.SkipRegimeFilter = true // isolate VWAP logic from regime classification

	s := VWAPMeanReversion{Cfg: cfg}

	// Create ranging market with varying prices to establish VWAP around 100,
	// then a sustained dip that breaches the tightened lower band.
	// Use small ATR ranges to avoid triggering DEFENSIVE_STORM regime.
	n := 200
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		price := 100.0
		// Add some variation in first half to establish VWAP/stddev baseline.
		if i < 80 {
			price = 100.0 + float64(i%5)*0.5 // oscillate 100-102
		} else if i >= 90 && i <= 120 {
			price = 92.0 // sustained dip well below VWAP(~100)
		} else if i > 120 {
			price = 100.0 // revert
		}
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600000,
			Open:      price - 0.1,
			High:      price + 0.3,
			Low:       price - 0.3,
			Close:     price,
			Volume:    1000 + float64(i%10)*10, // slight volume variation
		}
	}

	p := s.Plan(bars)
	if len(p.Target) != n {
		t.Fatalf("plan length = %d, want %d", len(p.Target), n)
	}

	// Should have at least one LONG target during or after the dip.
	hasLong := false
	for i := 90; i < n; i++ {
		if p.Target[i] == 1 {
			hasLong = true
			break
		}
	}
	if !hasLong {
		t.Error("expected at least one LONG entry after dip below VWAP")
	}
}

func TestVWAPMeanReversion_TimeStop(t *testing.T) {
	cfg := DefaultVWAPMeanReversionConfig()
	cfg.MaxADX = 100
	cfg.RSILow = 100
	cfg.TimeStopBars = 5

	s := VWAPMeanReversion{Cfg: cfg}

	n := 150
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		price := 100.0
		if i >= 60 && i <= 70 {
			price = 80.0 // deep dip
		}
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600000,
			Open:      price - 0.1,
			High:      price + 0.3,
			Low:       price - 0.3,
			Close:     price,
			Volume:    1000,
		}
	}

	p := s.Plan(bars)

	// No continuous run of non-zero targets should exceed TimeStopBars significantly.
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
	if maxRun > cfg.TimeStopBars+5 {
		t.Errorf("max consecutive position run = %d, expected <= %d + tolerance", maxRun, cfg.TimeStopBars)
	}
}

func TestVWAPMeanReversion_RevertToVWAP(t *testing.T) {
	cfg := DefaultVWAPMeanReversionConfig()
	cfg.MaxADX = 100
	cfg.RSILow = 100
	cfg.TimeStopBars = 100

	s := VWAPMeanReversion{Cfg: cfg}

	// Price dips then reverts to VWAP — should exit on reversion.
	n := 200
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		price := 100.0
		if i >= 80 && i <= 90 {
			price = 70.0 // deep dip
		} else if i > 90 {
			price = 100.0 // revert to VWAP level
		}
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600000,
			Open:      price - 0.1,
			High:      price + 0.3,
			Low:       price - 0.3,
			Close:     price,
			Volume:    1000,
		}
	}

	p := s.Plan(bars)

	// After price reverts to ~100 (VWAP area), position should close.
	lastNonZero := -1
	for i := 0; i < n; i++ {
		if p.Target[i] != 0 {
			lastNonZero = i
		}
	}
	// Position should not persist much beyond the reversion point (~bar 90).
	if lastNonZero > 110 {
		t.Errorf("position persisted to bar %d, expected closure near VWAP reversion (~bar 90-100)", lastNonZero)
	}
}

func TestVWAPMeanReversion_StopFracPositive(t *testing.T) {
	cfg := DefaultVWAPMeanReversionConfig()
	cfg.MaxADX = 100
	cfg.RSILow = 100

	s := VWAPMeanReversion{Cfg: cfg}

	n := 150
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		price := 100.0
		if i >= 70 && i <= 80 {
			price = 70.0
		}
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600000,
			Open:      price - 0.1,
			High:      price + 0.3,
			Low:       price - 0.3,
			Close:     price,
			Volume:    1000,
		}
	}

	p := s.Plan(bars)

	for i := 60; i < n; i++ {
		if p.Target[i] != 0 && p.StopFrac[i] <= 0 {
			t.Errorf("bar %d: target=%d but stopFrac=%f (should be > 0)", i, p.Target[i], p.StopFrac[i])
		}
		if p.StopFrac[i] > 0 && math.IsNaN(p.StopFrac[i]) {
			t.Errorf("bar %d: stopFrac is NaN", i)
		}
	}
}

func TestVWAPStdDevSeries(t *testing.T) {
	bars := make([]models.Candle, 100)
	for i := range bars {
		bars[i] = models.Candle{
			High:   100 + float64(i%5),
			Low:    98 + float64(i%5),
			Close:  99 + float64(i%5),
			Volume: 1000,
		}
	}

	sd := vwapStdDevSeries(bars, 20)
	if len(sd) != 100 {
		t.Fatalf("length = %d, want 100", len(sd))
	}

	// First 19 values should be NaN.
	for i := 0; i < 19; i++ {
		if !math.IsNaN(sd[i]) {
			t.Errorf("sd[%d] = %f, want NaN (warmup)", i, sd[i])
		}
	}

	// Valid values should be positive.
	for i := 19; i < 100; i++ {
		if math.IsNaN(sd[i]) {
			t.Errorf("sd[%d] is NaN, want valid value", i)
		} else if sd[i] < 0 {
			t.Errorf("sd[%d] = %f, want >= 0", i, sd[i])
		}
	}
}

func TestVWAPMeanReversion_DefaultConfig(t *testing.T) {
	cfg := DefaultVWAPMeanReversionConfig()
	if cfg.VWAPPeriod != 50 {
		t.Errorf("VWAPPeriod = %d, want 50", cfg.VWAPPeriod)
	}
	if cfg.StdDevMult != 2.0 {
		t.Errorf("StdDevMult = %f, want 2.0", cfg.StdDevMult)
	}
	if cfg.RSILow != 35.0 {
		t.Errorf("RSILow = %f, want 35.0", cfg.RSILow)
	}
	if cfg.MaxADX != 25.0 {
		t.Errorf("MaxADX = %f, want 25.0", cfg.MaxADX)
	}
	if cfg.ATRMult != 2.5 {
		t.Errorf("ATRMult = %f, want 2.5", cfg.ATRMult)
	}
	if cfg.TimeStopBars != 12 {
		t.Errorf("TimeStopBars = %d, want 12", cfg.TimeStopBars)
	}
}