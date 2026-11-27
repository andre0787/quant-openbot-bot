package backtest

import (
	"slices"
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestConfirmBreakoutRequiresSameCandle(t *testing.T) {
	breakout := SymbolSignals{Target: []int{0, 1, 1, 0, -1, -1, 0, 1, 1, 0}}
	momentum := SymbolSignals{
		Long:  []float64{0, 5.9, 7, 0, 0, 0, 0, 6, 4, 0},
		Short: []float64{0, 0, 0, 0, 6, 4, 0, 0, 0, 0},
	}
	if got := ConfirmBreakout(breakout, momentum, 6).Target; !slices.Equal(got, []int{0, 0, 0, 0, -1, -1, 0, 1, 1, 0}) {
		t.Fatalf("targets: %v", got)
	}
}

func TestResampleDropsPartialBuckets(t *testing.T) {
	var bars []models.Candle
	for _, hour := range []int64{1, 2, 3, 4, 5, 7, 8, 9, 10, 11, 12} {
		bars = append(bars, models.Candle{Timestamp: hour * 3_600_000, Open: float64(hour), Close: float64(hour), Volume: 1})
	}
	got := Resample(bars, 4)
	if len(got) != 1 || got[0].Open != 8 || got[0].Close != 11 || got[0].Volume != 4 {
		t.Fatalf("expected only the complete bucket: %+v", got)
	}
}
