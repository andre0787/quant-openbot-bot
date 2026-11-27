package okx

import (
	"github.com/shopspring/decimal"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"quant-openbot-bot/internal/models"
)

func okxServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v5/account/balance", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]any{{"totalEq": "1200.5", "details": []map[string]string{{"ccy": "USDC", "eq": "1200.5", "availBal": "1000"}}}})
	})
	mux.HandleFunc("/api/v5/account/positions", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{{"instId": "BTC-USDT-SWAP", "posSide": "net", "pos": "2", "avgPx": "100", "markPx": "101", "upl": "2", "lever": "2", "mgnMode": "isolated"}})
	})
	mux.HandleFunc("/api/v5/public/instruments", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{{"instId": "BTC-USDT-SWAP", "state": "live", "ctType": "linear", "ctVal": "0.01", "ctValCcy": "BTC", "lotSz": "1", "minSz": "1", "tickSz": "0.1"}})
	})
	mux.HandleFunc("/api/v5/trade/orders-pending", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{{"ordId": "1", "clOrdId": "c1", "instId": "BTC-USDT-SWAP", "side": "buy", "sz": "2", "px": "100", "state": "live"}})
	})
	mux.HandleFunc("/api/v5/trade/orders-algo-pending", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{{"algoId": "9", "instId": "BTC-USDT-SWAP", "side": "sell", "sz": "2", "state": "live", "slTriggerPx": "95", "tpTriggerPx": "110", "ordType": "conditional"}})
	})
	mux.HandleFunc("/api/v5/trade/order", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("clOrdId") == "missing" {
			writeOKX(w, []map[string]string{})
			return
		}
		writeOKX(w, []map[string]string{{"ordId": "7", "clOrdId": "c1", "instId": "BTC-USDT-SWAP", "side": "buy", "state": "filled", "accFillSz": "2", "avgPx": "100", "fee": "-0.01"}})
	})
	mux.HandleFunc("/api/v5/trade/close-position", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["instId"] != "BTC-USDT-SWAP" || body["mgnMode"] != "isolated" {
			t.Errorf("close body = %v err=%v", body, err)
		}
		writeOKX(w, []map[string]string{{"instId": "BTC-USDT-SWAP"}})
	})
	mux.HandleFunc("/api/v5/trade/cancel-batch", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{{"ordId": "1", "sCode": "0"}})
	})
	mux.HandleFunc("/api/v5/trade/cancel-algos", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{{"algoId": "9", "sCode": "0"}})
	})
	return httptest.NewServer(mux)
}

func writeOKX(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code": "0", "data": data})
}

func testClient(t *testing.T) *Client {
	srv := okxServer(t)
	t.Cleanup(srv.Close)
	c := NewDemo(Credentials{APIKey: "k", Secret: "s", Passphrase: "p"})
	c.base = srv.URL
	return c
}

func TestAdapterAccountUsesContracts(t *testing.T) {
	c := testClient(t)
	acct, err := c.Account(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if acct.Equity != 1200.5 || acct.Available != 1000 {
		t.Fatalf("account = %+v", acct)
	}
	if len(acct.Positions) != 1 || acct.Positions[0].Size != 0.02 || acct.Positions[0].Side != "LONG" {
		t.Fatalf("positions = %+v", acct.Positions)
	}
}

func TestAdapterMergesProtectionOrders(t *testing.T) {
	c := testClient(t)
	orders, err := c.OpenOrders(context.Background(), "BTC-USDT-SWAP")
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 2 {
		t.Fatalf("orders = %+v", orders)
	}
	var stop, take bool
	for _, o := range orders {
		if o.StopPrice == 95 {
			stop = true
		}
		if o.TakeProfitPrice == 110 {
			take = true
		}
	}
	if !stop || !take {
		t.Fatalf("protection not merged: %+v", orders)
	}
}

func TestAdapterOrderByClientID(t *testing.T) {
	c := testClient(t)
	o, err := c.OrderByClientID(context.Background(), "BTC-USDT-SWAP", "c1")
	if err != nil {
		t.Fatal(err)
	}
	if o.State != "FILLED" || o.FilledSize != 0.02 || o.AveragePrice != 100 || o.Fee != 0.01 {
		t.Fatalf("order = %+v", o)
	}
	if _, err := c.OrderByClientID(context.Background(), "BTC-USDT-SWAP", "missing"); err == nil {
		t.Fatal("missing order did not return an error")
	}
}

// closeClient builds a client whose venue reports one long and one short hedge
// position, so a close can be checked for side scoping.
func closeClient(t *testing.T, mu *sync.Mutex, closed *[]map[string]string) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v5/account/positions", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{
			{"instId": "BTC-USDT-SWAP", "posSide": "long", "pos": "2", "avgPx": "100", "markPx": "101", "mgnMode": "isolated"},
			{"instId": "BTC-USDT-SWAP", "posSide": "short", "pos": "5", "avgPx": "100", "markPx": "101", "mgnMode": "isolated"},
		})
	})
	mux.HandleFunc("/api/v5/public/instruments", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{{"instId": "BTC-USDT-SWAP", "state": "live", "ctType": "linear", "ctVal": "0.01", "ctValCcy": "BTC", "lotSz": "1", "minSz": "1", "tickSz": "0.1"}})
	})
	mux.HandleFunc("/api/v5/trade/order", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("close body: %v", err)
		}
		mu.Lock()
		*closed = append(*closed, body)
		mu.Unlock()
		writeOKX(w, []map[string]string{{"ordId": "9"}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewDemo(Credentials{APIKey: "k", Secret: "s", Passphrase: "p"})
	c.base = srv.URL
	return c
}

func TestAdapterClosePositionScopesToLocalSizeAndSide(t *testing.T) {
	var mu sync.Mutex
	var closed []map[string]string
	c := closeClient(t, &mu, &closed)
	if err := c.ClosePosition(context.Background(), models.Position{Symbol: "BTC-USDT", Side: "LONG", Size: decimal.RequireFromString("0.02")}); err != nil {
		t.Fatal(err)
	}
	if len(closed) != 1 {
		t.Fatalf("close orders = %+v", closed)
	}
	body := closed[0]
	if body["side"] != "sell" || body["reduceOnly"] != "true" || body["sz"] != "2" || body["posSide"] != "long" {
		t.Fatalf("close body = %+v", body)
	}
}

func TestAdapterClosePositionRefusesBeyondVenue(t *testing.T) {
	var mu sync.Mutex
	var closed []map[string]string
	c := closeClient(t, &mu, &closed)
	if err := c.ClosePosition(context.Background(), models.Position{Symbol: "BTC-USDT", Side: "SHORT", Size: decimal.RequireFromString("0.5")}); err == nil {
		t.Fatal("close accepted more than the venue exposes")
	}
	if len(closed) != 0 {
		t.Fatalf("venue was mutated: %+v", closed)
	}
}

func TestAdapterCancelOrdersOnlyOurs(t *testing.T) {
	var mu sync.Mutex
	var cancelled, algos []map[string]string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v5/trade/orders-pending", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{
			{"ordId": "1", "clOrdId": "q1", "instId": "BTC-USDT-SWAP", "side": "buy", "sz": "1", "state": "live"},
			{"ordId": "2", "clOrdId": "manual", "instId": "BTC-USDT-SWAP", "side": "buy", "sz": "1", "state": "live"},
		})
	})
	mux.HandleFunc("/api/v5/trade/orders-algo-pending", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{
			{"algoId": "9", "clOrdId": "q2-1", "instId": "BTC-USDT-SWAP", "side": "sell", "sz": "1", "state": "live", "slTriggerPx": "95", "ordType": "conditional"},
			{"algoId": "10", "clOrdId": "manual-tp", "instId": "BTC-USDT-SWAP", "side": "sell", "sz": "1", "state": "live", "tpTriggerPx": "120", "ordType": "conditional"},
		})
	})
	mux.HandleFunc("/api/v5/trade/cancel-batch", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Orders []map[string]string `json:"orders"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("cancel body: %v", err)
		}
		mu.Lock()
		cancelled = append(cancelled, body.Orders...)
		mu.Unlock()
		writeOKX(w, []map[string]string{{"ordId": "1", "sCode": "0"}})
	})
	mux.HandleFunc("/api/v5/trade/cancel-algos", func(w http.ResponseWriter, r *http.Request) {
		var body []map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("cancel algo body: %v", err)
		}
		mu.Lock()
		algos = append(algos, body...)
		mu.Unlock()
		writeOKX(w, []map[string]string{{"algoId": "9", "sCode": "0"}})
	})
	mux.HandleFunc("/api/v5/public/instruments", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{{"instId": "BTC-USDT-SWAP", "state": "live", "ctType": "linear", "ctVal": "0.01", "ctValCcy": "BTC", "lotSz": "1", "minSz": "1", "tickSz": "0.1"}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewDemo(Credentials{APIKey: "k", Secret: "s", Passphrase: "p"})
	c.base = srv.URL

	if err := c.CancelOrders(context.Background(), "BTC-USDT-SWAP", []string{"q1", "q2"}); err != nil {
		t.Fatal(err)
	}
	if len(cancelled) != 1 || cancelled[0]["ordId"] != "1" {
		t.Fatalf("cancelled = %+v", cancelled)
	}
	if len(algos) != 1 || algos[0]["algoId"] != "9" {
		t.Fatalf("cancelled algos = %+v", algos)
	}
}

func TestAdapterCancelOrdersEmptyIsNoop(t *testing.T) {
	c := NewDemo(Credentials{APIKey: "k", Secret: "s", Passphrase: "p"})
	c.base = "http://127.0.0.1:1"
	if err := c.CancelOrders(context.Background(), "BTC-USDT-SWAP", nil); err != nil {
		t.Fatal(err)
	}
}

func TestAdapterName(t *testing.T) {
	if NewDemo(Credentials{}).Name() != "okx-demo" {
		t.Fatal("wrong venue name")
	}
}

func TestAdapterAccountReadsUSDTDemoBalance(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v5/account/balance", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]any{{"totalEq": "80221.99", "details": []map[string]string{
			{"ccy": "USDT", "eq": "5000", "availBal": "5000"},
		}}})
	})
	mux.HandleFunc("/api/v5/account/positions", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewDemo(Credentials{APIKey: "k", Secret: "s", Passphrase: "p"})
	c.base = srv.URL
	acct, err := c.Account(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if acct.Equity != 80221.99 || acct.Available != 5000 {
		t.Fatalf("account = %+v", acct)
	}
	if len(acct.Positions) != 0 {
		t.Fatalf("positions = %+v", acct.Positions)
	}
}

func TestAdapterOpenOrdersIncludesAttachedOCO(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v5/trade/orders-pending", func(w http.ResponseWriter, r *http.Request) {
		writeOKX(w, []map[string]string{})
	})
	mux.HandleFunc("/api/v5/trade/orders-algo-pending", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ordType") == "oco" {
			writeOKX(w, []map[string]string{{
				"algoId": "41", "instId": "BTC-USDT-SWAP", "side": "sell", "sz": "4.84",
				"state": "live", "ordType": "oco", "reduceOnly": "true",
				"slTriggerPx": "63360.69", "tpTriggerPx": "66863.73",
			}})
			return
		}
		writeOKX(w, []map[string]string{})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewDemo(Credentials{APIKey: "k", Secret: "s", Passphrase: "p"})
	c.base = srv.URL
	orders, err := c.OpenOrders(context.Background(), "BTC-USDT-SWAP")
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 1 || orders[0].ID != "41" || orders[0].StopPrice != 63360.69 || orders[0].TakeProfitPrice != 66863.73 || !orders[0].ReduceOnly {
		t.Fatalf("orders = %+v", orders)
	}
}
