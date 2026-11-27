package microstructure

import (
	"testing"
	"time"

	"quant-openbot-bot/internal/models"
)

func TestComputeBookImbalance(t *testing.T) {
	bids := []DepthLevel{
		{Price: 100.0, Size: 10.0}, // $1000
		{Price: 99.8, Size: 20.0},  // $1996
	}
	asks := []DepthLevel{
		{Price: 100.02, Size: 5.0}, // $500.10
		{Price: 100.2, Size: 10.0}, // $1002
	}

	imb := ComputeBookImbalance(bids, asks, 100.01)
	if imb.SpreadBps <= 0 || imb.SpreadBps > 5.0 {
		t.Fatalf("unexpected spread: %f bps", imb.SpreadBps)
	}

	if imb.BidDepthUSD05 <= imb.AskDepthUSD05 {
		t.Fatalf("expected bid depth to exceed ask depth, got bid=%f ask=%f", imb.BidDepthUSD05, imb.AskDepthUSD05)
	}
	if imb.Imbalance05Pct <= 0 {
		t.Fatalf("expected positive imbalance, got %f", imb.Imbalance05Pct)
	}
}

func TestEvaluateMicrostructureGates(t *testing.T) {
	metrics := &MicrostructureMetrics{
		Symbol:    "BTC-USDT-SWAP",
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		SpreadBps: 2.1,
		CVD1H:     150.0,
		OrderBook: OrderBookImbalance{
			AskDepthUSD05: 50000.0,
			BidDepthUSD05: 60000.0,
		},
	}

	// Case 1: Pass
	pass, msg := EvaluateMicrostructureGates(metrics, "LONG", 100.0)
	if !pass {
		t.Fatalf("expected gates to pass, got: %s", msg)
	}

	// Case 2: Spread too wide (> 5.0 bps)
	metrics.SpreadBps = 7.5
	pass, _ = EvaluateMicrostructureGates(metrics, "LONG", 100.0)
	if pass {
		t.Fatalf("expected spread gate to reject when spread is 7.5 bps")
	}

	// Case 3: CVD Divergence
	metrics.SpreadBps = 2.0
	metrics.CVD1H = -2500.0
	pass, _ = EvaluateMicrostructureGates(metrics, "LONG", 100.0)
	if pass {
		t.Fatalf("expected CVD gate to reject buying into negative CVD divergence")
	}
}

func TestCalculateCVD(t *testing.T) {
	bars := []models.Candle{
		{Open: 100, High: 105, Low: 99, Close: 104, Volume: 1000}, // Bullish bar
		{Open: 104, High: 106, Low: 101, Close: 102, Volume: 800}, // Bearish bar
	}
	cvd1H, cvdTotal := CalculateCVD(bars)
	if cvdTotal == 0 {
		t.Fatalf("expected non-zero CVD")
	}
	_ = cvd1H
}
