package indicators

import (
	"math"
	"quant-openbot-bot/internal/models"
	"testing"
)

func TestKnownSeries(t *testing.T) {
	c := make([]models.Candle, 30)
	for i := range c {
		v := float64(i + 1)
		c[i] = models.Candle{Close: v, High: v + 1, Low: v - 1, Volume: 1}
	}
	if v := CalculateRSI(c, 14); v != 100 {
		t.Fatal(v)
	}
	if v := CalculateATR(c, 14); v != 2 {
		t.Fatal(v)
	}
	if v := CalculateEMA([]float64{1, 2, 3, 4}, 3); v != 3 {
		t.Fatal(v)
	}
	if v := CalculateVolumeZScore(c, 20); v != 0 {
		t.Fatal(v)
	}
	if CalculateBollingerWidthPct(c, 20, 2) <= 0 {
		t.Fatal("band width")
	}
}
func TestNeutralAndGrid(t *testing.T) {
	if CalculateRSI(nil, 14) != 50 || CalculateATR(nil, 14) != 0 || CalculateEMA(nil, 9) != 0 || CalculateVWAP(nil, 14) != 0 {
		t.Fatal("non-neutral result")
	}
	b, s := CalculateGridLevels(100, 100, 3)
	if len(b) != 3 || len(s) != 3 {
		t.Fatal(b, s)
	}
	for i := range b {
		if math.Abs((b[i]+s[i])-200) > 1e-9 {
			t.Fatal(b, s)
		}
	}
}

func TestOpenMarketPriceActionIndicators(t *testing.T) {
	// Test VWAP
	candles := []models.Candle{
		{Open: 10, High: 12, Low: 9, Close: 11, Volume: 100}, // Typical: 32/3 = 10.6667 * 100 = 1066.67
		{Open: 11, High: 15, Low: 10, Close: 14, Volume: 200}, // Typical: 39/3 = 13 * 200 = 2600
	}
	expectedVWAP := (10.666666666666666*100 + 13.0*200) / 300.0
	vwap := CalculateVWAP(candles, 2)
	if math.Abs(vwap-expectedVWAP) > 1e-6 {
		t.Fatalf("expected VWAP %f, got %f", expectedVWAP, vwap)
	}

	// Test Liquidity Sweep (Bull Sweep: price pierces prior high 100 to 105, but closes at 98 with long upper wick)
	sweepCandles := make([]models.Candle, 25)
	for i := 0; i < 24; i++ {
		sweepCandles[i] = models.Candle{Open: 95, High: 100, Low: 90, Close: 95, Volume: 100}
	}
	sweepCandles[24] = models.Candle{Open: 97, High: 106, Low: 94, Close: 98, Volume: 500}
	bullSweep, bearSweep := DetectLiquiditySweep(sweepCandles, 20)
	if !bullSweep || bearSweep {
		t.Fatalf("expected bull liquidity sweep (rejection short): bull=%t, bear=%t", bullSweep, bearSweep)
	}

	// Test Fair Value Gap (FVG)
	fvgCandles := []models.Candle{
		{High: 100, Low: 90},
		{High: 115, Low: 99},
		{High: 130, Low: 105}, // Low of 105 > High of 100 -> Bullish FVG
	}
	bullFVG, bearFVG, fvgH, fvgL := DetectFairValueGap(fvgCandles)
	if !bullFVG || bearFVG || fvgH != 105 || fvgL != 100 {
		t.Fatalf("expected bull FVG: bull=%t, bear=%t, high=%f, low=%f", bullFVG, bearFVG, fvgH, fvgL)
	}

	// Test Bollinger Bands Squeeze inside Keltner Channels (TTM Squeeze)
	// Case A: Flat tight range (stdDev = 0, ATR > 0) -> Squeeze ON
	squeezeCandles := make([]models.Candle, 25)
	for i := 0; i < 25; i++ {
		squeezeCandles[i] = models.Candle{Open: 100, High: 102, Low: 98, Close: 100, Volume: 100}
	}
	squeezeOn, ratio, momentum := CalculateSqueeze(squeezeCandles, 20, 2.0, 14, 1.5)
	if !squeezeOn || ratio != 0 {
		t.Fatalf("expected squeezeOn=true, ratio=0, got %t, %f", squeezeOn, ratio)
	}
	if math.Abs(momentum) > 1e-9 {
		t.Fatalf("expected momentum 0, got %f", momentum)
	}

	// Case B: Volatile breakout expansion (stdDev spikes above KC ATR) -> Squeeze OFF
	wildCandles := make([]models.Candle, 25)
	for i := 0; i < 20; i++ {
		wildCandles[i] = models.Candle{Open: 100, High: 101, Low: 99, Close: 100, Volume: 100}
	}
	for i := 20; i < 25; i++ {
		px := 100.0 + float64(i-19)*20.0
		wildCandles[i] = models.Candle{Open: px - 5, High: px + 2, Low: px - 2, Close: px, Volume: 500}
	}
	squeezeOnWild, ratioWild, _ := CalculateSqueeze(wildCandles, 20, 2.0, 14, 1.5)
	if squeezeOnWild || ratioWild <= 1.0 {
		t.Fatalf("expected squeezeOn=false with ratio > 1.0, got %t, %f", squeezeOnWild, ratioWild)
	}

	// Case C: Edge cases / insufficient data
	if s, r, _ := CalculateSqueeze(nil, 20, 2.0, 14, 1.5); s || r != 0 {
		t.Fatalf("expected false on nil, got %t, %f", s, r)
	}
	if s, r, _ := CalculateSqueeze(squeezeCandles[:15], 20, 2.0, 14, 1.5); s || r != 0 {
		t.Fatalf("expected false on <20 candles, got %t, %f", s, r)
	}
}
