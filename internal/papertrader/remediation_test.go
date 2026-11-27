package papertrader

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/monitor"
)

func TestMigrationKeepsUnknownDifferenceAndBothETHPositions(t *testing.T) {
	at := time.Date(2026, 10, 17, 13, 0, 0, 0, time.UTC)
	legacy, err := LoadPortfolioAt("testdata/legacy_unreconciled.json", at)
	if err != nil {
		t.Fatal(err)
	}
	if !legacy.RequiresReconciliation || !legacy.Reconcile().CashDifference.Equal(dec(-9.52)) ||
		len(legacy.CashEvents) != 0 || legacy.LegacyDaily.RealizedPnL != -9.52 {
		t.Fatalf("migration must preserve unresolved funds without explaining them: %+v", legacy.History())
	}
	another, err := LoadPortfolioAt("testdata/legacy_unreconciled.json", at)
	if err != nil {
		t.Fatal(err)
	}
	another.CashBalance, another.CurrentEquity = 990, 1000
	another.Positions["ETH-USDT-SWAP"].Strategy = "Donchian 40/20"
	another.Positions["ETH-USDT-SWAP"].StrategyKey = "donchian-40-20"
	merged, err := MergeIndependentBooks(map[string]*Portfolio{"eth": legacy, "directional": another}, at)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.Positions) != 2 || merged.AllocatedMargin != 20 || merged.InitialEquity != 2000 || !merged.RequiresReconciliation {
		t.Fatalf("merged books missing both exposures: %+v", merged)
	}
	if !merged.Reconcile().CashDifference.Equal(dec(-9.52)) {
		t.Fatalf("merged discrepancy: %+v", merged.Reconcile())
	}
}

func TestDrawdownStopsOtherPositionsAndStaysLatched(t *testing.T) {
	at := time.Date(2026, 10, 17, 13, 0, 0, 0, time.UTC)
	p := NewPortfolioAt(at)
	p.CashBalance, p.AllocatedMargin = 960, 40
	quotes := map[string]monitor.Quote{}
	for _, sym := range []string{"BTC-USDT-SWAP", "ETH-USDT-SWAP"} {
		p.Positions[sym] = &Position{ID: sym, Symbol: sym, Size: 2, EntryPrice: 100, StopLoss: 95,
			Margin: 20, Notional: 200, Side: "LONG", Strategy: "ETH Alavancado", EntryTime: at.Add(-time.Hour)}
		price := dec(100)
		if sym == "BTC-USDT-SWAP" {
			price = dec(70)
		}
		quotes[sym] = monitor.Quote{Bid: price, Ask: price, At: at}
	}
	_, err := Sync(context.Background(), monitor.Snapshot{CheckedAt: at, Quotes: quotes}, p, at)
	if err != nil {
		t.Fatal(err)
	}
	if !p.KillSwitch || len(p.Positions) != 0 || len(p.ClosedTrades) != 2 || p.ClosedTrades[1].Reason != "Kill switch de drawdown" {
		t.Fatalf("unsafe drawdown state: %+v", p)
	}
	next := at.Add(24 * time.Hour)
	if _, err := Sync(context.Background(), monitor.Snapshot{CheckedAt: next}, p, next); err != nil {
		t.Fatal(err)
	}
	if !p.KillSwitch {
		t.Fatal("UTC rollover cleared a latched kill switch")
	}
}

func TestOutboxAndAdjustmentSurviveReload(t *testing.T) {
	at := time.Date(2026, 10, 17, 13, 0, 0, 0, time.UTC)
	p := NewPortfolioAt(at)
	for range 2 {
		if err := p.ApplyAdjustment("deposit/example", "comprovante sintético", dec(20), at); err != nil {
			t.Fatal(err)
		}
	}
	notice := Notification{Type: NotifyDaily, Message: "example"}
	issued := p.QueueNotifications([]Notification{notice, notice})
	if len(issued) != 1 {
		t.Fatalf("daily duplicates: %v", issued)
	}
	path := filepath.Join(t.TempDir(), "portfolio.json")
	if err := SavePortfolioAt(path, p, at); err != nil {
		t.Fatal(err)
	}
	p, err := LoadPortfolioAt(path, at)
	if err != nil {
		t.Fatal(err)
	}
	if p.CashBalance != 1020 || !p.Reconcile().CashDifference.IsZero() || len(p.Outbox) != 1 {
		t.Fatalf("unexpected recovered state: %+v", p)
	}
	if err := p.AckNotification(issued[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := SavePortfolioAt(path, p, at); err != nil {
		t.Fatal(err)
	}
	p, err = LoadPortfolioAt(path, at)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Outbox) != 0 || len(p.QueueNotifications([]Notification{notice})) != 0 {
		t.Fatal("acknowledged notification was enqueued again")
	}
}

func TestFundingAppliedOnceAndBreakevenCoversExecution(t *testing.T) {
	at := time.Date(2026, 10, 17, 13, 0, 0, 0, time.UTC)
	p := NewPortfolioAt(at)
	pos := &Position{ID: "id", Symbol: "ETH-USDT-SWAP", Side: "LONG", Size: 2, EntryPrice: 100, Notional: 200, TickSize: .01, EntryTime: at.Add(-time.Hour)}
	funding := []monitor.FundingSettlement{{At: at, Rate: dec(.001), Price: dec(100)}}
	for range 2 {
		p.applyFunding(pos, funding, at)
	}
	if p.CashBalance != 999.8 || len(p.CashEvents) != 1 || !p.Reconcile().CashDifference.IsZero() {
		t.Fatalf("funding mismatch: %+v", p.History())
	}
	for _, side := range []string{"LONG", "SHORT"} {
		pos.Side = side
		stop := breakEven(pos, p.FeeRate, p.Slippage)
		pnl := p.EstimateExitPnL(pos, stop) + pos.AccruedFunding
		if pnl < 0 || pnl > .04 {
			t.Fatalf("breakeven %s fill pnl %.8f", side, pnl)
		}
	}
}

func TestRiskRejectsInstrumentsAndHighVolatility(t *testing.T) {
	at := time.Date(2026, 10, 17, 13, 0, 0, 0, time.UTC)
	const symbol = "ETH-USDT-SWAP"
	zero := decimal.Zero
	for _, name := range []string{"valid", "missing funding", "wide spread", "high volatility", "stale quote", "invalid tick"} {
		t.Run(name, func(t *testing.T) {
			quote := monitor.Quote{Bid: dec(100), Ask: dec(100.01), At: at}
			spec := monitor.InstrumentSpec{Tick: dec(.01), Lot: dec(.001), MinSize: dec(.001), Funding: &zero}
			regime := "BULL_TREND"
			switch name {
			case "missing funding":
				spec.Funding = nil
			case "wide spread":
				quote.Ask = dec(101)
			case "high volatility":
				regime = "HIGH_VOL_PAUSE"
			case "stale quote":
				quote.At = at.Add(-time.Hour)
			case "invalid tick":
				quote.Ask = dec(100.015)
			}
			snap := monitor.Snapshot{CheckedAt: at, Quotes: map[string]monitor.Quote{symbol: quote},
				Assets: []monitor.Asset{{Symbol: symbol, Spec: spec, Readings: []monitor.Reading{{Timeframe: "1H", Status: "Avaliado",
					ClosedAt: at, Regime: regime, ATRFraction: .01, Signals: []monitor.Signal{{Side: "LONG", Strategy: "ETH Alavancado", ReferencePrice: 100, ReferenceStop: 95}}}}}}}
			p := NewPortfolioAt(at)
			if _, err := Sync(context.Background(), snap, p, at); err != nil {
				t.Fatal(err)
			}
			if (len(p.Positions) == 1) != (name == "valid") {
				t.Fatalf("unexpected acceptance: %v", p.Positions)
			}
		})
	}
}

func TestMigrationFlagsCompensatingOriginsAfterReload(t *testing.T) {
	at := time.Date(2026, 10, 17, 13, 0, 0, 0, time.UTC)
	for _, mismatch := range []float64{0, 9.52} {
		less, more := NewPortfolioAt(at), NewPortfolioAt(at)
		less.CashBalance -= mismatch
		more.CashBalance += mismatch
		merged, err := MergeIndependentBooks(map[string]*Portfolio{"less": less, "more": more}, at)
		if err != nil {
			t.Fatal(err)
		}
		if merged.RequiresReconciliation != (mismatch != 0) || !merged.Reconcile().CashDifference.IsZero() {
			t.Fatalf("incorrect aggregate and source results: %+v", merged.History())
		}
		// An older writer could have persisted false after checking only the total.
		merged.RequiresReconciliation = false
		path := filepath.Join(t.TempDir(), "merged.json")
		if err := SavePortfolioAt(path, merged, at); err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadPortfolioAt(path, at)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.RequiresReconciliation != (mismatch != 0) || len(loaded.CashEvents) != 0 {
			t.Fatalf("incorrect reload or artificial entries: %+v", loaded.History())
		}
		other := NewPortfolioAt(at)
		nested, err := MergeIndependentBooks(map[string]*Portfolio{"prior": loaded, "other": other}, at)
		if err != nil {
			t.Fatal(err)
		}
		if nested.RequiresReconciliation != (mismatch != 0) || len(nested.MigratedBooks) != 4 {
			t.Fatalf("source lineage lost in a second merge: %+v", nested.History())
		}
	}
}
