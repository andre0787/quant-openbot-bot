package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"quant-openbot-bot/internal/models"
)

func mcpServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "quant-guardian", Version: "1.0.0"}, nil)
	invoke := func(args []string) (*mcp.CallToolResult, map[string]any, error) {
		var out bytes.Buffer
		if err := run(args, &out); err != nil {
			return nil, nil, err
		}
		if len(args) > 0 && args[0] == "snapshot" {
			var snap models.MarketSnapshot
			if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
				return nil, nil, err
			}
			compact := compactSnapshot(snap)
			data, err := json.Marshal(compact)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, compact, nil
		}
		var value map[string]any
		if err := json.Unmarshal(out.Bytes(), &value); err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out.String()}}}, value, nil
	}
	mcp.AddTool(server, &mcp.Tool{Name: "quant_snapshot", Description: "Read current paper market, indicators and risk state. Never an order."}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, map[string]any, error) {
		return invoke([]string{"snapshot"})
	})
	mcp.AddTool(server, &mcp.Tool{Name: "quant_propose", Description: "Submit a strategic proposal to the deterministic Go Hard Risk Guardian. It may reject it. Paper execution only."}, func(ctx context.Context, req *mcp.CallToolRequest, p models.AgentProposal) (*mcp.CallToolResult, map[string]any, error) {
		data, err := json.Marshal(p)
		if err != nil {
			return nil, nil, fmt.Errorf("proposal JSON: %w", err)
		}
		return invoke([]string{"propose", "--json", string(data)})
	})
	mcp.AddTool(server, &mcp.Tool{Name: "quant_panic", Description: "Persist the Kill-Switch, cancel pending paper grid levels and close paper inventory if a fresh price is available."}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, map[string]any, error) {
		return invoke([]string{"panic"})
	})
	return server
}

func compactSnapshot(s models.MarketSnapshot) map[string]any {
	round := func(v float64) float64 { return math.Round(v*10000) / 10000 }
	toF := func(d interface{ Float64() (float64, bool) }) float64 { f, _ := d.Float64(); return f }
	ta := s.Indicators
	out := map[string]any{"symbol": s.Symbol, "timestamp": s.Timestamp, "execution_mode": s.ExecutionMode, "source": s.DataSource, "price": round(toF(s.Price)), "equity": round(toF(s.EquityUSDC)), "daily_dd": round(toF(s.DailyDrawdownPct)), "regime": s.CurrentRegime, "kill_switch_active": s.KillSwitchActive, "max_leverage": toF(s.MaxLeverage), "max_risk_pct": toF(s.MaxRiskPct), "max_daily_dd": toF(s.MaxDailyDDPct), "funding8h": round(toF(s.FundingRate8hPct)), "ta": map[string]float64{"rsi14": round(ta.RSI14), "ema9": round(ta.EMA9), "ema21": round(ta.EMA21), "ema200": round(ta.EMA200), "atr14": round(ta.ATR14), "bb_width": round(ta.BBWidthPct), "volume_z": round(ta.VolumeZScore)}}
	if p := s.OpenPosition; p != nil {
		out["position"] = map[string]any{"side": p.Side, "size": round(toF(p.Size)), "sl": round(toF(p.StopLoss)), "tp": round(toF(p.TakeProfit)), "pnl": round(toF(p.UnrealizedPnL))}
	}
	return out
}
