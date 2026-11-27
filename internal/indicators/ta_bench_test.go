package indicators

import (
	"github.com/shopspring/decimal"
	"context"
	"math"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
	"testing"
)

var benchmarkResult models.ProposalResult

func benchmarkCycle(b *testing.B) {
	candles := make([]models.Candle, 250)
	for i := range candles {
		v := 100 + math.Sin(float64(i)/10)
		candles[i] = models.Candle{Open: v, High: v + 1, Low: v - 1, Close: v, Volume: 100 + float64(i%9)}
	}
	cfg := config.Config{MaxLeverage: 3, MaxRiskPct: 0.75, MaxDailyDDPct: 3}
	state := models.SystemState{TradingEnabled: true}
	p := models.AgentProposal{Symbol: "BTC-USDC", ProposedAction: "OPEN_LONG", Leverage: decimal.NewFromInt(2), RiskPct: decimal.RequireFromString("0.75"), SLATRMult: decimal.NewFromInt(1), TPATRMult: decimal.NewFromInt(2)}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ta := ComputeAll(candles, 100)
		snap := models.MarketSnapshot{Symbol: p.Symbol, Price: decimal.NewFromInt(100), EquityUSDC: decimal.NewFromInt(1000), Indicators: ta}
		benchmarkResult = risk.Evaluate(context.Background(), cfg, state, models.DailyMetrics{}, snap, p)
	}
}
func BenchmarkIndicatorsAndGuardian(b *testing.B) { benchmarkCycle(b) }
func TestProcessingBudget(t *testing.T) {
	result := testing.Benchmark(benchmarkCycle)
	t.Logf("250 candles + guardian: %d ns/op, %d allocs/op", result.NsPerOp(), result.AllocsPerOp())
	if !benchmarkResult.Approved {
		t.Fatal("benchmark did not exercise an accepted proposal")
	}
	if result.NsPerOp() >= 1000000 {
		t.Fatalf("sub-millisecond average budget exceeded: %d ns/op", result.NsPerOp())
	}
}
