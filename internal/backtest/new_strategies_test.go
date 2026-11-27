package backtest

import (
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestNewStrategiesGeneratePlan(t *testing.T) {
	bars := make([]models.Candle, 200)
	price := 100.0
	for i := 0; i < len(bars); i++ {
		price += float64((i % 5) - 2)
		bars[i] = models.Candle{
			Timestamp: int64(i * 3600),
			Open:      price - 0.5,
			High:      price + 1.0,
			Low:       price - 1.0,
			Close:     price,
			Volume:    1000,
		}
	}

	strat1 := BullishScoreStrategy{Threshold: 4.0, ExitScore: 2.0, ATRMult: 2.0}
	p1 := strat1.Plan(bars)
	if len(p1.Target) != len(bars) {
		t.Fatalf("expected len %d, got %d", len(bars), len(p1.Target))
	}

	strat2 := DualConfirmationStrategy{FastEMA: 9, SlowEMA: 21, ATRMult: 2.0}
	p2 := strat2.Plan(bars)
	if len(p2.Target) != len(bars) {
		t.Fatalf("expected len %d, got %d", len(bars), len(p2.Target))
	}
}
