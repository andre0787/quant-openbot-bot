package monitor

import (
	"context"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/venues/okx"
)

func TestEvaluateAlphaSnapshotRotationAndPairs(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 5, 0, 0, time.UTC)
	bars1H := make(map[string][]models.Candle, len(backtest.Crypto11Symbols))
	base := now.Truncate(time.Hour).Add(-250 * time.Hour)

	for sIdx, sym := range backtest.Crypto11Symbols {
		bars := make([]models.Candle, 250)
		for i := range bars {
			ts := base.Add(time.Duration(i) * time.Hour).UnixMilli()
			// Trending market with shared market-factor oscillation so return variance and correlation > 0.55.
			factor := 0.002*float64(i)*(1.0+0.15*float64(sIdx%4)) + 0.006*math.Sin(float64(i)*0.7) + 0.0008*math.Cos(float64(i+sIdx)*1.1)
			px := 100.0 * math.Exp(factor)
			if sym == "ETH-USDT-SWAP" && i == 249 {
				px *= 1.005 // +0.5% divergence -> z-score in [1.8, 3.0) entry band
			}
			bars[i] = models.Candle{
				Timestamp: ts,
				Open:      px * 0.998,
				High:      px * 1.005,
				Low:       px * 0.995,
				Close:     px,
				Volume:    1000,
			}
		}
		bars1H[sym] = bars
	}
	btc4H := backtest.ResampleHourlyTo4H(bars1H["BTC-USDT-SWAP"])
	snap := &Snapshot{CheckedAt: now}
	EvaluateAlphaSnapshot(snap, bars1H, btc4H, now)

	if !snap.BTCBull || snap.BTC4HADX < 20 {
		t.Fatalf("expected BTC bull regime with ADX >= 20, got bull=%v adx=%.2f", snap.BTCBull, snap.BTC4HADX)
	}
	if len(snap.RotationSignals) == 0 {
		t.Fatalf("expected RotationSignals in bullish trending market")
	}
	if len(snap.PairSignals) == 0 {
		t.Fatalf("expected PairSignals evaluated for Core8 pairs")
	}
	foundEthBtc := false
	for _, ps := range snap.PairSignals {
		if ps.PairID == "ETH-USDT-SWAP/BTC-USDT-SWAP" && ps.Dir == -1 {
			foundEthBtc = true
		}
	}
	if !foundEthBtc {
		t.Fatalf("expected ETH/BTC SHORT_A_LONG_B signal on +6%% divergence, got %+v", snap.PairSignals)
	}
}

type fakeExecMarket struct {
	quotes map[string]okx.Quote
}

func (f fakeExecMarket) MarketInstruments(context.Context) ([]okx.MarketInstrument, error) {
	return nil, nil
}
func (f fakeExecMarket) OpenInterestUSD(context.Context) (map[string]float64, error) {
	return nil, nil
}
func (f fakeExecMarket) ClosedCandles(context.Context, string, string, int) ([]models.Candle, error) {
	return nil, nil
}
func (f fakeExecMarket) SwapQuotes(context.Context) ([]okx.Quote, error) {
	out := make([]okx.Quote, 0, len(f.quotes))
	for _, q := range f.quotes {
		out = append(out, q)
	}
	return out, nil
}
func (f fakeExecMarket) SwapFunding(context.Context, string) (string, time.Duration, error) {
	return "0.0001", 8 * time.Hour, nil
}

type stubClock struct{ t time.Time }

func (s stubClock) Now() time.Time { return s.t }

func TestAttachExecutionPopulatesFundingForAlphaPairsWithoutDirectionalSignals(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	scanner := NewWithClock(fakeExecMarket{
		quotes: map[string]okx.Quote{
			"HYPE-USDT-SWAP": {Symbol: "HYPE-USDT-SWAP", Bid: "30.0", Ask: "30.05", Timestamp: ts},
			"SOL-USDT-SWAP":  {Symbol: "SOL-USDT-SWAP", Bid: "150.0", Ask: "150.1", Timestamp: ts},
			"INJ-USDT-SWAP":  {Symbol: "INJ-USDT-SWAP", Bid: "10.0", Ask: "10.02", Timestamp: ts},
		},
	}, stubClock{t: now})

	snap := &Snapshot{
		CheckedAt: now,
		Assets: []Asset{
			{Symbol: "HYPE-USDT-SWAP", Readings: []Reading{{Timeframe: "1H", Status: "Avaliado"}}},
			{Symbol: "SOL-USDT-SWAP", Readings: []Reading{{Timeframe: "1H", Status: "Avaliado"}}},
			{Symbol: "INJ-USDT-SWAP", Readings: []Reading{{Timeframe: "1H", Status: "Avaliado"}}},
		},
		RotationSignals: []RotationSignal{{Symbol: "INJ-USDT-SWAP", Side: "SHORT"}},
		PairSignals:     []PairSignal{{PairID: "HYPE-USDT-SWAP/SOL-USDT-SWAP", SymbolA: "HYPE-USDT-SWAP", SymbolB: "SOL-USDT-SWAP", Dir: 1, ZScore: -2.1}},
	}
	catalog := map[string]okx.MarketInstrument{
		"HYPE-USDT-SWAP": {Symbol: "HYPE-USDT-SWAP", ContractCurrency: "HYPE", ContractType: "linear", Settlement: "USDT", State: "live", Tick: "0.01", Lot: "1", MinSize: "1", ContractValue: "0.1"},
		"SOL-USDT-SWAP":  {Symbol: "SOL-USDT-SWAP", ContractCurrency: "SOL", ContractType: "linear", Settlement: "USDT", State: "live", Tick: "0.01", Lot: "1", MinSize: "1", ContractValue: "1"},
		"INJ-USDT-SWAP":  {Symbol: "INJ-USDT-SWAP", ContractCurrency: "INJ", ContractType: "linear", Settlement: "USDT", State: "live", Tick: "0.001", Lot: "1", MinSize: "1", ContractValue: "1"},
	}
	scanner.attachExecution(context.Background(), snap, catalog)

	for _, asset := range snap.Assets {
		if asset.Spec.Funding == nil || !asset.Spec.Funding.Equal(decimal.RequireFromString("0.0001")) {
			t.Fatalf("expected Funding populated on %s even without directional signals, got %+v", asset.Symbol, asset.Spec)
		}
		q, ok := snap.Quotes[asset.Symbol]
		if !ok || !asset.Spec.Valid(q, now) {
			t.Fatalf("expected Spec.Valid true for %s, ok=%v quote=%+v spec=%+v", asset.Symbol, ok, q, asset.Spec)
		}
	}
}
