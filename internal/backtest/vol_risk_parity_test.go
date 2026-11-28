package backtest

import (
	"math"
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestVolRiskParity_Name(t *testing.T) {
	s := VolRiskParity{Cfg: DefaultVolRiskParityConfig()}
	name := s.Name()
	if name == "" {
		t.Error("expected non-empty strategy name")
	}
}

func TestVolRiskParity_EmptyBars(t *testing.T) {
	s := VolRiskParity{Cfg: DefaultVolRiskParityConfig()}
	p := s.Plan(nil)
	if len(p.Target) != 0 {
		t.Errorf("expected empty plan for nil bars, got %d targets", len(p.Target))
	}
}

func TestVolRiskParity_ShortBars(t *testing.T) {
	s := VolRiskParity{Cfg: DefaultVolRiskParityConfig()}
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

func TestVolRiskParity_UptrendLong(t *testing.T) {
	cfg := DefaultVolRiskParityConfig()
	cfg.RebalanceBars = 10
	cfg.MomentumLookback = 20
	cfg.VolLookback = 10

	s := VolRiskParity{Cfg: cfg}

	n := 150
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		price := 100.0 + float64(i)*0.5 // steady uptrend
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
	if len(p.Target) != n {
		t.Fatalf("plan length = %d, want %d", len(p.Target), n)
	}

	// Should have at least one LONG target during uptrend.
	hasLong := false
	for i := 50; i < n; i++ {
		if p.Target[i] == 1 {
			hasLong = true
			break
		}
	}
	if !hasLong {
		t.Error("expected at least one LONG signal during strong uptrend")
	}
}

func TestVolRiskParity_DowntrendShort(t *testing.T) {
	cfg := DefaultVolRiskParityConfig()
	cfg.RebalanceBars = 10
	cfg.MomentumLookback = 20
	cfg.VolLookback = 10

	s := VolRiskParity{Cfg: cfg}

	n := 150
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		price := 200.0 - float64(i)*0.5 // steady downtrend
		if price < 10 {
			price = 10
		}
		bars[i] = models.Candle{
			Timestamp: int64(i) * 3600000,
			Open:      price + 0.1,
			High:      price + 0.3,
			Low:       price - 0.3,
			Close:     price,
			Volume:    1000,
		}
	}

	p := s.Plan(bars)

	// Should have at least one SHORT target during downtrend.
	hasShort := false
	for i := 50; i < n; i++ {
		if p.Target[i] == -1 {
			hasShort = true
			break
		}
	}
	if !hasShort {
		t.Error("expected at least one SHORT signal during strong downtrend")
	}
}

func TestVolRiskParity_RebalanceInterval(t *testing.T) {
	cfg := DefaultVolRiskParityConfig()
	cfg.RebalanceBars = 12
	cfg.MomentumLookback = 20
	cfg.VolLookback = 10

	s := VolRiskParity{Cfg: cfg}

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
			Volume:    1000,
		}
	}

	p := s.Plan(bars)

	// Between rebalance points, the signal should remain constant.
	warmup := max(cfg.MomentumLookback, cfg.VolLookback) + 1
	for i := warmup + 1; i < n; i++ {
		if (i-warmup)%cfg.RebalanceBars != 0 {
			// Non-rebalance bar: should match previous bar's target.
			if p.Target[i] != p.Target[i-1] {
				t.Errorf("bar %d: target=%d differs from bar %d target=%d (non-rebalance bar)",
					i, p.Target[i], i-1, p.Target[i-1])
			}
		}
	}
}

func TestVolRiskParity_StopFracPositive(t *testing.T) {
	cfg := DefaultVolRiskParityConfig()
	cfg.RebalanceBars = 10
	cfg.MomentumLookback = 20
	cfg.VolLookback = 10

	s := VolRiskParity{Cfg: cfg}

	n := 100
	bars := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		price := 100.0 + float64(i)*0.2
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

	for i := 50; i < n; i++ {
		if p.Target[i] != 0 && p.StopFrac[i] <= 0 {
			t.Errorf("bar %d: target=%d but stopFrac=%f (should be > 0)", i, p.Target[i], p.StopFrac[i])
		}
		if p.StopFrac[i] > 0 && math.IsNaN(p.StopFrac[i]) {
			t.Errorf("bar %d: stopFrac is NaN", i)
		}
	}
}

func TestRealizedVol(t *testing.T) {
	// Constant prices => zero vol.
	constant := []float64{100, 100, 100, 100, 100}
	v := realizedVol(constant, 4, 4)
	if v != 0 {
		t.Errorf("realizedVol for constant prices = %f, want 0", v)
	}

	// Varying prices => positive vol.
	varying := []float64{100, 102, 98, 103, 97, 105, 95, 110}
	v = realizedVol(varying, 7, 6)
	if v <= 0 {
		t.Errorf("realizedVol for varying prices = %f, want > 0", v)
	}

	// Insufficient data.
	v = realizedVol([]float64{100}, 0, 5)
	if v != 0 {
		t.Errorf("realizedVol with insufficient data = %f, want 0", v)
	}
}

func TestInverseVolWeights(t *testing.T) {
	vols := map[string]float64{
		"BTC": 0.02,
		"ETH": 0.04,
		"SOL": 0.08,
	}
	weights := InverseVolWeights(vols, 0.25)
	if len(weights) != 3 {
		t.Fatalf("expected 3 weights, got %d", len(weights))
	}

	// BTC (lowest vol) should have highest weight.
	if weights["BTC"] < weights["ETH"] {
		t.Errorf("BTC weight %f should be >= ETH weight %f (lower vol = higher weight)",
			weights["BTC"], weights["ETH"])
	}
	if weights["ETH"] < weights["SOL"] {
		t.Errorf("ETH weight %f should be >= SOL weight %f",
			weights["ETH"], weights["SOL"])
	}

	// All weights should be <= maxWeight.
	for sym, w := range weights {
		if w > 0.25+1e-9 {
			t.Errorf("%s weight %f exceeds max 0.25", sym, w)
		}
		if w < 0 {
			t.Errorf("%s weight %f is negative", sym, w)
		}
	}
}

func TestInverseVolWeights_Empty(t *testing.T) {
	weights := InverseVolWeights(nil, 0.25)
	if weights != nil {
		t.Errorf("expected nil for empty vols, got %v", weights)
	}
}

func TestInverseVolWeights_ZeroVol(t *testing.T) {
	vols := map[string]float64{
		"A": 0.0,
		"B": 0.0,
	}
	weights := InverseVolWeights(vols, 0.25)
	// Should fall back to equal weight.
	if len(weights) != 2 {
		t.Fatalf("expected 2 weights, got %d", len(weights))
	}
}

func TestRankMomentum(t *testing.T) {
	moms := map[string]float64{
		"BTC": 0.05,
		"ETH": 0.10,
		"SOL": -0.02,
		"LINK": 0.03,
	}
	ranked := RankMomentum(moms)
	if len(ranked) != 4 {
		t.Fatalf("expected 4 ranked symbols, got %d", len(ranked))
	}
	if ranked[0] != "ETH" {
		t.Errorf("top ranked = %q, want ETH (highest momentum)", ranked[0])
	}
	if ranked[len(ranked)-1] != "SOL" {
		t.Errorf("bottom ranked = %q, want SOL (lowest momentum)", ranked[len(ranked)-1])
	}
}

func TestVolRiskParity_DefaultConfig(t *testing.T) {
	cfg := DefaultVolRiskParityConfig()
	if cfg.RebalanceBars != 12 {
		t.Errorf("RebalanceBars = %d, want 12", cfg.RebalanceBars)
	}
	if cfg.TopN != 3 {
		t.Errorf("TopN = %d, want 3", cfg.TopN)
	}
	if cfg.BottomN != 3 {
		t.Errorf("BottomN = %d, want 3", cfg.BottomN)
	}
	if cfg.MaxWeightPerAsset != 0.25 {
		t.Errorf("MaxWeightPerAsset = %f, want 0.25", cfg.MaxWeightPerAsset)
	}
	if cfg.MaxGrossLeverage != 3.0 {
		t.Errorf("MaxGrossLeverage = %f, want 3.0", cfg.MaxGrossLeverage)
	}
}