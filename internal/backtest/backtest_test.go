package backtest

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"quant-openbot-bot/internal/models"
)

func bar(ts int64, o, h, l, c float64) models.Candle {
	return models.Candle{Timestamp: ts, Open: o, High: h, Low: l, Close: c, Volume: 1}
}

func plan(target []int, stop []float64) Plan {
	return Plan{Name: "test", Target: target, StopFrac: stop}
}

func TestEntryExecutesAtNextOpenWithCosts(t *testing.T) {
	bars := []models.Candle{
		bar(0, 100, 101, 99.5, 100),
		bar(3600_000, 100, 101, 99.5, 100),
		bar(7200_000, 100, 101, 99.5, 100),
		bar(10800_000, 100, 101, 99.5, 100),
	}
	o := Options{RiskPct: 1, MaxLeverage: 3, FeeRate: 0.001, Slippage: 0.001, InitialEquity: 10000, BarsPerYear: 8760}
	p := plan([]int{1, 1, 0, 0}, []float64{0.01, 0.01, 0.01, 0.01})
	out, trades := Run(bars, p, o)
	if out.Trades != 1 || len(trades) != 1 {
		t.Fatalf("trades = %d", out.Trades)
	}
	tr := trades[0]
	if math.Abs(tr.Entry-100.1) > 1e-9 {
		t.Fatalf("entry = %v, want 100.1 (next open + slippage)", tr.Entry)
	}
	// Long from 100.1 to 99.9 exit plus two 10bp fees is a loss.
	if tr.PnL >= 0 {
		t.Fatalf("costs not charged: %+v", tr)
	}
	if math.Abs(tr.Exit-99.9) > 1e-9 {
		t.Fatalf("exit = %v, want 99.9", tr.Exit)
	}
}

func TestStopFillsAtStopOrWorseOnGap(t *testing.T) {
	o := Options{RiskPct: 1, MaxLeverage: 3, FeeRate: 0, Slippage: 0, InitialEquity: 10000, BarsPerYear: 8760}
	// Entry at bar 1 open = 100, stop 5% -> 95. Bar 2 trades through 94.
	bars := []models.Candle{
		bar(0, 100, 100, 100, 100),
		bar(1, 100, 100, 100, 100),
		bar(2, 99, 99, 94, 96),
		bar(3, 96, 96, 96, 96),
	}
	_, trades := Run(bars, plan([]int{1, 1, 0, 0}, []float64{0.05, 0.05, 0.05, 0.05}), o)
	if len(trades) != 1 || trades[0].Reason != "stop" {
		t.Fatalf("trades = %+v", trades)
	}
	if trades[0].Exit != 95 {
		t.Fatalf("stop exit = %v, want 95", trades[0].Exit)
	}

	// A gap opens below the stop: fill at the open, not the stop.
	bars[2] = bar(2, 90, 92, 89, 91)
	_, trades = Run(bars, plan([]int{1, 1, 0, 0}, []float64{0.05, 0.05, 0.05, 0.05}), o)
	if len(trades) != 1 || trades[0].Exit != 90 {
		t.Fatalf("gap exit = %+v, want 90", trades)
	}
}

func TestRiskSizingAndLeverageCap(t *testing.T) {
	o := Options{RiskPct: 1, MaxLeverage: 3, FeeRate: 0, Slippage: 0, InitialEquity: 10000, BarsPerYear: 8760}
	bars := []models.Candle{
		bar(0, 100, 100, 100, 100),
		bar(1, 100, 100, 100, 100),
		bar(2, 100, 100, 100, 100),
	}
	_, trades := Run(bars, plan([]int{1, 1, 1}, []float64{0.01, 0.01, 0.01}), o)
	if len(trades) != 1 || math.Abs(trades[0].Notional-10000) > 1e-6 {
		t.Fatalf("risk sizing: %+v", trades)
	}
	_, trades = Run(bars, plan([]int{1, 1, 1}, []float64{0.001, 0.001, 0.001}), o)
	if len(trades) != 1 || math.Abs(trades[0].Notional-30000) > 1e-6 {
		t.Fatalf("leverage cap: %+v", trades)
	}
}

func TestShortSideMirrorsLong(t *testing.T) {
	o := Options{RiskPct: 1, MaxLeverage: 2, FeeRate: 0, Slippage: 0, InitialEquity: 10000, BarsPerYear: 8760}
	bars := []models.Candle{
		bar(0, 100, 100, 100, 100),
		bar(1, 100, 100, 100, 100),
		bar(2, 90, 90, 90, 90),
		bar(3, 90, 90, 90, 90),
	}
	out, trades := Run(bars, plan([]int{-1, -1, 0, 0}, []float64{0.02, 0.02, 0.02, 0.02}), o)
	if len(trades) != 1 || trades[0].PnL <= 0 {
		t.Fatalf("short should profit: %+v", trades)
	}
	if out.ReturnPct <= 0 {
		t.Fatalf("return = %v", out.ReturnPct)
	}
}

func TestResampleBuildsHigherTimeframe(t *testing.T) {
	start := int64(0)
	var bars []models.Candle
	for i := 0; i < 8; i++ {
		bars = append(bars, bar(start+int64(i)*3600_000, 100+float64(i), 101+float64(i), 99+float64(i), 100.5+float64(i)))
	}
	h4 := Resample(bars, 4)
	if len(h4) != 2 {
		t.Fatalf("h4 bars = %d", len(h4))
	}
	if h4[0].Open != 100 || h4[0].Close != 103.5 || h4[0].High != 104 || h4[0].Low != 99 || h4[0].Volume != 4 {
		t.Fatalf("first bucket = %+v", h4[0])
	}
	if h4[1].Open != 104 || h4[1].Close != 107.5 {
		t.Fatalf("second bucket = %+v", h4[1])
	}
}

func TestGapsCountsMissingBars(t *testing.T) {
	bars := []models.Candle{
		bar(0, 1, 1, 1, 1),
		bar(3600_000, 1, 1, 1, 1),
		bar(10800_000, 1, 1, 1, 1),
	}
	if got := Gaps(bars, 3600_000); got != 1 {
		t.Fatalf("gaps = %d", got)
	}
}

func TestFetchOKXPaginatesAndDropsUnconfirmed(t *testing.T) {
	page := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("instId") != "BTC-USDT-SWAP" {
			t.Errorf("instId = %s", r.URL.Query().Get("instId"))
		}
		page++
		if page > 2 {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "0", "data": [][]string{}})
			return
		}
		var rows [][]string
		if page == 1 {
			for i := 0; i < 3; i++ {
				ts := 1000 - int64(i)
				rows = append(rows, []string{itoa(ts * 3600_000), "100", "105", "95", "101", "10", "1", "1", "1"})
			}
			// Unconfirmed row must be ignored.
			rows = append(rows, []string{itoa(999 * 3600_000), "100", "105", "95", "101", "10", "1", "1", "0"})
		} else {
			rows = append(rows, []string{itoa(997 * 3600_000), "100", "105", "95", "101", "10", "1", "1", "1"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "0", "data": rows})
	}))
	defer srv.Close()
	bars, err := FetchOKX(context.Background(), "BTC-USDT-SWAP", 1, FetchOptions{
		BaseURL: srv.URL, Limit: 100,
		Now: func() time.Time { return time.UnixMilli(1000 * 3600_000) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 4 {
		t.Fatalf("bars = %d", len(bars))
	}
	for i := 1; i < len(bars); i++ {
		if bars[i].Timestamp <= bars[i-1].Timestamp {
			t.Fatalf("not ascending: %+v", bars)
		}
	}
}

func TestScanReportsInAndOutOfSample(t *testing.T) {
	var bars []models.Candle
	price := 100.0
	for i := 0; i < 800; i++ {
		// Deterministic wave plus drift, no randomness.
		price *= 1 + 0.0015*math.Sin(float64(i)/9) + 0.0002
		o := price
		h := price * 1.004
		l := price * 0.996
		c := price * (1 + 0.0005*math.Cos(float64(i)/7))
		bars = append(bars, bar(int64(i)*3600_000, o, h, l, c))
	}
	samples := []Sample{{Symbol: "TEST-USDT", TF: "1h", Bars: bars}}
	opts := map[string]Options{"1h": DefaultOptions("1h")}
	rep := Scan(samples, 70, opts)
	if len(rep.Families) != len(FamilyOrder()) {
		t.Fatalf("families = %d", len(rep.Families))
	}
	traded := 0
	for _, f := range rep.Families {
		if f.Params == "" || f.IS.Symbols != 1 || f.OOS.Symbols != 1 {
			t.Fatalf("family %s incomplete: %+v", f.Family, f)
		}
		if f.OOS.Trades > 0 || f.IS.Trades > 0 {
			traded++
		}
	}
	if traded == 0 {
		t.Fatal("no family traded on the synthetic series")
	}
}

func TestSortBarsDedupesAndOrders(t *testing.T) {
	in := []models.Candle{bar(2, 1, 1, 1, 1), bar(1, 1, 1, 1, 1), bar(2, 2, 2, 2, 2)}
	out := SortBars(in)
	if len(out) != 2 || out[0].Timestamp != 1 || out[1].Timestamp != 2 || out[1].Close != 2 {
		t.Fatalf("out = %+v", out)
	}
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b)
}

func TestScanBuildsPortfolioAndRobustness(t *testing.T) {
	var samples []Sample
	for i, sym := range []string{"AAA", "BBB", "CCC"} {
		var bars []models.Candle
		price := 100 + float64(i)*20
		for d := 0; d < 400; d++ {
			// Different deterministic trends so the ranking has something to do.
			price *= 1 + 0.0015*math.Sin(float64(d)/13+float64(i)) + float64(i-1)*0.0004
			bars = append(bars, bar(int64(d)*86_400_000, price, price*1.01, price*0.99, price))
		}
		samples = append(samples, Sample{Symbol: sym, TF: "1d", Bars: bars})
	}
	opts := map[string]Options{"1d": DefaultOptions("1d")}
	rep := Scan(samples, 70, opts)
	if rep.Portfolio == nil || rep.Portfolio.Params == "" || rep.Portfolio.Skipped != "" {
		t.Fatalf("portfolio = %+v", rep.Portfolio)
	}
	if rep.Portfolio.OOS.ReturnPct == 0 && rep.Portfolio.OOS.Rebalances == 0 {
		t.Fatalf("portfolio never ran out of sample: %+v", rep.Portfolio.OOS)
	}
	if len(rep.Robustness) != 2 {
		t.Fatalf("robustness = %+v", rep.Robustness)
	}
	for _, sc := range rep.Robustness {
		if len(sc.Families) != len(FamilyOrder()) || sc.Portfolio == nil {
			t.Fatalf("scenario %s incomplete: %+v", sc.Name, sc)
		}
	}
}

func TestPortfolioOutOfSampleIgnoresWarmupEquity(t *testing.T) {
	// The first 90 days double, the next 30 are flat. Starting the measurement
	// at day 90 must report a flat result, not the earlier gain.
	var a []float64
	for d := 0; d < 90; d++ {
		a = append(a, 100*math.Pow(2, float64(d)/89))
	}
	for d := 0; d < 30; d++ {
		a = append(a, 200)
	}
	series := []DailySeries{daily("AAA", a), daily("BBB", a)}
	out := RunPortfolio(series, CrossSectional{
		Lookback: 10, TopK: 1, Rebalance: 10, StartTs: 90 * 86_400_000,
	}, Options{RiskPct: 1, MaxLeverage: 1, FeeRate: 0, Slippage: 0, InitialEquity: 10000, BarsPerYear: 365})
	if math.Abs(out.ReturnPct) > 1e-6 {
		t.Fatalf("warmup gain leaked into OOS: %.4f%%", out.ReturnPct)
	}
	if out.Days != 30 {
		t.Fatalf("days = %d", out.Days)
	}
}
