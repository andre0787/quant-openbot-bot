package models

import (
	"github.com/shopspring/decimal"
	"encoding/json"
	"strings"
	"testing"
)

func TestSnapshotJSONContract(t *testing.T) {
	snapshot := MarketSnapshot{Symbol: "BTCUSDC", Indicators: TechnicalIndicators{EMA200: 100, GridBuyLevels: []float64{99}}, KillSwitchActive: true}
	b, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"symbol":"BTCUSDC"`, `"ema_200":100`, `"grid_buy_levels":[99]`, `"kill_switch_active":true`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %s in %s", want, b)
		}
	}
	if strings.Contains(string(b), `"open_position"`) {
		t.Fatalf("nil position must be omitted: %s", b)
	}
}

func TestProposalJSONContract(t *testing.T) {
	var p AgentProposal
	if err := json.Unmarshal([]byte(`{"symbol":"BTCUSDC","proposed_action":"OPEN_LONG","risk_pct":1.5,"sl_atr_mult":2}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.Symbol != "BTCUSDC" || p.ProposedAction != "OPEN_LONG" || !p.RiskPct.Equal(decimal.RequireFromString("1.5")) || !p.SLATRMult.Equal(decimal.NewFromInt(2)) {
		t.Fatalf("unexpected proposal: %+v", p)
	}
}
