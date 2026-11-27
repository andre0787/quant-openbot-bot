package okx

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/venues"
)

func (c *Client) Name() string { return "okx-demo" }

type balanceRow struct {
	TotalEq string `json:"totalEq"`
	Details []struct {
		Ccy     string `json:"ccy"`
		Eq      string `json:"eq"`
		Avail   string `json:"availBal"`
		CashBal string `json:"cashBal"`
	} `json:"details"`
}

func num(raw string) float64 {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// Account returns authenticated equity and positions converted to base units.
func (c *Client) Account(ctx context.Context) (venues.Account, error) {
	var bal []balanceRow
	if err := c.request(ctx, "GET", "/api/v5/account/balance", nil, true, &bal); err != nil {
		return venues.Account{}, err
	}
	if len(bal) != 1 {
		return venues.Account{}, errors.New("OKX balance unavailable")
	}
	acct := venues.Account{Equity: num(bal[0].TotalEq)}
	// Demo accounts are usually funded in USDT, live ones in USDC. Read both
	// and prefer the one that actually holds balance instead of assuming USDC.
	var usdc, usdt *struct {
		Ccy     string `json:"ccy"`
		Eq      string `json:"eq"`
		Avail   string `json:"availBal"`
		CashBal string `json:"cashBal"`
	}
	for i := range bal[0].Details {
		switch bal[0].Details[i].Ccy {
		case "USDC":
			if usdc == nil {
				usdc = &bal[0].Details[i]
			}
		case "USDT":
			if usdt == nil {
				usdt = &bal[0].Details[i]
			}
		}
	}
	// Equity stays totalEq (USD across every asset); Available is the free
	// margin of the currency that actually funds the account.
	switch {
	case usdc != nil && num(usdc.Avail) > 0:
		acct.Available = num(usdc.Avail)
	case usdt != nil:
		acct.Available = num(usdt.Avail)
	}
	var rows []struct {
		InstID  string `json:"instId"`
		PosSide string `json:"posSide"`
		Pos     string `json:"pos"`
		AvgPx   string `json:"avgPx"`
		MarkPx  string `json:"markPx"`
		Upl     string `json:"upl"`
		Lever   string `json:"lever"`
	}
	if err := c.request(ctx, "GET", "/api/v5/account/positions?instType=SWAP", nil, true, &rows); err != nil {
		return venues.Account{}, err
	}
	for _, r := range rows {
		size := math.Abs(num(r.Pos))
		if size == 0 {
			continue
		}
		ctVal := 1.0
		if spec, err := c.Instrument(ctx, r.InstID); err == nil && num(spec.Value) > 0 {
			ctVal = num(spec.Value)
		}
		side := "LONG"
		if r.PosSide == "short" || (r.PosSide != "long" && num(r.Pos) < 0) {
			side = "SHORT"
		}
		acct.Positions = append(acct.Positions, venues.Position{
			Symbol: strings.TrimSuffix(r.InstID, "-SWAP"), Side: side, Size: size * ctVal,
			EntryPrice: num(r.AvgPx), MarkPrice: num(r.MarkPx),
			UnrealizedPnL: num(r.Upl), Leverage: num(r.Lever),
		})
	}
	return acct, nil
}

type orderRow struct {
	OrdID     string `json:"ordId"`
	AlgoID    string `json:"algoId"`
	ClOrdID   string `json:"clOrdId"`
	InstID    string `json:"instId"`
	Side      string `json:"side"`
	PosSide   string `json:"posSide"`
	Sz        string `json:"sz"`
	Px        string `json:"px"`
	State     string `json:"state"`
	OrdType   string `json:"ordType"`
	AvgPx     string `json:"avgPx"`
	FillSz    string `json:"accFillSz"`
	Fee       string `json:"fee"`
	Reduce    string `json:"reduceOnly"`
	SLTrigger string `json:"slTriggerPx"`
	TPTrigger string `json:"tpTriggerPx"`
}

func (c *Client) orderFromRow(ctx context.Context, r orderRow) venues.Order {
	spec, err := c.Instrument(ctx, r.InstID)
	ctVal := 1.0
	if err == nil {
		ctVal = num(spec.Value)
		if ctVal <= 0 {
			ctVal = 1
		}
	}
	side := "LONG"
	if r.Side == "sell" {
		side = "SHORT"
	}
	id := r.OrdID
	if id == "" {
		id = r.AlgoID
	}
	o := venues.Order{
		ID: id, ClientID: r.ClOrdID, Symbol: strings.TrimSuffix(r.InstID, "-SWAP"), Side: side,
		State:     venues.NormalizeState(r.State),
		Type:      r.OrdType,
		Fee:       math.Abs(num(r.Fee)),
		StopPrice: num(r.SLTrigger), TakeProfitPrice: num(r.TPTrigger),
	}
	o.FilledSize = math.Abs(num(r.FillSz)) * ctVal
	if o.FilledSize == 0 {
		o.FilledSize = math.Abs(num(r.Sz)) * ctVal
	}
	o.AveragePrice = num(r.AvgPx)
	if o.AveragePrice == 0 {
		o.AveragePrice = num(r.Px)
	}
	o.ReduceOnly = r.Reduce == "true" || r.Reduce == "1" || r.SLTrigger != "" || r.TPTrigger != ""
	return o
}

// OpenOrders merges regular pending orders with conditional protection orders.
func (c *Client) OpenOrders(ctx context.Context, symbol string) ([]venues.Order, error) {
	inst := swapID(symbol)
	var rows []orderRow
	if err := c.request(ctx, "GET", "/api/v5/trade/orders-pending?instType=SWAP&instId="+url.QueryEscape(inst), nil, true, &rows); err != nil {
		return nil, err
	}
	out := make([]venues.Order, 0, len(rows))
	for _, r := range rows {
		out = append(out, c.orderFromRow(ctx, r))
	}
	// OKX lists an attached TP/SL pair as an OCO algo order. Conditional
	// orders appear when protection is placed separately. Query both and
	// dedupe, otherwise reconciliation reports a false missing-stop drift.
	seen := make(map[string]bool, len(out))
	for _, r := range rows {
		seen[r.OrdID] = true
	}
	for _, typ := range []string{"conditional", "oco"} {
		var algos []orderRow
		if err := c.request(ctx, "GET", "/api/v5/trade/orders-algo-pending?ordType="+typ+"&instId="+url.QueryEscape(inst), nil, true, &algos); err != nil {
			return nil, err
		}
		for _, r := range algos {
			if r.AlgoID != "" && seen[r.AlgoID] {
				continue
			}
			if r.AlgoID != "" {
				seen[r.AlgoID] = true
			}
			o := c.orderFromRow(ctx, r)
			o.ReduceOnly = true
			out = append(out, o)
		}
	}
	return out, nil
}

func (c *Client) OrderByClientID(ctx context.Context, symbol, clientID string) (venues.Order, error) {
	if symbol == "" || clientID == "" {
		return venues.Order{}, errors.New("invalid order lookup")
	}
	var rows []orderRow
	path := "/api/v5/trade/order?instId=" + url.QueryEscape(swapID(symbol)) + "&clOrdId=" + url.QueryEscape(clientID)
	if err := c.request(ctx, "GET", path, nil, true, &rows); err != nil {
		return venues.Order{}, err
	}
	if len(rows) == 0 {
		return venues.Order{}, venues.ErrNoOrder
	}
	if len(rows) != 1 || rows[0].ClOrdID != clientID {
		return venues.Order{}, errors.New("OKX order lookup mismatch")
	}
	return c.orderFromRow(ctx, rows[0]), nil
}

func (c *Client) Submit(ctx context.Context, cfg config.Config, state models.SystemState, metrics models.DailyMetrics, snap models.MarketSnapshot, p models.AgentProposal, clientID string) (venues.Ack, error) {
	ack, err := c.SubmitProposal(ctx, cfg, state, metrics, snap, p, clientID)
	if err != nil {
		return venues.Ack{}, err
	}
	return venues.Ack{ID: ack.ID, ClientID: ack.ClientID}, nil
}

// CancelOrders cancels only orders whose client ID is one of ours. An empty
// list cancels nothing: manual orders in the same instrument stay untouched.
func (c *Client) CancelOrders(ctx context.Context, symbol string, clientIDs []string) error {
	if len(clientIDs) == 0 {
		return nil
	}
	want := make(map[string]bool, len(clientIDs))
	for _, id := range clientIDs {
		if id != "" {
			want[id] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	orders, err := c.OpenOrders(ctx, symbol)
	if err != nil {
		return err
	}
	inst := swapID(symbol)
	var cancel []map[string]string
	var algos []map[string]string
	for _, o := range orders {
		if o.ID == "" || !ours(want, o.ClientID) {
			continue
		}
		if o.StopPrice > 0 || o.TakeProfitPrice > 0 || o.Type == "conditional" || o.Type == "oco" {
			algos = append(algos, map[string]string{"instId": inst, "algoId": o.ID})
			continue
		}
		cancel = append(cancel, map[string]string{"instId": inst, "ordId": o.ID})
	}
	for _, r := range algos {
		if err := c.request(ctx, "POST", "/api/v5/trade/cancel-algos", []map[string]string{r}, true, nil); err != nil {
			return fmt.Errorf("OKX cancel algo: %w", err)
		}
	}
	if len(cancel) > 0 {
		if err := c.request(ctx, "POST", "/api/v5/trade/cancel-batch", map[string]any{"orders": cancel}, true, nil); err != nil {
			return fmt.Errorf("OKX cancel order: %w", err)
		}
	}
	return nil
}

// ours matches an exact client ID or one of its venue-side children.
func ours(want map[string]bool, clientID string) bool {
	if clientID == "" {
		return false
	}
	for id := range want {
		if clientID == id || strings.HasPrefix(clientID, id+"-") {
			return true
		}
	}
	return false
}

// ClosePosition sends a reduce-only market order for exactly p.Size of the local
// position. It refuses to act when the venue exposes less than the ledger says,
// and it never closes another position in the same instrument.
func (c *Client) ClosePosition(ctx context.Context, p models.Position) error {
	pSizeF, _ := p.Size.Float64()
	if pSizeF <= 0 || (p.Side != "LONG" && p.Side != "SHORT") || p.Symbol == "" {
		return errors.New("invalid local position to close")
	}
	inst := swapID(p.Symbol)
	var rows []struct {
		InstID  string `json:"instId"`
		PosSide string `json:"posSide"`
		Pos     string `json:"pos"`
		MgnMode string `json:"mgnMode"`
	}
	if err := c.request(ctx, "GET", "/api/v5/account/positions?instType=SWAP&instId="+url.QueryEscape(inst), nil, true, &rows); err != nil {
		return err
	}
	spec, err := c.Instrument(ctx, inst)
	if err != nil {
		return err
	}
	ctVal, lot := num(spec.Value), num(spec.Lot)
	if ctVal <= 0 || lot <= 0 {
		return errors.New("OKX contract metadata unavailable")
	}
	// Net mode reports one position per instrument; hedge mode reports one per
	// side. Only the matching side is considered.
	wantSide := "long"
	if p.Side == "SHORT" {
		wantSide = "short"
	}
	var venueSize float64
	var mode, posSide string
	for _, r := range rows {
		size := math.Abs(num(r.Pos))
		if size == 0 {
			continue
		}
		side := strings.ToLower(r.PosSide)
		if side == "" || side == "net" {
			if num(r.Pos) > 0 {
				side = "long"
			} else {
				side = "short"
			}
		}
		if side != wantSide {
			continue
		}
		venueSize += size * ctVal
		mode = r.MgnMode
		if r.PosSide != "" && r.PosSide != "net" {
			posSide = r.PosSide
		}
	}
	if venueSize <= 0 {
		return errors.New("venue position not found for local close")
	}
	pSizeF, _ = p.Size.Float64()
	tolerance := math.Max(pSizeF*0.01, ctVal*lot/2)
	if venueSize+tolerance < pSizeF {
		return errors.New("venue exposure below local position size")
	}
	contracts := math.Floor(math.Min(pSizeF, venueSize)/ctVal/lot+1e-9) * lot
	if contracts <= 0 {
		return errors.New("close size below one contract")
	}
	if min := num(spec.Minimum); min > 0 && contracts < min {
		return errors.New("close size below exchange minimum")
	}
	if mode == "" {
		mode = "isolated"
	}
	side := "sell"
	if p.Side == "SHORT" {
		side = "buy"
	}
	body := map[string]string{
		"instId": inst, "tdMode": mode, "side": side,
		"ordType": "market", "sz": strconv.FormatFloat(contracts, 'f', -1, 64), "reduceOnly": "true",
	}
	if posSide != "" {
		body["posSide"] = posSide
	}
	if err := c.request(ctx, "POST", "/api/v5/trade/order", body, true, nil); err != nil {
		return fmt.Errorf("OKX close position: %w", err)
	}
	return nil
}

// ReducePosition sends a reduce-only market order for exactly p.Size, which
// must be less than the full local position. It validates venue exposure and
// refuses when the requested reduction exceeds what the venue holds.
func (c *Client) ReducePosition(ctx context.Context, p models.Position) error {
	pSizeF, _ := p.Size.Float64()
	if pSizeF <= 0 || (p.Side != "LONG" && p.Side != "SHORT") || p.Symbol == "" {
		return errors.New("invalid local position to reduce")
	}
	inst := swapID(p.Symbol)
	var rows []struct {
		InstID  string `json:"instId"`
		PosSide string `json:"posSide"`
		Pos     string `json:"pos"`
		MgnMode string `json:"mgnMode"`
	}
	if err := c.request(ctx, "GET", "/api/v5/account/positions?instType=SWAP&instId="+url.QueryEscape(inst), nil, true, &rows); err != nil {
		return err
	}
	spec, err := c.Instrument(ctx, inst)
	if err != nil {
		return err
	}
	ctVal, lot := num(spec.Value), num(spec.Lot)
	if ctVal <= 0 || lot <= 0 {
		return errors.New("OKX contract metadata unavailable")
	}
	wantSide := "long"
	if p.Side == "SHORT" {
		wantSide = "short"
	}
	var venueSize float64
	var mode, posSide string
	for _, r := range rows {
		size := math.Abs(num(r.Pos))
		if size == 0 {
			continue
		}
		side := strings.ToLower(r.PosSide)
		if side == "" || side == "net" {
			if num(r.Pos) > 0 {
				side = "long"
			} else {
				side = "short"
			}
		}
		if side != wantSide {
			continue
		}
		venueSize += size * ctVal
		mode = r.MgnMode
		if r.PosSide != "" && r.PosSide != "net" {
			posSide = r.PosSide
		}
	}
	if venueSize <= 0 {
		return errors.New("venue position not found for local reduce")
	}
	pSizeF, _ = p.Size.Float64()
	tolerance := math.Max(pSizeF*0.01, ctVal*lot/2)
	if venueSize+tolerance < pSizeF {
		return errors.New("venue exposure below local reduce size")
	}
	contracts := math.Floor(pSizeF/ctVal/lot+1e-9) * lot
	if contracts <= 0 {
		return errors.New("reduce size below one contract")
	}
	if min := num(spec.Minimum); min > 0 && contracts < min {
		return errors.New("reduce size below exchange minimum")
	}
	if mode == "" {
		mode = "isolated"
	}
	side := "sell"
	if p.Side == "SHORT" {
		side = "buy"
	}
	body := map[string]string{
		"instId": inst, "tdMode": mode, "side": side,
		"ordType": "market", "sz": strconv.FormatFloat(contracts, 'f', -1, 64), "reduceOnly": "true",
	}
	if posSide != "" {
		body["posSide"] = posSide
	}
	if err := c.request(ctx, "POST", "/api/v5/trade/order", body, true, nil); err != nil {
		return fmt.Errorf("OKX reduce position: %w", err)
	}
	return nil
}

// now is exposed for deterministic tests.
func (c *Client) SetClock(f func() time.Time) { c.now = f }
