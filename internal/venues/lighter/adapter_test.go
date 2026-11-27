package lighter

import (
	"github.com/shopspring/decimal"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	sdk "github.com/elliottech/lighter-go/client"

	"quant-openbot-bot/internal/models"
)

func adapterClient(t *testing.T, mux *http.ServeMux) (*Client, *httptest.Server) {
	t.Helper()
	key, _, err := sdk.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewTestnet(Credentials{PrivateKey: key, AccountIndex: 100, APIKeyIndex: 3})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c.base = srv.URL
	return c, srv
}

func marketRoute(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/orderBookDetails", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"order_book_details":[{"symbol":"BTC","market_id":0,"market_type":"perp","status":"active","supported_size_decimals":5,"supported_price_decimals":1,"min_base_amount":"0.00001","min_quote_amount":"1","multiplier":"1"}]}`)
	})
}

func TestAdapterAccount(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/account", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("by") != "index" || r.URL.Query().Get("value") != "100" {
			t.Errorf("wrong account query %s", r.URL.RawQuery)
		}
		io.WriteString(w, `{"code":200,"accounts":[{"collateral":"500.25","available_balance":"450","total_asset_value":"510","positions":[{"symbol":"BTC","sign":-1,"position":"0.5","avg_entry_price":"100","mark_price":"99","unrealized_pnl":"0.5","initial_margin_fraction":"5000"}]}]}`)
	})
	c, _ := adapterClient(t, mux)
	acct, err := c.Account(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if acct.Equity != 500.25 || acct.Available != 450 || len(acct.Positions) != 1 {
		t.Fatalf("account = %+v", acct)
	}
	p := acct.Positions[0]
	if p.Symbol != "BTC-USDC" || p.Side != "SHORT" || p.Size != 0.5 || p.Leverage != 2 {
		t.Fatalf("position = %+v", p)
	}
}

func TestAdapterAuthReadsAndOrders(t *testing.T) {
	mux := http.NewServeMux()
	marketRoute(mux)
	mux.HandleFunc("/api/v1/accountActiveOrders", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Error("missing auth token")
		}
		if r.URL.Query().Get("market_id") != "0" {
			t.Errorf("wrong market %s", r.URL.RawQuery)
		}
		io.WriteString(w, `{"code":200,"orders":[{"order_index":1,"client_order_index":42,"order_id":"a","market_index":0,"market_symbol":"BTC","initial_base_amount":"0.5","price":"100","filled_base_amount":"0.2","filled_quote_amount":"20","is_ask":false,"status":"open","type":"limit"}]}`)
	})
	mux.HandleFunc("/api/v1/accountOrders", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" || r.URL.Query().Get("client_order_indexes") != "42" {
			t.Error("bad order lookup")
		}
		io.WriteString(w, `{"code":200,"orders":[{"order_index":2,"client_order_index":42,"order_id":"b","market_index":0,"market_symbol":"BTC","initial_base_amount":"0.5","filled_base_amount":"0.5","filled_quote_amount":"50","is_ask":false,"status":"filled","type":"limit"}]}`)
	})
	c, _ := adapterClient(t, mux)
	orders, err := c.OpenOrders(context.Background(), "BTC-USDC")
	if err != nil || len(orders) != 1 {
		t.Fatalf("orders=%+v err=%v", orders, err)
	}
	if orders[0].FilledSize != 0.2 || orders[0].AveragePrice != 100 || orders[0].Symbol != "BTC-USDC" {
		t.Fatalf("order = %+v", orders[0])
	}
	o, err := c.OrderByClientID(context.Background(), "BTC-USDC", "42")
	if err != nil || o.State != "FILLED" || o.FilledSize != 0.5 {
		t.Fatalf("lookup = %+v err=%v", o, err)
	}
	if _, err := c.OrderByClientID(context.Background(), "BTC-USDC", "bad"); err == nil {
		t.Fatal("invalid client ID accepted")
	}
}

func TestAdapterCandlesAndFunding(t *testing.T) {
	mux := http.NewServeMux()
	marketRoute(mux)
	mux.HandleFunc("/api/v1/candles", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("market_id") != "0" || r.URL.Query().Get("resolution") != "15m" {
			t.Errorf("candle query %s", r.URL.RawQuery)
		}
		io.WriteString(w, `{"code":200,"r":"15m","c":[{"t":1700000000000,"o":1,"h":2,"l":0.5,"c":1.5,"v":10}]}`)
	})
	mux.HandleFunc("/api/v1/funding-rates", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"funding_rates":[{"market_id":0,"exchange":"lighter","symbol":"BTC","rate":0.0001}]}`)
	})
	c, _ := adapterClient(t, mux)
	candles, err := c.FetchCandles(context.Background(), "BTC-USDC", 10)
	if err != nil || len(candles) != 1 || candles[0].Close != 1.5 {
		t.Fatalf("candles=%+v err=%v", candles, err)
	}
	if got := c.FetchFundingRate(context.Background(), "BTC-USDC"); got != 0.01 {
		t.Fatalf("funding = %v", got)
	}
}

func TestAdapterClosePositionSignsReduceOnlyLocalSize(t *testing.T) {
	var nonces, sends int32
	mux := http.NewServeMux()
	marketRoute(mux)
	mux.HandleFunc("/api/v1/account", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"accounts":[{"collateral":"500","available_balance":"500","positions":[{"symbol":"BTC","sign":1,"position":"0.5","avg_entry_price":"100","mark_price":"101","unrealized_pnl":"0.5"}]}]}`)
	})
	mux.HandleFunc("/api/v1/nextNonce", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&nonces, 1)
		fmt.Fprintf(w, `{"code":200,"nonce":%d}`, n)
	})
	mux.HandleFunc("/api/v1/sendTx", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&sends, 1)
		io.WriteString(w, `{"code":200,"tx_hash":"hash"}`)
	})
	c, _ := adapterClient(t, mux)
	if err := c.ClosePosition(context.Background(), models.Position{Symbol: "BTC-USDC", Side: "LONG", Size: decimal.RequireFromString("0.3")}); err != nil {
		t.Fatal(err)
	}
	// One nonce and one send: no cancel-all follows the reduce-only close.
	if nonces != 1 || sends != 1 {
		t.Fatalf("nonces=%d sends=%d, want 1/1", nonces, sends)
	}
}

func TestAdapterClosePositionRefusesBeyondVenue(t *testing.T) {
	var nonces, sends int32
	mux := http.NewServeMux()
	marketRoute(mux)
	mux.HandleFunc("/api/v1/account", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"accounts":[{"collateral":"500","available_balance":"500","positions":[{"symbol":"BTC","sign":1,"position":"0.5","avg_entry_price":"100","mark_price":"101"}]}]}`)
	})
	mux.HandleFunc("/api/v1/nextNonce", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&nonces, 1)
		fmt.Fprintf(w, `{"code":200,"nonce":%d}`, nonces)
	})
	mux.HandleFunc("/api/v1/sendTx", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&sends, 1)
		io.WriteString(w, `{"code":200,"tx_hash":"hash"}`)
	})
	c, _ := adapterClient(t, mux)
	if err := c.ClosePosition(context.Background(), models.Position{Symbol: "BTC-USDC", Side: "LONG", Size: decimal.RequireFromString("0.6")}); err == nil {
		t.Fatal("close accepted more than the venue exposes")
	}
	if nonces != 0 || sends != 0 {
		t.Fatalf("venue mutated: nonces=%d sends=%d", nonces, sends)
	}
}

func TestAdapterCancelOrdersUsesClientIndexesOnly(t *testing.T) {
	var nonces, sends int32
	mux := http.NewServeMux()
	marketRoute(mux)
	mux.HandleFunc("/api/v1/nextNonce", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&nonces, 1)
		fmt.Fprintf(w, `{"code":200,"nonce":%d}`, n)
	})
	mux.HandleFunc("/api/v1/sendTx", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&sends, 1)
		io.WriteString(w, `{"code":200,"tx_hash":"hash"}`)
	})
	c, _ := adapterClient(t, mux)
	if err := c.CancelOrders(context.Background(), "BTC-USDC", []string{"42", "43", "manual"}); err != nil {
		t.Fatal(err)
	}
	if nonces != 2 || sends != 2 {
		t.Fatalf("nonces=%d sends=%d, want one cancel per numeric client index", nonces, sends)
	}
	if err := c.CancelOrders(context.Background(), "BTC-USDC", nil); err != nil {
		t.Fatal(err)
	}
	if nonces != 2 || sends != 2 {
		t.Fatal("empty cancel list touched the venue")
	}
}
