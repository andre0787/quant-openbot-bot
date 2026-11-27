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
