package backtest

import (
	"math"
	"strings"
	"testing"
	"time"

	"quant-openbot-bot/internal/models"
)

// makeSweepTestBars creates n candles with controlled OHLCV for sweep reversal testing.
func makeSweepTestBars(n int, price, volume float64) []models.Candle {
	bars := make([]models.Candle, n)
	baseTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		bars[i] = models.Candle{
			Timestamp: baseTime.Add(time.Duration(i) * time.Hour).UnixMilli(),
			Open:      price,
			High:      price + 0.5,
			Low:       price - 0.5,
			Close:     price,
			Volume:    volume,
		}
	}
	return bars
}

func TestLiquiditySweepReversal_Name(t *testing.T) {
	cfg := DefaultLiquiditySweepReversalConfig()
	s := LiquiditySweepReversal{Cfg: cfg}
	name := s.Name()
	if !strings.HasPrefix(name, "sweep_reversal_lb") {
		t.Errorf("expected name to start with 'sweep_reversal_lb', got %q", name)
	}
	if !strings.Contains(name, "adx") {
		t.Errorf("expected name to contain 'adx', got %q", name)
	}
}

func TestLiquiditySweepReversal_EmptyBars(t *testing.T) {
	s := LiquiditySweepReversal{Cfg: DefaultLiquiditySweepReversalConfig()}
	p := s.Plan(nil)
	if len(p.Target) != 0 {
		t.Errorf("expected empty plan for nil bars, got %d targets", len(p.Target))
	}
	p2 := s.Plan([]models.Candle{})
	if len(p2.Target) != 0 {
		t.Errorf("expected empty plan for empty bars, got %d targets", len(p2.Target))
	}
}

func TestLiquiditySweepReversal_InsufficientBars(t *testing.T) {
	cfg := DefaultLiquiditySweepReversalConfig() // SweepLookback=20
	s := LiquiditySweepReversal{Cfg: cfg}
	bars := makeSweepTestBars(21, 100, 1000)
	p := s.Plan(bars)
	allZero := true
	for _, v := range p.Target {
		if v != 0 {
			allZero = false
			break
		}
	}
	if !allZero {
		t.Error("expected all-zero targets when bars < lookback+2")
	}
}

func TestLiquiditySweepReversal_BearSweepLong(t *testing.T) {
	cfg := LiquiditySweepReversalConfig{
		SweepLookback:   5,
		ADXPeriod:       5,
		MaxADX:          100.0,
		MinVolumeZScore: -999.0,
		VWAPPeriod:      5,
		ATRMult:         1.5,
		ScaleOutR:       1.5,
		TimeStopBars:    50,
	}
	s := LiquiditySweepReversal{Cfg: cfg}

	n := 30
	bars := makeSweepTestBars(n, 100, 1000)

	// Create ranging market with small oscillation to avoid zero-variance issues.
	for i := 0; i < n; i++ {
		offset := float64(i%5) * 0.2
		bars[i].Close = 100 + offset
		bars[i].Open = 100 + offset
		bars[i].High = 100 + offset + 0.5
		bars[i].Low = 100 + offset - 0.5
		bars[i].Volume = 1000 + float64(i%3)*100
	}

	// Set prior low in bars[20..24] to 98.
	for i := 20; i < 25; i++ {
		bars[i].Low = 98.0
	}

	// Bar 26: bear sweep — Low breaks below 98, Close > 98, big lower wick.
	bars[26].Low = 96.0
	bars[26].High = 101.0
	bars[26].Open = 100.5
	bars[26].Close = 100.5
	bars[26].Volume = 3000

	p := s.Plan(bars)
	foundLong := false
	for i := 26; i < n; i++ {
		if p.Target[i] == 1 {
			foundLong = true
			break
		}
	}
	if !foundLong {
		t.Error("expected LONG signal after bear sweep")
	}
}

func TestLiquiditySweepReversal_BullSweepShort(t *testing.T) {
	cfg := LiquiditySweepReversalConfig{
		SweepLookback:   5,
		ADXPeriod:       5,
		MaxADX:          100.0,
		MinVolumeZScore: -999.0,
		VWAPPeriod:      5,
		ATRMult:         1.5,
		ScaleOutR:       1.5,
		TimeStopBars:    50,
	}
	s := LiquiditySweepReversal{Cfg: cfg}

	n := 30
	bars := makeSweepTestBars(n, 100, 1000)

	for i := 0; i < n; i++ {
		offset := float64(i%5) * 0.2
		bars[i].Close = 100 + offset
		bars[i].Open = 100 + offset
		bars[i].High = 100 + offset + 0.5
		bars[i].Low = 100 + offset - 0.5
		bars[i].Volume = 1000 + float64(i%3)*100
	}

	// Set prior high in bars[20..24] to 102.
	for i := 20; i < 25; i++ {
		bars[i].High = 102.0
	}

	// Bar 26: bull sweep — High breaks above 102, Close < 102, big upper wick.
	bars[26].High = 104.0
	bars[26].Low = 99.0
	bars[26].Open = 99.5
	bars[26].Close = 99.5
	bars[26].Volume = 3000

	p := s.Plan(bars)
	foundShort := false
	for i := 26; i < n; i++ {
		if p.Target[i] == -1 {
			foundShort = true
			break
		}
	}
	if !foundShort {
		t.Error("expected SHORT signal after bull sweep")
	}
}

func TestLiquiditySweepReversal_ADXFilter(t *testing.T) {
	cfg := LiquiditySweepReversalConfig{
		SweepLookback:   5,
		ADXPeriod:       5,
		MaxADX:          0.001,
		MinVolumeZScore: -999.0,
		VWAPPeriod:      5,
		ATRMult:         1.5,
		ScaleOutR:       1.5,
		TimeStopBars:    50,
	}
	s := LiquiditySweepReversal{Cfg: cfg}

	n := 30
	bars := makeSweepTestBars(n, 100, 1000)
	for i := 0; i < n; i++ {
		offset := float64(i%5) * 0.2
		bars[i].Close = 100 + offset
		bars[i].Open = 100 + offset
		bars[i].High = 100 + offset + 0.5
		bars[i].Low = 100 + offset - 0.5
	}
	for i := 20; i < 25; i++ {
		bars[i].Low = 98.0
	}
	bars[26].Low = 96.0
	bars[26].Close = 100.5
	bars[26].Open = 100.5
	bars[26].High = 101.0

	p := s.Plan(bars)
	allZero := true
	for _, v := range p.Target {
		if v != 0 {
			allZero = false
			break
		}
	}
	if !allZero {
		t.Error("expected no signals when MaxADX is near zero")
	}
}

func TestLiquiditySweepReversal_VolumeFilter(t *testing.T) {
	cfg := LiquiditySweepReversalConfig{
		SweepLookback:   5,
		ADXPeriod:       5,
		MaxADX:          100.0,
		MinVolumeZScore: 999.0,
		VWAPPeriod:      5,
		ATRMult:         1.5,
		ScaleOutR:       1.5,
		TimeStopBars:    50,
	}
	s := LiquiditySweepReversal{Cfg: cfg}

	n := 30
	bars := makeSweepTestBars(n, 100, 1000)
	for i := 0; i < n; i++ {
		offset := float64(i%5) * 0.2
		bars[i].Close = 100 + offset
		bars[i].Open = 100 + offset
		bars[i].High = 100 + offset + 0.5
		bars[i].Low = 100 + offset - 0.5
	}
	for i := 20; i < 25; i++ {
		bars[i].Low = 98.0
	}
	bars[26].Low = 96.0
	bars[26].Close = 100.5
	bars[26].Open = 100.5
	bars[26].High = 101.0

	p := s.Plan(bars)
	allZero := true
	for _, v := range p.Target {
		if v != 0 {
			allZero = false
			break
		}
	}
	if !allZero {
		t.Error("expected no signals when volume z-score filter is impossibly high")
	}
}

func TestLiquiditySweepReversal_TimeStop(t *testing.T) {
	cfg := LiquiditySweepReversalConfig{
		SweepLookback:   5,
		ADXPeriod:       5,
		MaxADX:          100.0,
		MinVolumeZScore: -999.0,
		VWAPPeriod:      5,
		ATRMult:         1.5,
		ScaleOutR:       1.5,
		TimeStopBars:    3,
	}
	s := LiquiditySweepReversal{Cfg: cfg}

	n := 40
	bars := makeSweepTestBars(n, 100, 1000)
	for i := 0; i < n; i++ {
		offset := float64(i%5) * 0.2
		bars[i].Close = 100 + offset
		bars[i].Open = 100 + offset
		bars[i].High = 100 + offset + 0.5
		bars[i].Low = 100 + offset - 0.5
		bars[i].Volume = 1000 + float64(i%3)*100
	}
	for i := 20; i < 25; i++ {
		bars[i].Low = 98.0
	}
	bars[26].Low = 96.0
	bars[26].Close = 100.5
	bars[26].Open = 100.5
	bars[26].High = 101.0
	bars[26].Volume = 3000

	p := s.Plan(bars)

	entryIdx := -1
	for i := 26; i < n; i++ {
		if p.Target[i] == 1 {
			entryIdx = i
			break
		}
	}
	if entryIdx < 0 {
		t.Fatal("expected LONG entry for time-stop test")
	}
	exitIdx := entryIdx + cfg.TimeStopBars
	if exitIdx < n && p.Target[exitIdx] != 0 {
		t.Errorf("expected flat (0) at bar %d after time-stop, got %d", exitIdx, p.Target[exitIdx])
	}
}

func TestDetectSweepAtBar(t *testing.T) {
	bars := makeSweepTestBars(20, 100, 1000)
	lookback := 5

	for i := 10; i < 15; i++ {
		bars[i].High = 105.0
		bars[i].Low = 95.0
	}

	// Bull sweep at bar 15.
	bars[15].High = 108.0
	bars[15].Close = 103.0
	bars[15].Open = 104.0
	bars[15].Low = 102.0

	bull, bear := detectSweepAtBar(bars, 15, lookback)
	if !bull {
		t.Error("expected bull sweep at bar 15")
	}
	if bear {
		t.Error("did not expect bear sweep at bar 15")
	}

	// Bear sweep.
	bars2 := makeSweepTestBars(20, 100, 1000)
	for i := 10; i < 15; i++ {
		bars2[i].High = 105.0
		bars2[i].Low = 95.0
	}
	bars2[15].Low = 92.0
	bars2[15].Close = 97.0
	bars2[15].Open = 96.0
	bars2[15].High = 98.0

	bull2, bear2 := detectSweepAtBar(bars2, 15, lookback)
	if bull2 {
		t.Error("did not expect bull sweep for bear sweep bar")
	}
	if !bear2 {
		t.Error("expected bear sweep at bar 15")
	}

	// No sweep.
	bars3 := makeSweepTestBars(20, 100, 1000)
	for i := 10; i < 15; i++ {
		bars3[i].High = 105.0
		bars3[i].Low = 95.0
	}
	bars3[15].High = 103.0
	bars3[15].Low = 97.0
	bars3[15].Close = 100.0
	bars3[15].Open = 100.0

	bull3, bear3 := detectSweepAtBar(bars3, 15, lookback)
	if bull3 || bear3 {
		t.Error("expected no sweep for bar within prior range")
	}

	// Out of bounds.
	bull4, bear4 := detectSweepAtBar(bars, 0, lookback)
	if bull4 || bear4 {
		t.Error("expected no sweep when idx < lookback")
	}
}

func TestVwapSeries(t *testing.T) {
	bars := makeSweepTestBars(30, 100, 1000)
	for i := range bars {
		bars[i].Close = 100 + float64(i)*0.5
		bars[i].High = bars[i].Close + 1.0
		bars[i].Low = bars[i].Close - 1.0
	}
	period := 10
	vwap := vwapSeries(bars, period)

	for i := 0; i < period-1; i++ {
		if !math.IsNaN(vwap[i]) {
			t.Errorf("expected NaN at index %d, got %f", i, vwap[i])
		}
	}
	if math.IsNaN(vwap[period-1]) {
		t.Fatal("expected valid VWAP at index period-1")
	}

	vwapEmpty := vwapSeries(nil, 10)
	if len(vwapEmpty) != 0 {
		t.Error("expected empty VWAP for nil bars")
	}

	vwapShort := vwapSeries(makeSweepTestBars(5, 100, 1000), 10)
	for i, v := range vwapShort {
		if !math.IsNaN(v) {
			t.Errorf("expected NaN at index %d when period > len(bars), got %f", i, v)
		}
	}
}

func TestVolumeZScoreSeries(t *testing.T) {
	// Constant volume → z-score should be 0.
	bars := makeSweepTestBars(30, 100, 1000)
	z := volumeZScoreSeries(bars, 20)
	for i := 20; i < 30; i++ {
		if z[i] != 0 {
			t.Errorf("expected z-score 0 for constant volume at index %d, got %f", i, z[i])
		}
	}

	// Variable volume baseline then spike.
	bars2 := makeSweepTestBars(30, 100, 1000)
	for i := 0; i < 29; i++ {
		bars2[i].Volume = 900 + float64(i%5)*50
	}
	bars2[29].Volume = 5000
	z2 := volumeZScoreSeries(bars2, 20)
	if z2[29] <= 0 {
		t.Errorf("expected positive z-score for volume spike, got %f", z2[29])
	}

	// Too few bars.
	zShort := volumeZScoreSeries(makeSweepTestBars(5, 100, 1000), 20)
	for i, v := range zShort {
		if v != 0 {
			t.Errorf("expected 0 z-score for insufficient bars at index %d, got %f", i, v)
		}
	}
}

func TestDefaultLiquiditySweepReversalConfig(t *testing.T) {
	cfg := DefaultLiquiditySweepReversalConfig()
	if cfg.SweepLookback <= 0 {
		t.Error("SweepLookback should be positive")
	}
	if cfg.ADXPeriod <= 0 {
		t.Error("ADXPeriod should be positive")
	}
	if cfg.MaxADX <= 0 {
		t.Error("MaxADX should be positive")
	}
	if cfg.VWAPPeriod <= 0 {
		t.Error("VWAPPeriod should be positive")
	}
	if cfg.ATRMult <= 0 {
		t.Error("ATRMult should be positive")
	}
	if cfg.ScaleOutR <= 0 {
		t.Error("ScaleOutR should be positive")
	}
	if cfg.TimeStopBars <= 0 {
		t.Error("TimeStopBars should be positive")
	}
	if cfg.SweepLookback < 5 || cfg.SweepLookback > 100 {
		t.Errorf("SweepLookback=%d seems unreasonable", cfg.SweepLookback)
	}
	if cfg.MaxADX < 10 || cfg.MaxADX > 60 {
		t.Errorf("MaxADX=%f seems unreasonable", cfg.MaxADX)
	}
}