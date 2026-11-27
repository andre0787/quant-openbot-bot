package storage

import (
	"github.com/shopspring/decimal"
	"quant-openbot-bot/internal/models"
	"testing"
)

func TestLifecycle(t *testing.T) {
	s, e := Open(":memory:", 1000)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	p := models.Position{ID: "1", Symbol: "BTC-USDC", Status: "OPEN", Size: decimal.NewFromInt(1)}
	if e = s.UpsertPosition(p); e != nil {
		t.Fatal(e)
	}
	got, e := s.GetOpenPosition(p.Symbol)
	if e != nil || got == nil || got.ID != p.ID {
		t.Fatalf("%+v %v", got, e)
	}
	if e = s.UpdateEquity(-30); e != nil {
		t.Fatal(e)
	}
	m, e := s.GetTodayMetrics()
	if e != nil || !m.Equity.Equal(decimal.NewFromInt(970)) || !m.MaxDrawdownPct.Equal(decimal.NewFromInt(3)) {
		t.Fatalf("%+v %v", m, e)
	}
	if e = s.ClosePosition(p.ID, -30, "2026-01-01T00:00:00Z"); e != nil {
		t.Fatal(e)
	}
	got, e = s.GetOpenPosition(p.Symbol)
	if e != nil || got != nil {
		t.Fatalf("%+v %v", got, e)
	}
}

func TestWALAndConcurrentUpdates(t *testing.T) {
	s, e := Open(t.TempDir()+"/state.db", 1000)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	var mode string
	if e = s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); e != nil || mode != "wal" {
		t.Fatalf("mode=%q err=%v", mode, e)
	}
	const n = 20
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() { errs <- s.UpdateEquity(-1) }()
	}
	for i := 0; i < n; i++ {
		if e := <-errs; e != nil {
			t.Fatal(e)
		}
	}
	m, e := s.GetTodayMetrics()
	if e != nil || !m.Equity.Equal(decimal.NewFromInt(980)) || !m.MaxDrawdownPct.Equal(decimal.NewFromInt(2)) {
		t.Fatalf("%+v %v", m, e)
	}
}

func TestDailyLockExpiresButManualKillPersists(t *testing.T) {
	s, err := Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.SetDailyLock(); err != nil {
		t.Fatal(err)
	}
	state, err := s.GetState()
	if err != nil || !state.KillSwitchActive {
		t.Fatal(state, err)
	}
	if _, err = s.db.Exec(`UPDATE daily_lock SET date='2000-01-01'`); err != nil {
		t.Fatal(err)
	}
	state, err = s.GetState()
	if err != nil || state.KillSwitchActive {
		t.Fatal("expired daily lock retained", state, err)
	}
	if err = s.SetKillSwitch(true); err != nil {
		t.Fatal(err)
	}
	state, err = s.GetState()
	if err != nil || !state.KillSwitchActive {
		t.Fatal("manual lock expired", state, err)
	}
}
