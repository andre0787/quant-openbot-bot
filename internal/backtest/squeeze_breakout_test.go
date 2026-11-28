package backtest

import (
	"math"
	"strings"
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestSqueezeBreakout_Name(t *testing.T) {
	cfg := DefaultSqueezeBreakoutConfig()
	s := SqueezeBreakout{Cfg: cfg}
	name := s.Name()
	if !strings.HasPrefix(name, "squeeze_bo_bb") {
		t.Errorf("expected name to start with 'squeeze_bo_bb', got %q", name)
	}
	if !strings.Contains(name, "kc") {
		t.Errorf("expected name to contain 'kc', got %q", name)
	}
	if !strings.Contains(name, "atr") {
		t.Errorf("expected name to contain 'atr', got %q", name)
	}
}

func TestSqueezeBreakout_EmptyBars(t *testing.T) {
	s := SqueezeBreakout{Cfg: DefaultSqueezeBreakoutConfig()}
	p := s.Plan(nil)
	if len(p.Target) != 0 {
		t.Errorf("expected empty plan for nil bars, got %d targets", len(p.Target))
	}
	p2 := s.Plan([]models.Candle{})
	if len(p2.Target) != 0 {
		t.Errorf("expected empty plan for empty bars, got %d targets", len(p2.Target))
	}
}

func TestSqueezeBreakout_NoSqueeze(t *testing.T) {
	// High-volatility bars where BB is always wider than KC -> no squeeze ever.
	cfg := SqueezeBreakoutConfig{
		BBPeriod:         10,
		BBMult:           2.0,
		KCPeriod:         10,
		KCMult:           0.5, // very narrow KC -> BB rarely inside
		MinSqueezeBars:   3,
		MinVolumeZScore:  -999,
		TrendEMAPeriod:   10,
		MaxATRPercentile: 100.0,
		ATRMult:          2.0,
		TimeStopBars:     50,
	}
	s := SqueezeBreakout{Cfg: cfg}

	n := 60
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		base := 100.0 + float64(i)*0.5
		// Large range bars -> wide BB, narrow KC multiplier makes KC tight.
		bars[i] = models.Candle{
			Timestamp: int64(1000000 + i*3600),
			Open:      base,
			High:      base + 10.0,
			Low:       base - 10.0,
			Close:     base + 1.0,
			Volume:    1000,
		}
	}

	p := s.Plan(bars)
	allZero := true
	for _, v := range p.Target {
		if v != 0 {
			allZero = false
			break
		}
	}
	if !allZero {
		t.Error("expected no signals when no squeeze occurs")
	}
}

// buildSqueezeTestData creates bars with a compression phase followed by expansion.
// The compression phase uses extremely tight ranges to guarantee BB < KC (squeeze ON).
// The expansion phase breaks out with directional momentum.
func buildSqueezeTestData(n, compressEnd int, direction int) []models.Candle {
	bars := make([]models.Candle, n)
	base := 100.0

	// Phase 1: extreme compression - nearly identical candles with tiny range.
	// This ensures BB std dev is near zero while ATR-based KC has some width.
	for i := 0; i < compressEnd; i++ {
		bars[i] = models.Candle{
			Timestamp: int64(1000000 + i*3600),
			Open:      base,
			High:      base + 0.1,
			Low:       base - 0.1,
			Close:     base,
			Volume:    1000 + float64(i%5)*100, // varying volume for z-score variance
		}
	}

	// Phase 2: breakout with expanding range and directional closes.
	for i := compressEnd; i < n; i++ {
		step := float64(i - compressEnd)
		var c, o, h, l float64
		if direction > 0 {
			// Upward breakout.
			c = base + step*3.0
			o = base + step*2.5
			h = c + 2.0
			l = o - 1.0
		} else {
			// Downward breakout.
			c = base - step*3.0
			o = base - step*2.5
			h = o + 1.0
			l = c - 2.0
		}
		bars[i] = models.Candle{
			Timestamp: int64(1000000 + i*3600),
			Open:      o,
			High:      h,
			Low:       l,
			Close:     c,
			Volume:    5000 + float64(i%3)*500,
		}
	}
	return bars
}

func TestSqueezeBreakout_SqueezeOffLong(t *testing.T) {
	cfg := SqueezeBreakoutConfig{
		BBPeriod:         10,
		BBMult:           2.0,
		KCPeriod:         10,
		KCMult:           1.5,
		MinSqueezeBars:   3,
		MinVolumeZScore:  -999,   // disable volume filter
		TrendEMAPeriod:   10,
		MaxATRPercentile: 101.0, // effectively disable ATR percentile filter (>100% always passes)
		ATRMult:          2.0,
		TimeStopBars:     50,
	}
	s := SqueezeBreakout{Cfg: cfg}

	n := 60
	bars := buildSqueezeTestData(n, 30, 1) // compress 0-29, break up 30-59

	p := s.Plan(bars)

	// Debug: check squeeze series.
	on, mom := squeezeSeries(bars, 10, 2.0, 10, 1.5)
	squeezeOnCount := 0
	for i := 15; i < 30; i++ {
		if on[i] {
			squeezeOnCount++
		}
	}
	t.Logf("squeeze ON count in [15,30): %d", squeezeOnCount)
	for i := 28; i < 35 && i < n; i++ {
		t.Logf("bar[%d]: squeezeOn=%v mom=%.2f close=%.2f", i, on[i], mom[i], bars[i].Close)
	}

	foundLong := false
	for i := 30; i < n; i++ {
		if p.Target[i] == 1 {
			foundLong = true
			break
		}
	}
	if !foundLong {
		t.Error("expected LONG signal after squeeze-off with positive momentum")
	}
}

func TestSqueezeBreakout_SqueezeOffShort(t *testing.T) {
	cfg := SqueezeBreakoutConfig{
		BBPeriod:         10,
		BBMult:           2.0,
		KCPeriod:         10,
		KCMult:           1.5,
		MinSqueezeBars:   3,
		MinVolumeZScore:  -999,
		TrendEMAPeriod:   10,
		MaxATRPercentile: 101.0,
		ATRMult:          2.0,
		TimeStopBars:     50,
	}
	s := SqueezeBreakout{Cfg: cfg}

	n := 60
	bars := buildSqueezeTestData(n, 30, -1) // compress 0-29, break down 30-59

	p := s.Plan(bars)
	foundShort := false
	for i := 30; i < n; i++ {
		if p.Target[i] == -1 {
			foundShort = true
			break
		}
	}
	if !foundShort {
		on, mom := squeezeSeries(bars, 10, 2.0, 10, 1.5)
		for i := 28; i < 35 && i < n; i++ {
			t.Logf("bar[%d]: squeezeOn=%v mom=%.2f close=%.2f", i, on[i], mom[i], bars[i].Close)
		}
		t.Error("expected SHORT signal after squeeze-off with negative momentum")
	}
}

func TestSqueezeBreakout_VolumeFilter(t *testing.T) {
	cfg := SqueezeBreakoutConfig{
		BBPeriod:         10,
		BBMult:           2.0,
		KCPeriod:         10,
		KCMult:           1.5,
		MinSqueezeBars:   3,
		MinVolumeZScore:  999.0, // impossibly high
		TrendEMAPeriod:   10,
		MaxATRPercentile: 100.0,
		ATRMult:          2.0,
		TimeStopBars:     50,
	}
	s := SqueezeBreakout{Cfg: cfg}

	n := 60
	bars := buildSqueezeTestData(n, 30, 1)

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

func TestSqueezeBreakout_ATRPercentileFilter(t *testing.T) {
	cfg := SqueezeBreakoutConfig{
		BBPeriod:         10,
		BBMult:           2.0,
		KCPeriod:         10,
		KCMult:           1.5,
		MinSqueezeBars:   3,
		MinVolumeZScore:  -999,
		TrendEMAPeriod:   10,
		MaxATRPercentile: 0.001, // block almost everything
		ATRMult:          2.0,
		TimeStopBars:     50,
	}
	s := SqueezeBreakout{Cfg: cfg}

	n := 60
	bars := buildSqueezeTestData(n, 30, 1)

	p := s.Plan(bars)
	allZero := true
	for _, v := range p.Target {
		if v != 0 {
			allZero = false
			break
		}
	}
	if !allZero {
		t.Error("expected no signals when MaxATRPercentile is near zero")
	}
}

func TestSqueezeBreakout_TimeStop(t *testing.T) {
	cfg := SqueezeBreakoutConfig{
		BBPeriod:         10,
		BBMult:           2.0,
		KCPeriod:         10,
		KCMult:           1.5,
		MinSqueezeBars:   3,
		MinVolumeZScore:  -999,
		TrendEMAPeriod:   10,
		MaxATRPercentile: 101.0,
		ATRMult:          2.0,
		TimeStopBars:     3, // very short
	}
	s := SqueezeBreakout{Cfg: cfg}

	n := 60
	bars := buildSqueezeTestData(n, 30, 1)

	p := s.Plan(bars)

	entryIdx := -1
	for i := 30; i < n; i++ {
		if p.Target[i] != 0 {
			entryIdx = i
			break
		}
	}
	if entryIdx < 0 {
		t.Skip("no entry detected; skipping time-stop verification")
	}
	exitIdx := entryIdx + cfg.TimeStopBars
	if exitIdx < n && p.Target[exitIdx] != 0 {
		t.Errorf("expected flat (0) at bar %d after time-stop, got %d", exitIdx, p.Target[exitIdx])
	}
}

func TestSqueezeBreakout_SqueezeBackOn(t *testing.T) {
	cfg := SqueezeBreakoutConfig{
		BBPeriod:         10,
		BBMult:           2.0,
		KCPeriod:         10,
		KCMult:           1.5,
		MinSqueezeBars:   3,
		MinVolumeZScore:  -999,
		TrendEMAPeriod:   10,
		MaxATRPercentile: 101.0,
		ATRMult:          2.0,
		TimeStopBars:     100, // long so time-stop doesn't interfere
	}
	s := SqueezeBreakout{Cfg: cfg}

	n := 80
	bars := make([]models.Candle, n)
	base := 100.0

	// Phase 1 (0-29): extreme compression -> squeeze ON.
	for i := 0; i < 30; i++ {
		bars[i] = models.Candle{
			Timestamp: int64(1000000 + i*3600),
			Open: base, High: base + 0.1, Low: base - 0.1, Close: base,
			Volume: 1000 + float64(i%5)*100,
		}
	}
	// Phase 2 (30-49): breakout upward -> squeeze OFF, entry triggered.
	for i := 30; i < 50; i++ {
		step := float64(i - 30)
		c := base + step*3.0
		bars[i] = models.Candle{
			Timestamp: int64(1000000 + i*3600),
			Open: base + step*2.5, High: c + 2.0, Low: base + step*2.5 - 1.0, Close: c,
			Volume: 5000,
		}
	}
	// Phase 3 (50-79): re-compression -> squeeze back ON -> exit.
	for i := 50; i < n; i++ {
		bars[i] = models.Candle{
			Timestamp: int64(1000000 + i*3600),
			Open: 160.0, High: 160.1, Low: 159.9, Close: 160.0,
			Volume: 1000,
		}
	}

	p := s.Plan(bars)

	// Find entry.
	entryIdx := -1
	for i := 30; i < n; i++ {
		if p.Target[i] != 0 {
			entryIdx = i
			break
		}
	}
	if entryIdx < 0 {
		t.Skip("no entry detected; skipping squeeze-back-on verification")
	}

	// After phase 3 starts, position should eventually go flat.
	foundFlat := false
	for i := 55; i < n; i++ {
		if p.Target[i] == 0 {
			foundFlat = true
			break
		}
	}
	if !foundFlat {
		t.Error("expected position to exit when squeeze turns back on")
	}
}

func TestSqueezeSeries(t *testing.T) {
	// Low-volatility bars should produce squeeze ON.
	n := 30
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		bars[i] = models.Candle{
			Timestamp: int64(1000000 + i*3600),
			Open: 100.0, High: 100.05, Low: 99.95, Close: 100.0, Volume: 1000,
		}
	}
	on, mom := squeezeSeries(bars, 10, 2.0, 10, 1.5)

	// After warmup, squeeze should be ON for extremely low-vol bars.
	squeezeCount := 0
	for i := 15; i < n; i++ {
		if on[i] {
			squeezeCount++
		}
	}
	if squeezeCount == 0 {
		t.Error("expected squeeze ON for low-volatility bars")
	}

	// Momentum should be near zero for flat prices.
	for i := 15; i < n; i++ {
		if math.Abs(mom[i]) > 1.0 {
			t.Errorf("expected near-zero momentum for flat bars at index %d, got %f", i, mom[i])
		}
	}

	// High-volatility bars should produce squeeze OFF.
	// Use bars with large per-bar range AND trending closes so BB std dev is large.
	// With KCMult=0.1, KC half-width = 0.1 * ATR which is very narrow relative to BB.
	bars2 := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		base := 100.0 + float64(i)*5.0 // trending close -> large BB std dev
		bars2[i] = models.Candle{
			Timestamp: int64(1000000 + i*3600),
			Open: base, High: base + 10.0, Low: base - 10.0, Close: base, Volume: 1000,
		}
	}
	on2, _ := squeezeSeries(bars2, 10, 2.0, 10, 0.1) // very narrow KC
	noSqueezeCount := 0
	for i := 15; i < n; i++ {
		if !on2[i] {
			noSqueezeCount++
		}
	}
	if noSqueezeCount == 0 {
		t.Error("expected squeeze OFF for high-volatility bars with narrow KC")
	}

	// Empty input.
	onEmpty, momEmpty := squeezeSeries(nil, 10, 2.0, 10, 2.0)
	if len(onEmpty) != 0 || len(momEmpty) != 0 {
		t.Error("expected empty output for nil bars")
	}
}

func TestDefaultSqueezeBreakoutConfig(t *testing.T) {
	cfg := DefaultSqueezeBreakoutConfig()
	if cfg.BBPeriod <= 0 {
		t.Error("BBPeriod should be positive")
	}
	if cfg.BBMult <= 0 {
		t.Error("BBMult should be positive")
	}
	if cfg.KCPeriod <= 0 {
		t.Error("KCPeriod should be positive")
	}
	if cfg.KCMult <= 0 {
		t.Error("KCMult should be positive")
	}
	if cfg.MinSqueezeBars <= 0 {
		t.Error("MinSqueezeBars should be positive")
	}
	if cfg.TrendEMAPeriod <= 0 {
		t.Error("TrendEMAPeriod should be positive")
	}
	if cfg.MaxATRPercentile <= 0 {
		t.Error("MaxATRPercentile should be positive")
	}
	if cfg.ATRMult <= 0 {
		t.Error("ATRMult should be positive")
	}
	if cfg.TimeStopBars <= 0 {
		t.Error("TimeStopBars should be positive")
	}
	// Sanity checks.
	if cfg.BBPeriod < 10 || cfg.BBPeriod > 50 {
		t.Errorf("BBPeriod=%d seems unreasonable", cfg.BBPeriod)
	}
	if cfg.MinSqueezeBars < 3 || cfg.MinSqueezeBars > 20 {
		t.Errorf("MinSqueezeBars=%d seems unreasonable", cfg.MinSqueezeBars)
	}
	if cfg.TrendEMAPeriod < 50 || cfg.TrendEMAPeriod > 400 {
		t.Errorf("TrendEMAPeriod=%d seems unreasonable", cfg.TrendEMAPeriod)
	}
}