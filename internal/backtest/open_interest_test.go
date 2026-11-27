package backtest

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestOpenInterestFilter(t *testing.T) {
	snap := &OISnapshotFile{
		Total: 3,
		Instruments: []OISnapshotItem{
			{Symbol: "BTC-USDT-SWAP", OIUSD: 2000000000},
			{Symbol: "ETH-USDT-SWAP", OIUSD: 1000000000},
			{Symbol: "SOL-USDT-SWAP", OIUSD: 200000000},
			{Symbol: "MEME-USDT-SWAP", OIUSD: 5000000},
		},
	}

	symbols := []string{"SOL-USDT", "BTC-USDT", "MEME-USDT", "ETH-USDT"}

	// Test top 2
	filtered := FilterUniverseByOI(symbols, snap, 2, 0)
	if len(filtered) != 2 {
		t.Fatalf("expected 2 symbols, got %d", len(filtered))
	}
	if filtered[0] != "BTC-USDT" || filtered[1] != "ETH-USDT" {
		t.Errorf("unexpected top 2 order: %v", filtered)
	}

	// Test min OI USD
	filteredMin := FilterUniverseByOI(symbols, snap, 0, 100000000)
	if len(filteredMin) != 3 {
		t.Fatalf("expected 3 symbols >= 100M, got %d", len(filteredMin))
	}
}

func TestRollingOIZ(t *testing.T) {
	bars := []models.Candle{
		{Timestamp: 1000, Close: 100},
		{Timestamp: 2000, Close: 101},
		{Timestamp: 3000, Close: 102},
		{Timestamp: 4000, Close: 103},
		{Timestamp: 5000, Close: 104},
	}

	points := []HistoricalOIPoint{
		{Time: 1000, OIUSD: 100},
		{Time: 2000, OIUSD: 100},
		{Time: 3000, OIUSD: 100},
		{Time: 4000, OIUSD: 150},
		{Time: 5000, OIUSD: 200},
	}

	z := RollingOIZ(bars, points, 3)
	if len(z) != len(bars) {
		t.Fatalf("expected length %d, got %d", len(bars), len(z))
	}

	// First 3 should be NaN because window=3
	if !math.IsNaN(z[0]) || !math.IsNaN(z[1]) || !math.IsNaN(z[2]) {
		t.Errorf("expected initial NaN, got %v, %v, %v", z[0], z[1], z[2])
	}

	// Fourth point has OI=150 while prior 3 were 100 -> positive expansion
	// Mean was 100, variance is 0 so z[3] handles 0 variance
	if math.IsNaN(z[3]) {
		t.Errorf("expected non-NaN for point 3")
	}
}

func TestLoadOISnapshot(t *testing.T) {
	tmpDir := t.TempDir()
	p := filepath.Join(tmpDir, "oi.json")
	content := `{"total": 1, "instruments": [{"symbol": "BTC-USDT-SWAP", "oi_usd": 12345}]}`
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	snap, err := LoadOISnapshot(p)
	if err != nil {
		t.Fatalf("failed to load: %v", err)
	}
	if snap.Total != 1 || len(snap.Instruments) != 1 || snap.Instruments[0].OIUSD != 12345 {
		t.Errorf("unexpected content: %+v", snap)
	}
}
