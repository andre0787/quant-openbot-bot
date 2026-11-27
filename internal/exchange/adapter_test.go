package exchange

import (
	"github.com/shopspring/decimal"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPaperExecution(t *testing.T) {
	p := NewPaperAdapter()
	pos, e := p.ExecuteOrder("BTC-USDC", "LONG", 100, 1000, 2, 90, 120)
	if e != nil {
		t.Fatal(e)
	}
	if !pos.EntryPrice.Equal(decimal.RequireFromString("100.02")) || !pos.RealizedPnL.Equal(decimal.RequireFromString("-0.5")) {
		t.Fatal(pos)
	}
	if p.CalcUnrealizedPnL(pos, 110) <= 0 {
		t.Fatal("expected profit")
	}
}
func TestFeed(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fapi/v1/klines" {
			w.Write([]byte(`[[123,"100","102","99","101","4"]]`))
			return
		}
		w.Write([]byte(`{"lastFundingRate":"0.0001"}`))
	}))
	defer s.Close()
	p := NewPaperAdapter()
	p.BaseURL = s.URL
	c, e := p.FetchCandles(context.Background(), "BTC-USDC", 1)
	if e != nil || len(c) != 1 || c[0].Close != 101 {
		t.Fatalf("%v %v", c, e)
	}
	if f := p.FetchFundingRate(context.Background(), "BTC-USDC"); f != 0.01 {
		t.Fatal(f)
	}
}
func TestSyntheticFallbackMarked(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "offline", 503) }))
	defer s.Close()
	p := NewPaperAdapter()
	p.BaseURL = s.URL
	c, e := p.FetchCandles(context.Background(), "BTC-USDC", 20)
	if e != nil || len(c) != 20 || !p.LastFeedSynthetic() {
		t.Fatalf("candles=%d synthetic=%v err=%v", len(c), p.LastFeedSynthetic(), e)
	}
}
