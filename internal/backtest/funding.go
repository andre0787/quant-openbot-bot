package backtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"quant-openbot-bot/internal/models"
)

// FundingPoint is one settled funding payment of a perpetual.
type FundingPoint struct {
	Time int64   `json:"time"`
	Rate float64 `json:"rate"` // realized rate for the 8h period, as a fraction
}

// FundingFile is the on-disk cache for one instrument's funding history.
type FundingFile struct {
	Symbol    string         `json:"symbol"`
	FetchedAt string         `json:"fetched_at"`
	Points    []FundingPoint `json:"points"`
}

// FundingPath returns the cache path used by the CLI.
func FundingPath(dir, symbol string) string {
	return filepath.Join(dir, symbol+".json")
}

// FetchFunding downloads settled funding rates, newest page first, until the
// cutoff. The endpoint is public and needs no key.
func FetchFunding(ctx context.Context, instID string, days int, opts FetchOptions) ([]FundingPoint, error) {
	if instID == "" || days <= 0 {
		return nil, errors.New("invalid funding request")
	}
	if opts.BaseURL == "" {
		opts.BaseURL = "https://www.okx.com"
	}
	if opts.Limit <= 0 || opts.Limit > 100 {
		opts.Limit = 100
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	client := &http.Client{Timeout: 20 * time.Second}
	cutoff := opts.Now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	var (
		out  []FundingPoint
		last int64
	)
	for {
		u := opts.BaseURL + "/api/v5/public/funding-rate-history?instId=" + url.QueryEscape(instID) +
			"&limit=" + strconv.Itoa(opts.Limit)
		if last > 0 {
			// OKX returns the page older than `after`, which is how this
			// endpoint paginates backwards despite the name.
			u += "&after=" + strconv.FormatInt(last, 10)
		}
		rows, err := getFunding(ctx, client, u)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, p := range rows {
			if p.Time == 0 {
				continue
			}
			out = append(out, p)
			if last == 0 || p.Time < last {
				last = p.Time
			}
		}
		if last <= cutoff || len(rows) < opts.Limit {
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
	// Oldest first, de-duplicated and trimmed to the requested window.
	seen := map[int64]bool{}
	clean := make([]FundingPoint, 0, len(out))
	for i := len(out) - 1; i >= 0; i-- {
		if seen[out[i].Time] || out[i].Time < cutoff {
			continue
		}
		seen[out[i].Time] = true
		clean = append(clean, out[i])
	}
	return clean, nil
}

func getFunding(ctx context.Context, client *http.Client, u string) ([]FundingPoint, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
		Data []struct {
			FundingTime string `json:"fundingTime"`
			FundingRate string `json:"fundingRate"`
			Realized    string `json:"realizedRate"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("funding decode: %w", err)
	}
	if payload.Code != "0" {
		return nil, fmt.Errorf("OKX funding code %s: %s", payload.Code, payload.Msg)
	}
	out := make([]FundingPoint, 0, len(payload.Data))
	for _, row := range payload.Data {
		ts, err := strconv.ParseInt(row.FundingTime, 10, 64)
		if err != nil {
			continue
		}
		raw := row.Realized
		if raw == "" {
			raw = row.FundingRate
		}
		rate, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			continue
		}
		out = append(out, FundingPoint{Time: ts, Rate: rate})
	}
	return out, nil
}

// SaveFunding writes the cache file atomically enough for local use.
func SaveFunding(path string, f FundingFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// LoadFunding reads a cache file.
func LoadFunding(path string) (FundingFile, error) {
	var f FundingFile
	data, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, err
	}
	return f, nil
}

// FundingZ maps each bar to the z-score of the last settled funding rate
// against a trailing window of events. A positive value means longs are paying
// more than usual (crowded longs), a negative value the opposite.
func FundingZ(bars []models.Candle, points []FundingPoint, window int) []float64 {
	out := make([]float64, len(bars))
	for i := range out {
		out[i] = math.NaN()
	}
	if len(points) < window+1 || len(bars) == 0 {
		return out
	}
	// Rolling mean and variance over the last `window` events ending at j.
	z := make([]float64, len(points))
	for j := range points {
		z[j] = math.NaN()
		if j < window {
			continue
		}
		var sum, sumSq float64
		for k := j - window; k < j; k++ {
			sum += points[k].Rate
			sumSq += points[k].Rate * points[k].Rate
		}
		mean := sum / float64(window)
		variance := sumSq/float64(window) - mean*mean
		if variance <= 0 {
			z[j] = 0
			continue
		}
		z[j] = (points[j].Rate - mean) / math.Sqrt(variance)
	}
	// Two-pointer walk over bars and funding events.
	j := 0
	for i := range bars {
		for j+1 < len(points) && points[j+1].Time <= bars[i].Timestamp {
			j++
		}
		if points[j].Time <= bars[i].Timestamp && !math.IsNaN(z[j]) {
			out[i] = z[j]
		}
	}
	return out
}
