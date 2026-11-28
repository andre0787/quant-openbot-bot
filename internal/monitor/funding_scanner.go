package monitor

import (
	"context"

	"quant-openbot-bot/internal/backtest"
)

// FundingRateFetcher fetches historical funding rates for a symbol from one venue.
type FundingRateFetcher interface {
	FetchFundingHistory(ctx context.Context, symbol string, limit int) ([]float64, error)
}

// ScanFundingArbOpportunities checks all provided symbols across two venues and
// returns actionable funding arbitrage signals sorted by expected yield.
// Both fetchers must return aligned rate series (oldest-first, same length).
func ScanFundingArbOpportunities(
	ctx context.Context,
	symbols []string,
	fetcherA FundingRateFetcher,
	fetcherB FundingRateFetcher,
	venueA, venueB string,
	cfg backtest.FundingArbConfig,
) ([]backtest.FundingArbSignal, error) {
	var signals []backtest.FundingArbSignal
	for _, sym := range symbols {
		ratesA, errA := fetcherA.FetchFundingHistory(ctx, sym, cfg.LookbackPeriods+5)
		if errA != nil || len(ratesA) < cfg.LookbackPeriods+1 {
			continue
		}
		ratesB, errB := fetcherB.FetchFundingHistory(ctx, sym, cfg.LookbackPeriods+5)
		if errB != nil || len(ratesB) < cfg.LookbackPeriods+1 {
			continue
		}
		sig := backtest.DetectFundingArb(sym, venueA, venueB, ratesA, ratesB, cfg)
		if sig != nil && backtest.PassesReturnCostGate(sig.SpreadBps, cfg) {
			signals = append(signals, *sig)
		}
	}
	backtest.SortSignalsByYield(signals)
	return signals, nil
}