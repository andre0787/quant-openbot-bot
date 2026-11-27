package venues

import (
	"github.com/shopspring/decimal"
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestReconcile(t *testing.T) {
	local := &models.Position{Symbol: "BTC-USDT", Side: "LONG", Size: decimal.NewFromInt(2), EntryPrice: decimal.NewFromInt(100), StopLoss: decimal.NewFromInt(95), TakeProfit: decimal.NewFromInt(110)}
	tests := []struct {
		name   string
		local  *models.Position
		acct   Account
		orders []Order
		status string
		issue  string
	}{
		{name: "flat", status: "EMPTY"},
		{name: "matching", local: local, acct: Account{Positions: []Position{{Symbol: "BTC-USDT", Side: "LONG", Size: 2, EntryPrice: 100}}}, orders: []Order{{ReduceOnly: true, StopPrice: 95}, {ReduceOnly: true, TakeProfitPrice: 110}}, status: "OK"},
		{name: "untracked", acct: Account{Positions: []Position{{Symbol: "BTC-USDT", Side: "LONG", Size: 2}}}, status: "DRIFT", issue: "untracked"},
		{name: "missing", local: local, status: "DRIFT", issue: "missing at venue"},
		{name: "side", local: local, acct: Account{Positions: []Position{{Symbol: "BTC-USDT", Side: "SHORT", Size: 2, EntryPrice: 100}}}, orders: []Order{{StopPrice: 105}, {TakeProfitPrice: 90}}, status: "DRIFT", issue: "side mismatch"},
		{name: "size", local: local, acct: Account{Positions: []Position{{Symbol: "BTC-USDT", Side: "LONG", Size: 2.5, EntryPrice: 100}}}, orders: []Order{{StopPrice: 95}, {TakeProfitPrice: 110}}, status: "DRIFT", issue: "size mismatch"},
		{name: "no stop", local: local, acct: Account{Positions: []Position{{Symbol: "BTC-USDT", Side: "LONG", Size: 2, EntryPrice: 100}}}, orders: []Order{{TakeProfitPrice: 110}}, status: "DRIFT", issue: "stop-loss"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Reconcile(tc.local, tc.acct, tc.orders)
			if got.Status != tc.status {
				t.Fatalf("status = %s, want %s (%v)", got.Status, tc.status, got.Issues)
			}
			if tc.issue != "" {
				found := false
				for _, s := range got.Issues {
					if contains(s, tc.issue) {
						found = true
					}
				}
				if !found {
					t.Fatalf("issues = %v, want %q", got.Issues, tc.issue)
				}
			}
			if tc.status == "DRIFT" && got.Healthy() {
				t.Fatal("drift reported as healthy")
			}
		})
	}
}

func TestNormalizeState(t *testing.T) {
	cases := map[string]string{
		"live": "OPEN", "filled": "FILLED", "partially_filled": "PARTIAL",
		"canceled": "CANCELED", "mmp_canceled": "CANCELED", "pending": "OPEN",
		"canceled-oco": "CANCELED", "weird": "UNKNOWN",
	}
	for in, want := range cases {
		if got := NormalizeState(in); got != want {
			t.Errorf("%s => %s, want %s", in, got, want)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
