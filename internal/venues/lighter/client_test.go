package lighter

import (
	"github.com/shopspring/decimal"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	sdk "github.com/elliottech/lighter-go/client"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
)

func TestOfficialSignerAndTestnetContract(t *testing.T) {
	key, _, err := sdk.GenerateAPIKey()
	if err != nil {
		t.Fatal("test key generation failed")
	}
	c, err := NewTestnet(Credentials{PrivateKey: key, AccountIndex: 100, APIKeyIndex: 3})
	if err != nil {
		t.Fatal(err)
	}
	sends := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/orderBookDetails":
			io.WriteString(w, `{"code":200,"order_book_details":[{"symbol":"BTC","market_id":0,"market_type":"perp","status":"active","supported_size_decimals":5,"supported_price_decimals":1,"min_base_amount":"0.00001","min_quote_amount":"1","multiplier":"1"}]}`)
		case "/api/v1/nextNonce":
			if r.URL.Query().Get("account_index") != "100" || r.URL.Query().Get("api_key_index") != "3" {
				t.Error("wrong account")
			}
			io.WriteString(w, `{"code":200,"nonce":1}`)
		case "/api/v1/sendTx":
			sends++
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			var tx map[string]any
			if err := json.Unmarshal([]byte(r.Form.Get("tx_info")), &tx); err != nil {
				t.Error("invalid signed transaction")
			}
			if tx["Sig"] == nil {
				t.Error("missing official signature")
			}
			if sends == 2 {
				if r.Form.Get("tx_type") != "28" {
					t.Error("not a grouped order")
				}
				orders, ok := tx["Orders"].([]any)
				if !ok || len(orders) != 3 {
					t.Error("bracket missing")
				}
			}
			fmt.Fprintf(w, `{"code":200,"tx_hash":"hash%d"}`, sends)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	c.base = server.URL
	cfg := config.Config{MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}
	state := models.SystemState{TradingEnabled: true}
	snap := models.MarketSnapshot{Symbol: "BTC-USDC", Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Price: decimal.NewFromInt(100), EquityUSDC: decimal.NewFromInt(1000), DataSource: "live", Indicators: models.TechnicalIndicators{ATR14: 2}}
	p := models.AgentProposal{Symbol: snap.Symbol, ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(3), RiskPct: decimal.RequireFromString("0.75"), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)}
	ack, err := c.SubmitProposal(context.Background(), cfg, state, models.DailyMetrics{}, snap, p, 1000)
	if err != nil || ack.Hash != "hash2" || sends != 2 {
		t.Fatal(ack, err, sends)
	}
	state.KillSwitchActive = true
	if _, err = c.SubmitProposal(context.Background(), cfg, state, models.DailyMetrics{}, snap, p, 1003); err == nil {
		t.Fatal("guardian bypass")
	}
	if sends != 2 {
		t.Fatal("rejected proposal sent")
	}
	if _, err = c.CancelAllByMarket(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if sends != 3 {
		t.Fatal("cancel not sent")
	}
}
func TestRejectsBadCredentials(t *testing.T) {
	if _, err := NewTestnet(Credentials{}); err == nil {
		t.Fatal("invalid key accepted")
	}
}

func TestNewMainnetAndFeeSchedule(t *testing.T) {
	key, _, err := sdk.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewMainnet(Credentials{PrivateKey: key, AccountIndex: 1, APIKeyIndex: 0})
	if err != nil {
		t.Fatal(err)
	}
	if c.Name() != "lighter-mainnet" {
		t.Fatalf("expected lighter-mainnet, got %s", c.Name())
	}
	fees := c.FeeSchedule()
	if fees.MakerBps != 0.0 || fees.TakerBps != 0.0 {
		t.Fatalf("expected 0/0 fees for Lighter Standard Account, got maker=%f taker=%f", fees.MakerBps, fees.TakerBps)
	}
}

func TestMicrostructureGateRejection(t *testing.T) {
	key, _, err := sdk.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewTestnet(Credentials{PrivateKey: key, AccountIndex: 100, APIKeyIndex: 3})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}
	state := models.SystemState{TradingEnabled: true}
	snap := models.MarketSnapshot{
		Symbol:     "BTC-USDC",
		Timestamp:  time.Now().UTC().Format(time.RFC3339Nano),
		Price:      decimal.NewFromInt(100),
		EquityUSDC: decimal.NewFromInt(1000),
		DataSource: "live",
		Indicators: models.TechnicalIndicators{ATR14: 2},
		Microstructure: &models.MicrostructureMetrics{
			Symbol:    "BTC-USDC",
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
			SpreadBps: 8.5, // > 5.0 bps limit
		},
	}
	p := models.AgentProposal{Symbol: snap.Symbol, ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(3), RiskPct: decimal.RequireFromString("0.75"), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)}
	if _, err := c.SubmitProposal(context.Background(), cfg, state, models.DailyMetrics{}, snap, p, 1000); err == nil {
		t.Fatal("expected order to be rejected when spread > 5 bps")
	}
}
