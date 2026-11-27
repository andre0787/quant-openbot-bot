package lighter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/elliottech/lighter-go/types"
	"github.com/elliottech/lighter-go/types/txtypes"
	"github.com/shopspring/decimal"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/venues"
)

func (c *Client) Name() string {
	if strings.Contains(c.base, "mainnet") {
		return "lighter-mainnet"
	}
	return "lighter-testnet"
}

// Probe proves the API key signs a token the server accepts and the account is readable.
func (c *Client) Probe(ctx context.Context) error {
	markets, err := c.Markets(ctx)
	if err != nil {
		return err
	}
	if len(markets) == 0 {
		return errors.New("Lighter has no markets")
	}
	var out struct {
		Orders []apiOrder `json:"orders"`
	}
	path := fmt.Sprintf("/api/v1/accountActiveOrders?account_index=%d&market_id=%d", c.account, markets[0].ID)
	if err := c.authRequest(ctx, path, &out); err != nil {
		return err
	}
	_, err = c.Account(ctx)
	return err
}

func venueSymbol(symbol string) string {
	return strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(symbol)), "-USDC")
}
func localSymbol(symbol string) string {
	if strings.Contains(symbol, "-") {
		return symbol
	}
	return symbol + "-USDC"
}
func num(raw string) float64 {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func (c *Client) auth(ctx context.Context) (string, error) {
	token, err := c.signer.GetAuthToken(time.Now().Add(10 * time.Minute))
	if err != nil {
		return "", errors.New("Lighter auth token failed")
	}
	return token, nil
}

// authRequest performs an authenticated read. It never mutates account state.
func (c *Client) authRequest(ctx context.Context, path string, out any) error {
	token, err := c.auth(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", token)
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("Lighter authenticated read failed")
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

func (c *Client) Account(ctx context.Context) (venues.Account, error) {
	var out struct {
		Accounts []struct {
			Collateral         string `json:"collateral"`
			TotalAssetValue    string `json:"total_asset_value"`
			AvailableBalance   string `json:"available_balance"`
			CrossAssetValue    string `json:"cross_asset_value"`
			AccountTradingMode int    `json:"account_trading_mode"`
			Positions          []struct {
				Symbol        string `json:"symbol"`
				Sign          int    `json:"sign"`
				Position      string `json:"position"`
				AvgEntry      string `json:"avg_entry_price"`
				PositionValue string `json:"position_value"`
				Unrealized    string `json:"unrealized_pnl"`
				IMF           string `json:"initial_margin_fraction"`
				MarkPrice     string `json:"mark_price"`
				Leverage      string `json:"leverage"`
			} `json:"positions"`
		} `json:"accounts"`
	}
	path := fmt.Sprintf("/api/v1/account?by=index&value=%d", c.account)
	if err := c.request(ctx, "GET", path, nil, &out); err != nil {
		return venues.Account{}, err
	}
	if len(out.Accounts) != 1 {
		return venues.Account{}, errors.New("Lighter account unavailable")
	}
	a := out.Accounts[0]
	acct := venues.Account{Equity: num(a.Collateral), Available: num(a.AvailableBalance)}
	if acct.Equity == 0 {
		acct.Equity = num(a.TotalAssetValue)
	}
	for _, p := range a.Positions {
		size := math.Abs(num(p.Position))
		if size == 0 {
			continue
		}
		side := "LONG"
		if p.Sign < 0 {
			side = "SHORT"
		}
		lev := num(p.Leverage)
		if lev == 0 && num(p.IMF) > 0 {
			lev = 10000 / num(p.IMF)
		}
		acct.Positions = append(acct.Positions, venues.Position{
			Symbol: localSymbol(p.Symbol), Side: side, Size: size,
			EntryPrice: num(p.AvgEntry), MarkPrice: num(p.MarkPrice),
			UnrealizedPnL: num(p.Unrealized), Leverage: lev,
		})
	}
	return acct, nil
}

type apiOrder struct {
	OrderIndex        int64  `json:"order_index"`
	ClientOrderIndex  int64  `json:"client_order_index"`
	OrderID           string `json:"order_id"`
	MarketIndex       int64  `json:"market_index"`
	MarketSymbol      string `json:"market_symbol"`
	InitialBaseAmount string `json:"initial_base_amount"`
	Price             string `json:"price"`
	RemainingBase     string `json:"remaining_base_amount"`
	IsAsk             bool   `json:"is_ask"`
	FilledBase        string `json:"filled_base_amount"`
	FilledQuote       string `json:"filled_quote_amount"`
	Side              string `json:"side"`
	Type              string `json:"type"`
	ReduceOnly        bool   `json:"reduce_only"`
	TriggerPrice      string `json:"trigger_price"`
	Status            string `json:"status"`
}

func (c *Client) orderFromAPI(o apiOrder) venues.Order {
	side := "LONG"
	if o.IsAsk {
		side = "SHORT"
	}
	out := venues.Order{
		ID: o.OrderID, ClientID: strconv.FormatInt(o.ClientOrderIndex, 10),
		Symbol: localSymbol(o.MarketSymbol), Side: side,
		State: venues.NormalizeState(o.Status), Type: o.Type,
		ReduceOnly:   o.ReduceOnly,
		FilledSize:   num(o.FilledBase),
		AveragePrice: num(o.Price),
	}
	if out.FilledSize == 0 && out.State == "FILLED" {
		out.FilledSize = num(o.InitialBaseAmount)
	}
	if out.FilledSize > 0 && num(o.FilledQuote) > 0 {
		out.AveragePrice = num(o.FilledQuote) / out.FilledSize
	}
	trigger := num(o.TriggerPrice)
	switch {
	case strings.Contains(o.Type, "stop"):
		out.StopPrice = trigger
	case strings.Contains(o.Type, "take-profit"):
		out.TakeProfitPrice = trigger
	}
	if o.ReduceOnly {
		out.ReduceOnly = true
	}
	return out
}

func (c *Client) market(ctx context.Context, symbol string) (Market, error) {
	markets, err := c.Markets(ctx)
	if err != nil {
		return Market{}, err
	}
	want := venueSymbol(symbol)
	for _, m := range markets {
		if m.Symbol == want && m.Type == "perp" && m.Status == "active" {
			return m, nil
		}
	}
	return Market{}, errors.New("Lighter market unavailable")
}

func (c *Client) OpenOrders(ctx context.Context, symbol string) ([]venues.Order, error) {
	m, err := c.market(ctx, symbol)
	if err != nil {
		return nil, err
	}
	var out struct {
		Orders []apiOrder `json:"orders"`
	}
	path := fmt.Sprintf("/api/v1/accountActiveOrders?account_index=%d&market_id=%d", c.account, m.ID)
	if err := c.authRequest(ctx, path, &out); err != nil {
		return nil, err
	}
	orders := make([]venues.Order, 0, len(out.Orders))
	for _, o := range out.Orders {
		orders = append(orders, c.orderFromAPI(o))
	}
	return orders, nil
}

func (c *Client) OrderByClientID(ctx context.Context, symbol, clientID string) (venues.Order, error) {
	idx, err := strconv.ParseInt(clientID, 10, 64)
	if err != nil || idx <= 0 {
		return venues.Order{}, venues.ErrNoOrder
	}
	var out struct {
		Orders []apiOrder `json:"orders"`
	}
	path := fmt.Sprintf("/api/v1/accountOrders?account_index=%d&client_order_indexes=%d", c.account, idx)
	if err := c.authRequest(ctx, path, &out); err != nil {
		return venues.Order{}, err
	}
	for _, o := range out.Orders {
		if o.ClientOrderIndex == idx {
			return c.orderFromAPI(o), nil
		}
	}
	return venues.Order{}, venues.ErrNoOrder
}

func (c *Client) Submit(ctx context.Context, cfg config.Config, state models.SystemState, metrics models.DailyMetrics, snap models.MarketSnapshot, p models.AgentProposal, clientID string) (venues.Ack, error) {
	idx, err := strconv.ParseInt(clientID, 10, 64)
	if err != nil || idx <= 0 {
		return venues.Ack{}, errors.New("invalid client order index")
	}
	ack, err := c.SubmitProposal(ctx, cfg, state, metrics, snap, p, idx)
	if err != nil {
		return venues.Ack{}, err
	}
	return venues.Ack{ID: ack.Hash, ClientID: clientID}, nil
}

// CancelOrders cancels only the given client order indexes. An empty list is a
// no-op, so manual orders in the same market are never cancelled.
func (c *Client) CancelOrders(ctx context.Context, symbol string, clientIDs []string) error {
	if len(clientIDs) == 0 {
		return nil
	}
	m, err := c.market(ctx, symbol)
	if err != nil {
		return err
	}
	seen := make(map[int64]bool, len(clientIDs))
	for _, raw := range clientIDs {
		idx, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if parseErr != nil || idx <= 0 || seen[idx] {
			continue
		}
		seen[idx] = true
		if _, err := c.CancelOrderByIndex(ctx, m.ID, idx); err != nil {
			return err
		}
	}
	return nil
}

// ClosePosition sends one reduce-only IOC order for exactly the local size. It
// never sends a cancel-all and never closes more than the ledger records.
func (c *Client) ClosePosition(ctx context.Context, p models.Position) error {
	pSizeF, _ := p.Size.Float64()
	if pSizeF <= 0 || (p.Side != "LONG" && p.Side != "SHORT") || p.Symbol == "" {
		return errors.New("invalid local position to close")
	}
	acct, err := c.Account(ctx)
	if err != nil {
		return err
	}
	m, err := c.market(ctx, p.Symbol)
	if err != nil {
		return err
	}
	if m.PriceDecimals < 0 || m.PriceDecimals > 9 || m.SizeDecimals < 0 || m.SizeDecimals > 12 {
		return errors.New("unsupported market precision")
	}
	venueSize := 0.0
	mark := 0.0
	for _, vp := range acct.Positions {
		if vp.Symbol == localSymbol(m.Symbol) && vp.Side == p.Side && vp.Size > 0 {
			venueSize += vp.Size
			mark = vp.MarkPrice
		}
	}
	if venueSize <= 0 {
		return errors.New("venue position not found for local close")
	}
	sizeScale, priceScale := math.Pow10(m.SizeDecimals), math.Pow10(m.PriceDecimals)
	tolerance := math.Max(pSizeF*0.01, 1/sizeScale)
	if venueSize+tolerance < pSizeF {
		return errors.New("venue exposure below local position size")
	}
	if mark <= 0 {
		return errors.New("missing mark price")
	}
	isAsk := uint8(1)
	price := mark * 0.99
	if p.Side == "SHORT" {
		isAsk = 0
		price = mark * 1.0201
	}
	scaledSize := math.Floor(math.Min(pSizeF, venueSize) * sizeScale)
	scaledPrice := math.Floor(price * priceScale)
	if scaledPrice < 1 || scaledPrice > math.MaxUint32 || scaledSize < 1 || scaledSize >= math.MaxInt64 {
		return errors.New("position cannot be represented")
	}
	nonce, err := c.nextNonce(ctx)
	if err != nil {
		return err
	}
	tx, err := c.signer.GetCreateOrderTransaction(&types.CreateOrderTxReq{
		MarketIndex: m.ID, ClientOrderIndex: nonce, BaseAmount: int64(scaledSize),
		Price: uint32(scaledPrice), IsAsk: isAsk, Type: txtypes.LimitOrder,
		TimeInForce: txtypes.ImmediateOrCancel, ReduceOnly: 1,
	}, &types.TransactOpts{Nonce: &nonce, ExpiredAt: time.Now().Add(time.Minute).UnixMilli()})
	if err != nil {
		return errors.New("Lighter close signing failed")
	}
	_, err = c.send(ctx, tx)
	return err
}

// ReducePosition sends a reduce-only IOC order for exactly p.Size, which must
// be less than the full local position. It validates venue exposure and refuses
// when the requested reduction exceeds what the venue holds.
func (c *Client) ReducePosition(ctx context.Context, p models.Position) error {
	pSizeF, _ := p.Size.Float64()
	if pSizeF <= 0 || (p.Side != "LONG" && p.Side != "SHORT") || p.Symbol == "" {
		return errors.New("invalid local position to reduce")
	}
	acct, err := c.Account(ctx)
	if err != nil {
		return err
	}
	m, err := c.market(ctx, p.Symbol)
	if err != nil {
		return err
	}
	if m.PriceDecimals < 0 || m.PriceDecimals > 9 || m.SizeDecimals < 0 || m.SizeDecimals > 12 {
		return errors.New("unsupported market precision")
	}
	venueSize := 0.0
	mark := 0.0
	for _, vp := range acct.Positions {
		if vp.Symbol == localSymbol(m.Symbol) && vp.Side == p.Side && vp.Size > 0 {
			venueSize += vp.Size
			mark = vp.MarkPrice
		}
	}
	if venueSize <= 0 {
		return errors.New("venue position not found for local reduce")
	}
	sizeScale, priceScale := math.Pow10(m.SizeDecimals), math.Pow10(m.PriceDecimals)
	tolerance := math.Max(pSizeF*0.01, 1/sizeScale)
	if venueSize+tolerance < pSizeF {
		return errors.New("venue exposure below local reduce size")
	}
	if mark <= 0 {
		return errors.New("missing mark price")
	}
	isAsk := uint8(1)
	price := mark * 0.99
	if p.Side == "SHORT" {
		isAsk = 0
		price = mark * 1.0201
	}
	scaledSize := math.Floor(math.Min(pSizeF, venueSize) * sizeScale)
	scaledPrice := math.Floor(price * priceScale)
	if scaledPrice < 1 || scaledPrice > math.MaxUint32 || scaledSize < 1 || scaledSize >= math.MaxInt64 {
		return errors.New("reduce size cannot be represented")
	}
	nonce, err := c.nextNonce(ctx)
	if err != nil {
		return err
	}
	tx, err := c.signer.GetCreateOrderTransaction(&types.CreateOrderTxReq{
		MarketIndex: m.ID, ClientOrderIndex: nonce, BaseAmount: int64(scaledSize),
		Price: uint32(scaledPrice), IsAsk: isAsk, Type: txtypes.LimitOrder,
		TimeInForce: txtypes.ImmediateOrCancel, ReduceOnly: 1,
	}, &types.TransactOpts{Nonce: &nonce, ExpiredAt: time.Now().Add(time.Minute).UnixMilli()})
	if err != nil {
		return errors.New("Lighter reduce signing failed")
	}
	_, err = c.send(ctx, tx)
	return err
}

// FetchCandles implements the market-data contract using Lighter candles.
func (c *Client) FetchCandles(ctx context.Context, symbol string, limit int) ([]models.Candle, error) {
	if limit < 1 || limit > 500 {
		return nil, errors.New("invalid candle limit")
	}
	m, err := c.market(ctx, symbol)
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("/api/v1/candles?market_id=%d&resolution=15m&start_timestamp=0&end_timestamp=%d&count_back=%d", m.ID, time.Now().UnixMilli(), limit)
	var out struct {
		Candles []struct {
			T int64   `json:"t"`
			O float64 `json:"o"`
			H float64 `json:"h"`
			L float64 `json:"l"`
			C float64 `json:"c"`
			V float64 `json:"v"`
		} `json:"c"`
	}
	if err := c.request(ctx, "GET", path, nil, &out); err != nil {
		return nil, err
	}
	if len(out.Candles) > limit {
		out.Candles = out.Candles[len(out.Candles)-limit:]
	}
	candles := make([]models.Candle, 0, len(out.Candles))
	for _, x := range out.Candles {
		candles = append(candles, models.Candle{Timestamp: x.T, Open: x.O, High: x.H, Low: x.L, Close: x.C, Volume: x.V})
	}
	return candles, nil
}

func (c *Client) FetchFundingRate(ctx context.Context, symbol string) float64 {
	var out struct {
		Rates []struct {
			Exchange string  `json:"exchange"`
			Symbol   string  `json:"symbol"`
			Rate     float64 `json:"rate"`
		} `json:"funding_rates"`
	}
	if err := c.request(ctx, "GET", "/api/v1/funding-rates", nil, &out); err != nil {
		return 0
	}
	want := venueSymbol(symbol)
	for _, r := range out.Rates {
		if r.Exchange == "lighter" && r.Symbol == want {
			return r.Rate * 100
		}
	}
	return 0
}

// CalcUnrealizedPnL matches the linear USDC-margined paper contract.
func (c *Client) CalcUnrealizedPnL(pos models.Position, price float64) float64 {
	dPrice := decimal.NewFromFloat(price)
	pnl := dPrice.Sub(pos.EntryPrice).Mul(pos.Size)
	if pos.Side == "SHORT" {
		pnl = pnl.Neg()
	}
	f, _ := pnl.Float64()
	return f
}
