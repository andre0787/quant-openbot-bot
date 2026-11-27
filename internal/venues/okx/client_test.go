package okx

import (
	"github.com/shopspring/decimal"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
)

func TestDemoContractAndGuardian(t *testing.T) {
	privateCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-simulated-trading") != "1" {
			t.Error("production request")
		}
		body, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(r.URL.Path, "/api/v5/public/") {
			io.WriteString(w, `{"code":"0","data":[{"instId":"BTC-USDT-SWAP","state":"live","ctType":"linear","ctVal":"0.01","ctValCcy":"BTC","lotSz":"0.01","minSz":"0.01","tickSz":"0.1"}]}`)
			return
		}
		privateCalls++
		mac := hmac.New(sha256.New, []byte("test-secret"))
		mac.Write([]byte(r.Header.Get("OK-ACCESS-TIMESTAMP") + r.Method + r.URL.RequestURI() + string(body)))
		if r.Header.Get("OK-ACCESS-SIGN") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
			t.Error("signature mismatch")
		}
		if r.Method == "GET" && r.URL.Path == "/api/v5/trade/order" {
			io.WriteString(w, `{"code":"0","data":[{"ordId":"1","state":"live","avgPx":"","accFillSz":"0"}]}`)
			return
		}
		if r.URL.Path == "/api/v5/trade/order" {
			if !strings.Contains(string(body), `"attachAlgoOrds"`) || !strings.Contains(string(body), `"posSide":"net"`) {
				t.Error("missing protective order/net mode")
			}
		}
		io.WriteString(w, `{"code":"0","data":[{"ordId":"1","sCode":"0"}]}`)
	}))
	defer server.Close()
	c := NewDemo(Credentials{APIKey: "test-api", Secret: "test-secret", Passphrase: "test-passphrase"})
	c.base = server.URL
	cfg := config.Config{MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}
	state := models.SystemState{TradingEnabled: true}
	snap := models.MarketSnapshot{Symbol: "BTC-USDT", Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Price: decimal.NewFromInt(100), EquityUSDC: decimal.NewFromInt(1000), DataSource: "live", Indicators: models.TechnicalIndicators{ATR14: 2}}
	p := models.AgentProposal{Symbol: snap.Symbol, ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(10), RiskPct: decimal.RequireFromString("0.75"), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)}
	ack, err := c.SubmitProposal(context.Background(), cfg, state, models.DailyMetrics{}, snap, p, "quant1")
	if err != nil || ack.ID != "1" {
		t.Fatal(ack, err)
	}
	order, err := c.Order(context.Background(), "BTC-USDT-SWAP", ack.ID)
	if err != nil || order.State != "live" || order.FilledContracts != "0" {
		t.Fatal(order, err)
	}
	if err := c.Cancel(context.Background(), "BTC-USDT-SWAP", ack.ID); err != nil {
		t.Fatal(err)
	}
	before := privateCalls
	state.KillSwitchActive = true
	if _, err = c.SubmitProposal(context.Background(), cfg, state, models.DailyMetrics{}, snap, p, "quant2"); err == nil {
		t.Fatal("guardian bypass")
	}
	if privateCalls != before {
		t.Fatal("rejected order reached broker")
	}
}
func TestProbeErrorsRedactBody(t *testing.T) {
	c := NewDemo(Credentials{})
	if err := c.Probe(context.Background()); err == nil {
		t.Fatal("missing credentials accepted")
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":"50101","msg":"sensitive-response","data":[]}`)
	}))
	defer s.Close()
	c.creds = Credentials{APIKey: "test", Secret: "test", Passphrase: "test"}
	c.base = s.URL
	if err := c.Probe(context.Background()); err == nil || strings.Contains(err.Error(), "sensitive-response") {
		t.Fatal(err)
	}
}
