package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"quant-openbot-bot/internal/models"

	"github.com/shopspring/decimal"
)

type Adapter interface {
	FetchCandles(context.Context, string, int) ([]models.Candle, error)
	FetchFundingRate(context.Context, string) float64
	ExecuteOrder(string, string, float64, float64, float64, float64, float64) (models.Position, error)
	CalcUnrealizedPnL(models.Position, float64) float64
}
type PaperAdapter struct {
	Client    *http.Client
	BaseURL   string
	mu        sync.RWMutex
	synthetic bool
}

func NewPaperAdapter() *PaperAdapter {
	return &PaperAdapter{Client: &http.Client{Timeout: 3 * time.Second}, BaseURL: "https://fapi.binance.com"}
}
func pair(symbol string) string { return strings.ReplaceAll(strings.ToUpper(symbol), "-", "") }

// LastFeedSynthetic reports whether the last successful fetch used synthetic data.
func (p *PaperAdapter) LastFeedSynthetic() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.synthetic
}
func (p *PaperAdapter) FetchCandles(ctx context.Context, symbol string, limit int) ([]models.Candle, error) {
	if limit < 1 || limit > 1500 || pair(symbol) == "" {
		return nil, errors.New("invalid candle request")
	}
	candles, err := p.fetchCandles(ctx, symbol, limit)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	p.mu.Lock()
	p.synthetic = err != nil
	p.mu.Unlock()
	if err == nil {
		return candles, nil
	}
	out := make([]models.Candle, limit)
	end := time.Now().UTC().Truncate(15 * time.Minute)
	for i := range out {
		n := float64(i)
		close := 100 + 5*math.Sin(n/11) + math.Sin(n/3)*0.3
		out[i] = models.Candle{Timestamp: end.Add(time.Duration(i-limit+1) * 15 * time.Minute).UnixMilli(), Open: close, High: close + 0.5, Low: close - 0.5, Close: close, Volume: 100 + 10*math.Sin(n/7)}
	}
	return out, nil
}
func (p *PaperAdapter) fetchCandles(ctx context.Context, symbol string, limit int) ([]models.Candle, error) {
	if limit < 1 || limit > 1500 || pair(symbol) == "" {
		return nil, errors.New("invalid candle request")
	}
	u := p.BaseURL + "/fapi/v1/klines?symbol=" + url.QueryEscape(pair(symbol)) + "&interval=15m&limit=" + strconv.Itoa(limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("market feed unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("market feed status %d", resp.StatusCode)
	}
	var rows [][]json.RawMessage
	if err = json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, err
	}
	out := make([]models.Candle, 0, len(rows))
	for _, row := range rows {
		if len(row) < 6 {
			return nil, errors.New("invalid candle data")
		}
		var ts int64
		if err = json.Unmarshal(row[0], &ts); err != nil {
			return nil, err
		}
		v := [5]float64{}
		for i := range v {
			var raw string
			if err = json.Unmarshal(row[i+1], &raw); err != nil {
				return nil, err
			}
			if v[i], err = strconv.ParseFloat(raw, 64); err != nil || math.IsNaN(v[i]) || math.IsInf(v[i], 0) {
				return nil, errors.New("invalid candle number")
			}
		}
		out = append(out, models.Candle{Timestamp: ts, Open: v[0], High: v[1], Low: v[2], Close: v[3], Volume: v[4]})
	}
	return out, nil
}
func (p *PaperAdapter) FetchFundingRate(ctx context.Context, symbol string) float64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.BaseURL+"/fapi/v1/premiumIndex?symbol="+url.QueryEscape(pair(symbol)), nil)
	if err != nil {
		return 0
	}
	resp, err := p.Client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0
	}
	var x struct {
		Last string `json:"lastFundingRate"`
	}
	if json.NewDecoder(resp.Body).Decode(&x) != nil {
		return 0
	}
	v, err := strconv.ParseFloat(x.Last, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v * 100
}
func (p *PaperAdapter) ExecuteOrder(symbol, side string, price, notional, lev, sl, tp float64) (models.Position, error) {
	for _, v := range []float64{price, notional, lev, sl, tp} {
		if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return models.Position{}, errors.New("invalid order")
		}
	}
	if symbol == "" || lev > 5 || (side != "LONG" && side != "SHORT") {
		return models.Position{}, errors.New("invalid order")
	}
	fill := price * 1.0002
	if side == "SHORT" {
		fill = price * 0.9998
	}
	if (side == "LONG" && (sl >= fill || tp <= fill)) || (side == "SHORT" && (sl <= fill || tp >= fill)) {
		return models.Position{}, errors.New("invalid stops")
	}
	now := time.Now().UTC()
	dFill := decimal.NewFromFloat(fill)
	dNotional := decimal.NewFromFloat(notional)
	dSize := dNotional.Div(dFill)
	dLev := decimal.NewFromFloat(lev)
	dSL := decimal.NewFromFloat(sl)
	dTP := decimal.NewFromFloat(tp)
	dFee := dNotional.Mul(decimal.RequireFromString("-0.0005"))
	return models.Position{ID: fmt.Sprintf("%d", now.UnixNano()), Symbol: symbol, Side: side, EntryPrice: dFill, Size: dSize, NotionalUSD: dNotional, Leverage: dLev, StopLoss: dSL, TakeProfit: dTP, RealizedPnL: dFee, Status: "OPEN", OpenedAt: now.Format(time.RFC3339Nano)}, nil
}
func (p *PaperAdapter) CalcUnrealizedPnL(pos models.Position, price float64) float64 {
	dPrice := decimal.NewFromFloat(price)
	pnl := dPrice.Sub(pos.EntryPrice).Mul(pos.Size)
	if pos.Side == "SHORT" {
		pnl = pnl.Neg()
	}
	f, _ := pnl.Float64()
	return f
}
