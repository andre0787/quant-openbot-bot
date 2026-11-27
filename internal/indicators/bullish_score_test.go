package indicators

import (
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestBullishCompositeScore(t *testing.T) {
	candles := make([]models.Candle, 80)
	price := 100.0
	for i := 0; i < len(candles); i++ {
		price += float64(i) * 0.2 // strong uptrend
		candles[i] = models.Candle{
			Timestamp: int64(i * 3600),
			Open:      price - 0.5,
			High:      price + 1.0,
			Low:       price - 1.0,
			Close:     price,
			Volume:    1000 + float64(i*10),
		}
	}

	sma20 := CalculateSMA(candles, 20)
	if sma20 <= 0 {
		t.Fatalf("expected valid SMA20, got %f", sma20)
	}

	mLine, mSig, mHist, _ := CalculateMACD(candles, 12, 26, 9)
	if mLine == 0 && mSig == 0 && mHist == 0 {
		t.Fatalf("expected valid MACD")
	}

	score := ComputeBullishCompositeScore(candles, 60.0, 150.0, 140.0)
	if score < 3.0 {
		t.Fatalf("expected high bullish score in uptrend, got %f", score)
	}
}
