package main

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quant-openbot-bot/internal/monitor"
)

func TestObservedQuotesRequireDatedMetadataAndRejectFuture(t *testing.T) {
	const symbol = "ETH-USDT-SWAP"
	at := time.Date(2026, 10, 20, 11, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	path := filepath.Join(dir, "ETH", "2026-10-20.json.gz")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(source time.Time) {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		z := gzip.NewWriter(f)
		data := map[string]any{"symbol": symbol, "start_ms": at.Truncate(24 * time.Hour).UnixMilli(), "step_ms": 30000,
			"archive_sha256": strings.Repeat("a", 64), "quotes": []map[string]any{
				{"at_ms": at.UnixMilli(), "source_ms": source.UnixMilli(), "bid": "100.01", "ask": "100.02", "bid_contracts": "2", "ask_contracts": "3"},
			}}
		if err := json.NewEncoder(z).Encode(data); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	points := map[time.Time]*monitor.Snapshot{at: {Quotes: map[string]monitor.Quote{}}, at.Truncate(24 * time.Hour): {}}
	source := observedQuotes{dir: dir}
	write(at.Add(-time.Millisecond))
	var quality coverage
	if err := source.load(symbol, "ETH", points, &quality); err != nil {
		t.Fatal(err)
	}
	if quality.ProtectionSamples != 1 || quality.SpecAndQuoteSamples != 0 || len(points[at].Quotes) != 0 {
		t.Fatalf("unknown metadata unlocked the quotes: %+v", quality)
	}
	source.specs = datedSpecs{symbol: {{Symbol: symbol, From: at.Add(-time.Hour), Until: at.Add(time.Hour), BasePerContract: d(0.1)}}}
	quality = coverage{}
	if err := source.load(symbol, "ETH", points, &quality); err != nil {
		t.Fatal(err)
	}
	q := points[at].Quotes[symbol]
	if quality.SpecAndQuoteSamples != 1 || q.AskSize == nil || !q.AskSize.Equal(d(0.3)) || !q.Ask.Equal(d(100.02)) {
		t.Fatalf("incorrect executable BBO: %+v", q)
	}
	write(at.Add(time.Millisecond))
	if err := source.load(symbol, "ETH", points, &coverage{}); err == nil {
		t.Fatal("future book quote accepted")
	}
}
