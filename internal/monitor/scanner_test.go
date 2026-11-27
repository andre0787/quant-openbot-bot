package monitor

import (
	"testing"
	"time"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/venues/okx"
)

func TestMonitorKeepsOnlyHomologatedAssetsAndReportsUnavailable(t *testing.T) {
	live, absent, unapproved := "BTC-USDT-SWAP", "ETH-USDT-SWAP", "DOGE-USDT-SWAP"
	catalog := map[string]okx.MarketInstrument{
		live: {Symbol: live, State: "live"}, absent: {Symbol: absent, State: "suspend"}, unapproved: {Symbol: unapproved, State: "live"},
	}
	got := catalogAssets(catalog, map[string]float64{unapproved: 999, live: 1})
	want := []string{"BTC", "ETH", "SOL", "SUI", "UNI", "LINK", "ARB", "HYPE", "XAU", "TSLA", "NVDA", "NEAR", "AAPL", "INJ", "PYTH"}
	if len(got) != len(want) || got[0].Status != "Em avaliação" || got[1].Status != "Instrumento indisponível" {
		t.Fatalf("unexpected monitor inventory: %v", got)
	}
	for i, name := range want {
		if got[i].Symbol != name+"-USDT-SWAP" {
			t.Fatalf("unexpected asset at slot %d: %v", i, got[i])
		}
	}
}

func TestAssessEmitsOnlyFreshEntry(t *testing.T) {
	span := 4 * time.Hour
	closeAt := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	bars := make([]models.Candle, 250)
	for i := range bars {
		bars[i] = models.Candle{Timestamp: closeAt.Add(time.Duration(i-len(bars)) * span).UnixMilli(), Open: 100, High: 101, Low: 99, Close: 100, Volume: 100}
	}
	bars[len(bars)-1].High, bars[len(bars)-1].Close = 105, 104
	fresh := assess("BTC-USDT-SWAP", "4H", span, bars, nil, closeAt.Add(time.Minute))
	if fresh.Status != "Avaliado" || len(fresh.Signals) < 2 || fresh.Signals[0].Strategy != "Donchian 20/10" || fresh.Signals[0].Side != "LONG" || fresh.Signals[0].ReferencePrice != 104 || fresh.Signals[0].ReferenceStop >= 104 {
		t.Fatalf("entry missing: %+v", fresh)
	}
	stale := assess("BTC-USDT-SWAP", "4H", span, bars, nil, closeAt.Add(span))
	if stale.Status == "Avaliado" || len(stale.Signals) != 0 {
		t.Fatalf("stale entry published: %+v", stale)
	}
}

func TestAssessETH1HFreshnessGate(t *testing.T) {
	closeAt := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	bars := make([]models.Candle, 250)
	for i := range bars {
		bars[i] = models.Candle{Timestamp: closeAt.Add(time.Duration(i-len(bars)) * time.Hour).UnixMilli(), Open: 3000, High: 3010, Low: 2990, Close: 3000, Volume: 100}
	}
	fresh := assessETH1H(bars, nil, closeAt.Add(30*time.Minute))
	if fresh.Status != "Avaliado" || fresh.Timeframe != "1H" {
		t.Fatalf("fresh ETH reading rejected: %+v", fresh)
	}
	stale := assessETH1H(bars, nil, closeAt.Add(2*time.Hour))
	if stale.Status == "Avaliado" || len(stale.Signals) != 0 {
		t.Fatalf("stale ETH entry published: %+v", stale)
	}
	if r := assessETH1H(bars[:100], nil, closeAt); r.Status != "Histórico insuficiente" {
		t.Fatalf("short history accepted: %+v", r)
	}
}

func TestAssessEmitsTrueSqueezeFireSignal(t *testing.T) {
	span := 2 * time.Hour
	closeAt := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
	bars := make([]models.Candle, 250)
	for i := range bars {
		bars[i] = models.Candle{
			Timestamp: closeAt.Add(time.Duration(i-len(bars)) * span).UnixMilli(),
			Open:      100,
			High:      100.2,
			Low:       99.8,
			Close:     100,
			Volume:    100,
		}
	}
	// Last bar breaks out sharply upwards to trigger True Squeeze Fire
	bars[len(bars)-1].High = 120.0
	bars[len(bars)-1].Close = 118.0

	reading := assess("ETH-USDT-SWAP", "2H", span, bars, nil, closeAt.Add(time.Minute))
	if reading.Status != "Avaliado" {
		t.Fatalf("expected Avaliado, got %s", reading.Status)
	}

	foundSqueeze := false
	for _, sig := range reading.Signals {
		if sig.Strategy == "True Squeeze Fire (Ignição Precoce)" {
			foundSqueeze = true
			if sig.Side != "LONG" {
				t.Fatalf("expected LONG, got %s", sig.Side)
			}
			if sig.ReferencePrice != 118.0 {
				t.Fatalf("expected price 118.0, got %f", sig.ReferencePrice)
			}
			if sig.ReferenceStop >= sig.ReferencePrice {
				t.Fatalf("expected stop below price, got stop=%f, price=%f", sig.ReferenceStop, sig.ReferencePrice)
			}
		}
	}
	if !foundSqueeze {
		t.Fatalf("expected True Squeeze Fire signal to be emitted, got: %+v", reading.Signals)
	}
}

func TestAssessTrueSqueezeTierGating(t *testing.T) {
	now := time.Now().UTC()
	span := 2 * time.Hour
	closeAt := now.Truncate(span)
	bars := make([]models.Candle, 205)
	for i := range bars {
		bars[i] = models.Candle{
			Timestamp: closeAt.Add(time.Duration(i-len(bars)) * span).UnixMilli(),
			Open:      100,
			High:      100.2,
			Low:       99.8,
			Close:     100,
			Volume:    100,
		}
	}
	bars[len(bars)-1].High = 120.0
	bars[len(bars)-1].Close = 118.0

	// 1. Tier 2 asset without volume expansion or strong ADX should be blocked
	// SUI is a Tier 2 asset.
	readingTier2Blocked := assess("SUI-USDT-SWAP", "2H", span, bars, nil, closeAt.Add(time.Minute))
	if readingTier2Blocked.Status != "Avaliado" {
		t.Fatalf("expected Avaliado, got %s", readingTier2Blocked.Status)
	}
	for _, sig := range readingTier2Blocked.Signals {
		if sig.Strategy == "True Squeeze Fire (Ignição Precoce)" {
			t.Fatalf("expected Tier 2 asset SUI to be blocked without volume Z-score or ADX")
		}
	}

	// 2. Tier 2 asset WITH volume expansion (VolumeZScore >= 1.2) should fire
	barsWithVol := make([]models.Candle, len(bars))
	copy(barsWithVol, bars)
	barsWithVol[len(barsWithVol)-1].Volume = 500.0 // sharp volume spike

	readingTier2Allowed := assess("SUI-USDT-SWAP", "2H", span, barsWithVol, nil, closeAt.Add(time.Minute))
	foundSqueezeTier2 := false
	for _, sig := range readingTier2Allowed.Signals {
		if sig.Strategy == "True Squeeze Fire (Ignição Precoce)" {
			foundSqueezeTier2 = true
			if sig.Side != "LONG" {
				t.Fatalf("expected LONG on SUI squeeze, got %s", sig.Side)
			}
		}
	}
	if !foundSqueezeTier2 {
		t.Fatalf("expected True Squeeze Fire to fire for Tier 2 asset SUI with volume spike")
	}

	// 3. Tier 1 asset (e.g. BTC) fires with normal volume
	readingTier1 := assess("BTC-USDT-SWAP", "2H", span, bars, nil, closeAt.Add(time.Minute))
	foundSqueezeTier1 := false
	for _, sig := range readingTier1.Signals {
		if sig.Strategy == "True Squeeze Fire (Ignição Precoce)" {
			foundSqueezeTier1 = true
		}
	}
	if !foundSqueezeTier1 {
		t.Fatalf("expected True Squeeze Fire to fire for Tier 1 asset BTC")
	}
}
