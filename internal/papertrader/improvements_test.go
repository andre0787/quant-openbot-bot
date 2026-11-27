package papertrader

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/monitor"
)

func TestBTCMacroGateBlocksBearishTrendAligned(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	// BTC is in a BEAR trend where TrendAligned=true (EMA9 < EMA21 < EMA200),
	// CloseAboveEMA200=false, BullishTrend=false. Altcoin LONG must be blocked.
	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP", Class: "Cripto", OIUSD: 5000000,
				Readings: []monitor.Reading{{
					Timeframe: "4H", Status: "Avaliado",
					Regime: "BEAR_TREND", EMA200: 60000, CloseAboveEMA200: false,
					BullishTrend: false, TrendAligned: true,
				}},
			},
			{
				Symbol: "SOL-USDT-SWAP", Class: "Cripto", OIUSD: 2000000,
				Readings: []monitor.Reading{{
					Timeframe: "1H", Status: "Avaliado", Regime: "BULL_TREND",
					ATRFraction: 0.015, ClosePrice: 150,
					Signals: []monitor.Signal{{
						Strategy: "SOL Especialista Breakout", Side: "LONG",
						ReferencePrice: 150, ReferenceStop: 145,
					}},
				}},
			},
		},
		Quotes: map[string]monitor.Quote{
			"BTC-USDT-SWAP": {Bid: dec(55000), Ask: dec(55000), At: now},
			"SOL-USDT-SWAP": {Bid: dec(150), Ask: dec(150), At: now},
		},
	}
	zero := decimal.Zero
	for i := range snap.Assets {
		snap.Assets[i].Spec = monitor.InstrumentSpec{Tick: dec(0.01), Lot: dec(0.01), MinSize: dec(0.01), Funding: &zero}
		snap.Assets[i].Readings[0].ClosedAt = now
	}

	_, err := SyncFiltered(context.Background(), snap, p, now, nil, nil)
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if _, opened := p.Positions["SOL-USDT-SWAP"]; opened {
		t.Fatalf("SOL LONG must be blocked when BTC 4H is in BEAR_TREND even if TrendAligned is true")
	}

	// Flip BTC 4H to genuine BULL_TREND above EMA200 -> SOL LONG should now open.
	snap.Assets[0].Readings[0].Regime = "BULL_TREND"
	snap.Assets[0].Readings[0].CloseAboveEMA200 = true
	snap.Assets[0].Readings[0].BullishTrend = true
	_, err = SyncFiltered(context.Background(), snap, p, now.Add(time.Minute), nil, nil)
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if _, opened := p.Positions["SOL-USDT-SWAP"]; !opened {
		t.Fatalf("SOL LONG should open once BTC 4H confirms BULL_TREND above EMA200")
	}
}

func TestNEARHysteresisRequiresBothTimeAndMove(t *testing.T) {
	now := time.Now().UTC()

	// Case 1: 2 hours elapsed (>= 1h) but move is only 0.2% (< 0.5%) -> MUST suppress flip.
	p := NewPortfolio()
	p.Positions["NEAR-USDT-SWAP"] = &Position{
		ID: "POS-NEAR-1", Symbol: "NEAR-USDT-SWAP", Strategy: "Donchian 40/20", Timeframe: "1H",
		Side: "SHORT", EntryTime: now.Add(-2 * time.Hour), EntryPrice: 3.00, StopLoss: 3.20,
		Margin: 10, Leverage: 2, Size: 6.66, CurrentPrice: 2.994,
	}
	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{{
			Symbol: "NEAR-USDT-SWAP", Class: "Cripto",
			Readings: []monitor.Reading{{
				Status: "Avaliado", Timeframe: "1H", ClosePrice: 2.994, ClosedAt: now,
				Signals: []monitor.Signal{{Strategy: "Donchian 40/20", Side: "LONG", ReferencePrice: 2.994}},
			}},
		}},
		Quotes: map[string]monitor.Quote{
			"NEAR-USDT-SWAP": {Bid: dec(2.994), Ask: dec(2.994), At: now},
		},
	}
	if _, err := SyncFiltered(context.Background(), snap, p, now, []string{"NEAR-USDT-SWAP"}, nil); err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if pos := p.Positions["NEAR-USDT-SWAP"]; pos == nil || pos.Side != "SHORT" {
		t.Fatalf("expected NEAR SHORT to be held when move < 0.5%% even after 2h")
	}

	// Case 2: 20 minutes elapsed (< 1h) with 1.0% move -> MUST suppress flip.
	p.Positions["NEAR-USDT-SWAP"].EntryTime = now.Add(-20 * time.Minute)
	snap.Quotes["NEAR-USDT-SWAP"] = monitor.Quote{Bid: dec(2.97), Ask: dec(2.97), At: now}
	if _, err := SyncFiltered(context.Background(), snap, p, now, []string{"NEAR-USDT-SWAP"}, nil); err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if pos := p.Positions["NEAR-USDT-SWAP"]; pos == nil || pos.Side != "SHORT" {
		t.Fatalf("expected NEAR SHORT to be held when holding < 1h even with 1%% move")
	}

	// Case 3: Both >= 1h AND >= 0.5% move -> reversal allowed.
	p.Positions["NEAR-USDT-SWAP"].EntryTime = now.Add(-90 * time.Minute)
	if _, err := SyncFiltered(context.Background(), snap, p, now, []string{"NEAR-USDT-SWAP"}, nil); err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if _, stillOpen := p.Positions["NEAR-USDT-SWAP"]; stillOpen {
		t.Fatalf("expected NEAR SHORT to close on reversal once both >= 1h and >= 0.5%% move are satisfied")
	}
}

func TestLINKShortAllowedOnlyWhen4HBearish(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	// LINK 4H above EMA200 -> SHORT blocked.
	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{{
			Symbol: "LINK-USDT-SWAP", Class: "Cripto", OIUSD: 1000000,
			Readings: []monitor.Reading{
				{
					Timeframe: "4H", Status: "Avaliado", Regime: "BEAR_TREND",
					EMA200: 10.0, CloseAboveEMA200: true, RSI14: 40.0, ATRFraction: 0.02,
				},
				{
					Timeframe: "1H", Status: "Avaliado", Regime: "BEAR_TREND",
					ATRFraction: 0.02, ClosePrice: 10.5,
					Signals: []monitor.Signal{{
						Strategy: "EMA Trend 9/100", Side: "SHORT",
						ReferencePrice: 10.5, ReferenceStop: 11.0,
					}},
				},
			},
		}},
	}
	if _, err := syncFilteredFixture(context.Background(), snap, p, now, []string{"LINK-USDT-SWAP"}, nil); err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if _, opened := p.Positions["LINK-USDT-SWAP"]; opened {
		t.Fatalf("LINK SHORT should be blocked when 4H CloseAboveEMA200 is true")
	}

	// LINK 4H below EMA200 and RSI14 <= 45 -> SHORT allowed.
	snap.Assets[0].Readings[0].CloseAboveEMA200 = false
	snap.Assets[0].Readings[0].RSI14 = 38.0
	if _, err := syncFilteredFixture(context.Background(), snap, p, now.Add(time.Minute), []string{"LINK-USDT-SWAP"}, nil); err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if pos := p.Positions["LINK-USDT-SWAP"]; pos == nil || pos.Side != "SHORT" {
		t.Fatalf("LINK SHORT should be allowed when 4H confirms bearish below EMA200 and RSI <= 45")
	}
}

func TestClusterATrailingUses15ATR(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()
	p.Positions["ARB-USDT-SWAP"] = &Position{
		ID: "POS-ARB-1", Symbol: "ARB-USDT-SWAP", Strategy: "Donchian 40/20", Timeframe: "1H",
		Side: "LONG", EntryTime: now.Add(-2 * time.Hour), EntryPrice: 1.00,
		InitialStopLoss: 0.90, StopLoss: 1.001, Target1Price: 1.20, TakeProfit: 1.30,
		ScaleOutDone: true, BreakevenTriggered: true, PeakPrice: 1.25,
		ATRAtEntry: 0.04, // 1.5 * ATR = 0.06 -> trail = 1.25 - 0.06 = 1.19
		Margin: 5, Leverage: 2, Size: 10, TickSize: 0.0001, LotSize: 0.01, MinSize: 0.01,
	}
	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{{
			Symbol: "ARB-USDT-SWAP",
			Readings: []monitor.Reading{{Timeframe: "1H", Status: "Avaliado", ClosePrice: 1.25}},
		}},
		Quotes: map[string]monitor.Quote{
			"ARB-USDT-SWAP": {Bid: dec(1.25), Ask: dec(1.25), At: now},
		},
	}
	if _, err := SyncFiltered(context.Background(), snap, p, now, []string{"ARB-USDT-SWAP"}, nil); err != nil {
		t.Fatalf("sync error: %v", err)
	}
	pos := p.Positions["ARB-USDT-SWAP"]
	if math.Abs(pos.StopLoss-1.19) > 0.001 {
		t.Fatalf("expected Cluster A trailing stop at 1.19 (Peak - 1.5*ATR), got %f", pos.StopLoss)
	}
}

func TestRegimeMR1HOpensInRangeAndLegacyDisabledByDefault(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{{
			Symbol: "HYPE-USDT-SWAP", Class: "Cripto", OIUSD: 1000000,
			Readings: []monitor.Reading{{
				Timeframe: "1H", Status: "Avaliado", Regime: "RANGE_GRID",
				ATRFraction: 0.015, ClosePrice: 50.0,
				Signals: []monitor.Signal{
					{Strategy: "True Squeeze Fire (Ignição Precoce)", Side: "LONG", ReferencePrice: 50, ReferenceStop: 47},
					{Strategy: "Liquidity Sweep (OpenMarket)", Side: "LONG", ReferencePrice: 50, ReferenceStop: 48},
					{Strategy: backtest.RegimeMRStrategyName, Side: "LONG", ReferencePrice: 50, ReferenceStop: 48},
				},
			}},
		}},
		Quotes: map[string]monitor.Quote{
			"HYPE-USDT-SWAP": {Bid: dec(50), Ask: dec(50), At: now},
		},
	}
	zero := decimal.Zero
	snap.Assets[0].Spec = monitor.InstrumentSpec{Tick: dec(0.01), Lot: dec(0.01), MinSize: dec(0.01), Funding: &zero}
	snap.Assets[0].Readings[0].ClosedAt = now

	_, err := SyncFiltered(context.Background(), snap, p, now, nil, nil)
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}
	pos := p.Positions["HYPE-USDT-SWAP"]
	if pos == nil {
		t.Fatalf("expected RegimeMR-1H position to open in RANGE_GRID")
	}
	if pos.Strategy != backtest.RegimeMRStrategyName {
		t.Fatalf("expected RegimeMR-1H to be selected and legacy Squeeze/Sweep blocked, got %s", pos.Strategy)
	}
	if pos.MaxHoldingHours != 16 || pos.Target1Price != 0 {
		t.Fatalf("unexpected RegimeMR params: maxHold=%d, T1=%f", pos.MaxHoldingHours, pos.Target1Price)
	}
	expectedTP := pos.EntryPrice + 1.6*math.Abs(pos.EntryPrice-pos.StopLoss)
	if math.Abs(pos.TakeProfit-expectedTP) > 0.001 {
		t.Fatalf("expected RegimeMR TP @ +1.6R (%f), got %f", expectedTP, pos.TakeProfit)
	}
}

func TestDeltaNeutralTriBasketAccruesYieldAndReconciles(t *testing.T) {
	p := NewPortfolio()
	t0 := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	p.CashBalance = 1000.0 - 355.94
	p.DeltaNeutral = &DeltaNeutralPosition{
		ID:               "DN-BASKET-TRI-SOL-ETH-BTC",
		Symbol:           "CESTA TRIPLA (SOL 50% / ETH 30% / BTC 20%)",
		AllocatedCapital: 355.94,
		SpotLegUSD:       177.97,
		PerpLegUSD:       177.97,
		EstimatedAPR:     13.25,
		Status:           "ACTIVE",
		CreatedAt:        t0,
		UpdatedAt:        t0,
		Legs: []DeltaNeutralLeg{
			{Symbol: "SOL", WeightPct: 50, AllocatedCapital: 177.97, SpotLegUSD: 88.985, PerpLegUSD: 88.985},
			{Symbol: "ETH", WeightPct: 30, AllocatedCapital: 106.78, SpotLegUSD: 53.39, PerpLegUSD: 53.39},
			{Symbol: "BTC", WeightPct: 20, AllocatedCapital: 71.19, SpotLegUSD: 35.595, PerpLegUSD: 35.595},
		},
	}

	tSettle := t0.Add(8 * time.Hour)
	snap := monitor.Snapshot{
		CheckedAt: tSettle,
		Funding: map[string][]monitor.FundingSettlement{
			"SOL-USDT-SWAP": {{At: tSettle, Rate: dec(0.0002), Price: dec(100)}},
			"ETH-USDT-SWAP": {{At: tSettle, Rate: dec(0.0001), Price: dec(3000)}},
			"BTC-USDT-SWAP": {{At: tSettle, Rate: dec(0.0001), Price: dec(60000)}},
		},
	}
	if _, err := SyncFiltered(context.Background(), snap, p, tSettle, nil, nil); err != nil {
		t.Fatalf("sync error: %v", err)
	}
	// Run a second sync with the same settlements -> must be idempotent!
	if _, err := SyncFiltered(context.Background(), snap, p, tSettle.Add(5*time.Minute), nil, nil); err != nil {
		t.Fatalf("second sync error: %v", err)
	}

	expectedYield := 88.985*0.0002 + 53.39*0.0001 + 35.595*0.0001
	if math.Abs(p.DeltaNeutral.AccumulatedYield-expectedYield) > 1e-6 {
		t.Fatalf("expected DeltaNeutral yield %f, got %f", expectedYield, p.DeltaNeutral.AccumulatedYield)
	}
	rec := p.Reconcile()
	if !rec.CashDifference.IsZero() || p.RequiresReconciliation {
		t.Fatalf("expected zero reconciliation drift after delta-neutral funding, got diff=%s req=%v", rec.CashDifference, p.RequiresReconciliation)
	}
}
