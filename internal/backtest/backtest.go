// Package backtest is a deterministic, event-driven simulator for the strategy
// layer. It has no network or storage dependency: callers load candles, build a
// Plan for each strategy and read the Outcome.
//
// Rules that keep results honest:
//   - a decision taken on a closed bar is executed at the next bar's open;
//   - entry and exit pay taker fees plus slippage;
//   - stops are checked against the bar's high/low and gap through the stop;
//   - a position is never resized; size comes from risk and stop distance.
package backtest

import (
	"math"
	"sort"

	"quant-openbot-bot/internal/models"
)

const (
	// minStopFrac and maxStopFrac bound the stop distance used for sizing.
	minStopFrac = 0.003
	maxStopFrac = 0.10
	// atrPeriod is the ATR used for stop placement and volatility filters.
	atrPeriod = 14
)

// Options control costs and position sizing. Zero values are filled by
// withDefaults, so tests can set only the field under test.
type Options struct {
	RiskPct       float64 // risk per trade, percent of equity
	MaxLeverage   float64 // cap on notional/equity
	FeeRate       float64 // taker fee per side, fraction of notional
	Slippage      float64 // adverse price move per side, fraction of price
	InitialEquity float64 // starting equity
	BarsPerYear   float64 // used to annualize Sharpe
}

// DefaultOptions returns conservative perp costs for a timeframe.
func DefaultOptions(tf string) Options {
	bpy := 24 * 365.0
	switch tf {
	case "4h":
		bpy = 6 * 365.0
	case "1d":
		bpy = 365.0
	}
	return Options{
		RiskPct:       1,
		MaxLeverage:   3,
		FeeRate:       0.0005,
		Slippage:      0.0002,
		InitialEquity: 10000,
		BarsPerYear:   bpy,
	}
}

func (o Options) withDefaults() Options {
	d := DefaultOptions("1h")
	if o.RiskPct <= 0 {
		o.RiskPct = d.RiskPct
	}
	if o.MaxLeverage <= 0 {
		o.MaxLeverage = d.MaxLeverage
	}
	if o.FeeRate < 0 {
		o.FeeRate = d.FeeRate
	}
	if o.Slippage < 0 {
		o.Slippage = d.Slippage
	}
	if o.InitialEquity <= 0 {
		o.InitialEquity = d.InitialEquity
	}
	if o.BarsPerYear <= 0 {
		o.BarsPerYear = d.BarsPerYear
	}
	return o
}

// Plan is a strategy's full decision series. Target[i] is the desired exposure
// after bar i closes: 1 long, -1 short, 0 flat. StopFrac[i] is the stop distance
// as a fraction of price for an entry decided on bar i.
type Plan struct {
	Name     string
	Target   []int
	StopFrac []float64
}

// Strategy turns candles into a Plan. Implementations must not look past the
// bar they are deciding on.
type Strategy interface {
	Name() string
	Plan([]models.Candle) Plan
}

// Trade is one round trip, net of both fees.
type Trade struct {
	Dir       int     `json:"dir"`
	Entry     float64 `json:"entry"`
	Exit      float64 `json:"exit"`
	EntryTime int64   `json:"entry_time"`
	ExitTime  int64   `json:"exit_time"`
	Size      float64 `json:"size"`
	Notional  float64 `json:"notional"`
	PnL       float64 `json:"pnl"`
	ReturnPct float64 `json:"return_pct"`
	Bars      int     `json:"bars"`
	Reason    string  `json:"reason"`
}

// Outcome is the measured result of one simulation.
type Outcome struct {
	FinalEquity  float64 `json:"final_equity"`
	ReturnPct    float64 `json:"return_pct"`
	BuyHoldPct   float64 `json:"buy_hold_pct"`
	MaxDDPct     float64 `json:"max_dd_pct"`
	Sharpe       float64 `json:"sharpe"`
	Trades       int     `json:"trades"`
	WinRatePct   float64 `json:"win_rate_pct"`
	ProfitFactor float64 `json:"profit_factor"`
	ExposurePct  float64 `json:"exposure_pct"`
	AvgTradePct  float64 `json:"avg_trade_pct"`
}

type position struct {
	dir       int
	entry     float64
	size      float64
	notional  float64
	stop      float64
	entryFee  float64
	entryTime int64
	openedBar int
}

// Simulate runs one plan over one candle series and returns its metrics.
func Simulate(bars []models.Candle, plan Plan, options Options) Outcome {
	out, _ := Run(bars, plan, options)
	return out
}

// Run is Simulate plus the round trips, for reports that need them.
func Run(bars []models.Candle, plan Plan, options Options) (Outcome, []Trade) {
	o := options.withDefaults()
	out := Outcome{FinalEquity: o.InitialEquity}
	if len(bars) < 2 {
		return out, nil
	}
	out.BuyHoldPct = (bars[len(bars)-1].Close/bars[0].Close - 1) * 100

	equity := o.InitialEquity
	peak := equity
	prev := equity
	trades := make([]Trade, 0, 32)
	rets := make([]float64, 0, len(bars))
	var pos *position
	exposed := 0

	closePos := func(raw float64, ts int64, bar int, reason string) {
		dir := float64(pos.dir)
		exit := raw * (1 - dir*o.Slippage)
		notional := exit * pos.size
		gross := dir * (exit - pos.entry) * pos.size
		exitFee := notional * o.FeeRate
		pnl := gross - exitFee - pos.entryFee
		equity += pnl
		t := Trade{
			Dir: pos.dir, Entry: pos.entry, Exit: exit, EntryTime: pos.entryTime,
			ExitTime: ts, Size: pos.size, Notional: pos.notional, PnL: pnl,
			ReturnPct: pnl / pos.notional * 100, Bars: bar - pos.openedBar, Reason: reason,
		}
		trades = append(trades, t)
		pos = nil
	}
	openPos := func(dir int, raw float64, ts int64, stopFrac float64, bar int) bool {
		if stopFrac <= 0 || raw <= 0 {
			return false
		}
		riskUSD := equity * o.RiskPct / 100
		notional := riskUSD / stopFrac
		if capNotional := equity * o.MaxLeverage; notional > capNotional {
			notional = capNotional
		}
		if notional <= 0 {
			return false
		}
		entry := raw * (1 + float64(dir)*o.Slippage)
		fee := notional * o.FeeRate
		equity -= fee
		pos = &position{
			dir: dir, entry: entry, size: notional / entry, notional: notional,
			entryFee: fee, entryTime: ts, openedBar: bar,
		}
		if dir > 0 {
			pos.stop = entry * (1 - stopFrac)
		} else {
			pos.stop = entry * (1 + stopFrac)
		}
		return true
	}
	// stopHit reports the fill for a stop touched inside the bar. A gap through
	// the stop fills at the open, which is worse than the stop price.
	stopHit := func(b models.Candle) (float64, bool) {
		if pos.dir > 0 {
			if b.Low <= pos.stop {
				return math.Min(b.Open, pos.stop), true
			}
		} else if b.High >= pos.stop {
			return math.Max(b.Open, pos.stop), true
		}
		return 0, false
	}

	for i, b := range bars {
		stopped := false
		if pos != nil {
			if raw, hit := stopHit(b); hit {
				closePos(raw, b.Timestamp, i, "stop")
				stopped = true
			}
		}
		// A stop-out blocks a new entry on the same bar: the strategy did not
		// get a fresh decision since the stop was hit.
		if i > 0 && plan.Target != nil && !stopped {
			want := plan.Target[i-1]
			if pos != nil && want != pos.dir {
				closePos(b.Open, b.Timestamp, i, "signal")
			}
			if pos == nil && want != 0 {
				openPos(want, b.Open, b.Timestamp, plan.StopFrac[i-1], i)
				if pos != nil {
					if raw, hit := stopHit(b); hit {
						closePos(raw, b.Timestamp, i, "stop")
					}
				}
			}
		}
		mtm := equity
		if pos != nil {
			mtm += float64(pos.dir) * (b.Close - pos.entry) * pos.size
			exposed++
		}
		if mtm > peak {
			peak = mtm
		}
		if peak > 0 {
			if dd := (peak - mtm) / peak * 100; dd > out.MaxDDPct {
				out.MaxDDPct = dd
			}
		}
		rets = append(rets, mtm/prev-1)
		prev = mtm
	}
	if pos != nil {
		last := bars[len(bars)-1]
		closePos(last.Close, last.Timestamp, len(bars)-1, "end")
	}

	out.FinalEquity = equity
	out.ReturnPct = (equity/o.InitialEquity - 1) * 100
	out.Trades = len(trades)
	out.ExposurePct = float64(exposed) / float64(len(bars)) * 100
	if len(trades) > 0 {
		var wins, losses, sumRet float64
		for _, t := range trades {
			sumRet += t.ReturnPct
			if t.PnL > 0 {
				wins += t.PnL
			} else {
				losses -= t.PnL
			}
		}
		out.WinRatePct = float64(countWins(trades)) / float64(len(trades)) * 100
		if losses > 0 {
			out.ProfitFactor = wins / losses
		} else if wins > 0 {
			// No losing trade: capped so the value stays JSON-encodable.
			out.ProfitFactor = 999
		}
		out.AvgTradePct = sumRet / float64(len(trades))
	}
	out.Sharpe = sharpe(rets, o.BarsPerYear)
	return out, trades
}

func countWins(trades []Trade) int {
	n := 0
	for _, t := range trades {
		if t.PnL > 0 {
			n++
		}
	}
	return n
}

func sharpe(rets []float64, barsPerYear float64) float64 {
	if len(rets) < 2 {
		return 0
	}
	var sum float64
	for _, r := range rets {
		sum += r
	}
	mean := sum / float64(len(rets))
	var varSum float64
	for _, r := range rets {
		d := r - mean
		varSum += d * d
	}
	sd := math.Sqrt(varSum / float64(len(rets)-1))
	if sd == 0 || math.IsNaN(sd) {
		return 0
	}
	return mean / sd * math.Sqrt(barsPerYear)
}

// Slice returns bars[from:to] with bounds clamped, for segmenting IS/OOS.
func Slice(bars []models.Candle, from, to int) []models.Candle {
	if from < 0 {
		from = 0
	}
	if to > len(bars) {
		to = len(bars)
	}
	if from >= to {
		return nil
	}
	return bars[from:to]
}

// SortBars orders candles oldest first and drops duplicates.
func SortBars(bars []models.Candle) []models.Candle {
	out := append([]models.Candle(nil), bars...)
	sort.Slice(out, func(i, j int) bool { return out[i].Timestamp < out[j].Timestamp })
	dedup := out[:0]
	for _, b := range out {
		if n := len(dedup); n > 0 && dedup[n-1].Timestamp == b.Timestamp {
			// Keep the last value seen for a timestamp.
			dedup[n-1] = b
			continue
		}
		dedup = append(dedup, b)
	}
	return dedup
}
