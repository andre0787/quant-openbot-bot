// Package lighter signs Lighter testnet transactions using the official Go SDK.
// An accepted transaction is not a fill. The paper daemon does not select it.
package lighter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "github.com/elliottech/lighter-go/client"
	"github.com/elliottech/lighter-go/types"
	"github.com/elliottech/lighter-go/types/txtypes"
	"github.com/shopspring/decimal"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/microstructure"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
)

const (
	MainnetRESTBase = "https://mainnet.zklighter.elliot.ai"
	MainnetWSStream = "wss://mainnet.zklighter.elliot.ai/stream"
	TestnetRESTBase = "https://testnet.zklighter.elliot.ai"
	TestnetWSStream = "wss://testnet.zklighter.elliot.ai/stream"
)

type FeeTier struct {
	MakerBps float64 `json:"maker_bps"`
	TakerBps float64 `json:"taker_bps"`
}

type Credentials struct {
	PrivateKey   string `json:"api_private_key"`
	AccountIndex int64  `json:"account_index"`
	APIKeyIndex  uint8  `json:"api_key_index"`
}
type Client struct {
	mu      sync.Mutex
	signer  *sdk.TxClient
	http    *http.Client
	base    string
	account int64
	key     uint8
}

// FeeSchedule returns Lighter zero-fee structure for Standard Accounts: 0% maker / 0% taker.
func (c *Client) FeeSchedule() FeeTier {
	return FeeTier{
		MakerBps: 0.0,
		TakerBps: 0.0,
	}
}

func NewMainnet(c Credentials) (*Client, error) {
	if c.AccountIndex < 0 || c.APIKeyIndex == 255 {
		return nil, errors.New("invalid Lighter account or API key index")
	}
	signer, err := sdk.NewTxClient(nil, c.PrivateKey, c.AccountIndex, c.APIKeyIndex, 300)
	if err != nil {
		return nil, errors.New("invalid Lighter API private key")
	}
	return &Client{signer: signer, http: &http.Client{Timeout: 8 * time.Second}, base: MainnetRESTBase, account: c.AccountIndex, key: c.APIKeyIndex}, nil
}

func NewTestnet(c Credentials) (*Client, error) {
	if c.AccountIndex < 0 || c.APIKeyIndex == 255 {
		return nil, errors.New("invalid Lighter account or API key index")
	}
	signer, err := sdk.NewTxClient(nil, c.PrivateKey, c.AccountIndex, c.APIKeyIndex, 300)
	if err != nil {
		return nil, errors.New("invalid Lighter API private key")
	}
	return &Client{signer: signer, http: &http.Client{Timeout: 8 * time.Second}, base: TestnetRESTBase, account: c.AccountIndex, key: c.APIKeyIndex}, nil
}
func (c *Client) request(ctx context.Context, method, path string, form url.Values, out any) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("Lighter transport failed; reconcile before retry")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Lighter HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	var status struct {
		Code int `json:"code"`
	}
	if json.Unmarshal(data, &status) != nil {
		return errors.New("Lighter invalid response")
	}
	if status.Code != 200 {
		return fmt.Errorf("Lighter API code %d", status.Code)
	}
	return json.Unmarshal(data, out)
}

type Market struct {
	Symbol        string `json:"symbol"`
	ID            int64  `json:"market_id"`
	Type          string `json:"market_type"`
	Status        string `json:"status"`
	SizeDecimals  int    `json:"supported_size_decimals"`
	PriceDecimals int    `json:"supported_price_decimals"`
	MinBase       string `json:"min_base_amount"`
	MinQuote      string `json:"min_quote_amount"`
	Multiplier    string `json:"multiplier"`
}

func (c *Client) Markets(ctx context.Context) ([]Market, error) {
	var out struct {
		Markets []Market `json:"order_book_details"`
	}
	err := c.request(ctx, "GET", "/api/v1/orderBookDetails", nil, &out)
	return out.Markets, err
}
func (c *Client) nextNonce(ctx context.Context) (int64, error) {
	var out struct {
		Nonce int64 `json:"nonce"`
	}
	err := c.request(ctx, "GET", fmt.Sprintf("/api/v1/nextNonce?account_index=%d&api_key_index=%d", c.account, c.key), nil, &out)
	return out.Nonce, err
}

type Acknowledgement struct {
	Hash string `json:"tx_hash"`
}

func (c *Client) send(ctx context.Context, tx txtypes.TxInfo) (Acknowledgement, error) {
	info, err := tx.GetTxInfo()
	if err != nil {
		return Acknowledgement{}, errors.New("Lighter transaction encoding failed")
	}
	var out Acknowledgement
	err = c.request(ctx, "POST", "/api/v1/sendTx", url.Values{"tx_type": {strconv.Itoa(int(tx.GetTxType()))}, "tx_info": {info}, "price_protection": {"true"}}, &out)
	if err != nil {
		return out, err
	}
	if out.Hash == "" {
		return out, errors.New("Lighter missing transaction hash")
	}
	return out, nil
}

// SubmitProposal signs leverage and an entry/stop/take-profit OTOCO group only
// after the deterministic guardian accepts the proposal. It never retries.
func (c *Client) SubmitProposal(ctx context.Context, cfg config.Config, state models.SystemState, metrics models.DailyMetrics, snap models.MarketSnapshot, p models.AgentProposal, clientIndex int64) (Acknowledgement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p.Leverage = risk.ClampLeverageDecimal(cfg, p.Leverage)
	if p.Leverage.LessThan(decimal.NewFromInt(1)) {
		return Acknowledgement{}, errors.New("Lighter leverage must be at least 1")
	}
	r := risk.Evaluate(ctx, cfg, state, metrics, snap, p)
	if !r.Approved {
		return Acknowledgement{}, fmt.Errorf("guardian: %s", r.RejectionReason)
	}
	// Invariante de Microestrutura: Conectar ao internal/microstructure para bloquear ordens se spread > 5 bps ou book depth < 3x nocional
	if snap.Microstructure != nil {
		side := "LONG"
		if p.ProposedAction == "OPEN_SHORT" {
			side = "SHORT"
		}
		posSizeF, _ := r.PositionSizeUSD.Float64()
		pass, reason := microstructure.EvaluateMicrostructureGates(snap.Microstructure, side, posSizeF)
		if !pass {
			return Acknowledgement{}, fmt.Errorf("microstructure: %s", reason)
		}
	}
	if p.ProposedAction != "OPEN_LONG" && p.ProposedAction != "OPEN_SHORT" {
		return Acknowledgement{}, errors.New("entry action required")
	}
	ts, err := time.Parse(time.RFC3339Nano, snap.Timestamp)
	if snap.DataSource != "live" || err != nil || time.Since(ts) > time.Minute || ts.After(time.Now().Add(time.Second)) {
		return Acknowledgement{}, errors.New("fresh live snapshot required")
	}
	if clientIndex <= 0 || clientIndex >= (1<<48)-3 {
		return Acknowledgement{}, errors.New("invalid client order index")
	}
	markets, err := c.Markets(ctx)
	if err != nil {
		return Acknowledgement{}, err
	}
	var market *Market
	for i := range markets {
		if markets[i].Symbol == strings.TrimSuffix(p.Symbol, "-USDC") && markets[i].Type == "perp" && markets[i].Status == "active" {
			market = &markets[i]
			break
		}
	}
	if market == nil {
		return Acknowledgement{}, errors.New("Lighter perpetual market unavailable")
	}
	if market.SizeDecimals < 0 || market.SizeDecimals > 12 || market.PriceDecimals < 0 || market.PriceDecimals > 9 || market.Multiplier != "1.000000000000000000" && market.Multiplier != "1" {
		return Acknowledgement{}, errors.New("unsupported market precision or multiplier")
	}
	sizeScale, priceScale := math.Pow10(market.SizeDecimals), math.Pow10(market.PriceDecimals)
	snapPriceF, _ := snap.Price.Float64()
	stopF, _ := r.StopLossPrice.Float64()
	targetF, _ := r.TakeProfitPrice.Float64()
	equityF, _ := snap.EquityUSDC.Float64()
	riskPctF, _ := p.RiskPct.Float64()
	posSizeF, _ := r.PositionSizeUSD.Float64()
	loss := math.Abs(snapPriceF-stopF) + 0.002*(snapPriceF+stopF)
	size := math.Min(posSizeF/snapPriceF, equityF*riskPctF/100/loss)
	scaled := math.Floor(size * sizeScale)
	minBase, e1 := strconv.ParseFloat(market.MinBase, 64)
	minQuote, e2 := strconv.ParseFloat(market.MinQuote, 64)
	if e1 != nil || e2 != nil || !finite(minBase) || !finite(minQuote) || minBase < 0 || minQuote < 0 || scaled <= 0 || scaled >= math.MaxInt64 || scaled/sizeScale < minBase || scaled/sizeScale*snapPriceF < minQuote {
		return Acknowledgement{}, errors.New("risk budget below market minimum")
	}
	price, stop, target := snapPriceF*priceScale, stopF*priceScale, targetF*priceScale
	ask := uint8(0)
	if p.ProposedAction == "OPEN_LONG" {
		price = math.Floor(price * 1.001)
		stop = math.Ceil(stop)
		target = math.Ceil(target)
	} else {
		ask = 1
		price = math.Ceil(price * 0.999)
		stop = math.Floor(stop)
		target = math.Floor(target)
	}
	for _, v := range []float64{price, stop, target} {
		if !finite(v) || v < 1 || v > math.MaxUint32 {
			return Acknowledgement{}, errors.New("price cannot be represented")
		}
	}
	nonce, err := c.nextNonce(ctx)
	if err != nil {
		return Acknowledgement{}, err
	}
	expiry := time.Now().Add(24 * time.Hour).UnixMilli()
	orders := []*types.CreateOrderTxReq{
		{MarketIndex: market.ID, ClientOrderIndex: clientIndex, BaseAmount: int64(scaled), Price: uint32(price), IsAsk: ask, Type: txtypes.LimitOrder, TimeInForce: txtypes.ImmediateOrCancel, OrderExpiry: 0},
		{MarketIndex: market.ID, ClientOrderIndex: clientIndex + 1, BaseAmount: 0, Price: uint32(stop), IsAsk: 1 - ask, Type: txtypes.StopLossOrder, TimeInForce: txtypes.ImmediateOrCancel, ReduceOnly: 1, TriggerPrice: uint32(stop), OrderExpiry: expiry},
		{MarketIndex: market.ID, ClientOrderIndex: clientIndex + 2, BaseAmount: 0, Price: uint32(target), IsAsk: 1 - ask, Type: txtypes.TakeProfitOrder, TimeInForce: txtypes.ImmediateOrCancel, ReduceOnly: 1, TriggerPrice: uint32(target), OrderExpiry: expiry},
	}
	// IOC entry has nil expiry; the two conditional exits share a durable expiry.
	opts := func(n int64) *types.TransactOpts {
		return &types.TransactOpts{Nonce: &n, ExpiredAt: time.Now().Add(time.Minute).UnixMilli()}
	}
	levF, _ := p.Leverage.Float64()
	leverage, err := c.signer.GetUpdateLeverageTransaction(&types.UpdateLeverageTxReq{MarketIndex: market.ID, InitialMarginFraction: uint16(math.Ceil(10000 / levF)), MarginMode: txtypes.IsolatedMargin}, opts(nonce))
	if err != nil {
		return Acknowledgement{}, errors.New("Lighter leverage signing failed")
	}
	group, err := c.signer.GetCreateGroupedOrdersTransaction(&types.CreateGroupedOrdersTxReq{GroupingType: txtypes.GroupingType_OneTriggersAOneCancelsTheOther, Orders: orders}, opts(nonce+1))
	if err != nil {
		return Acknowledgement{}, fmt.Errorf("Lighter bracket validation: %w", err)
	}
	if _, err = c.send(ctx, leverage); err != nil {
		return Acknowledgement{}, err
	}
	return c.send(ctx, group)
}
func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// CancelAllByMarket cancels every order in one market under a fresh nonce.
func (c *Client) CancelAllByMarket(ctx context.Context, marketID int64) (Acknowledgement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if marketID < 0 {
		return Acknowledgement{}, errors.New("invalid market ID")
	}
	nonce, err := c.nextNonce(ctx)
	if err != nil {
		return Acknowledgement{}, err
	}
	tx, err := c.signer.GetCancelAllOrdersTransaction(&types.CancelAllOrdersTxReq{TimeInForce: 0, Time: 0}, &types.TransactOpts{Nonce: &nonce, TxAttributes: &types.L2TxAttributes{CancelAllMarketIndex: &marketID}})
	if err != nil {
		return Acknowledgement{}, errors.New("Lighter cancel signing failed")
	}
	return c.send(ctx, tx)
}

// CancelOrderByIndex cancels one order by its client order index under a fresh
// nonce. It is the scoped alternative to CancelAllByMarket.
func (c *Client) CancelOrderByIndex(ctx context.Context, marketID, orderIndex int64) (Acknowledgement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if marketID < 0 || orderIndex <= 0 {
		return Acknowledgement{}, errors.New("invalid order index")
	}
	nonce, err := c.nextNonce(ctx)
	if err != nil {
		return Acknowledgement{}, err
	}
	tx, err := c.signer.GetCancelOrderTransaction(&types.CancelOrderTxReq{MarketIndex: marketID, Index: orderIndex}, &types.TransactOpts{Nonce: &nonce})
	if err != nil {
		return Acknowledgement{}, errors.New("Lighter cancel signing failed")
	}
	return c.send(ctx, tx)
}
