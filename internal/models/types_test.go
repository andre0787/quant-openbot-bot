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

// Round-trip JSON tests for all migrated structs.
// These verify that decimal fields serialize as strings and deserialize
// from both string and number formats without precision loss.

func TestPositionRoundTripJSON(t *testing.T) {
	original := Position{
		ID:            "pos-1",
		Symbol:        "BTC-USDC",
		Side:          "LONG",
		EntryPrice:    decimal.RequireFromString("100000.50"),
		Size:          decimal.RequireFromString("0.123456789"),
		NotionalUSD:   decimal.RequireFromString("12345.6789"),
		Leverage:      decimal.NewFromInt(3),
		StopLoss:      decimal.RequireFromString("97750.25"),
		TakeProfit:    decimal.RequireFromString("104500.75"),
		UnrealizedPnL: decimal.RequireFromString("-125.333"),
		RealizedPnL:   decimal.RequireFromString("0.000001"),
		Status:        "OPEN",
		OpenedAt:      "2024-01-15T10:30:00Z",
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Verify serialized as strings, not numbers
	for _, field := range []string{`"entry_price":"100000.5"`, `"size":"0.123456789"`, `"leverage":"3"`} {
		if !strings.Contains(string(data), field) {
			t.Errorf("expected string serialization %s in %s", field, data)
		}
	}
	var decoded Position
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !decoded.EntryPrice.Equal(original.EntryPrice) ||
		!decoded.Size.Equal(original.Size) ||
		!decoded.NotionalUSD.Equal(original.NotionalUSD) ||
		!decoded.Leverage.Equal(original.Leverage) ||
		!decoded.StopLoss.Equal(original.StopLoss) ||
		!decoded.TakeProfit.Equal(original.TakeProfit) ||
		!decoded.UnrealizedPnL.Equal(original.UnrealizedPnL) ||
		!decoded.RealizedPnL.Equal(original.RealizedPnL) {
		t.Fatalf("round-trip mismatch:\n  original: %+v\n  decoded:  %+v", original, decoded)
	}
}

func TestMarketSnapshotRoundTripJSON(t *testing.T) {
	original := MarketSnapshot{
		ExecutionMode:    "paper",
		MaxLeverage:      decimal.NewFromInt(5),
		MaxRiskPct:       decimal.RequireFromString("0.75"),
		MaxDailyDDPct:    decimal.NewFromInt(3),
		Symbol:           "ETH-USDC",
		Timestamp:        "2024-01-15T10:30:00Z",
		Price:            decimal.RequireFromString("2500.123456"),
		FundingRate8hPct: decimal.RequireFromString("0.0001"),
		EquityUSDC:       decimal.RequireFromString("50000.99"),
		DailyDrawdownPct: decimal.RequireFromString("1.25"),
		CurrentRegime:    "BULL_TREND",
		KillSwitchActive: false,
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded MarketSnapshot
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !decoded.MaxLeverage.Equal(original.MaxLeverage) ||
		!decoded.MaxRiskPct.Equal(original.MaxRiskPct) ||
		!decoded.Price.Equal(original.Price) ||
		!decoded.FundingRate8hPct.Equal(original.FundingRate8hPct) ||
		!decoded.EquityUSDC.Equal(original.EquityUSDC) ||
		!decoded.DailyDrawdownPct.Equal(original.DailyDrawdownPct) {
		t.Fatalf("round-trip mismatch:\n  original: %+v\n  decoded:  %+v", original, decoded)
	}
}

func TestAgentProposalRoundTripJSON(t *testing.T) {
	original := AgentProposal{
		Symbol:         "SOL-USDC",
		ProposedAction: "OPEN_SHORT",
		Leverage:       decimal.NewFromInt(2),
		RiskPct:        decimal.RequireFromString("0.5"),
		SLATRMult:      decimal.RequireFromString("1.5"),
		TPATRMult:      decimal.RequireFromString("3.0"),
		GridSpreadBps:  50,
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded AgentProposal
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !decoded.Leverage.Equal(original.Leverage) ||
		!decoded.RiskPct.Equal(original.RiskPct) ||
		!decoded.SLATRMult.Equal(original.SLATRMult) ||
		!decoded.TPATRMult.Equal(original.TPATRMult) ||
		decoded.GridSpreadBps != original.GridSpreadBps {
		t.Fatalf("round-trip mismatch:\n  original: %+v\n  decoded:  %+v", original, decoded)
	}
}

func TestProposalResultRoundTripJSON(t *testing.T) {
	original := ProposalResult{
		Approved:        true,
		ExecutedAction:  "OPEN_LONG",
		PositionSizeUSD: decimal.RequireFromString("3750.123456789"),
		StopLossPrice:   decimal.RequireFromString("97750.000001"),
		TakeProfitPrice: decimal.RequireFromString("104500.999999"),
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded ProposalResult
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !decoded.PositionSizeUSD.Equal(original.PositionSizeUSD) ||
		!decoded.StopLossPrice.Equal(original.StopLossPrice) ||
		!decoded.TakeProfitPrice.Equal(original.TakeProfitPrice) {
		t.Fatalf("round-trip mismatch:\n  original: %+v\n  decoded:  %+v", original, decoded)
	}
}

func TestSystemStateRoundTripJSON(t *testing.T) {
	original := SystemState{
		Regime:           "RANGE_GRID",
		MaxLeverage:      decimal.NewFromInt(3),
		RiskPct:          decimal.RequireFromString("0.75"),
		GridSpreadBps:    100,
		KillSwitchActive: false,
		TradingEnabled:   true,
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded SystemState
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !decoded.MaxLeverage.Equal(original.MaxLeverage) ||
		!decoded.RiskPct.Equal(original.RiskPct) ||
		decoded.GridSpreadBps != original.GridSpreadBps {
		t.Fatalf("round-trip mismatch:\n  original: %+v\n  decoded:  %+v", original, decoded)
	}
}

func TestDailyMetricsRoundTripJSON(t *testing.T) {
	original := DailyMetrics{
		Date:             "2024-01-15",
		StartingEquity:   decimal.RequireFromString("10000.00"),
		Equity:           decimal.RequireFromString("10250.333333"),
		MaxDrawdownPct:   decimal.RequireFromString("1.5"),
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded DailyMetrics
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !decoded.StartingEquity.Equal(original.StartingEquity) ||
		!decoded.Equity.Equal(original.Equity) ||
		!decoded.MaxDrawdownPct.Equal(original.MaxDrawdownPct) {
		t.Fatalf("round-trip mismatch:\n  original: %+v\n  decoded:  %+v", original, decoded)
	}
}

func TestGridLevelRoundTripJSON(t *testing.T) {
	original := GridLevel{
		Price:    decimal.RequireFromString("99500.25"),
		Side:     "LONG",
		Consumed: false,
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded GridLevel
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !decoded.Price.Equal(original.Price) || decoded.Side != original.Side || decoded.Consumed != original.Consumed {
		t.Fatalf("round-trip mismatch:\n  original: %+v\n  decoded:  %+v", original, decoded)
	}
}

// Test backward compatibility: UnmarshalJSON must accept both string and number formats.
func TestDecimalUnmarshalBackwardCompat(t *testing.T) {
	// Number format (legacy)
	jsonNumber := `{"id":"p1","symbol":"BTC","side":"LONG","entry_price":100000.50,"size":0.5,"notional_usd":50000.25,"leverage":2,"stop_loss":95000,"take_profit":110000,"unrealized_pnl":-100.5,"realized_pnl":0,"status":"OPEN","opened_at":"2024-01-01T00:00:00Z"}`
	var pNum Position
	if err := json.Unmarshal([]byte(jsonNumber), &pNum); err != nil {
		t.Fatalf("unmarshal number format: %v", err)
	}
	if !pNum.EntryPrice.Equal(decimal.RequireFromString("100000.5")) {
		t.Fatalf("number format entry_price: got %s", pNum.EntryPrice)
	}

	// String format (new)
	jsonString := `{"id":"p1","symbol":"BTC","side":"LONG","entry_price":"100000.50","size":"0.5","notional_usd":"50000.25","leverage":"2","stop_loss":"95000","take_profit":"110000","unrealized_pnl":"-100.5","realized_pnl":"0","status":"OPEN","opened_at":"2024-01-01T00:00:00Z"}`
	var pStr Position
	if err := json.Unmarshal([]byte(jsonString), &pStr); err != nil {
		t.Fatalf("unmarshal string format: %v", err)
	}
	if !pStr.EntryPrice.Equal(decimal.RequireFromString("100000.50")) {
		t.Fatalf("string format entry_price: got %s", pStr.EntryPrice)
	}

	// Both should produce equal values
	if !pNum.EntryPrice.Equal(pStr.EntryPrice) || !pNum.Size.Equal(pStr.Size) {
		t.Fatalf("number vs string mismatch: num=%+v str=%+v", pNum, pStr)
	}
}
