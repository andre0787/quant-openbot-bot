package backtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"quant-openbot-bot/internal/models"
)

// CandleFile is the on-disk cache for one instrument and timeframe.
type CandleFile struct {
	Symbol    string          `json:"symbol"`
	TF        string          `json:"tf"`
	FetchedAt string          `json:"fetched_at"`
	Bars      []models.Candle `json:"bars"`
}

// FetchOptions tune the public OKX history endpoint. The endpoint needs no key.
type FetchOptions struct {
	BaseURL string
	Limit   int
	Delay   time.Duration
	Now     func() time.Time
	Bar     string // OKX bar size, e.g. 1H, 15m, 5m (default 1H)
}

// FetchOKX downloads history backwards from now, newest page first, and returns
// candles oldest first. Rows the exchange has not confirmed yet are dropped.
func FetchOKX(ctx context.Context, instID string, days int, opts FetchOptions) ([]models.Candle, error) {
	if instID == "" || days <= 0 {
		return nil, errors.New("invalid fetch request")
	}
	if opts.BaseURL == "" {
		opts.BaseURL = "https://www.okx.com"
	}
	if opts.Limit <= 0 || opts.Limit > 100 {
		opts.Limit = 100
	}
	if opts.Bar == "" {
		opts.Bar = "1H"
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	client := &http.Client{Timeout: 20 * time.Second}
	cutoff := opts.Now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	var (
		out  []models.Candle
		last int64
	)
	for {
		u := opts.BaseURL + "/api/v5/market/history-candles?instId=" + url.QueryEscape(instID) +
			"&bar=" + opts.Bar + "&limit=" + strconv.Itoa(opts.Limit)
		if last > 0 {
			u += "&after=" + strconv.FormatInt(last, 10)
		}
		rows, err := getCandles(ctx, client, u)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, b := range rows {
			if b.Timestamp == 0 {
				continue
			}
			out = append(out, b)
			if b.Timestamp < last || last == 0 {
				last = b.Timestamp
			}
		}
		if last <= cutoff {
			break
		}
		if opts.Delay > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(opts.Delay):
			}
		}
	}
	out = SortBars(out)
	// Trim to the requested window so every symbol shares the same span.
	start := 0
	for start < len(out) && out[start].Timestamp < cutoff {
		start++
	}
	return out[start:], nil
}

func getCandles(ctx context.Context, client *http.Client, u string) ([]models.Candle, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OKX candles: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("OKX candles HTTP %d", resp.StatusCode)
	}
	var env struct {
		Code string     `json:"code"`
		Data [][]string `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&env); err != nil {
		return nil, errors.New("OKX candles invalid response")
	}
	if env.Code != "0" {
		return nil, fmt.Errorf("OKX candles code %s", env.Code)
	}
	out := make([]models.Candle, 0, len(env.Data))
	for _, r := range env.Data {
		if len(r) < 9 || r[8] != "1" {
			continue
		}
		ts, err := strconv.ParseInt(r[0], 10, 64)
		if err != nil {
			continue
		}
		nums := make([]float64, 5)
		ok := true
		for i := 0; i < 5; i++ {
			v, err := strconv.ParseFloat(r[i+1], 64)
			if err != nil || v < 0 {
				ok = false
				break
			}
			nums[i] = v
		}
		if !ok || nums[1] < nums[2] {
			continue
		}
		out = append(out, models.Candle{Timestamp: ts, Open: nums[0], High: nums[1], Low: nums[2], Close: nums[3], Volume: nums[4]})
	}
	return out, nil
}

// Resample groups consecutive candles into buckets of factor bars, aligned to
// the Unix epoch. It refuses a series that does not start on a bucket edge,
// except for the first partial bucket, which is dropped.
func Resample(bars []models.Candle, factor int) []models.Candle {
	if factor <= 1 || len(bars) == 0 {
		return append([]models.Candle(nil), bars...)
	}
	step := int64(3600_000) * int64(factor)
	out := make([]models.Candle, 0, len(bars)/factor+1)
	var cur *models.Candle
	var bucket int64
	count := 0
	flush := func() {
		if cur != nil {
			if count == factor {
				out = append(out, *cur)
			}
			cur = nil
			count = 0
		}
	}
	for _, b := range bars {
		bk := b.Timestamp - b.Timestamp%step
		if cur == nil || bk != bucket {
			flush()
			cur = &models.Candle{Timestamp: bk, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume}
			bucket = bk
			count = 1
			continue
		}
		count++
		cur.High = maxf(cur.High, b.High)
		cur.Low = minf(cur.Low, b.Low)
		cur.Close = b.Close
		cur.Volume += b.Volume
	}
	flush()
	return out
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// Gaps counts missing bars for a fixed step, ignoring the boundaries.
func Gaps(bars []models.Candle, stepMs int64) int {
	if len(bars) < 2 || stepMs <= 0 {
		return 0
	}
	missing := 0
	for i := 1; i < len(bars); i++ {
		d := bars[i].Timestamp - bars[i-1].Timestamp
		if d > stepMs {
			missing += int(d/stepMs) - 1
		}
	}
	return missing
}

// SaveFile writes a cache file atomically.
func SaveFile(path string, cf CandleFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	data, err := json.Marshal(cf)
	if err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadFile reads a cache file and normalizes bar order.
func LoadFile(path string) (CandleFile, error) {
	var cf CandleFile
	data, err := os.ReadFile(path)
	if err != nil {
		return cf, err
	}
	if err := json.Unmarshal(data, &cf); err != nil {
		return cf, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	cf.Bars = SortBars(cf.Bars)
	if len(cf.Bars) < 2 {
		return cf, fmt.Errorf("%s: not enough candles", filepath.Base(path))
	}
	return cf, nil
}

// Instrument converts BTC to BTC-USDT-SWAP.
func Instrument(symbol string) string {
	s := strings.ToUpper(strings.TrimSpace(symbol))
	if strings.Contains(s, "-") {
		return s
	}
	return s + "-USDT-SWAP"
}
