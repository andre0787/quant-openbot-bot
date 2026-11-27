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

func TestSyncAlpha3BookLifecycleAndReconciliation(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 5, 0, 0, time.UTC)
	p := NewAlpha3BookPortfolioAt(now)
	zero := decimal.Zero

	snap := monitor.Snapshot{
		CheckedAt: now,
		Quotes: map[string]monitor.Quote{
			"SOL-USDT-SWAP":  {Bid: dec(150.0), Ask: dec(150.02), At: now},
			"ETH-USDT-SWAP":  {Bid: dec(3000.0), Ask: dec(3000.5), At: now},
			"BTC-USDT-SWAP":  {Bid: dec(60000.0), Ask: dec(60001.0), At: now},
			"HYPE-USDT-SWAP": {Bid: dec(40.0), Ask: dec(40.01), At: now},
		},
		Assets: []monitor.Asset{
			{
				Symbol: "HYPE-USDT-SWAP", Class: "Cripto", Status: "Avaliado",
				Spec: monitor.InstrumentSpec{Tick: dec(0.01), Lot: dec(0.01), MinSize: dec(0.01), Funding: &zero},
				Readings: []monitor.Reading{{
					Timeframe: "1H", Status: "Avaliado", Regime: "RANGE_GRID", ATRFraction: 0.015,
					ClosedAt: now.Truncate(time.Hour),
					Signals: []monitor.Signal{{
						Strategy: backtest.RegimeMRStrategyName, Side: "LONG",
						ReferencePrice: 40.0, ReferenceStop: 38.5,
					}},
				}},
			},
			{
				Symbol: "SOL-USDT-SWAP", Class: "Cripto", Status: "Avaliado",
				Spec: monitor.InstrumentSpec{Tick: dec(0.01), Lot: dec(0.01), MinSize: dec(0.01), Funding: &zero},
				Readings: []monitor.Reading{{Timeframe: "1H", Status: "Avaliado", ATRFraction: 0.02, ClosedAt: now.Truncate(time.Hour)}},
			},
			{
				Symbol: "ETH-USDT-SWAP", Class: "Cripto", Status: "Avaliado",
				Spec: monitor.InstrumentSpec{Tick: dec(0.01), Lot: dec(0.001), MinSize: dec(0.001), Funding: &zero},
				Readings: []monitor.Reading{{Timeframe: "1H", Status: "Avaliado", ATRFraction: 0.015, ClosedAt: now.Truncate(time.Hour)}},
			},
			{
				Symbol: "BTC-USDT-SWAP", Class: "Cripto", Status: "Avaliado",
				Spec: monitor.InstrumentSpec{Tick: dec(0.1), Lot: dec(0.0001), MinSize: dec(0.0001), Funding: &zero},
				Readings: []monitor.Reading{{Timeframe: "1H", Status: "Avaliado", ATRFraction: 0.01, ClosedAt: now.Truncate(time.Hour)}},
			},
		},
		RotationSignals: []monitor.RotationSignal{
			{Symbol: "SOL-USDT-SWAP", Side: "LONG", AnnVol: 0.50, ReferencePrice: 150.0, ClosedAt: now.Truncate(time.Hour)},
		},
		PairSignals: []monitor.PairSignal{
			{
				PairID: "ETH-USDT-SWAP/BTC-USDT-SWAP", SymbolA: "ETH-USDT-SWAP", SymbolB: "BTC-USDT-SWAP",
				Side: "SHORT_A_LONG_B", Dir: -1, Beta: 1.1, Corr: 0.85, ZScore: 2.1,
				PriceA: 3000.0, PriceB: 60000.0, ClosedAt: now.Truncate(time.Hour),
			},
		},
	}

	notifs, err := SyncAlpha3Book(context.Background(), snap, p, now)
	if err != nil {
		t.Fatalf("SyncAlpha3Book open failed: %v", err)
	}
	if len(notifs) != 3 {
		t.Fatalf("expected 3 opens (MR + Rotation + Pair), got %d", len(notifs))
	}
	if queued := p.QueueNotifications(notifs); len(queued) != 3 {
		t.Fatalf("expected QueueNotifications to retain all 3 opens (including StatArb Pair), got %d", len(queued))
	}
	if p.Positions["MR:HYPE-USDT-SWAP"] == nil || p.Positions["ROT:SOL-USDT-SWAP"] == nil || p.PairPositions["ETH-USDT-SWAP/BTC-USDT-SWAP"] == nil {
		t.Fatalf("expected all 3 sub-books active: pos=%v pairs=%v", p.Positions, p.PairPositions)
	}
	if rec := p.Reconcile(); !rec.CashDifference.IsZero() || !rec.MarginDifference.IsZero() || p.RequiresReconciliation {
		t.Fatalf("expected exact reconciliation after multi-book open, got diff=%s marginDiff=%s", rec.CashDifference, rec.MarginDifference)
	}
	if p.AllocatedMargin > p.CurrentEquity*0.35+1e-6 {
		t.Fatalf("margin cap violated: alloc=%.2f equity=%.2f", p.AllocatedMargin, p.CurrentEquity)
	}

	// Simulate pair mean reversion (Z -> 0.1) and RegimeMR TP hit (40 -> 42.5)
	tExit := now.Add(time.Hour)
	snap.CheckedAt = tExit
	snap.Quotes["HYPE-USDT-SWAP"] = monitor.Quote{Bid: dec(42.5), Ask: dec(42.51), At: tExit}
	snap.Quotes["ETH-USDT-SWAP"] = monitor.Quote{Bid: dec(2920.0), Ask: dec(2920.5), At: tExit}
	snap.Quotes["BTC-USDT-SWAP"] = monitor.Quote{Bid: dec(60200.0), Ask: dec(60201.0), At: tExit}
	snap.Quotes["SOL-USDT-SWAP"] = monitor.Quote{Bid: dec(150.0), Ask: dec(150.02), At: tExit}
	snap.PairSignals[0].Dir = 0
	snap.PairSignals[0].ZScore = 0.10

	exitNotifs, err := SyncAlpha3Book(context.Background(), snap, p, tExit)
	if err != nil {
		t.Fatalf("SyncAlpha3Book exit failed: %v", err)
	}
	if len(exitNotifs) != 2 {
		t.Fatalf("expected 2 closes (MR TP + StatArb mean reversion), got %d", len(exitNotifs))
	}
	if queuedExit := p.QueueNotifications(exitNotifs); len(queuedExit) != 2 {
		t.Fatalf("expected QueueNotifications to retain both exits, got %d", len(queuedExit))
	}
	if len(p.PairPositions) != 0 || p.Positions["MR:HYPE-USDT-SWAP"] != nil {
		t.Fatalf("expected MR and Pair positions closed")
	}
	if p.CurrentEquity <= 1000.0 || math.Abs(p.CurrentEquity-1000.0) < 0.5 {
		t.Fatalf("expected profitable net PnL on equity, got %.4f", p.CurrentEquity)
	}
	if rec := p.Reconcile(); !rec.CashDifference.IsZero() || !rec.MarginDifference.IsZero() || p.RequiresReconciliation {
		t.Fatalf("expected zero reconciliation drift after exits, got diff=%s marginDiff=%s", rec.CashDifference, rec.MarginDifference)
	}
}

func TestAlpha3BookStatArbBidAskAndFrictionFilter(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 5, 0, 0, time.UTC)
	zero := decimal.Zero

	baseSnap := func() monitor.Snapshot {
		return monitor.Snapshot{
			CheckedAt: now,
			Quotes: map[string]monitor.Quote{
				"ETH-USDT-SWAP": {Bid: dec(3000.0), Ask: dec(3000.4), At: now},  // 1.3 bps spread
				"BTC-USDT-SWAP": {Bid: dec(60000.0), Ask: dec(60001.0), At: now}, // 0.17 bps spread
			},
			Assets: []monitor.Asset{
				{
					Symbol: "ETH-USDT-SWAP", Class: "Cripto", Status: "Avaliado",
					Spec: monitor.InstrumentSpec{Tick: dec(0.01), Lot: dec(0.001), MinSize: dec(0.001), Funding: &zero},
					Readings: []monitor.Reading{{Timeframe: "1H", Status: "Avaliado", ATRFraction: 0.015, ClosedAt: now.Truncate(time.Hour)}},
				},
				{
					Symbol: "BTC-USDT-SWAP", Class: "Cripto", Status: "Avaliado",
					Spec: monitor.InstrumentSpec{Tick: dec(0.1), Lot: dec(0.0001), MinSize: dec(0.0001), Funding: &zero},
					Readings: []monitor.Reading{{Timeframe: "1H", Status: "Avaliado", ATRFraction: 0.01, ClosedAt: now.Truncate(time.Hour)}},
				},
			},
			PairSignals: []monitor.PairSignal{
				{
					PairID: "ETH-USDT-SWAP/BTC-USDT-SWAP", SymbolA: "ETH-USDT-SWAP", SymbolB: "BTC-USDT-SWAP",
					Side: "SHORT_A_LONG_B", Dir: -1, Beta: 1.1, Corr: 0.85, ZScore: 2.2,
					PriceA: 3000.0, PriceB: 60000.0, ClosedAt: now.Truncate(time.Hour),
				},
			},
		}
	}

	// 1. Wide spread on Leg A (Ask 3006.0 -> 20 bps > 15 bps max spread): reject
	p1 := NewAlpha3BookPortfolioAt(now)
	s1 := baseSnap()
	s1.Quotes["ETH-USDT-SWAP"] = monitor.Quote{Bid: dec(3000.0), Ask: dec(3006.0), At: now}
	notifs1, err := SyncAlpha3Book(context.Background(), s1, p1, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p1.PairPositions) != 0 || len(notifs1) != 0 {
		t.Fatalf("expected pair rejected on wide spread A, got %v", p1.PairPositions)
	}

	// 2. Wide spread on Leg B (Ask 60120.0 -> 20 bps > 15 bps max spread): reject
	p2 := NewAlpha3BookPortfolioAt(now)
	s2 := baseSnap()
	s2.Quotes["BTC-USDT-SWAP"] = monitor.Quote{Bid: dec(60000.0), Ask: dec(60120.0), At: now}
	notifs2, err := SyncAlpha3Book(context.Background(), s2, p2, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p2.PairPositions) != 0 || len(notifs2) != 0 {
		t.Fatalf("expected pair rejected on wide spread B, got %v", p2.PairPositions)
	}

	// 3. Friction Asymmetry Hurdle: |Z| = 1.82 with fees + slippage + spread: reject
	p3 := NewAlpha3BookPortfolioAt(now)
	s3 := baseSnap()
	s3.PairSignals[0].ZScore = 1.82
	notifs3, err := SyncAlpha3Book(context.Background(), s3, p3, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p3.PairPositions) != 0 || len(notifs3) != 0 {
		t.Fatalf("expected pair rejected when |Z| fails friction asymmetry hurdle, got %v", p3.PairPositions)
	}

	// 4. Valid tight spreads and |Z| = 2.2 exceeding friction hurdle: approve
	p4 := NewAlpha3BookPortfolioAt(now)
	s4 := baseSnap()
	notifs4, err := SyncAlpha3Book(context.Background(), s4, p4, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p4.PairPositions) != 1 || len(notifs4) != 1 {
		t.Fatalf("expected pair accepted when |Z| overcomes combined friction, got pos=%v notifs=%d", p4.PairPositions, len(notifs4))
	}
}

func TestAlpha3BookBTCSystemicVolatilityCircuitBreaker(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 5, 0, 0, time.UTC)
	zero := decimal.Zero

	baseSnap := func(btcRegime string, btcVolZ float64) monitor.Snapshot {
		return monitor.Snapshot{
			CheckedAt: now,
			Quotes: map[string]monitor.Quote{
				"BTC-USDT-SWAP": {Bid: dec(60000.0), Ask: dec(60001.0), At: now},
				"SOL-USDT-SWAP": {Bid: dec(150.0), Ask: dec(150.02), At: now},
			},
			Assets: []monitor.Asset{
				{
					Symbol: "BTC-USDT-SWAP", Class: "Cripto", Status: "Avaliado",
					Spec: monitor.InstrumentSpec{Tick: dec(0.1), Lot: dec(0.0001), MinSize: dec(0.0001), Funding: &zero},
					Readings: []monitor.Reading{{
						Timeframe: "1H", Status: "Avaliado", Regime: btcRegime, VolumeZScore: btcVolZ,
						ATRFraction: 0.015, ClosedAt: now.Truncate(time.Hour),
					}},
				},
				{
					Symbol: "SOL-USDT-SWAP", Class: "Cripto", Status: "Avaliado",
					Spec: monitor.InstrumentSpec{Tick: dec(0.01), Lot: dec(0.01), MinSize: dec(0.01), Funding: &zero},
					Readings: []monitor.Reading{{Timeframe: "1H", Status: "Avaliado", ATRFraction: 0.02, ClosedAt: now.Truncate(time.Hour)}},
				},
			},
			RotationSignals: []monitor.RotationSignal{
				{Symbol: "SOL-USDT-SWAP", Side: "LONG", AnnVol: 0.50, ReferencePrice: 150.0, ClosedAt: now.Truncate(time.Hour)},
			},
		}
	}

	// 1. BTC in HIGH_VOL_PAUSE: new rotation position is blocked
	p1 := NewAlpha3BookPortfolioAt(now)
	s1 := baseSnap("HIGH_VOL_PAUSE", 1.0)
	notifs1, err := SyncAlpha3Book(context.Background(), s1, p1, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p1.Positions) != 0 || len(notifs1) != 0 {
		t.Fatalf("expected rotation entry blocked by BTC HIGH_VOL_PAUSE circuit breaker, got %v", p1.Positions)
	}

	// 2. BTC Volume/Volatility Z-Score >= 3.0: new rotation position is blocked
	p2 := NewAlpha3BookPortfolioAt(now)
	s2 := baseSnap("BULL_TREND", 3.2)
	notifs2, err := SyncAlpha3Book(context.Background(), s2, p2, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p2.Positions) != 0 || len(notifs2) != 0 {
		t.Fatalf("expected rotation entry blocked by BTC 3-sigma volatility circuit breaker, got %v", p2.Positions)
	}

	// 3. Open rotation position liquidated when BTC intraday volatility explodes (> 3 sigma)
	p3 := NewAlpha3BookPortfolioAt(now)
	sNormal := baseSnap("BULL_TREND", 0.5)
	_, err = SyncAlpha3Book(context.Background(), sNormal, p3, now)
	if err != nil {
		t.Fatalf("unexpected error on open: %v", err)
	}
	if p3.Positions["ROT:SOL-USDT-SWAP"] == nil {
		t.Fatalf("expected SOL rotation position open in normal regime")
	}

	// Volatility explosion at t+1h
	tExplosion := now.Add(time.Hour)
	sExplosion := baseSnap("HIGH_VOL_PAUSE", 3.5)
	sExplosion.CheckedAt = tExplosion
	sExplosion.Quotes["BTC-USDT-SWAP"] = monitor.Quote{Bid: dec(58000.0), Ask: dec(58001.0), At: tExplosion}
	sExplosion.Quotes["SOL-USDT-SWAP"] = monitor.Quote{Bid: dec(148.0), Ask: dec(148.02), At: tExplosion}

	notifsClose, err := SyncAlpha3Book(context.Background(), sExplosion, p3, tExplosion)
	if err != nil {
		t.Fatalf("unexpected error on circuit breaker: %v", err)
	}
	if p3.Positions["ROT:SOL-USDT-SWAP"] != nil {
		t.Fatalf("expected open rotation position closed by BTC circuit breaker")
	}
	foundCBClose := false
	for _, n := range notifsClose {
		if n.Type == NotifyClose && n.Trade != nil && n.Trade.Reason == "Disjuntor Sistêmico BTC HIGH_VOL_PAUSE (> 3σ)" {
			foundCBClose = true
			break
		}
	}
	if !foundCBClose {
		t.Fatalf("expected close notification with reason 'Disjuntor Sistêmico BTC HIGH_VOL_PAUSE (> 3σ)', got %v", notifsClose)
	}
}

func TestAlpha3BookRegimeMREarlyTrailingBreakeven(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 5, 0, 0, time.UTC)
	zero := decimal.Zero

	baseSnap := func(tNow time.Time, hypePrice, hypeRSI float64, hypeVolZ float64) monitor.Snapshot {
		return monitor.Snapshot{
			CheckedAt: tNow,
			Quotes: map[string]monitor.Quote{
				"HYPE-USDT-SWAP": {Bid: dec(hypePrice), Ask: dec(hypePrice).Add(dec(0.01)), At: tNow},
			},
			Assets: []monitor.Asset{
				{
					Symbol: "HYPE-USDT-SWAP", Class: "Cripto", Status: "Avaliado",
					Spec: monitor.InstrumentSpec{Tick: dec(0.01), Lot: dec(0.01), MinSize: dec(0.01), Funding: &zero},
					Readings: []monitor.Reading{{
						Timeframe: "1H", Status: "Avaliado", Regime: "RANGE_GRID", RSI14: hypeRSI, VolumeZScore: hypeVolZ,
						ATRFraction: 0.015, ClosedAt: tNow.Truncate(time.Hour),
					}},
				},
			},
		}
	}

	// Setup portfolio with open RegimeMR LONG position on HYPE:
	// Entry = 40.0, StopLoss = 38.5, Risk = 1.5, Normal BE @ +0.75R = 41.125, TP @ +1.6R = 42.4
	p := NewAlpha3BookPortfolioAt(now)
	pos := &Position{
		ID:                 "ALPHA-MR-HYPE-USDT-SWAP-1",
		Symbol:             "HYPE-USDT-SWAP",
		Class:              "Cripto",
		Timeframe:          "1H",
		Strategy:           backtest.RegimeMRStrategyName,
		StrategyKey:        "regime-mr",
		Side:               "LONG",
		EntryTime:          now,
		EntryPrice:         40.0,
		StopLoss:           38.5,
		InitialStopLoss:    38.5,
		TakeProfit:         42.4,
		BreakevenPrice:     41.125,
		MaxHoldingHours:    16,
		Margin:             30.0,
		Leverage:           3.0,
		Notional:           90.0,
		Size:               2.25,
		CurrentPrice:       40.0,
		PeakPrice:          40.0,
		TickSize:           0.01,
		LotSize:            0.01,
		MinSize:            0.01,
		BreakevenTriggered: false,
	}
	p.Positions["MR:HYPE-USDT-SWAP"] = pos
	p.CashBalance = 970.0
	p.AllocatedMargin = 30.0

	// 1. Price advances into partial profit: reaches 40.60 (+0.40 R, PeakPrice updated)
	// (Note: 40.60 is well below normal BE price of 41.125)
	s1 := baseSnap(now, 40.60, 55.0, 0.5)
	_, err := SyncAlpha3Book(context.Background(), s1, p, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if pos.BreakevenTriggered {
		t.Fatalf("expected BE not triggered yet while advancing with normal momentum")
	}
	if pos.PeakPrice != 40.60 {
		t.Fatalf("expected peak price 40.60, got %f", pos.PeakPrice)
	}

	// 2. Price retraces from peak (40.60 -> 40.20, retracement of (0.60 - 0.20)/0.60 = 66% >= 35%)
	// Trade is still in profit (40.20 > 40.0), but momentum is lost.
	// Early Trailing Breakeven MUST trigger to protect capital!
	t2 := now.Add(10 * time.Minute)
	s2 := baseSnap(t2, 40.20, 52.0, 0.0)
	notifs2, err := SyncAlpha3Book(context.Background(), s2, p, t2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !pos.BreakevenTriggered {
		t.Fatalf("expected Early Trailing Breakeven triggered upon momentum loss / price pullback")
	}
	expectedBE := breakEven(pos, p.FeeRate, p.Slippage)
	if math.Abs(pos.StopLoss-expectedBE) > 1e-4 {
		t.Fatalf("expected StopLoss updated to exact breakEven price %f, got %f", expectedBE, pos.StopLoss)
	}
	foundBENotif := false
	for _, n := range notifs2 {
		if n.Type == NotifyBreakeven {
			foundBENotif = true
			break
		}
	}
	if !foundBENotif {
		t.Fatalf("expected NotifyBreakeven notification emitted, got %v", notifs2)
	}
}
