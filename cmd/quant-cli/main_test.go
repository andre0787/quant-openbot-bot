package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/engine"
	"quant-openbot-bot/internal/exchange"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/storage"
	"quant-openbot-bot/internal/web"
	"testing"
)

func TestCLI(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer s.Close()
	t.Setenv("QUANT_API_URL", s.URL)
	for _, args := range [][]string{{"snapshot"}, {"propose", "--json", `{"risk_pct":1}`}, {"panic"}} {
		var out bytes.Buffer
		if err := run(args, &out); err != nil || out.String() != "{\"ok\":true}\n" {
			t.Fatalf("%v %q %v", args, out.String(), err)
		}
	}
	if run([]string{"propose", "--json", "bad"}, &bytes.Buffer{}) == nil {
		t.Fatal("accepted invalid JSON")
	}
}

func TestCLIThroughRealAPI(t *testing.T) {
	store, err := storage.Open(t.TempDir()+"/paper.db", 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := httptest.NewServer(web.New(engine.New(config.Config{Symbol: "BTC-USDC"}, store, exchange.NewPaperAdapter())))
	defer server.Close()
	t.Setenv("QUANT_API_URL", server.URL)
	var out bytes.Buffer
	if err := run([]string{"panic"}, &out); err != nil {
		t.Fatal(err)
	}
	state, err := store.GetState()
	if err != nil || !state.KillSwitchActive {
		t.Fatalf("kill not persisted: %+v %v", state, err)
	}
	out.Reset()
	if err := run([]string{"snapshot"}, &out); err != nil {
		t.Fatal(err)
	}
	var snap models.MarketSnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil || !snap.KillSwitchActive {
		t.Fatalf("snapshot: %s %v", out.String(), err)
	}
	out.Reset()
	if err := run([]string{"propose", "--json", `{"symbol":"BTC-USDC","proposed_action":"OPEN_LONG","leverage":2,"risk_pct":1,"sl_atr_mult":1,"tp_atr_mult":2}`}, &out); err != nil {
		t.Fatal(err)
	}
	var result models.ProposalResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Approved {
		t.Fatalf("proposal accepted: %s %v", out.String(), err)
	}
	decisions, err := store.RecentDecisions(10)
	if err != nil || len(decisions) != 1 || decisions[0].Result.Approved {
		t.Fatalf("audit: %+v %v", decisions, err)
	}
}
