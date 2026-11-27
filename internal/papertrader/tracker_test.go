package papertrader

import (
	"context"
	"github.com/shopspring/decimal"
	"math"
	"path/filepath"
	"testing"
	"time"

	"quant-openbot-bot/internal/monitor"
	"quant-openbot-bot/internal/risk"
)

func TestNewAndSaveLoadPortfolio(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "portfolio.json")

	p := NewPortfolio()
	if p.InitialEquity != 1000.0 || p.MaxParallel != 15 || p.MaxMarginPct != 25.0 || p.MarginPerTrade != 10.0 {
		t.Fatalf("unexpected defaults: %+v", p)
	}

	if err := SavePortfolio(path, p); err != nil {
		t.Fatalf("save error: %v", err)
	}

	loaded, err := LoadPortfolio(path)
	if err != nil {
		t.Fatalf("load error: %v", err)
	}
	if loaded.InitialEquity != 1000.0 || len(loaded.Positions) != 0 {
		t.Fatalf("mismatched loaded portfolio: %+v", loaded)
	}
}

func TestSyncOpenPositions(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  1000000,
				Readings: []monitor.Reading{
					{
						Timeframe: "4H",
						Status:    "Avaliado",
						Signals: []monitor.Signal{
							{
								Strategy:       "Momento composto 6,5",
								Side:           "LONG",
								ReferencePrice: 60000.0,
								ReferenceStop:  58000.0,
							},
						},
					},
				},
			},
			{
				Symbol: "ETH-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  500000,
				Readings: []monitor.Reading{
					{
						Timeframe: "2H",
						Status:    "Avaliado",
						Signals: []monitor.Signal{
							{
								Strategy:       "Donchian 40/20",
								Side:           "SHORT",
								ReferencePrice: 3000.0,
								ReferenceStop:  3100.0,
							},
						},
					},
				},
			},
		},
	}

	notifs, err := syncFixture(context.Background(), snap, p, now)
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}

	if len(notifs) != 2 {
		t.Fatalf("expected 2 open notifications, got %d", len(notifs))
	}
	if len(p.Positions) != 2 {
		t.Fatalf("expected 2 positions open, got %d", len(p.Positions))
	}

	btc := p.Positions["BTC-USDT-SWAP"]
	if btc == nil || btc.Side != "LONG" || btc.Leverage != 2.5 || math.Abs(btc.Margin-10) > 1e-7 {
		t.Fatalf("unexpected btc position: %+v", btc)
	}
	// Risk distance = 2000. BE = 60000 + 0.75*2000 = 61500. TP = 60000 + 2.5*2000 = 65000.
	if btc.BreakevenPrice != 61500.0 || btc.TakeProfit != 65000.0 {
		t.Fatalf("unexpected BE or TP: BE=%f, TP=%f", btc.BreakevenPrice, btc.TakeProfit)
	}

	eth := p.Positions["ETH-USDT-SWAP"]
	if eth == nil || eth.Side != "SHORT" || eth.Leverage != 2.0 || math.Abs(eth.Margin-10) > 1e-7 {
		t.Fatalf("unexpected eth position: %+v", eth)
	}
	// Risk distance = 100. BE = 3000 - 0.75*100 = 2925. TP = 3000 - 2.5*100 = 2750.
	if eth.BreakevenPrice != 2925.0 || eth.TakeProfit != 2750.0 {
		t.Fatalf("unexpected BE or TP for ETH: BE=%f, TP=%f", eth.BreakevenPrice, eth.TakeProfit)
	}

	if math.Abs(p.AllocatedMargin-20) > 1e-7 || math.Abs(p.CashBalance-980) > 1e-7 {
		t.Fatalf("unexpected equity allocation: Cash=%f, Margin=%f", p.CashBalance, p.AllocatedMargin)
	}
}

func TestSyncBreakevenAndTakeProfit(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	// Initial open
	initSnap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  1000000,
				Readings: []monitor.Reading{
					{
						Timeframe: "4H",
						Status:    "Avaliado",
						Signals: []monitor.Signal{
							{
								Strategy:       "Momento composto 6,5",
								Side:           "LONG",
								ReferencePrice: 60000.0,
								ReferenceStop:  58000.0,
							},
						},
					},
				},
			},
		},
	}
	_, _ = syncFixture(context.Background(), initSnap, p, now)

	// Price moves to 61600 (above BE of 61500, but below TP of 65000)
	beSnap := monitor.Snapshot{
		CheckedAt: now.Add(time.Hour),
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP",
				Readings: []monitor.Reading{
					{
						Timeframe:  "4H",
						Status:     "Avaliado",
						ClosePrice: 61600.0,
					},
				},
			},
		},
	}

	notifs, err := syncFixture(context.Background(), beSnap, p, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if len(notifs) != 1 || notifs[0].Type != NotifyBreakeven {
		t.Fatalf("expected 1 breakeven notification, got %v", notifs)
	}
	btc := p.Positions["BTC-USDT-SWAP"]
	if !btc.BreakevenTriggered || math.Abs(btc.StopLoss-60000*(1+p.FeeRate)/(1-p.FeeRate)) > 1e-7 {
		t.Fatalf("expected stop loss to cover entry and exit fees, got %f", btc.StopLoss)
	}

	// Next: price hits TP of 65100
	tpSnap := monitor.Snapshot{
		CheckedAt: now.Add(2 * time.Hour),
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP",
				Readings: []monitor.Reading{
					{
						Timeframe:  "4H",
						Status:     "Avaliado",
						ClosePrice: 65100.0,
					},
				},
			},
		},
	}

	notifs, err = syncFixture(context.Background(), tpSnap, p, now.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if len(notifs) != 1 || notifs[0].Type != NotifyClose {
		t.Fatalf("expected 1 close notification, got %v", notifs)
	}
	if len(p.Positions) != 0 {
		t.Fatalf("position should be closed, remaining: %d", len(p.Positions))
	}
	if len(p.ClosedTrades) != 1 {
		t.Fatalf("expected 1 closed trade, got %d", len(p.ClosedTrades))
	}
	trade := p.ClosedTrades[0]
	if trade.Reason != "Alvo Atingido (Take Profit +2.5R)" || trade.PnL <= 0 {
		t.Fatalf("unexpected trade result: %+v", trade)
	}
	if p.DailyStats.Wins != 1 || p.DailyStats.RealizedPnL <= 0 {
		t.Fatalf("unexpected daily stats: %+v", p.DailyStats)
	}
}

func TestSyncFilteredETHAlavancado(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "ETH-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  900000,
				Readings: []monitor.Reading{
					{Timeframe: "2H", Status: "Avaliado", Signals: []monitor.Signal{
						{Strategy: "Donchian 40/20", Side: "SHORT", ReferencePrice: 3000.0, ReferenceStop: 3100.0},
					}},
					{Timeframe: "1H", Status: "Avaliado", Signals: []monitor.Signal{
						{Strategy: "ETH Alavancado", Side: "LONG", ReferencePrice: 3000.0, ReferenceStop: 2940.0},
					}},
				},
			},
			{
				Symbol: "BTC-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  2000000,
				Readings: []monitor.Reading{
					{Timeframe: "4H", Status: "Avaliado", Signals: []monitor.Signal{
						{Strategy: "Momento composto 6,5", Side: "LONG", ReferencePrice: 60000.0, ReferenceStop: 58000.0},
					}},
				},
			},
		},
	}

	notifs, err := syncFilteredFixture(context.Background(), snap, p, now,
		[]string{"ETH-USDT-SWAP"}, []string{"ETH Alavancado"})
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if len(notifs) != 1 || len(p.Positions) != 1 {
		t.Fatalf("expected only the ETH alavancado position, got %d notifications, %d positions", len(notifs), len(p.Positions))
	}
	eth := p.Positions["ETH-USDT-SWAP"]
	if eth == nil || eth.Side != "LONG" || eth.Strategy != "ETH Alavancado" {
		t.Fatalf("unexpected eth position: %+v", eth)
	}
	// stopFrac = 60/3000 = 0.02 -> lev = min(1/(2*0.02+0.005), 20) = 20.
	if eth.Leverage != 5.0 || math.Abs(eth.Notional-50) > 1e-7 {
		t.Fatalf("unexpected leverage/notional: lev=%f notional=%f", eth.Leverage, eth.Notional)
	}

	// A huge rally must not trigger breakeven or take profit: the strategy
	// exits only on the stop or a signal flip.
	rally := monitor.Snapshot{
		CheckedAt: now.Add(time.Hour),
		Assets: []monitor.Asset{{
			Symbol: "ETH-USDT-SWAP",
			Readings: []monitor.Reading{
				{Timeframe: "1H", Status: "Avaliado", ClosePrice: 4000.0},
			},
		}},
	}
	notifs, err = syncFilteredFixture(context.Background(), rally, p, now.Add(time.Hour),
		[]string{"ETH-USDT-SWAP"}, []string{"ETH Alavancado"})
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if len(notifs) != 0 || len(p.Positions) != 1 || p.Positions["ETH-USDT-SWAP"].StopLoss != 2940.0 {
		t.Fatalf("stop-only strategy moved stop or closed early: %+v", notifs)
	}

	// The stop still closes the trade.
	dump := monitor.Snapshot{
		CheckedAt: now.Add(2 * time.Hour),
		Assets: []monitor.Asset{{
			Symbol: "ETH-USDT-SWAP",
			Readings: []monitor.Reading{
				{Timeframe: "1H", Status: "Avaliado", ClosePrice: 2900.0},
			},
		}},
	}
	notifs, err = syncFilteredFixture(context.Background(), dump, p, now.Add(2*time.Hour),
		[]string{"ETH-USDT-SWAP"}, []string{"ETH Alavancado"})
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if len(notifs) != 1 || notifs[0].Type != NotifyClose || len(p.Positions) != 0 {
		t.Fatalf("expected stop-loss close, got %+v positions=%d", notifs, len(p.Positions))
	}
}

func TestSyncStopLoss(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	initSnap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "SOL-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  2000000,
				Readings: []monitor.Reading{
					{
						Timeframe: "2H",
						Status:    "Avaliado",
						Signals: []monitor.Signal{
							{
								Strategy:       "Donchian 40/20",
								Side:           "LONG",
								ReferencePrice: 200.0,
								ReferenceStop:  190.0,
							},
						},
					},
				},
			},
		},
	}
	_, _ = syncFixture(context.Background(), initSnap, p, now)

	// Drop to 189 (below SL 190)
	slSnap := monitor.Snapshot{
		CheckedAt: now.Add(time.Hour),
		Assets: []monitor.Asset{
			{
				Symbol: "SOL-USDT-SWAP",
				Readings: []monitor.Reading{
					{
						Timeframe:  "2H",
						Status:     "Avaliado",
						ClosePrice: 189.0,
					},
				},
			},
		},
	}

	notifs, err := syncFixture(context.Background(), slSnap, p, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if len(notifs) != 1 || notifs[0].Type != NotifyClose {
		t.Fatalf("expected 1 close notification, got %v", notifs)
	}
	if len(p.Positions) != 0 {
		t.Fatalf("expected 0 open positions")
	}
	if p.ClosedTrades[0].Reason != "Stop Loss Atingido" || p.ClosedTrades[0].PnL >= 0 {
		t.Fatalf("unexpected loss trade: %+v", p.ClosedTrades[0])
	}
	if p.DailyStats.Losses != 1 {
		t.Fatalf("expected 1 loss")
	}
}

func TestClosePositionManual(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()
	p.Positions["BTC-USDT-SWAP"] = &Position{
		ID:         "POS-BTC-1",
		Symbol:     "BTC-USDT-SWAP",
		Side:       "LONG",
		EntryPrice: 60000.0,
		Margin:     10.0,
		Leverage:   2.0,
		Notional:   20.0,
		Size:       20.0 / 60000.0,
		StopLoss:   58000.0,
		TakeProfit: 64000.0,
	}
	p.CashBalance -= 10.0
	p.AllocatedMargin += 10.0

	ct, err := p.ClosePosition("BTC-USDT-SWAP", 63000.0, "Manual Profit Close", now)
	if err != nil {
		t.Fatalf("failed to close position: %v", err)
	}
	if ct.PnL <= 0 {
		t.Fatalf("expected positive pnl, got %f", ct.PnL)
	}
	if len(p.Positions) != 0 {
		t.Fatalf("expected 0 positions remaining")
	}
	if p.DailyStats.Wins != 1 {
		t.Fatalf("expected 1 win")
	}
}

func TestSyncScaleOutAndTrailingStop(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	initSnap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  1000000,
				Readings: []monitor.Reading{
					{
						Timeframe: "4H",
						Status:    "Avaliado",
						Signals: []monitor.Signal{
							{
								Strategy:       "Momento composto 6,5",
								Side:           "LONG",
								ReferencePrice: 60000.0,
								ReferenceStop:  58000.0,
							},
						},
					},
				},
			},
		},
	}
	_, err := syncFixture(context.Background(), initSnap, p, now)
	if err != nil {
		t.Fatalf("sync open failed: %v", err)
	}

	btc := p.Positions["BTC-USDT-SWAP"]
	if btc == nil || btc.Target1Price != 63000.0 || btc.TakeProfit != 65000.0 {
		t.Fatalf("unexpected targets: %+v", btc)
	}

	// Move price to 63100 (hits Target 1 at 63000, but below TP 65000)
	t1Snap := monitor.Snapshot{
		CheckedAt: now.Add(time.Hour),
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP",
				Readings: []monitor.Reading{
					{
						Timeframe:  "4H",
						Status:     "Avaliado",
						ClosePrice: 63100.0,
					},
				},
			},
		},
	}

	notifs, err := syncFixture(context.Background(), t1Snap, p, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("sync scale-out failed: %v", err)
	}
	if len(notifs) != 1 || notifs[0].Type != NotifyScaleOut {
		t.Fatalf("expected 1 scale-out notification, got %+v", notifs)
	}
	if !btc.ScaleOutDone {
		t.Fatalf("expected ScaleOutDone = true")
	}
	if math.Abs(btc.Margin-5) > 1e-7 || math.Abs(btc.Notional-12.5) > 1e-7 {
		t.Fatalf("expected margin 5.0 and notional 12.5, got margin=%f notional=%f", btc.Margin, btc.Notional)
	}
	expectedBE := 60000.0 * (1.0 + p.FeeRate) / (1.0 - p.FeeRate)
	if math.Abs(btc.StopLoss-expectedBE) > 1e-7 {
		t.Fatalf("expected stop loss trailed to cost-adjusted breakeven %f, got %f", expectedBE, btc.StopLoss)
	}
	if p.DailyStats.Wins != 1 || p.DailyStats.RealizedPnL <= 0 {
		t.Fatalf("expected 1 win from scale out, got %+v", p.DailyStats)
	}

	// Now move to 65200 (hits final Take Profit)
	tpSnap := monitor.Snapshot{
		CheckedAt: now.Add(2 * time.Hour),
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP",
				Readings: []monitor.Reading{
					{
						Timeframe:  "4H",
						Status:     "Avaliado",
						ClosePrice: 65200.0,
					},
				},
			},
		},
	}

	notifs, err = syncFixture(context.Background(), tpSnap, p, now.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("sync tp failed: %v", err)
	}
	if len(notifs) != 1 || notifs[0].Type != NotifyClose {
		t.Fatalf("expected 1 close notification, got %+v", notifs)
	}
	if len(p.Positions) != 0 || p.AllocatedMargin != 0.0 {
		t.Fatalf("expected 0 open positions and 0 margin, got %d positions and %f margin", len(p.Positions), p.AllocatedMargin)
	}
	if len(p.ClosedTrades) != 2 || !p.ClosedTrades[0].Partial || p.ClosedTrades[1].Partial ||
		p.ClosedTrades[0].PositionID != p.ClosedTrades[1].PositionID {
		t.Fatalf("expected partial and final exit for one position, got %+v", p.ClosedTrades)
	}
	if p.DailyStats.Wins != 2 {
		t.Fatalf("expected 2 wins (1 scale out + 1 tp), got %d", p.DailyStats.Wins)
	}
}

func TestSyncTimeStop(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	initSnap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "ETH-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  500000,
				Readings: []monitor.Reading{
					{
						Timeframe: "2H",
						Status:    "Avaliado",
						Signals: []monitor.Signal{
							{
								Strategy:       "Donchian 40/20",
								Side:           "LONG",
								ReferencePrice: 3000.0,
								ReferenceStop:  2900.0,
							},
						},
					},
				},
			},
		},
	}
	_, err := syncFixture(context.Background(), initSnap, p, now)
	if err != nil {
		t.Fatalf("sync open failed: %v", err)
	}

	// Stagnant for 73 hours: price at 3010 (never reached BE 3075 or T1 3150)
	timeStopSnap := monitor.Snapshot{
		CheckedAt: now.Add(73 * time.Hour),
		Assets: []monitor.Asset{
			{
				Symbol: "ETH-USDT-SWAP",
				Readings: []monitor.Reading{
					{
						Timeframe:  "2H",
						Status:     "Avaliado",
						ClosePrice: 3010.0,
					},
				},
			},
		},
	}

	notifs, err := syncFixture(context.Background(), timeStopSnap, p, now.Add(73*time.Hour))
	if err != nil {
		t.Fatalf("sync time-stop failed: %v", err)
	}
	if len(notifs) != 1 || notifs[0].Type != NotifyClose {
		t.Fatalf("expected 1 close notification, got %+v", notifs)
	}
	if len(p.Positions) != 0 || p.AllocatedMargin != 0.0 {
		t.Fatalf("expected position to be closed by time stop")
	}
	if p.ClosedTrades[0].Reason != "Time-Stop Expirado (Liberação de Margem)" {
		t.Fatalf("unexpected reason: %s", p.ClosedTrades[0].Reason)
	}
}

func TestSyncCostAwareGate(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	// Signal with stop very close to price: riskDist = 10, TP return = 25/60000 = 0.0416%
	// Total friction = 2 * (0.0005 + 0.0002) = 0.14%. Gate requires >= 0.35%.
	rejectSnap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  1000000,
				Readings: []monitor.Reading{
					{
						Timeframe: "4H",
						Status:    "Avaliado",
						Signals: []monitor.Signal{
							{
								Strategy:       "Momento composto 6,5",
								Side:           "LONG",
								ReferencePrice: 60000.0,
								ReferenceStop:  59990.0,
							},
						},
					},
				},
			},
		},
	}

	notifs, err := syncFixture(context.Background(), rejectSnap, p, now)
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if len(notifs) != 0 || len(p.Positions) != 0 {
		t.Fatalf("cost aware gate should reject insufficient expected return: notifs=%d positions=%d", len(notifs), len(p.Positions))
	}
}

func TestOfficialSymbolsList(t *testing.T) {
	if len(OfficialSymbols) != 15 {
		t.Fatalf("expected 15 official symbols, got %d", len(OfficialSymbols))
	}
	expected := map[string]bool{
		"BTC-USDT-SWAP":  true,
		"ETH-USDT-SWAP":  true,
		"SOL-USDT-SWAP":  true,
		"SUI-USDT-SWAP":  true,
		"UNI-USDT-SWAP":  true,
		"LINK-USDT-SWAP": true,
		"ARB-USDT-SWAP":  true,
		"HYPE-USDT-SWAP": true,
		"XAU-USDT-SWAP":  true,
		"TSLA-USDT-SWAP": true,
		"NVDA-USDT-SWAP": true,
		"NEAR-USDT-SWAP": true,
		"AAPL-USDT-SWAP": true,
		"INJ-USDT-SWAP":  true,
		"PYTH-USDT-SWAP": true,
	}
	for _, sym := range OfficialSymbols {
		if !expected[sym] {
			t.Errorf("unexpected official symbol: %s", sym)
		}
	}
}

func TestMaxMarginAllocationEnforcement(t *testing.T) {
	p := NewPortfolio()
	p.InitialEquity = 1000.0
	p.CurrentEquity = 1000.0
	p.CashBalance = 1000.0
	p.MaxMarginPct = 25.0 // Up to 25% = $250 max allocated margin
	p.MarginPerTrade = 10.0
	p.MaxParallel = 15

	// Simulate that $245 of margin is already allocated
	p.AllocatedMargin = 245.0
	p.CashBalance = 755.0

	snap := monitor.Snapshot{
		CheckedAt: time.Now().UTC(),
		Assets: []monitor.Asset{
			{
				Symbol: "BTC-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  2000000,
				Readings: []monitor.Reading{
					{
						Timeframe: "4H",
						Status:    "Avaliado",
						Signals: []monitor.Signal{
							{Strategy: "Macro Trend", Side: "LONG", ReferencePrice: 60000.0, ReferenceStop: 58000.0},
						},
					},
				},
			},
		},
	}

	notifs, err := syncFilteredFixture(context.Background(), snap, p, time.Now().UTC(), []string{"BTC-USDT-SWAP"}, nil)
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}

	// Because adding $10 to $245 would exceed $250 (25% of $1000), position must be rejected!
	if len(p.Positions) != 0 || len(notifs) != 0 {
		t.Fatalf("expected 0 positions opened when 25%% margin cap reached, got %d positions and %d notifs", len(p.Positions), len(notifs))
	}
}

func TestDCAModuleConfiguration(t *testing.T) {
	p := NewPortfolio()
	if p.TrendMarginPct != 18.0 {
		t.Fatalf("expected TrendMarginPct 18.0, got %f", p.TrendMarginPct)
	}
	if p.DCAMarginPct != 7.0 {
		t.Fatalf("expected DCAMarginPct 7.0, got %f", p.DCAMarginPct)
	}
	if (p.TrendMarginPct + p.DCAMarginPct) != p.MaxMarginPct {
		t.Fatalf("expected sub-budgets to sum to MaxMarginPct (25.0), got %f", p.TrendMarginPct+p.DCAMarginPct)
	}

	expectedSymbols := map[string]bool{
		"SOL-USDT-SWAP":  true,
		"NEAR-USDT-SWAP": true,
		"BTC-USDT-SWAP":  true,
		"ETH-USDT-SWAP":  true,
		"SUI-USDT-SWAP":  true,
	}
	if len(p.DCASymbols) != len(expectedSymbols) {
		t.Fatalf("expected %d DCA symbols, got %d", len(expectedSymbols), len(p.DCASymbols))
	}
	for _, sym := range p.DCASymbols {
		if !expectedSymbols[sym] {
			t.Fatalf("unexpected DCA symbol: %s", sym)
		}
	}
}

func TestPortfolioDynamicRegimeApplication(t *testing.T) {
	p := NewPortfolio()
	ctrl := risk.NewDynamicMarginRegimeController()

	// Apply Neutral Standard Regime (35% total, 25% trend, 10% DCA, 65% cash)
	allocNeut := ctrl.EvaluateRegime(risk.MarketRegimeInput{
		ADX14:         24.0,
		ATRPercentile: 50.0,
	})
	p.ApplyDynamicRegime(allocNeut)

	if p.ActiveRegimeMode != string(risk.RegimeNeutralStandard) {
		t.Fatalf("expected active mode NEUTRAL_STANDARD, got %s", p.ActiveRegimeMode)
	}
	if p.MaxMarginPct != 35.0 || p.CurrentMarginCapPct != 35.0 {
		t.Fatalf("expected 35%% margin cap, got %f", p.MaxMarginPct)
	}
	if p.TrendMarginPct != 25.0 || p.DCAMarginPct != 10.0 {
		t.Fatalf("expected 25%% trend and 10%% DCA, got %f and %f", p.TrendMarginPct, p.DCAMarginPct)
	}
	if (p.TrendMarginPct + p.DCAMarginPct) != p.MaxMarginPct {
		t.Fatalf("expected sub-budgets to sum to MaxMarginPct (35.0)")
	}
	if p.MinFreeCashPct != 65.0 {
		t.Fatalf("expected 65%% min free cash, got %f", p.MinFreeCashPct)
	}

	// Apply Expansion High Conviction Regime (45% total, 32% trend, 13% DCA, 55% cash)
	allocExp := ctrl.EvaluateRegime(risk.MarketRegimeInput{
		ADX14:        35.0,
		TrendAligned: true,
		VolumeZScore: 2.0,
	})
	p.ApplyDynamicRegime(allocExp)
	if p.MaxMarginPct != 45.0 || p.MinFreeCashPct != 55.0 {
		t.Fatalf("expected 45%% margin in expansion, got %f", p.MaxMarginPct)
	}
	if (p.TrendMarginPct + p.DCAMarginPct) != 45.0 {
		t.Fatalf("expected 32 + 13 = 45 in expansion, got %f", p.TrendMarginPct+p.DCAMarginPct)
	}

	// Apply Defensive Storm Regime (20% total, 15% trend, 5% DCA, 80% cash)
	allocDef := ctrl.EvaluateRegime(risk.MarketRegimeInput{
		ATRPercentile: 92.0,
	})
	p.ApplyDynamicRegime(allocDef)
	if p.MaxMarginPct != 20.0 || p.MinFreeCashPct != 80.0 {
		t.Fatalf("expected 20%% margin in defensive storm, got %f", p.MaxMarginPct)
	}
	if (p.TrendMarginPct + p.DCAMarginPct) != 20.0 {
		t.Fatalf("expected 15 + 5 = 20 in defensive storm, got %f", p.TrendMarginPct+p.DCAMarginPct)
	}
}

func TestAdaptiveBreakevenHighBeta(t *testing.T) {
	p := NewPortfolio()
	now := time.Now().UTC()

	// Snapshot with NEAR (High Beta) and BTC (Tier 1 Major)
	snap := monitor.Snapshot{
		CheckedAt: now,
		Assets: []monitor.Asset{
			{
				Symbol: "NEAR-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  500000,
				Readings: []monitor.Reading{
					{
						Timeframe:  "4H",
						Status:     "Avaliado",
						ClosePrice: 2.0,
						Signals: []monitor.Signal{
							{
								Strategy:       "Donchian 20/10",
								Side:           "LONG",
								ReferencePrice: 2.0,
								ReferenceStop:  1.5, // riskDist = 0.5. For NEAR (high beta), beMult=1.1 -> BE = 2.0 + 1.1*0.5 = 2.55
							},
						},
					},
				},
			},
			{
				Symbol: "BTC-USDT-SWAP",
				Class:  "Cripto",
				OIUSD:  1000000,
				Readings: []monitor.Reading{
					{
						Timeframe:  "4H",
						Status:     "Avaliado",
						ClosePrice: 60000.0,
						Signals: []monitor.Signal{
							{
								Strategy:       "Donchian 20/10",
								Side:           "LONG",
								ReferencePrice: 60000.0,
								ReferenceStop:  58000.0, // riskDist = 2000. For BTC (major), beMult=0.75 -> BE = 60000 + 0.75*2000 = 61500
							},
						},
					},
				},
			},
		},
	}

	_, err := syncFixture(context.Background(), snap, p, now)
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}

	near := p.Positions["NEAR-USDT-SWAP"]
	if near == nil {
		t.Fatalf("expected NEAR position to be opened")
	}
	expectedNearBE := 2.0 + 1.1*0.5 // 2.55
	if math.Abs(near.BreakevenPrice-expectedNearBE) > 1e-6 {
		t.Fatalf("expected high-beta NEAR BreakevenPrice=%f, got %f", expectedNearBE, near.BreakevenPrice)
	}

	btc := p.Positions["BTC-USDT-SWAP"]
	if btc == nil {
		t.Fatalf("expected BTC position to be opened")
	}
	expectedBtcBE := 60000.0 + 0.75*2000.0 // 61500
	if math.Abs(btc.BreakevenPrice-expectedBtcBE) > 1e-6 {
		t.Fatalf("expected major BTC BreakevenPrice=%f, got %f", expectedBtcBE, btc.BreakevenPrice)
	}
}

func TestDeltaNeutralIntegration(t *testing.T) {
	p := NewPortfolio()
	p.CashBalance = 1000.0
	now := time.Now().UTC()

	// Allocate 40% of cash ($400) to SOL Delta Neutral Cash & Carry
	err := p.SetupDeltaNeutral("SOL", "SOL/USDT", "SOL-USDT-SWAP", 400.0, 100.0, 0.00015, now)
	if err != nil {
		t.Fatalf("setup delta neutral failed: %v", err)
	}

	if p.CashBalance != 600.0 {
		t.Fatalf("expected remaining cash 600.0, got %f", p.CashBalance)
	}
	if p.DeltaNeutral == nil {
		t.Fatalf("expected active delta neutral position")
	}
	if p.DeltaNeutral.AllocatedCapital != 400.0 {
		t.Fatalf("expected 400.0 capital, got %f", p.DeltaNeutral.AllocatedCapital)
	}
	if p.DeltaNeutral.SpotLegUSD != 200.0 || p.DeltaNeutral.PerpLegUSD != 200.0 {
		t.Fatalf("expected 200/200 split, got %f / %f", p.DeltaNeutral.SpotLegUSD, p.DeltaNeutral.PerpLegUSD)
	}
	if p.DeltaNeutral.Delta != 0.0 {
		t.Fatalf("expected 0.0 delta, got %f", p.DeltaNeutral.Delta)
	}
	expectedAPR := 0.00015 * 3.0 * 365.0 * 100.0 // 16.425%
	if math.Abs(p.DeltaNeutral.EstimatedAPR-expectedAPR) > 1e-6 {
		t.Fatalf("expected APR %f, got %f", expectedAPR, p.DeltaNeutral.EstimatedAPR)
	}

	// Verify equity accounting: Cash (600) + DeltaNeutral (400) = 1000
	snap := monitor.Snapshot{CheckedAt: now}
	notifs, err := syncFixture(context.Background(), snap, p, now)
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	_ = notifs
	if math.Abs(p.CurrentEquity-1000.0) > 1e-6 {
		t.Fatalf("expected CurrentEquity=1000.0, got %f", p.CurrentEquity)
	}
}

func syncFixture(ctx context.Context, snap monitor.Snapshot, p *Portfolio, now time.Time) ([]Notification, error) {
	return syncFilteredFixture(ctx, snap, p, now, nil, nil)
}

func syncFilteredFixture(ctx context.Context, snap monitor.Snapshot, p *Portfolio, now time.Time, symbols, strategies []string) ([]Notification, error) {
	p.Slippage = 0
	snap.Quotes = make(map[string]monitor.Quote)
	zero := decimal.Zero
	for i := range snap.Assets {
		asset := &snap.Assets[i]
		asset.Spec = monitor.InstrumentSpec{Tick: dec(0.00000001), Lot: dec(0.000000000001), MinSize: dec(0.000000000001), Funding: &zero}
		for j := range asset.Readings {
			r := &asset.Readings[j]
			r.ClosedAt = now
			r.Regime = "BULL_TREND"
			r.ATRFraction = 0.01
			price := r.ClosePrice
			if price == 0 && len(r.Signals) > 0 {
				price = r.Signals[0].ReferencePrice
			}
			if price > 0 {
				snap.Quotes[asset.Symbol] = monitor.Quote{Bid: dec(price), Ask: dec(price), At: now}
			}
		}
	}
	return SyncFiltered(ctx, snap, p, now, symbols, strategies)
}
