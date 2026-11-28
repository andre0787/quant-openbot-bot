package backtest

import (
	"math"
	"sort"
	"time"
)

// FundingArbConfig holds parameters for cross-venue funding rate arbitrage.
// Funding rates are percentages and use float64 for comparison/signal generation.
// Any notional/PnL calculation downstream must use shopspring/decimal.
type FundingArbConfig struct {
	MinSpreadBps    float64 // minimum funding rate spread between venues to enter (bps)
	ExitSpreadBps   float64 // spread threshold to close position (bps)
	MaxPositionUSD  float64 // max notional per leg
	LookbackPeriods int     // number of funding periods for z-score calculation
	ZScoreEntry     float64 // minimum z-score of spread to enter
	MaxHoldPeriods  int     // maximum funding periods to hold before forced exit
	FeeRateBps      float64 // round-trip fee per leg in bps (entry + exit)
	MinYieldRatio   float64 // projected yield must exceed this multiple of total friction
}

// DefaultFundingArbConfig returns conservative defaults calibrated for 8h funding intervals.
// P5-9 adjustments: MinYieldRatio reduced to 2.0 (delta-neutral justifies lower threshold),
// MaxHoldPeriods increased to 30 (~10 days at 3 settlements/day).
func DefaultFundingArbConfig() FundingArbConfig {
	return FundingArbConfig{
		MinSpreadBps:    3.0,
		ExitSpreadBps:   0.5,
		MaxPositionUSD:  500.0,
		LookbackPeriods: 30,
		ZScoreEntry:     1.5,
		MaxHoldPeriods:  30, // ~10 days at 3 settlements/day (P5-9: was 21)
		FeeRateBps:      4.0, // 2 bps per leg round trip
		MinYieldRatio:   2.0, // P5-9: delta-neutral justifies 2.0x (was 2.5)
	}
}

// FundingArbSignal represents a detected cross-venue funding arbitrage opportunity.
type FundingArbSignal struct {
	Symbol        string    `json:"symbol"`
	LongVenue     string    `json:"long_venue"`
	ShortVenue    string    `json:"short_venue"`
	SpreadBps     float64   `json:"spread_bps"`
	SpreadZScore  float64   `json:"spread_z_score"`
	LongRate      float64   `json:"long_rate"`
	ShortRate     float64   `json:"short_rate"`
	ExpectedYield float64   `json:"expected_yield_annual_pct"`
	Timestamp     time.Time `json:"timestamp"`
}

// DetectFundingArb compares the latest funding rates from two venues and returns
// a signal if the spread exceeds thresholds. ratesA and ratesB are historical
// funding rate series (as fractions, e.g. 0.0001 = 1 bp) for venue A and B,
// ordered oldest-first. Returns nil when conditions are not met.
func DetectFundingArb(symbol string, venueA, venueB string, ratesA, ratesB []float64, cfg FundingArbConfig) *FundingArbSignal {
	if len(ratesA) == 0 || len(ratesB) == 0 {
		return nil
	}
	rateA := ratesA[len(ratesA)-1]
	rateB := ratesB[len(ratesB)-1]

	spreadFrac := rateA - rateB
	spreadBps := math.Abs(spreadFrac) * 10000.0

	if spreadBps < cfg.MinSpreadBps {
		return nil
	}

	z := SpreadZScore(ratesA, ratesB, cfg.LookbackPeriods)
	if math.IsNaN(z) || math.Abs(z) < cfg.ZScoreEntry {
		return nil
	}

	longVenue, shortVenue := venueA, venueB
	longRate, shortRate := rateA, rateB
	if rateA > rateB {
		longVenue, shortVenue = venueB, venueA
		longRate, shortRate = rateB, rateA
	}

	yield := EstimateAnnualizedYield(spreadBps, 3) // 3 settlements per day (8h)

	return &FundingArbSignal{
		Symbol:        symbol,
		LongVenue:     longVenue,
		ShortVenue:    shortVenue,
		SpreadBps:     spreadBps,
		SpreadZScore:  z,
		LongRate:      longRate,
		ShortRate:     shortRate,
		ExpectedYield: yield,
		Timestamp:     time.Now().UTC(),
	}
}

// SpreadZScore computes the z-score of the current spread against a trailing
// window of historical spreads. Returns NaN if insufficient data.
func SpreadZScore(ratesA, ratesB []float64, lookback int) float64 {
	n := min(len(ratesA), len(ratesB))
	if n < lookback+1 || lookback < 2 {
		return math.NaN()
	}
	spreads := make([]float64, n)
	for i := 0; i < n; i++ {
		spreads[i] = ratesA[i] - ratesB[i]
	}
	current := spreads[n-1]
	hist := spreads[n-lookback-1 : n-1]
	mean := meanSlice(hist)
	var sumSq float64
	for _, v := range hist {
		d := v - mean
		sumSq += d * d
	}
	sd := math.Sqrt(sumSq / float64(len(hist)))
	if sd <= 1e-12 {
		return math.NaN()
	}
	return (current - mean) / sd
}

// EstimateAnnualizedYield converts a per-period spread in bps to an annualized
// percentage yield. periodsPerDay is typically 3 for 8h funding intervals.
func EstimateAnnualizedYield(spreadBps float64, periodsPerDay int) float64 {
	if periodsPerDay <= 0 {
		return 0
	}
	perPeriodPct := spreadBps / 100.0
	dailyPct := perPeriodPct * float64(periodsPerDay)
	return dailyPct * 365.0
}

// ShouldExit determines whether a funding arb position should be closed.
// entrySpreadBps is the spread at entry; currentSpreadBps is the current spread.
// holdPeriods counts how many funding periods the position has been held.
// entrySign is the sign of the spread at entry (+1 or -1).
func ShouldExit(currentSpreadBps, entrySpreadBps float64, holdPeriods int, currentSign int, entrySign int, cfg FundingArbConfig) bool {
	if currentSpreadBps <= cfg.ExitSpreadBps {
		return true
	}
	if holdPeriods >= cfg.MaxHoldPeriods {
		return true
	}
	if entrySign != 0 && currentSign != 0 && currentSign != entrySign {
		return true
	}
	return false
}

// VenueFriction holds asymmetric friction parameters per venue.
// P5-9: allows different fee rates for each leg of the arb.
type VenueFriction struct {
	Venue       string  `json:"venue"`
	EntryFeeBps float64 `json:"entry_fee_bps"`
	ExitFeeBps  float64 `json:"exit_fee_bps"`
}

// DefaultVenueFrictions returns typical friction values for supported venues.
// OKX: 0.12% (12 bps) per side; Lighter: 0.10% (10 bps) per side.
func DefaultVenueFrictions() map[string]VenueFriction {
	return map[string]VenueFriction{
		"okx":     {Venue: "okx", EntryFeeBps: 12.0, ExitFeeBps: 12.0},
		"lighter": {Venue: "lighter", EntryFeeBps: 10.0, ExitFeeBps: 10.0},
		"paper":   {Venue: "paper", EntryFeeBps: 14.0, ExitFeeBps: 14.0},
	}
}

// AsymmetricFrictionBps computes total round-trip friction for two specific venues.
// Each venue may have different entry and exit fees.
func AsymmetricFrictionBps(longVenue, shortVenue string, frictions map[string]VenueFriction) float64 {
	longF, longOK := frictions[longVenue]
	shortF, shortOK := frictions[shortVenue]

	var total float64
	if longOK {
		total += longF.EntryFeeBps + longF.ExitFeeBps
	} else {
		total += 4.0 // fallback to default
	}
	if shortOK {
		total += shortF.EntryFeeBps + shortF.ExitFeeBps
	} else {
		total += 4.0 // fallback to default
	}
	return total
}

// PassesAsymmetricReturnCostGate checks return/cost gate with venue-specific friction.
func PassesAsymmetricReturnCostGate(spreadBps float64, longVenue, shortVenue string, yieldRatio float64, frictions map[string]VenueFriction) bool {
	friction := AsymmetricFrictionBps(longVenue, shortVenue, frictions)
	if friction <= 0 {
		return true
	}
	return spreadBps >= friction*yieldRatio
}

// RollingMeanSpread computes the simple moving average of the spread over the
// last `period` values. Used for mean-reversion signal on funding spread.
// Returns NaN if insufficient data.
func RollingMeanSpread(ratesA, ratesB []float64, period int) float64 {
	n := min(len(ratesA), len(ratesB))
	if n < period || period <= 0 {
		return math.NaN()
	}
	var sum float64
	for i := n - period; i < n; i++ {
		sum += math.Abs(ratesA[i]-ratesB[i]) * 10000.0
	}
	return sum / float64(period)
}

// SpreadMeanReversionSignal returns true when the current spread deviates from
// its rolling mean by more than thresholdBps, indicating a mean-reversion opportunity.
// direction: +1 if current > mean (expecting convergence down), -1 if current < mean.
func SpreadMeanReversionSignal(currentSpreadBps, rollingMeanBps, thresholdBps float64) (bool, int) {
	if math.IsNaN(rollingMeanBps) || thresholdBps <= 0 {
		return false, 0
	}
	deviation := currentSpreadBps - rollingMeanBps
	if deviation > thresholdBps {
		return true, 1 // spread above mean, expect reversion down
	}
	if deviation < -thresholdBps {
		return true, -1 // spread below mean, expect reversion up
	}
	return false, 0
}

// FrictionBps returns the total round-trip friction in bps for both legs.
func FrictionBps(cfg FundingArbConfig) float64 {
	return cfg.FeeRateBps * 2 // entry + exit for both legs
}

// PassesReturnCostGate checks AGENTS.md rule: projected return >= 2.5x total friction.
func PassesReturnCostGate(spreadBps float64, cfg FundingArbConfig) bool {
	friction := FrictionBps(cfg)
	if friction <= 0 {
		return true
	}
	return spreadBps >= friction*cfg.MinYieldRatio
}

// FundingArbPlan is the output of the funding arb strategy over a series of
// funding periods. Each entry corresponds to one funding settlement.
type FundingArbPlan struct {
	Targets []int     // +1 = long A / short B, -1 = short A / long B, 0 = flat
	Spreads []float64 // spread in bps at each period
	ZScores []float64 // z-score at each period
}

// BuildFundingArbPlan generates a complete plan from aligned funding rate series.
// ratesA and ratesB must be the same length, ordered oldest-first.
func BuildFundingArbPlan(venueA, venueB string, ratesA, ratesB []float64, cfg FundingArbConfig) FundingArbPlan {
	n := min(len(ratesA), len(ratesB))
	plan := FundingArbPlan{
		Targets: make([]int, n),
		Spreads: make([]float64, n),
		ZScores: make([]float64, n),
	}
	if n == 0 {
		return plan
	}

	inPosition := false
	entrySpreadBps := 0.0
	entrySign := 0
	holdPeriods := 0

	for i := 0; i < n; i++ {
		spreadFrac := ratesA[i] - ratesB[i]
		spreadBps := math.Abs(spreadFrac) * 10000.0
		plan.Spreads[i] = spreadBps

		sign := 0
		if spreadFrac > 0 {
			sign = 1
		} else if spreadFrac < 0 {
			sign = -1
		}

		if i < cfg.LookbackPeriods+1 {
			plan.ZScores[i] = math.NaN()
			plan.Targets[i] = 0
			continue
		}

		z := SpreadZScore(ratesA[:i+1], ratesB[:i+1], cfg.LookbackPeriods)
		plan.ZScores[i] = z

		if inPosition {
			holdPeriods++
			if ShouldExit(spreadBps, entrySpreadBps, holdPeriods, sign, entrySign, cfg) {
				inPosition = false
				plan.Targets[i] = 0
				continue
			}
			plan.Targets[i] = entrySign
		} else {
			if !math.IsNaN(z) && math.Abs(z) >= cfg.ZScoreEntry &&
				spreadBps >= cfg.MinSpreadBps &&
				PassesReturnCostGate(spreadBps, cfg) {
				inPosition = true
				entrySpreadBps = spreadBps
				entrySign = sign
				holdPeriods = 0
				plan.Targets[i] = entrySign
			}
		}
	}
	return plan
}

// SortSignalsByYield sorts funding arb signals by expected annualized yield descending.
func SortSignalsByYield(signals []FundingArbSignal) {
	sort.Slice(signals, func(i, j int) bool {
		return signals[i].ExpectedYield > signals[j].ExpectedYield
	})
}