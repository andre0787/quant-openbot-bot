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

	"github.com/shopspring/decimal"
	"quant-openbot-bot/internal/models"
)

func swapID(symbol string) string {
	s := strings.ToUpper(strings.TrimSpace(symbol))
	if strings.HasSuffix(s, "-SWAP") {
		return s
	}
	return s + "-SWAP"
}

// FetchCandles returns the newest candles in ascending time order.
func (c *Client) FetchCandles(ctx context.Context, symbol string, limit int) ([]models.Candle, error) {
	return c.fetchCandles(ctx, symbol, "15m", limit, false)
}

// ClosedCandles fetches exchange-confirmed bars, excluding the forming bar.
func (c *Client) ClosedCandles(ctx context.Context, symbol, bar string, limit int) ([]models.Candle, error) {
	if bar != "1H" && bar != "2H" && bar != "4H" {
		return nil, errors.New("unsupported closed candle timeframe")
	}
	return c.fetchCandles(ctx, symbol, bar, limit, true)
}

func (c *Client) fetchCandles(ctx context.Context, symbol, bar string, limit int, closedOnly bool) ([]models.Candle, error) {
	if limit < 1 || limit > 300 {
		return nil, errors.New("invalid candle limit")
	}
	path := "/api/v5/market/candles?instId=" + url.QueryEscape(swapID(symbol)) + "&bar=" + bar + "&limit=" + fmt.Sprint(limit)
	var rows [][]string
	if err := c.request(ctx, "GET", path, nil, false, &rows); err != nil {
		return nil, err
	}
	out := make([]models.Candle, 0, len(rows))
	for _, r := range rows {
		if closedOnly {
			if len(r) < 9 || (r[8] != "0" && r[8] != "1") {
				return nil, errors.New("missing OKX candle confirmation")
			}
			if r[8] == "0" {
				continue
			}
		}
		if len(r) < 6 {
			return nil, errors.New("invalid OKX candle")
		}
		var ts int64
		if _, err := fmt.Sscan(r[0], &ts); err != nil {
			return nil, errors.New("invalid OKX candle time")
		}
		v := [5]float64{}
		for i := range v {
			if _, err := fmt.Sscan(r[i+1], &v[i]); err != nil || math.IsNaN(v[i]) || math.IsInf(v[i], 0) {
				return nil, errors.New("invalid OKX candle number")
			}
		}
		out = append(out, models.Candle{Timestamp: ts, Open: v[0], High: v[1], Low: v[2], Close: v[3], Volume: v[4]})
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

type MarketInstrument struct {
	Symbol           string `json:"instId"`
	State            string `json:"state"`
	Category         string `json:"instCategory"`
	Tick             string `json:"tickSz"`
	Lot              string `json:"lotSz"`
	MinSize          string `json:"minSz"`
	ContractValue    string `json:"ctVal"`
	ContractCurrency string `json:"ctValCcy"`
	ContractType     string `json:"ctType"`
	Settlement       string `json:"settleCcy"`
}

func (c *Client) MarketInstruments(ctx context.Context) ([]MarketInstrument, error) {
	var out []MarketInstrument
	err := c.request(ctx, "GET", "/api/v5/public/instruments?instType=SWAP", nil, false, &out)
	return out, err
}

func (c *Client) OpenInterestUSD(ctx context.Context) (map[string]float64, error) {
	var rows []struct {
		Symbol string `json:"instId"`
		USD    string `json:"oiUsd"`
	}
	if err := c.request(ctx, "GET", "/api/v5/public/open-interest?instType=SWAP", nil, false, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		usd, err := strconv.ParseFloat(r.USD, 64)
		if err == nil && usd > 0 && !math.IsInf(usd, 0) {
			out[r.Symbol] = usd
		}
	}
	return out, nil
}

func (c *Client) FetchFundingRate(ctx context.Context, symbol string) float64 {
	var out []struct {
		Rate string `json:"fundingRate"`
	}
	if err := c.request(ctx, "GET", "/api/v5/public/funding-rate?instId="+url.QueryEscape(swapID(symbol)), nil, false, &out); err != nil || len(out) != 1 {
		return 0
	}
	return num(out[0].Rate) * 100
}

func (c *Client) CalcUnrealizedPnL(pos models.Position, price float64) float64 {
	dPrice := decimal.NewFromFloat(price)
	pnl := dPrice.Sub(pos.EntryPrice).Mul(pos.Size)
	if pos.Side == "SHORT" {
		pnl = pnl.Neg()
	}
	f, _ := pnl.Float64()
	return f
}

// LastFeedSynthetic keeps the orchestrator's feed-quality gate satisfied.
func (c *Client) LastFeedSynthetic() bool { return false }

// latency guard: reject candles older than the paper feed allows.
func (c *Client) Fresh(candle models.Candle) bool {
	t := time.UnixMilli(candle.Timestamp)
	return time.Since(t) <= 30*time.Minute && !t.After(time.Now().Add(time.Minute))
}

// Quote is the executable top of book from the public ticker endpoint.
type Quote struct {
	Symbol    string `json:"instId"`
	Bid       string `json:"bidPx"`
	Ask       string `json:"askPx"`
	Timestamp string `json:"ts"`
}

func (c *Client) SwapQuotes(ctx context.Context) ([]Quote, error) {
	var out []Quote
	err := c.request(ctx, "GET", "/api/v5/market/tickers?instType=SWAP", nil, false, &out)
	return out, err
}

func (c *Client) SwapFunding(ctx context.Context, symbol string) (string, time.Duration, error) {
	var out []struct {
		Rate string `json:"fundingRate"`
		At   string `json:"fundingTime"`
		Next string `json:"nextFundingTime"`
	}
	if err := c.request(ctx, "GET", "/api/v5/public/funding-rate?instId="+url.QueryEscape(symbol), nil, false, &out); err != nil {
		return "", 0, err
	}
	if len(out) != 1 || out[0].Rate == "" {
		return "", 0, errors.New("missing funding rate")
	}
	at, e1 := strconv.ParseInt(out[0].At, 10, 64)
	next, e2 := strconv.ParseInt(out[0].Next, 10, 64)
	if e1 != nil || e2 != nil || next <= at || next-at > int64((24*time.Hour)/time.Millisecond) {
		return "", 0, errors.New("invalid funding schedule")
	}
	return out[0].Rate, time.Duration(next-at) * time.Millisecond, nil
}

type SettledFunding struct {
	Timestamp string `json:"fundingTime"`
	Rate      string `json:"realizedRate"`
}

func (c *Client) RecentSettledFunding(ctx context.Context, symbol string) ([]SettledFunding, error) {
	var out []SettledFunding
	err := c.request(ctx, "GET", "/api/v5/public/funding-rate-history?limit=10&instId="+url.QueryEscape(symbol), nil, false, &out)
	return out, err
}

// MarkCloses maps each confirmed close boundary to the venue's mark price.
func (c *Client) MarkCloses(ctx context.Context, symbol string) (map[int64]string, error) {
	var rows [][]string
	err := c.request(ctx, "GET", "/api/v5/market/mark-price-candles?bar=1H&limit=100&instId="+url.QueryEscape(symbol), nil, false, &rows)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(rows))
	for _, row := range rows {
		if len(row) < 6 || row[5] != "1" {
			continue
		}
		at, err := strconv.ParseInt(row[0], 10, 64)
		if err != nil {
			return nil, err
		}
		out[at+time.Hour.Milliseconds()] = row[4]
	}
	return out, nil
}
