package microstructure

import (
	"fmt"
	"math"
	"net/http"
	"time"

	"quant-openbot-bot/internal/models"
)

// Type aliases referencing canonical definitions in internal/models.
type DepthLevel = models.DepthLevel
type OrderBookImbalance = models.OrderBookImbalance
type MicrostructureMetrics = models.MicrostructureMetrics

// Inspector fetches and calculates microstructure data.
type Inspector struct {
	client *http.Client
}

// NewInspector creates a microstructure inspector.
func NewInspector() *Inspector {
	return &Inspector{
		client: &http.Client{Timeout: 3 * time.Second},
	}
}

// CalculateCVD computes Cumulative Volume Delta from candle volume approximations or tick flows.
func CalculateCVD(bars []models.Candle) (float64, float64) {
	if len(bars) == 0 {
		return 0, 0
	}
	cvdTotal := 0.0
	cvd1H := 0.0

	// Estimate delta: (Close - Low) - (High - Close) / (High - Low) * Volume
	for i, b := range bars {
		rng := b.High - b.Low
		if rng <= 0 {
			continue
		}
		buyingPressure := (b.Close - b.Low) / rng
		sellingPressure := (b.High - b.Close) / rng
		delta := (buyingPressure - sellingPressure) * b.Volume
		cvdTotal += delta
		if i >= len(bars)-4 {
			cvd1H += delta
		}
	}
	return cvd1H, cvdTotal
}

// ComputeBookImbalance parses bids and asks to determine depth and imbalance.
func ComputeBookImbalance(bids, asks []DepthLevel, midPrice float64) OrderBookImbalance {
	out := OrderBookImbalance{}
	if len(bids) == 0 || len(asks) == 0 || midPrice <= 0 {
		return out
	}

	bestBid := bids[0].Price
	bestAsk := asks[0].Price
	if bestAsk > bestBid && midPrice > 0 {
		out.SpreadBps = ((bestAsk - bestBid) / midPrice) * 10000.0
	}

	calcDepth := func(distPct float64) (float64, float64) {
		bidSum := 0.0
		askSum := 0.0
		minBid := midPrice * (1.0 - distPct/100.0)
		maxAsk := midPrice * (1.0 + distPct/100.0)

		for _, b := range bids {
			if b.Price >= minBid {
				bidSum += b.Price * b.Size
			}
		}
		for _, a := range asks {
			if a.Price <= maxAsk {
				askSum += a.Price * a.Size
			}
		}
		return bidSum, askSum
	}

	b01, a01 := calcDepth(0.1)
	if (b01 + a01) > 0 {
		out.Imbalance01Pct = (b01 - a01) / (b01 + a01) * 100.0
	}

	b05, a05 := calcDepth(0.5)
	out.BidDepthUSD05 = b05
	out.AskDepthUSD05 = a05
	if (b05 + a05) > 0 {
		out.Imbalance05Pct = (b05 - a05) / (b05 + a05) * 100.0
	}

	b10, a10 := calcDepth(1.0)
	if (b10 + a10) > 0 {
		out.Imbalance10Pct = (b10 - a10) / (b10 + a10) * 100.0
	}

	return out
}

// EvaluateMicrostructureGates validates the mandatory order execution safety gates.
func EvaluateMicrostructureGates(m *MicrostructureMetrics, side string, proposedNotional float64) (bool, string) {
	if m == nil {
		return false, "métricas de microestrutura indisponíveis"
	}

	// Gate 1: Spread <= 5.0 bps
	m.GateSpreadPass = (m.SpreadBps <= 5.0)
	if !m.GateSpreadPass {
		return false, fmt.Sprintf("spread excessivo (%.2f bps > 5.00 bps)", m.SpreadBps)
	}

	// Gate 2: Depth within 0.5% >= 3x proposed notional
	requiredDepth := proposedNotional * 3.0
	availableDepth := m.OrderBook.AskDepthUSD05
	if side == "SHORT" {
		availableDepth = m.OrderBook.BidDepthUSD05
	}
	m.GateDepthPass = (availableDepth >= requiredDepth)
	if !m.GateDepthPass && proposedNotional > 0 {
		return false, fmt.Sprintf("liquidez insuficiente no livro: depth $%.2f < $%.2f (3x notional)", availableDepth, requiredDepth)
	}

	// Gate 3: CVD Alignment (no LONG if CVD 1H has severe negative divergence, no SHORT if CVD 1H strong positive)
	m.GateCVDAligned = true
	if side == "LONG" && m.CVD1H < 0 && math.Abs(m.CVD1H) > 1000.0 {
		m.GateCVDAligned = false
		return false, "divergência de CVD: volume de venda agressivo no book de 1H"
	} else if side == "SHORT" && m.CVD1H > 0 && m.CVD1H > 1000.0 {
		m.GateCVDAligned = false
		return false, "divergência de CVD: volume de compra agressivo no book de 1H"
	}

	return true, "APROVADO: Microestrutura favorável à execução"
}
