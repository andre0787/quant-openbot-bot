package main

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/models"
)

func writeCache(t *testing.T, dir, symbol string, bars int) {
	t.Helper()
	out := make([]models.Candle, 0, bars)
	price := 100.0
	for i := 0; i < bars; i++ {
		price *= 1 + 0.002*math.Sin(float64(i)/11) + 0.0001
		out = append(out, models.Candle{
			Timestamp: int64(i) * 3600_000,
			Open:      price, High: price * 1.003, Low: price * 0.997, Close: price * 1.0005, Volume: 10,
		})
	}
	if err := backtest.SaveFile(filepath.Join(dir, symbol+"-USDT.json"), backtest.CandleFile{
		Symbol: symbol + "-USDT-SWAP", TF: "1h", Bars: out,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestBacktestCommandWritesReproducibleReport(t *testing.T) {
	dir := t.TempDir()
	writeCache(t, dir, "AAA", 900)
	writeCache(t, dir, "BBB", 900)
	prefix := filepath.Join(t.TempDir(), "report")
	var out bytes.Buffer
	if err := backtestCommand([]string{
		"--dir", dir, "--out", prefix, "--symbols", "AAA,BBB", "--timeframes", "1h,4h",
	}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "backtest report written") {
		t.Fatalf("output = %s", out.String())
	}
	data, err := os.ReadFile(prefix + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var rep backtest.Report
	if err := json.Unmarshal(data, &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Families) != len(backtest.FamilyOrder()) || rep.Bars["AAA"] != 900 {
		t.Fatalf("report = %+v", rep)
	}
	md, err := os.ReadFile(prefix + ".md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Conclusão honesta", "out-of-sample", "buy&hold"} {
		if !strings.Contains(string(md), want) {
			t.Fatalf("markdown missing %q", want)
		}
	}
}

func TestBacktestCommandRejectsBadTimeframe(t *testing.T) {
	if err := backtestCommand([]string{"--out", "x", "--timeframes", "2m", "--dir", t.TempDir()}, &bytes.Buffer{}); err == nil {
		t.Fatal("accepted 2m")
	}
}

func TestSplitSymbolsDedupes(t *testing.T) {
	got := splitSymbols("btc, ETH ,btc,,sol")
	if len(got) != 3 || got[0] != "BTC" || got[1] != "ETH" || got[2] != "SOL" {
		t.Fatalf("got %v", got)
	}
}
