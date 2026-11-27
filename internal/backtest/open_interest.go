package backtest

import (
	"encoding/json"
	"math"
	"os"
	"sort"
	"strings"

	"quant-openbot-bot/internal/models"
)

// OISnapshotItem represents a single instrument's open interest snapshot.
type OISnapshotItem struct {
	Symbol string  `json:"symbol"`
	OI     float64 `json:"oi"`
	OICcy  float64 `json:"oi_ccy"`
	OIUSD  float64 `json:"oi_usd"`
	TS     int64   `json:"ts"`
}

// OISnapshotFile represents the saved open interest database.
type OISnapshotFile struct {
	FetchedAt   string           `json:"fetched_at"`
	Total       int              `json:"total"`
	Instruments []OISnapshotItem `json:"instruments"`
}

// LoadOISnapshot reads and decodes an open interest snapshot file.
func LoadOISnapshot(path string) (*OISnapshotFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f OISnapshotFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

// FilterUniverseByOI filters a list of symbols based on open interest snapshot criteria.
// If topK > 0, only symbols ranked within topK by OI USD are returned.
// If minOIUSD > 0, symbols below this threshold are omitted.
func FilterUniverseByOI(symbols []string, snap *OISnapshotFile, topK int, minOIUSD float64) []string {
	if snap == nil || len(snap.Instruments) == 0 {
		return symbols
	}

	// Map normalized symbol to OI USD.
	oiMap := make(map[string]float64, len(snap.Instruments))
	for _, it := range snap.Instruments {
		cleanSym := cleanSymbol(it.Symbol)
		oiMap[cleanSym] = it.OIUSD
	}

	type symOI struct {
		symbol string
		oiUsd  float64
	}
	var matched []symOI
	for _, s := range symbols {
		clean := cleanSymbol(s)
		val := oiMap[clean]
		if minOIUSD > 0 && val < minOIUSD {
			continue
		}
		matched = append(matched, symOI{symbol: s, oiUsd: val})
	}

	// Sort descending by OI USD.
	sort.Slice(matched, func(i, j int) bool {
		return matched[i].oiUsd > matched[j].oiUsd
	})

	if topK > 0 && len(matched) > topK {
		matched = matched[:topK]
	}

	out := make([]string, len(matched))
	for i, m := range matched {
		out[i] = m.symbol
	}
	return out
}

func cleanSymbol(s string) string {
	s = strings.TrimSuffix(s, "-SWAP")
	s = strings.TrimSuffix(s, ".json")
	return s
}

// HistoricalOIPoint represents one timestamped measurement of open interest.
type HistoricalOIPoint struct {
	Time  int64   `json:"time"`
	OIUSD float64 `json:"oi_usd"`
}

// RollingOIZ computes the z-score of open interest over a trailing window of events.
// A positive z-score means open interest is significantly expanding above its recent average.
func RollingOIZ(bars []models.Candle, points []HistoricalOIPoint, window int) []float64 {
	out := make([]float64, len(bars))
	for i := range out {
		out[i] = math.NaN()
	}
	if len(points) < window+1 || len(bars) == 0 || window <= 1 {
		return out
	}

	z := make([]float64, len(points))
	for j := range points {
		z[j] = math.NaN()
		if j < window {
			continue
		}
		var sum, sumSq float64
		for k := j - window; k < j; k++ {
			sum += points[k].OIUSD
			sumSq += points[k].OIUSD * points[k].OIUSD
		}
		mean := sum / float64(window)
		variance := sumSq/float64(window) - mean*mean
		if variance <= 0 {
			z[j] = 0
			continue
		}
		z[j] = (points[j].OIUSD - mean) / math.Sqrt(variance)
	}

	// Align to bars by matching the latest point before or at each bar's timestamp.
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
