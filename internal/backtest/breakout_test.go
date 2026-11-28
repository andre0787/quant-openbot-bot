package backtest

import (
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestBreakoutSignals(t *testing.T) {
	bars := make([]models.Candle, 100)
	for i := range bars {
		price := 100.0 + float64(i)*1.0 // uptrend
		bars[i] = models.Candle{
			Timestamp: int64((i + 1) * 3600000),
			Open:      price,
			High:      price + 1.5,
			Low:       price - 0.5,
			Close:     price + 1.4,
			Volume:    1000,
		}
	}

	cfg := DefaultBreakoutConfig()
	cfg.EntryLookback = 10
	cfg.ExitLookback = 5
	cfg.TrendEMA = 20

	sig := BreakoutSignals("TEST-USDT", bars, cfg)
	if len(sig.Target) != len(bars) {
		t.Fatalf("expected target len %d, got %d", len(bars), len(sig.Target))
	}

	// In an uptrend with new highs above EMA, side should become 1
	hasLong := false
	for _, target := range sig.Target {
		if target == 1 {
			hasLong = true
			break
		}
	}
	if !hasLong {
		t.Errorf("expected long breakout signal in clear uptrend")
	}

	// Test with FundingGate active
	funding := make([]float64, len(bars))
	for i := range funding {
		funding[i] = 3.0 // extremely high funding -> should block longs
	}
	cfg.FundingGate = true
	sigFunding := BreakoutSignalsWithFunding("TEST-USDT", bars, funding, cfg)
	for _, target := range sigFunding.Target {
		if target == 1 {
			t.Errorf("expected FundingGate to block long entries when Z > 2.0")
			break
		}
	}
}

func TestGeneralizedBreakoutSignals_Uptrend(t *testing.T) {
	ctx := t.Context()
	bars := make([]models.Candle, 250)
	for i := range bars {
		price := 100.0 + float64(i)*0.8 // steady uptrend
		bars[i] = models.Candle{
			Timestamp: int64((i + 1) * 3600000),
			Open:      price,
			High:      price + 2.0,
			Low:       price - 0.5,
			Close:     price + 1.5,
			Volume:    1000 + float64(i%7)*200, // varied volume for z-score filter
		}
	}

	cfg := DefaultGeneralizedBreakoutConfig()
	cfg.EntryLookback = 10
	cfg.PullbackEMA = 10
	cfg.TrendEMA = 50
	cfg.MinVolumeZScore = -999 // disable volume filter for this unit test

	sig := GeneralizedBreakoutSignals(ctx, "TEST-USDT", bars, cfg)
	if len(sig.Target) != len(bars) {
		t.Fatalf("expected target len %d, got %d", len(bars), len(sig.Target))
	}

	hasLong := false
	for _, target := range sig.Target {
		if target == 1 {
			hasLong = true
			break
		}
	}
	if !hasLong {
		t.Errorf("expected long signal in clear uptrend above EMA200")
	}
}

func TestGeneralizedBreakoutSignals_RegimeFilter(t *testing.T) {
	ctx := t.Context()
	// Low volatility bars: ATR% should be below MinATRPct threshold.
	bars := make([]models.Candle, 250)
	for i := range bars {
		price := 100.0 // flat price
		bars[i] = models.Candle{
			Timestamp: int64((i + 1) * 3600000),
			Open:      price,
			High:      price + 0.01, // tiny range
			Low:       price - 0.01,
			Close:     price,
			Volume:    1000,
		}
	}

	cfg := DefaultGeneralizedBreakoutConfig()
	cfg.MinATRPct = 0.5 // require at least 0.5% ATR
	cfg.TrendEMA = 50
	cfg.EntryLookback = 10

	sig := GeneralizedBreakoutSignals(ctx, "QUIET-USDT", bars, cfg)
	for _, target := range sig.Target {
		if target != 0 {
			t.Errorf("expected no signals in low-volatility regime, got target %d", target)
			break
		}
	}
}

func TestAdaptConfig_HighVolatility(t *testing.T) {
	base := DefaultGeneralizedBreakoutConfig()
	profile := InstrumentProfile{
		Symbol:           "VOL-USDT-SWAP",
		AvgATRPct:        5.0, // high volatility
		SpreadBps:        2.0,
		TrendPersistence: 0.7,
	}

	adapted := AdaptConfig(base, profile)
	// High vol should shorten lookback.
	if adapted.EntryLookback >= base.EntryLookback {
		t.Errorf("expected shorter lookback for high-vol asset, got %d (base %d)",
			adapted.EntryLookback, base.EntryLookback)
	}
	if adapted.EntryLookback < 10 {
		t.Errorf("lookback should not go below 10, got %d", adapted.EntryLookback)
	}
}

func TestAdaptConfig_HighSpread(t *testing.T) {
	base := DefaultGeneralizedBreakoutConfig()
	profile := InstrumentProfile{
		Symbol:           "WIDE-USDT-SWAP",
		AvgATRPct:        1.5,
		SpreadBps:        20.0, // wide spread
		TrendPersistence: 0.5,
	}

	adapted := AdaptConfig(base, profile)
	// Wide spread should widen stop.
	if adapted.ATRMult <= base.ATRMult {
		t.Errorf("expected wider ATR mult for high-spread asset, got %.2f (base %.2f)",
			adapted.ATRMult, base.ATRMult)
	}
	// Wide spread should raise min ATR threshold.
	if adapted.MinATRPct <= base.MinATRPct {
		t.Errorf("expected higher MinATRPct for high-spread asset, got %.2f (base %.2f)",
			adapted.MinATRPct, base.MinATRPct)
	}
}

func TestComputeInstrumentProfile(t *testing.T) {
	ctx := t.Context()
	bars := make([]models.Candle, 100)
	for i := range bars {
		price := 100.0 + float64(i)*1.0
		bars[i] = models.Candle{
			Timestamp: int64((i + 1) * 3600000),
			Open:      price,
			High:      price + 3.0,
			Low:       price - 1.0,
			Close:     price + 2.0,
			Volume:    1000,
		}
	}

	profile := ComputeInstrumentProfile(ctx, "PROFILE-USDT", bars)
	if profile.Symbol != "PROFILE-USDT" {
		t.Errorf("expected symbol PROFILE-USDT, got %s", profile.Symbol)
	}
	if profile.AvgATRPct <= 0 {
		t.Errorf("expected positive AvgATRPct, got %.4f", profile.AvgATRPct)
	}
	// In a strong trend, ADX should be elevated most of the time.
	if profile.TrendPersistence <= 0 {
		t.Errorf("expected positive TrendPersistence, got %.4f", profile.TrendPersistence)
	}
}

func TestGeneralizedBreakoutSignals_ShortDisabled(t *testing.T) {
	ctx := t.Context()
	bars := make([]models.Candle, 250)
	for i := range bars {
		price := 200.0 - float64(i)*0.8 // downtrend
		bars[i] = models.Candle{
			Timestamp: int64((i + 1) * 3600000),
			Open:      price,
			High:      price + 0.5,
			Low:       price - 2.0,
			Close:     price - 1.5,
			Volume:    1000,
		}
	}

	cfg := DefaultGeneralizedBreakoutConfig()
	cfg.AllowShort = false
	cfg.TrendEMA = 50
	cfg.EntryLookback = 10

	sig := GeneralizedBreakoutSignals(ctx, "NOSHORT-USDT", bars, cfg)
	for _, target := range sig.Target {
		if target == -1 {
			t.Errorf("expected no short signals when AllowShort is false")
			break
		}
	}
}

func TestRotationSignals(t *testing.T) {
	barsA := make([]models.Candle, 50)
	barsB := make([]models.Candle, 50)
	for i := 0; i < 50; i++ {
		ts := int64((i + 1) * 3600000)
		barsA[i] = models.Candle{
			Timestamp: ts,
			Close:     100.0 + float64(i)*2.0, // strong momentum (+100%)
		}
		barsB[i] = models.Candle{
			Timestamp: ts,
			Close:     100.0 + float64(i)*0.1, // weak momentum
		}
	}

	sigs := []SymbolSignals{
		PrepareSignals("A-USDT", barsA),
		PrepareSignals("B-USDT", barsB),
	}

	cfg := DefaultRotationConfig()
	cfg.Lookback = 10
	cfg.TopK = 1
	cfg.TrendEMA = 10

	rot := RotationSignals(sigs, cfg)
	if len(rot) != 2 {
		t.Fatalf("expected 2 output signal series, got %d", len(rot))
	}

	// Asset A should be ranked #1 and held
	heldCountA := 0
	for _, target := range rot[0].Target {
		if target == 1 {
			heldCountA++
		}
	}
	if heldCountA == 0 {
		t.Errorf("expected Asset A with highest momentum to be selected in rotation")
	}
}
