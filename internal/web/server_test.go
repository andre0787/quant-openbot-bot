package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/engine"
	"quant-openbot-bot/internal/exchange"
	"quant-openbot-bot/internal/monitor"
	"quant-openbot-bot/internal/papertrader"
	"quant-openbot-bot/internal/storage"
	"strings"
	"testing"
	"time"
)

func TestRoutesAndOrigin(t *testing.T) {
	s, e := storage.Open(":memory:", 1000)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	h := New(engine.New(config.Config{}, s, exchange.NewPaperAdapter()))
	for _, path := range []string{"/", "/ui/state", "/api/v1/snapshot"} {
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "http://localhost/api/v1/killswitch", strings.NewReader(""))
	r.Header.Set("Origin", "https://attacker.invalid")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
	state, e := s.GetState()
	if e != nil || state.KillSwitchActive {
		t.Fatal(state, e)
	}
}

func TestProposalRejectsTrailingJSON(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := New(engine.New(config.Config{}, s, exchange.NewPaperAdapter()))
	for _, body := range []string{`{} {}`, `{} garbage`} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/propose", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body %q: status %d", body, w.Code)
		}
	}
}

func TestDashboardAssetsAreLocal(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := New(engine.New(config.Config{}, s, exchange.NewPaperAdapter()))
	for _, path := range []string{"/static/htmx.min.js", "/static/alpine.min.js"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Body.Len() < 10000 {
			t.Fatalf("asset %s: %d, %d bytes", path, w.Code, w.Body.Len())
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if strings.Contains(w.Body.String(), "https://") || !strings.Contains(w.Body.String(), "Grid pendente") {
		t.Fatal("dashboard depends on remote assets or misses grid")
	}
}

func TestDashboardReadsPaperHistory(t *testing.T) {
	s, err := storage.Open(":memory:", 1000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	at := time.Date(2026, 10, 17, 13, 0, 0, 0, time.UTC)
	p := papertrader.NewPortfolioAt(at)
	p.CashBalance += 3
	p.ClosedTrades = append(p.ClosedTrades, papertrader.ClosedTrade{
		ID: "fixture/partial", PositionID: "fixture", Partial: true, Symbol: "ETH-USDT-SWAP",
		Strategy: "Donchian 40/20", ExitTime: at, PnL: 3,
	})
	path := filepath.Join(t.TempDir(), "paper.json")
	if err := papertrader.SavePortfolioAt(path, p, at); err != nil {
		t.Fatal(err)
	}
	o := engine.New(config.Config{}, s, exchange.NewPaperAdapter())
	h := NewWithPaperHistory(o, func() monitor.Snapshot { return monitor.Snapshot{} }, path)
	for route, expected := range map[string][]string{
		"/":                     {"Histórico PAPER", "Parcial", "Caixa a reconciliar USD 0.00", "ETH-USDT-SWAP"},
		"/api/v1/paper/history": {`"partial":true`, `"unexplained_cash_difference":"0"`},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", route, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", route, w.Code)
		}
		for _, value := range expected {
			if !strings.Contains(w.Body.String(), value) {
				t.Fatalf("%s missing %q", route, value)
			}
		}
	}
}
