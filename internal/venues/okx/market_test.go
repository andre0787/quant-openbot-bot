package okx

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPublicClosedCandlesSkipFormingBar(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("bar") != "2H" || r.Header.Get("x-simulated-trading") != "" || r.Header.Get("OK-ACCESS-KEY") != "" {
			t.Error("unexpected candle query or credentials")
		}
		fmt.Fprint(w, `{"code":"0","data":[["300","10","12","9","11","30","30","30","0"],["200","9","11","8","10","20","20","20","1"],["100","8","10","7","9","10","10","10","1"]]}`)
	}))
	defer server.Close()
	c := NewPublicMarket()
	c.base = server.URL
	bars, err := c.ClosedCandles(context.Background(), "BTC-USDT", "2H", 3)
	if err != nil || len(bars) != 2 || bars[0].Timestamp != 100 || bars[1].Timestamp != 200 {
		t.Fatalf("unexpected bars: %+v, %v", bars, err)
	}
}
