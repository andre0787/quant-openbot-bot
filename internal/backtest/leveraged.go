package backtest

import (
	"math"
	"sort"

	"quant-openbot-bot/internal/models"
)

// MarginOptions describes a fixed-margin portfolio simulation. Every entry
// locks MarginUSD of isolated margin; the notional comes from the leverage that
// keeps the liquidation price behind the stop.
type MarginOptions struct {
	MarginUSD       float64 // isolated margin locked per trade
	MaxParallel     int     // slots, i.e. positions open at the same time
	MaxLeverage     float64 // exchange cap for this symbol class
	FixedLeverage   float64 // when > 0, use this leverage and ignore the stop rule
	LiqStopMultiple float64 // liquidation distance as a multiple of the stop distance
	Maintenance     float64 // maintenance margin fraction
	MaxGrossLev     float64 // gross notional cap as a multiple of equity
	FeeRate         float64 // taker fee per side
	Slippage        float64 // adverse move per side
	InitialEquity   float64 // bankroll that absorbs the PnL
	BarsPerYear     float64
	CooldownBars    int     // bars to wait before re-entering a stopped-out symbol
	Trailing        bool    // ratchet the stop with each new close
	BreakevenR      float64 // move the stop to entry after this many R of profit (0 = off)
	TakeProfitR     float64 // scale out this many R of profit (0 = off)
	PartialFrac     float64 // fraction of the position closed at the take-profit (default 0.5)
}

// DefaultMarginOptions is the study's baseline: $10 of margin per trade, five
// slots, and a stop that sits at half the distance to liquidation.
func DefaultMarginOptions() MarginOptions {
	return MarginOptions{
		MarginUSD:       10,
		MaxParallel:     5,
		MaxLeverage:     20,
		LiqStopMultiple: 2,
		Maintenance:     0.005,
		MaxGrossLev:     10,
		FeeRate:         0.0005,
		Slippage:        0.0002,
		InitialEquity:   100,
		BarsPerYear:     24 * 365.0,
		CooldownBars:    0,
	}
}

func (o MarginOptions) withDefaults() MarginOptions {
	d := DefaultMarginOptions()
	if o.MarginUSD <= 0 {
		o.MarginUSD = d.MarginUSD
	}
	if o.MaxParallel <= 0 {
		o.MaxParallel = d.MaxParallel
	}
	if o.MaxLeverage <= 0 {
		o.MaxLeverage = d.MaxLeverage
	}
	if o.Maintenance <= 0 {
		o.Maintenance = d.Maintenance
	}
	if o.MaxGrossLev <= 0 {
		o.MaxGrossLev = d.MaxGrossLev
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
	if o.TakeProfitR > 0 && (o.PartialFrac <= 0 || o.PartialFrac >= 1) {
		o.PartialFrac = 0.5
	}
	return o
}

// StopBasedLeverage is the largest leverage whose liquidation price stays at
// least liqStopMultiple stop distances behind the entry. A position opened with
// it loses roughly 1/liqStopMultiple of its margin when the stop fills.
func StopBasedLeverage(stopFrac, liqStopMultiple, maintenance, maxLeverage float64) float64 {
	if stopFrac <= 0 || liqStopMultiple <= 0 || maxLeverage <= 0 {
		return 0
	}
	need := liqStopMultiple*stopFrac + maintenance
	if need <= 0 {
		return maxLeverage
	}
	lev := 1 / need
	if lev > maxLeverage {
		lev = maxLeverage
	}
	lev = math.Floor(lev*10) / 10
	if lev < 1 {
		lev = 1
	}
	return lev
}

// MarginTrade is one round trip of the fixed-margin portfolio. PnL is net of
// both fees; ReturnOnMarginPct is the PnL over the locked margin.
type MarginTrade struct {
	Symbol            string  `json:"symbol"`
	Dir               int     `json:"dir"`
	EntryTime         int64   `json:"entry_time"`
	ExitTime          int64   `json:"exit_time"`
	Entry             float64 `json:"entry"`
	Exit              float64 `json:"exit"`
	Stop              float64 `json:"stop"`
	Liq               float64 `json:"liq"`
	Leverage          float64 `json:"leverage"`
	Margin            float64 `json:"margin"`
	Notional          float64 `json:"notional"`
	PnL               float64 `json:"pnl"`
	ReturnOnMarginPct float64 `json:"return_on_margin_pct"`
	Bars              int     `json:"bars"`
	Reason            string  `json:"reason"`
	EntryScore        float64 `json:"entry_score"`
}

// EquityPoint is one mark-to-market sample of the portfolio curve.
type EquityPoint struct {
	Time   int64   `json:"time"`
	Equity float64 `json:"equity"`
}

// SymbolStat aggregates the trades of one instrument.
type SymbolStat struct {
	Symbol       string  `json:"symbol"`
	Trades       int     `json:"trades"`
	PnL          float64 `json:"pnl"`
	WinRatePct   float64 `json:"win_rate_pct"`
	ProfitFactor float64 `json:"profit_factor"`
	AvgLeverage  float64 `json:"avg_leverage"`
	BestPct      float64 `json:"best_pct"`
	WorstPct     float64 `json:"worst_pct"`
}

// MarginOutcome is the measured result of one portfolio run.
type MarginOutcome struct {
	InitialEquity float64       `json:"initial_equity"`
	FinalEquity   float64       `json:"final_equity"`
	PnL           float64       `json:"pnl"`
	ReturnPct     float64       `json:"return_pct"`
	MaxDDPct      float64       `json:"max_dd_pct"`
	Sharpe        float64       `json:"sharpe"`
	Sortino       float64       `json:"sortino"`
	Trades        int           `json:"trades"`
	WinRatePct    float64       `json:"win_rate_pct"`
	ProfitFactor  float64       `json:"profit_factor"`
	AvgTradePct   float64       `json:"avg_trade_pct"`
	AvgWinPct     float64       `json:"avg_win_pct"`
	AvgLossPct    float64       `json:"avg_loss_pct"`
	BestTradePct  float64       `json:"best_trade_pct"`
	WorstTradePct float64       `json:"worst_trade_pct"`
	Liquidations  int           `json:"liquidations"`
	StopExits     int           `json:"stop_exits"`
	SignalExits   int           `json:"signal_exits"`
	EndExits      int           `json:"end_exits"`
	MaxConcurrent int           `json:"max_concurrent"`
	AvgConcurrent float64       `json:"avg_concurrent"`
	AvgLeverage   float64       `json:"avg_leverage"`
	MaxLeverage   float64       `json:"max_leverage"`
	AvgNotional   float64       `json:"avg_notional"`
	TotalFees     float64       `json:"total_fees"`
	AvgHoldBars   float64       `json:"avg_hold_bars"`
	ExposurePct   float64       `json:"exposure_pct"`
	StartTime     int64         `json:"start_time"`
	EndTime       int64         `json:"end_time"`
	Bars          int           `json:"bars"`
	Equity        []EquityPoint `json:"equity_curve,omitempty"`
	PerSymbol     []SymbolStat  `json:"per_symbol,omitempty"`
}

type marginPos struct {
	sym        string
	dir        int
	entry      float64
	risk       float64 // initial distance from entry to stop, in price
	stop       float64
	liq        float64
	size       float64
	notional   float64
	margin     float64
	leverage   float64
	entryTs    int64
	openedBar  int
	entryScore float64
	tpTaken    bool
}

// RunLeveraged simulates every signal between startTs and endTs with a fixed
// margin per trade and at most MaxParallel positions. Signals are decided on a
// closed bar and executed at the next bar's open; the window starts flat.
func RunLeveraged(signals []SymbolSignals, startTs, endTs int64, options MarginOptions) (MarginOutcome, []MarginTrade) {
	o := options.withDefaults()
	out := MarginOutcome{InitialEquity: o.InitialEquity, FinalEquity: o.InitialEquity}

	index := make([]map[int64]int, len(signals))
	tsSet := map[int64]bool{}
	for i, s := range signals {
		index[i] = make(map[int64]int, len(s.Bars))
		for j, b := range s.Bars {
			index[i][b.Timestamp] = j
			if b.Timestamp >= startTs && b.Timestamp <= endTs {
				tsSet[b.Timestamp] = true
			}
		}
	}
	ts := make([]int64, 0, len(tsSet))
	for t := range tsSet {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(a, b int) bool { return ts[a] < ts[b] })
	if len(ts) < 2 {
		return out, nil
	}
	out.StartTime, out.EndTime, out.Bars = ts[0], ts[len(ts)-1], len(ts)

	bar := func(i int, t int64) (models.Candle, bool) {
		j, ok := index[i][t]
		if !ok {
			return models.Candle{}, false
		}
		return signals[i].Bars[j], true
	}
	sigIndex := func(sym string) int {
		for i := range signals {
			if signals[i].Symbol == sym {
				return i
			}
		}
		return -1
	}

	equity := o.InitialEquity
	peak := equity
	prev := equity
	var (
		positions = map[string]*marginPos{}
		trades    []MarginTrade
		rets      []float64
		fees      float64
		exposed   int
		concurSum int
		levSum    float64
		notSum    float64
		holdSum   float64
		lastStop  = map[string]int{}
	)
	out.Equity = make([]EquityPoint, 0, len(ts))
	step := 1
	if len(ts) > 2000 {
		step = len(ts) / 1500
	}

	closeAt := func(p *marginPos, raw float64, ts int64, barIdx int, reason string) {
		dir := float64(p.dir)
		exit := raw * (1 - dir*o.Slippage)
		gross := dir * (exit - p.entry) * p.size
		exitFee := exit * p.size * o.FeeRate
		entryFee := p.notional * o.FeeRate
		pnl := gross - exitFee - entryFee // reported, net of both legs
		// The entry fee was already taken from equity at fill time.
		delta := gross - exitFee
		if delta < -(p.margin - entryFee) {
			// Isolated margin: a gap through the liquidation price cannot lose
			// more than the margin that was locked.
			delta = -(p.margin - entryFee)
			pnl = -p.margin
			reason = "liquidation"
		}
		equity += delta
		fees += entryFee + exitFee
		t := MarginTrade{
			Symbol: p.sym, Dir: p.dir, EntryTime: p.entryTs, ExitTime: ts,
			Entry: p.entry, Exit: exit, Stop: p.stop, Liq: p.liq,
			Leverage: p.leverage, Margin: p.margin, Notional: p.notional,
			PnL: pnl, ReturnOnMarginPct: pnl / p.margin * 100,
			Bars: barIdx - p.openedBar, Reason: reason, EntryScore: p.entryScore,
		}
		trades = append(trades, t)
		holdSum += float64(t.Bars)
		switch reason {
		case "stop", "liquidation":
			out.StopExits++
			if reason == "liquidation" {
				out.Liquidations++
			}
			lastStop[p.sym] = barIdx
		case "end":
			out.EndExits++
		default:
			out.SignalExits++
		}
		delete(positions, p.sym)
	}

	for d, t := range ts {
		// 1. Stops and liquidations are checked against this bar's range, before
		// any new decision can act on it.
		for _, p := range positions {
			i := sigIndex(p.sym)
			if i < 0 {
				continue
			}
			b, ok := bar(i, t)
			if !ok {
				continue
			}
			if p.dir > 0 {
				if b.Open <= p.liq {
					closeAt(p, b.Open, t, d, "liquidation")
					continue
				}
				if b.Low <= p.stop {
					closeAt(p, math.Min(b.Open, p.stop), t, d, "stop")
				}
			} else {
				if b.Open >= p.liq {
					closeAt(p, b.Open, t, d, "liquidation")
					continue
				}
				if b.High >= p.stop {
					closeAt(p, math.Max(b.Open, p.stop), t, d, "stop")
				}
			}
		}

		// 1a. Move the stop to entry once the trade has earned BreakevenR.
		if o.BreakevenR > 0 {
			for _, p := range positions {
				if p.risk <= 0 {
					continue
				}
				i := sigIndex(p.sym)
				if i < 0 {
					continue
				}
				b, ok := bar(i, t)
				if !ok {
					continue
				}
				if p.dir > 0 && b.Close >= p.entry+o.BreakevenR*p.risk && p.stop < p.entry {
					p.stop = p.entry
				}
				if p.dir < 0 && b.Close <= p.entry-o.BreakevenR*p.risk && p.stop > p.entry {
					p.stop = p.entry
				}
			}
		}

		// 1c. Scale out part of the position once it has earned TakeProfitR.
		if o.TakeProfitR > 0 {
			for _, p := range positions {
				if p.tpTaken || p.risk <= 0 {
					continue
				}
				i := sigIndex(p.sym)
				if i < 0 {
					continue
				}
				b, ok := bar(i, t)
				if !ok {
					continue
				}
				tp := p.entry + float64(p.dir)*o.TakeProfitR*p.risk
				hit := false
				var fill float64
				if p.dir > 0 {
					if b.High >= tp {
						hit = true
						fill = math.Max(b.Open, tp)
					}
				} else if b.Low <= tp {
					hit = true
					fill = math.Min(b.Open, tp)
				}
				if !hit {
					continue
				}
				sizeClosed := p.size * o.PartialFrac
				notionalClosed := p.notional * o.PartialFrac
				marginFreed := p.margin * o.PartialFrac
				exit := fill * (1 - float64(p.dir)*o.Slippage)
				gross := float64(p.dir) * (exit - p.entry) * sizeClosed
				exitFee := exit * sizeClosed * o.FeeRate
				entryFee := notionalClosed * o.FeeRate
				pnl := gross - exitFee - entryFee
				equity += gross - exitFee
				fees += entryFee + exitFee
				trades = append(trades, MarginTrade{
					Symbol: p.sym, Dir: p.dir, EntryTime: p.entryTs, ExitTime: t,
					Entry: p.entry, Exit: exit, Stop: p.stop, Liq: p.liq,
					Leverage: p.leverage, Margin: marginFreed, Notional: notionalClosed,
					PnL: pnl, ReturnOnMarginPct: pnl / marginFreed * 100,
					Bars: d - p.openedBar, Reason: "take_profit", EntryScore: p.entryScore,
				})
				holdSum += float64(d - p.openedBar)
				out.SignalExits++
				p.size -= sizeClosed
				p.notional -= notionalClosed
				p.margin -= marginFreed
				p.tpTaken = true
				p.stop = p.entry // the rest rides with a breakeven stop
			}
		}

		// 1b. A trailing stop ratchets with the close, never backwards.
		if o.Trailing {
			for _, p := range positions {
				i := sigIndex(p.sym)
				if i < 0 {
					continue
				}
				b, ok := bar(i, t)
				if !ok {
					continue
				}
				j := index[i][t]
				frac := signals[i].Stop[j]
				if frac <= 0 {
					continue
				}
				if p.dir > 0 {
					if next := b.Close * (1 - frac); next > p.stop {
						p.stop = next
					}
				} else if next := b.Close * (1 + frac); next < p.stop {
					p.stop = next
				}
			}
		}

		// 2. Mark to market at the close, before new orders are placed.
		mtm := equity
		openCount := 0
		for _, p := range positions {
			i := sigIndex(p.sym)
			if i < 0 {
				continue
			}
			if b, ok := bar(i, t); ok {
				mtm += float64(p.dir) * (b.Close - p.entry) * p.size
				openCount++
			}
		}
		if openCount > 0 {
			exposed++
		}
		if openCount > out.MaxConcurrent {
			out.MaxConcurrent = openCount
		}
		concurSum += openCount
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
		if d%step == 0 || d == len(ts)-1 {
			out.Equity = append(out.Equity, EquityPoint{Time: t, Equity: mtm})
		}

		// 3. Decide for the next bar: exits first, then ranked entries.
		if d+1 >= len(ts) {
			continue
		}
		reserved := 0.0
		gross := 0.0
		closed := map[string]bool{}
		for sym, p := range positions {
			i := sigIndex(sym)
			if i < 0 {
				continue
			}
			b, ok := bar(i, t)
			if !ok {
				continue
			}
			want := signals[i].Target[index[i][t]]
			if want != p.dir {
				closed[sym] = true
				continue
			}
			reserved += p.margin
			gross += p.notional * b.Close / p.entry
		}
		type cand struct {
			i     int
			score float64
		}
		var cands []cand
		for i := range signals {
			s := signals[i]
			if closed[s.Symbol] {
				continue
			}
			if _, open := positions[s.Symbol]; open {
				continue
			}
			if _, ok := bar(i, t); !ok || s.Target[index[i][t]] == 0 {
				continue
			}
			if o.CooldownBars > 0 {
				if last, ok := lastStop[s.Symbol]; ok && d-last < o.CooldownBars {
					continue
				}
			}
			cands = append(cands, cand{i, s.Score[index[i][t]]})
		}
		sort.SliceStable(cands, func(a, b int) bool { return cands[a].score > cands[b].score })

		// Closes are executed at the next open, so their margin frees up then.
		freeSlots := o.MaxParallel - len(positions) + len(closed)
		for _, c := range cands {
			if freeSlots <= 0 {
				break
			}
			s := signals[c.i]
			j := index[c.i][t]
			stopFrac := s.Stop[j]
			if stopFrac <= 0 {
				continue
			}
			nextBar, ok := bar(c.i, ts[d+1])
			if !ok {
				continue
			}
			px := nextBar.Open
			if px <= 0 {
				continue
			}
			lev := o.FixedLeverage
			if lev <= 0 {
				lev = StopBasedLeverage(stopFrac, o.LiqStopMultiple, o.Maintenance, o.MaxLeverage)
			}
			if lev <= 0 {
				continue
			}
			margin := o.MarginUSD
			notional := margin * lev
			if equity-reserved < margin {
				continue
			}
			if gross+notional > o.InitialEquity*o.MaxGrossLev {
				continue
			}
			dir := s.Target[j]
			entry := px * (1 + float64(dir)*o.Slippage)
			p := &marginPos{
				sym: s.Symbol, dir: dir, entry: entry, size: notional / entry,
				notional: notional, margin: margin, leverage: lev,
				risk:    entry * stopFrac,
				entryTs: ts[d+1], openedBar: d + 1, entryScore: c.score,
			}
			if dir > 0 {
				p.stop = entry * (1 - stopFrac)
				p.liq = entry * (1 - (1/lev - o.Maintenance))
			} else {
				p.stop = entry * (1 + stopFrac)
				p.liq = entry * (1 + (1/lev - o.Maintenance))
			}
			// A stop must fill before the liquidation price, otherwise the
			// leverage rule is being violated.
			if (dir > 0 && p.stop <= p.liq) || (dir < 0 && p.stop >= p.liq) {
				continue
			}
			equity -= notional * o.FeeRate // entry fee is paid at the fill
			positions[p.sym] = p
			reserved += margin
			gross += notional
			levSum += lev
			notSum += notional
			freeSlots--
		}

		// 4. Execute queued closes at the next open.
		for sym := range closed {
			p := positions[sym]
			if p == nil {
				continue
			}
			i := sigIndex(sym)
			if i < 0 {
				continue
			}
			b, ok := bar(i, ts[d+1])
			if !ok {
				continue
			}
			closeAt(p, b.Open, ts[d+1], d+1, "signal")
		}
	}

	// Close what is still open at the last known price.
	for _, p := range positions {
		i := sigIndex(p.sym)
		if i < 0 {
			continue
		}
		b, ok := bar(i, ts[len(ts)-1])
		if !ok {
			continue
		}
		closeAt(p, b.Close, ts[len(ts)-1], len(ts)-1, "end")
	}

	out.FinalEquity = equity
	out.PnL = equity - o.InitialEquity
	out.ReturnPct = out.PnL / o.InitialEquity * 100
	out.Trades = len(trades)
	out.TotalFees = fees
	out.ExposurePct = float64(exposed) / float64(len(ts)) * 100
	if len(ts) > 0 {
		out.AvgConcurrent = float64(concurSum) / float64(len(ts))
	}
	if out.Trades > 0 {
		out.AvgLeverage = levSum / float64(out.Trades)
		out.AvgNotional = notSum / float64(out.Trades)
		out.AvgHoldBars = holdSum / float64(out.Trades)
		var wins, losses, sumRet float64
		winCount := 0
		out.BestTradePct = -1e9
		out.WorstTradePct = 1e9
		bySymbol := map[string][]MarginTrade{}
		for _, tr := range trades {
			sumRet += tr.ReturnOnMarginPct
			bySymbol[tr.Symbol] = append(bySymbol[tr.Symbol], tr)
			if tr.PnL > 0 {
				wins += tr.PnL
				winCount++
			} else {
				losses -= tr.PnL
			}
			if tr.ReturnOnMarginPct > out.BestTradePct {
				out.BestTradePct = tr.ReturnOnMarginPct
			}
			if tr.ReturnOnMarginPct < out.WorstTradePct {
				out.WorstTradePct = tr.ReturnOnMarginPct
			}
			if tr.Leverage > out.MaxLeverage {
				out.MaxLeverage = tr.Leverage
			}
		}
		out.AvgTradePct = sumRet / float64(out.Trades)
		out.WinRatePct = float64(winCount) / float64(out.Trades) * 100
		if losses > 0 {
			out.ProfitFactor = wins / losses
		} else if wins > 0 {
			out.ProfitFactor = 999
		}
		// Average win and loss, as a share of the margin.
		var wSum, lSum float64
		var wN, lN int
		for _, tr := range trades {
			if tr.PnL > 0 {
				wSum += tr.ReturnOnMarginPct
				wN++
			} else {
				lSum += tr.ReturnOnMarginPct
				lN++
			}
		}
		if wN > 0 {
			out.AvgWinPct = wSum / float64(wN)
		}
		if lN > 0 {
			out.AvgLossPct = lSum / float64(lN)
		}
		out.PerSymbol = symbolStats(bySymbol)
	}
	out.Sharpe = sharpe(rets, o.BarsPerYear)
	out.Sortino = sortino(rets, o.BarsPerYear)
	return out, trades
}

func sortino(rets []float64, barsPerYear float64) float64 {
	if len(rets) < 2 {
		return 0
	}
	var sum float64
	for _, r := range rets {
		sum += r
	}
	mean := sum / float64(len(rets))
	var down float64
	var n int
	for _, r := range rets {
		if r < 0 {
			down += r * r
			n++
		}
	}
	if n == 0 {
		return 0
	}
	sd := math.Sqrt(down / float64(n))
	if sd == 0 || math.IsNaN(sd) {
		return 0
	}
	return mean / sd * math.Sqrt(barsPerYear)
}

func symbolStats(bySymbol map[string][]MarginTrade) []SymbolStat {
	out := make([]SymbolStat, 0, len(bySymbol))
	for sym, trades := range bySymbol {
		st := SymbolStat{Symbol: sym, Trades: len(trades), BestPct: -1e9, WorstPct: 1e9}
		var wins, losses, levSum float64
		for _, tr := range trades {
			st.PnL += tr.PnL
			if tr.PnL > 0 {
				wins += tr.PnL
			} else {
				losses -= tr.PnL
			}
			levSum += tr.Leverage
			if tr.ReturnOnMarginPct > st.BestPct {
				st.BestPct = tr.ReturnOnMarginPct
			}
			if tr.ReturnOnMarginPct < st.WorstPct {
				st.WorstPct = tr.ReturnOnMarginPct
			}
		}
		st.WinRatePct = winRate(trades)
		if losses > 0 {
			st.ProfitFactor = wins / losses
		} else if wins > 0 {
			st.ProfitFactor = 999
		}
		if st.Trades > 0 {
			st.AvgLeverage = levSum / float64(st.Trades)
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PnL > out[j].PnL })
	return out
}

func winRate(trades []MarginTrade) float64 {
	if len(trades) == 0 {
		return 0
	}
	n := 0
	for _, tr := range trades {
		if tr.PnL > 0 {
			n++
		}
	}
	return float64(n) / float64(len(trades)) * 100
}
