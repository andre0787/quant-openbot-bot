// Package okx implements the OKX V5 demo contract. Acknowledgements are never
// treated as fills; reconciliation is explicit through Order.
package okx

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

type Credentials struct {
	APIKey     string `json:"api_key"`
	Secret     string `json:"secret_key"`
	Passphrase string `json:"passphrase"`
}
type Client struct {
	creds      Credentials
	http       *http.Client
	base       string
	now        func() time.Time
	publicOnly bool
}

func NewDemo(c Credentials) *Client {
	return &Client{creds: c, http: &http.Client{Timeout: 8 * time.Second}, base: "https://www.okx.com", now: time.Now}
}

func NewPublicMarket() *Client {
	c := NewDemo(Credentials{})
	c.publicOnly = true
	return c
}
func (c *Client) request(ctx context.Context, method, path string, body any, private bool, out any) error {
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if !c.publicOnly {
		req.Header.Set("x-simulated-trading", "1")
	}
	if private {
		if c.publicOnly || c.creds.APIKey == "" || c.creds.Secret == "" || c.creds.Passphrase == "" {
			return errors.New("OKX demo credentials missing")
		}
		timestamp := c.now().UTC().Format("2006-01-02T15:04:05.000Z")
		mac := hmac.New(sha256.New, []byte(c.creds.Secret))
		mac.Write([]byte(timestamp + method + path + string(payload)))
		req.Header.Set("OK-ACCESS-KEY", c.creds.APIKey)
		req.Header.Set("OK-ACCESS-PASSPHRASE", c.creds.Passphrase)
		req.Header.Set("OK-ACCESS-TIMESTAMP", timestamp)
		req.Header.Set("OK-ACCESS-SIGN", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
		req.Header.Set("expTime", strconv.FormatInt(c.now().Add(5*time.Second).UnixMilli(), 10))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("OKX transport failed: %w", err)
	}
	defer resp.Body.Close()
	var envelope struct {
		Code string          `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&envelope)
	if resp.StatusCode != 200 {
		// OKX returns 401 with a JSON envelope for rejected credentials. Report
		// the numeric API code only: the message can echo private data.
		if decodeErr == nil && envelope.Code != "" && envelope.Code != "0" {
			return fmt.Errorf("OKX HTTP %d code %s", resp.StatusCode, envelope.Code)
		}
		return fmt.Errorf("OKX HTTP %d", resp.StatusCode)
	}
	if decodeErr != nil {
		return errors.New("OKX invalid response")
	}
	// Do not surface response bodies: they can echo private credentials.
	if envelope.Code != "0" {
		return fmt.Errorf("OKX API code %s", envelope.Code)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(envelope.Data, out)
}

type Instrument struct {
	ID            string `json:"instId"`
	State         string `json:"state"`
	Type          string `json:"ctType"`
	Value         string `json:"ctVal"`
	ValueCurrency string `json:"ctValCcy"`
	Lot           string `json:"lotSz"`
	Minimum       string `json:"minSz"`
	Tick          string `json:"tickSz"`
}

func (c *Client) Instrument(ctx context.Context, id string) (Instrument, error) {
	var out []Instrument
	err := c.request(ctx, "GET", "/api/v5/public/instruments?instType=SWAP&instId="+url.QueryEscape(id), nil, false, &out)
	if err != nil {
		return Instrument{}, err
	}
	if len(out) != 1 || out[0].ID != id {
		return Instrument{}, errors.New("OKX swap instrument unavailable")
	}
	return out[0], nil
}
func (c *Client) Probe(ctx context.Context) error {
	return c.request(ctx, "GET", "/api/v5/account/config", nil, true, nil)
}

type Acknowledgement struct {
	ID       string `json:"ordId"`
	ClientID string `json:"clOrdId"`
	Code     string `json:"sCode"`
}
type OrderState struct {
	ID              string `json:"ordId"`
	State           string `json:"state"`
	AveragePrice    string `json:"avgPx"`
	FilledContracts string `json:"accFillSz"`
	Fee             string `json:"fee"`
	FeeCurrency     string `json:"feeCcy"`
}

func (c *Client) Order(ctx context.Context, instrument, id string) (OrderState, error) {
	var out []OrderState
	err := c.request(ctx, "GET", "/api/v5/trade/order?instId="+url.QueryEscape(instrument)+"&ordId="+url.QueryEscape(id), nil, true, &out)
	if err != nil {
		return OrderState{}, err
	}
	if len(out) != 1 || out[0].ID != id {
		return OrderState{}, errors.New("OKX order unavailable")
	}
	return out[0], nil
}
func (c *Client) Cancel(ctx context.Context, instrument, id string) error {
	var out []Acknowledgement
	if err := c.request(ctx, "POST", "/api/v5/trade/cancel-order", map[string]string{"instId": instrument, "ordId": id}, true, &out); err != nil {
		return err
	}
	if len(out) != 1 || out[0].Code != "0" {
		return errors.New("OKX cancellation rejected")
	}
	return nil
}
func positive(raw string) (float64, error) {
	v, e := strconv.ParseFloat(raw, 64)
	if e != nil || v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("invalid instrument precision")
	}
	return v, nil
}

// SubmitProposal re-evaluates risk in Go before any authenticated mutation.
// The caller must journal the client ID and reconcile the acknowledgement.
// This client is intentionally not selectable by the paper daemon.
func (c *Client) SubmitProposal(ctx context.Context, cfg config.Config, state models.SystemState, metrics models.DailyMetrics, snap models.MarketSnapshot, p models.AgentProposal, clientID string) (Acknowledgement, error) {
	p.Leverage = risk.ClampLeverageDecimal(cfg, p.Leverage)
	r := risk.Evaluate(ctx, cfg, state, metrics, snap, p)
	if !r.Approved {
		return Acknowledgement{}, fmt.Errorf("guardian: %s", r.RejectionReason)
	}
	if snap.DataSource != "live" {
		return Acknowledgement{}, errors.New("live market required")
	}
	ts, err := time.Parse(time.RFC3339Nano, snap.Timestamp)
	if err != nil || c.now().Sub(ts) > time.Minute || ts.After(c.now().Add(time.Second)) {
		return Acknowledgement{}, errors.New("stale snapshot")
	}
	if p.ProposedAction != "OPEN_LONG" && p.ProposedAction != "OPEN_SHORT" {
		return Acknowledgement{}, errors.New("entry action required")
	}
	if len(clientID) < 1 || len(clientID) > 32 || strings.IndexFunc(clientID, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') }) >= 0 {
		return Acknowledgement{}, errors.New("invalid client order ID")
	}
	instrument := p.Symbol + "-SWAP"
	spec, err := c.Instrument(ctx, instrument)
	if err != nil {
		return Acknowledgement{}, err
	}
	if spec.State != "live" || spec.Type != "linear" || spec.ValueCurrency != strings.Split(p.Symbol, "-")[0] {
		return Acknowledgement{}, errors.New("unsupported contract")
	}
	ct, err := positive(spec.Value)
	if err != nil {
		return Acknowledgement{}, err
	}
	lot, err := positive(spec.Lot)
	if err != nil {
		return Acknowledgement{}, err
	}
	minimum, err := positive(spec.Minimum)
	if err != nil {
		return Acknowledgement{}, err
	}
	tick, err := positive(spec.Tick)
	if err != nil {
		return Acknowledgement{}, err
	}
	// Reserve 20bp entry/exit costs and 10bp adverse execution on both legs.
	dLoss := snap.Price.Sub(r.StopLossPrice).Abs().Add(snap.Price.Add(r.StopLossPrice).Mul(decimal.RequireFromString("0.002")))
	dBase1 := r.PositionSizeUSD.Div(snap.Price)
	dBase2 := snap.EquityUSDC.Mul(p.RiskPct).Div(decimal.NewFromInt(100)).Div(dLoss)
	var dBase decimal.Decimal
	if dBase1.LessThan(dBase2) {
		dBase = dBase1
	} else {
		dBase = dBase2
	}
	baseF, _ := dBase.Float64()
	contracts := math.Floor(baseF/ct/lot) * lot
	if contracts < minimum || contracts <= 0 {
		return Acknowledgement{}, errors.New("risk budget below minimum lot")
	}
	format := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	stop, target := r.StopLossPrice, r.TakeProfitPrice
	dTick := decimal.NewFromFloat(tick)
	// Round stop toward entry, so tick quantization cannot enlarge risk.
	side := "buy"
	if p.ProposedAction == "OPEN_LONG" {
		stopQ, _ := stop.Div(dTick).Ceil().Mul(dTick).Float64()
		targetQ, _ := target.Div(dTick).Ceil().Mul(dTick).Float64()
		stop = decimal.NewFromFloat(stopQ)
		target = decimal.NewFromFloat(targetQ)
	} else {
		side = "sell"
		stopQ, _ := stop.Div(dTick).Floor().Mul(dTick).Float64()
		targetQ, _ := target.Div(dTick).Floor().Mul(dTick).Float64()
		stop = decimal.NewFromFloat(stopQ)
		target = decimal.NewFromFloat(targetQ)
	}
	stopF, _ := stop.Float64()
	targetF, _ := target.Float64()
	priceF, _ := snap.Price.Float64()
	if stopF <= 0 || targetF <= 0 || (side == "buy" && (stopF >= priceF || targetF <= priceF)) || (side == "sell" && (stopF <= priceF || targetF >= priceF)) {
		return Acknowledgement{}, errors.New("stops incompatible with tick")
	}
	levF, _ := p.Leverage.Float64()
	if err := c.request(ctx, "POST", "/api/v5/account/set-leverage", map[string]string{"instId": instrument, "lever": format(levF), "mgnMode": "isolated"}, true, nil); err != nil {
		return Acknowledgement{}, err
	}
	body := map[string]any{"instId": instrument, "tdMode": "isolated", "side": side, "posSide": "net", "ordType": "market", "sz": format(contracts), "clOrdId": clientID, "attachAlgoOrds": []map[string]string{{"slTriggerPx": format(stopF), "slOrdPx": "-1", "slTriggerPxType": "mark", "tpTriggerPx": format(targetF), "tpOrdPx": "-1", "tpTriggerPxType": "mark"}}}
	var out []Acknowledgement
	if err := c.request(ctx, "POST", "/api/v5/trade/order", body, true, &out); err != nil {
		return Acknowledgement{}, err
	}
	if len(out) != 1 || out[0].Code != "0" || out[0].ID == "" {
		return Acknowledgement{}, errors.New("OKX order rejected")
	}
	return out[0], nil
}
