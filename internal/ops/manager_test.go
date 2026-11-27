package ops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"quant-openbot-bot/internal/papertrader"
)

func TestWatchdogCheck(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/snapshot" {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"price": 60000}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	mgr := NewManager(ts.URL, t.TempDir(), nil)
	status := mgr.CheckWatchdog(context.Background())
	if !status.IsAlive {
		t.Fatalf("expected watchdog to report alive, got error: %s", status.ErrorMessage)
	}
	if status.HTTPStatus != http.StatusOK {
		t.Fatalf("expected 200, got %d", status.HTTPStatus)
	}
}

func TestFeedFreshness(t *testing.T) {
	mgr := NewManager("", t.TempDir(), nil)
	now := time.Now().UTC()

	fresh := mgr.CheckFeedFreshness(now.Add(-2*time.Minute), 5*time.Minute, "BTC-USDT-SWAP")
	if !fresh.IsFresh {
		t.Fatalf("expected feed to be fresh (age: %.1fs)", fresh.AgeSeconds)
	}

	stale := mgr.CheckFeedFreshness(now.Add(-10*time.Minute), 5*time.Minute, "BTC-USDT-SWAP")
	if stale.IsFresh {
		t.Fatalf("expected feed to be stale (age: %.1fs)", stale.AgeSeconds)
	}
}

func TestDrawdownAlert(t *testing.T) {
	mgr := NewManager("", t.TempDir(), nil)
	p := papertrader.NewPortfolio()
	p.DailyStats.StartingEquity = 1000.0
	p.DailyStats.RealizedPnL = -25.0 // -2.5% DD

	alert := mgr.CheckDrawdown(p, 3.0)
	if !alert.IsWarning {
		t.Fatalf("expected warning alert for 2.5%% DD on 3.0%% max limit")
	}
	if alert.IsBreached {
		t.Fatalf("did not expect breach at 2.5%% DD on 3.0%% max")
	}

	p.DailyStats.RealizedPnL = -32.0 // -3.2% DD
	alertBreach := mgr.CheckDrawdown(p, 3.0)
	if !alertBreach.IsBreached {
		t.Fatalf("expected breach alert for 3.2%% DD on 3.0%% max")
	}
}

func TestBackupDailyState(t *testing.T) {
	tmpDir := t.TempDir()
	stateFile := filepath.Join(tmpDir, "paper-test.json")
	if err := os.WriteFile(stateFile, []byte(`{"test": true}`), 0644); err != nil {
		t.Fatalf("failed to write test state: %v", err)
	}

	backupDir := filepath.Join(tmpDir, "backups")
	mgr := NewManager("", backupDir, []string{stateFile})

	backed, err := mgr.BackupDailyState()
	if err != nil {
		t.Fatalf("backup failed: %v", err)
	}
	if len(backed) != 1 {
		t.Fatalf("expected 1 backup, got %d", len(backed))
	}

	data, err := os.ReadFile(backed[0])
	if err != nil {
		t.Fatalf("failed to read backup: %v", err)
	}
	if string(data) != `{"test": true}` {
		t.Fatalf("backup content mismatch: %s", string(data))
	}
}
