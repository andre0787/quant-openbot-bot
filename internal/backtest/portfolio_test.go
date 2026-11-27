package backtest

import (
	"math"
	"testing"

	"quant-openbot-bot/internal/models"
)

func daily(sym string, closes []float64) DailySeries {
	bars := make([]models.Candle, len(closes))
	for i, c := range closes {
		bars[i] = models.Candle{
			Timestamp: int64(i) * 86_400_000,
			Open:      c, High: c * 1.001, Low: c * 0.999, Close: c, Volume: 1,
		}
	}
	return DailySeries{Symbol: sym, Bars: bars}
}

func TestPortfolioHoldsStrongestSymbol(t *testing.T) {
	// AAA doubles over the window, the others are flat or falling.
	var a, b, c []float64
	for i := 0; i < 120; i++ {
		a = append(a, 100*math.Pow(2, float64(i)/119))
		b = append(b, 100)
		c = append(c, 100-0.1*float64(i))
	}
	series := []DailySeries{daily("AAA", a), daily("BBB", b), daily("CCC", c)}
	out := RunPortfolio(series, CrossSectional{Lookback: 14, TopK: 1, Rebalance: 7}, Options{
		RiskPct: 1, MaxLeverage: 3, FeeRate: 0, Slippage: 0, InitialEquity: 10000, BarsPerYear: 365,
	})
	if out.ReturnPct < 60 {
		t.Fatalf("return = %.2f%%, want most of the doubling", out.ReturnPct)
	}
	if out.Rebalances < 5 {
		t.Fatalf("rebalances = %d", out.Rebalances)
	}
	if out.ExposurePct <= 0 {
		t.Fatalf("never exposed: %+v", out)
	}
}

func TestPortfolioDoesNotBuyOnTheDecisionBar(t *testing.T) {
	// BBB is flat, then the last close doubles and the next open already gaps.
	// Buying at the decision close would fake a +100% return.
	var b []float64
	for i := 0; i < 60; i++ {
		b = append(b, 100)
	}
	b[59] = 200
	series := []DailySeries{daily("BBB", b)}
	out := RunPortfolio(series, CrossSectional{Lookback: 5, TopK: 1, Rebalance: 1}, Options{
		RiskPct: 1, MaxLeverage: 3, FeeRate: 0, Slippage: 0, InitialEquity: 10000, BarsPerYear: 365,
	})
	// The decision on bar 58 sees only 100, so no trade; bar 59 decides on the
	// spiked close but there is no next bar to trade at.
	if out.ReturnPct > 5 || out.TurnoverPct > 0 {
		t.Fatalf("lookahead: %+v", out)
	}
}

func TestPortfolioStaysInCashWithoutPositiveMomentum(t *testing.T) {
	var a, b []float64
	for i := 0; i < 80; i++ {
		a = append(a, 100-0.2*float64(i))
		b = append(b, 60-0.001*float64(i))
	}
	series := []DailySeries{daily("AAA", a), daily("BBB", b)}
	out := RunPortfolio(series, CrossSectional{Lookback: 10, TopK: 2, Rebalance: 5}, Options{
		RiskPct: 1, MaxLeverage: 3, FeeRate: 0.001, Slippage: 0.001, InitialEquity: 10000, BarsPerYear: 365,
	})
	if math.Abs(out.ReturnPct) > 1e-9 {
		t.Fatalf("should stay in cash, got %.4f%%", out.ReturnPct)
	}
	if out.ExposurePct != 0 {
		t.Fatalf("exposure = %.1f", out.ExposurePct)
	}
}

func TestPortfolioBenchmarksEqualWeightAndBTC(t *testing.T) {
	var a, b []float64
	for i := 0; i < 100; i++ {
		a = append(a, 100*math.Pow(1.5, float64(i)/99))
		b = append(b, 100*math.Pow(0.5, float64(i)/99))
	}
	series := []DailySeries{daily("BTC", a), daily("BBB", b)}
	out := RunPortfolio(series, CrossSectional{Lookback: 10, TopK: 1, Rebalance: 10}, Options{
		RiskPct: 1, MaxLeverage: 3, FeeRate: 0, Slippage: 0, InitialEquity: 10000, BarsPerYear: 365,
	})
	if math.Abs(out.BTCOnlyPct-50) > 0.01 {
		t.Fatalf("BTC benchmark = %.4f", out.BTCOnlyPct)
	}
	// Equal weight: half the capital in +50%, half in -50% -> 0%.
	if math.Abs(out.BenchmarkPct) > 0.01 {
		t.Fatalf("benchmark = %.4f", out.BenchmarkPct)
	}
}

func TestSplitDailyKeepsBothSides(t *testing.T) {
	bars := make([]models.Candle, 100)
	for i := range bars {
		bars[i] = models.Candle{Timestamp: int64(i), Close: 100}
	}
	is, oos := SplitDaily(bars, 70)
	if len(is) != 70 || len(oos) != 30 {
		t.Fatalf("is=%d oos=%d", len(is), len(oos))
	}
	if _, oos = SplitDaily(bars[:1], 70); oos != nil {
		t.Fatal("tiny series should not split")
	}
}
