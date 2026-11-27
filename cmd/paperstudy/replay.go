package main

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"quant-openbot-bot/internal/monitor"
	"quant-openbot-bot/internal/papertrader"
)

type group struct {
	Capital   float64
	Peak      float64
	MaxDD     float64
	Mark      float64
	Series    map[string]float64
	Realized  float64
	Open      int
	Trades    map[string]float64
	Completed map[string]bool
}

func newGroup() *group {
	return &group{Series: map[string]float64{}, Trades: map[string]float64{}, Completed: map[string]bool{}}
}

func book(strategy string) string {
	if strategy == "ETH Alavancado" {
		return "eth"
	}
	return "directional"
}

type groups struct {
	total      *group
	books      map[string]*group
	assets     map[string]*group
	strategies map[string]*group
}

func (g groups) matching(symbol, strategy string) []*group {
	add := func(groups map[string]*group, key string) *group {
		if groups[key] == nil {
			groups[key] = newGroup()
		}
		return groups[key]
	}
	return []*group{g.total, add(g.books, book(strategy)), add(g.assets, symbol), add(g.strategies, strategy)}
}

func (g groups) all() []*group {
	items := []*group{g.total}
	for _, set := range []map[string]*group{g.books, g.assets, g.strategies} {
		for _, item := range set {
			items = append(items, item)
		}
	}
	return items
}

type signalStamp struct {
	signal monitor.Signal
	at     time.Time
}

func choose(snapshot monitor.Snapshot, v variant, queued map[string][]signalStamp) monitor.Snapshot {
	assets := make([]monitor.Asset, 0, len(snapshot.Assets))
	for _, asset := range snapshot.Assets {
		readings := make([]monitor.Reading, 0, len(asset.Readings))
		for _, r := range asset.Readings {
			var fresh []monitor.Signal
			for _, s := range r.Signals {
				if v.Book != "" && book(s.Strategy) != v.Book {
					continue
				}
				if v.NoSweep && strings.Contains(s.Strategy, "Liquidity Sweep") {
					continue
				}
				fresh = append(fresh, s)
			}
			if v.Confirm {
				key := asset.Symbol + "/" + r.Timeframe
				var next []signalStamp
				for _, s := range fresh {
					next = append(next, signalStamp{s, r.ClosedAt})
				}
				fresh = nil
				if r.Status == "Avaliado" {
					step, _ := time.ParseDuration(strings.ToLower(r.Timeframe))
					for _, candidate := range queued[key] {
						s := candidate.signal
						if candidate.at.Add(step).Equal(r.ClosedAt) && ((s.Side == "LONG" && r.ClosePrice > s.ReferencePrice) ||
							(s.Side == "SHORT" && r.ClosePrice < s.ReferencePrice)) {
							fresh = append(fresh, s)
						}
					}
				}
				queued[key] = next
			}
			r.Signals = fresh
			readings = append(readings, r)
		}
		asset.Readings = readings
		assets = append(assets, asset)
	}
	snapshot.Assets = assets
	return snapshot
}

type accountSpec struct {
	Name                 string
	Capital              float64
	Symbols              []string
	Strategies           []string
	HistoricalETHCeiling float64
}

type replayAccount struct {
	spec        accountSpec
	portfolio   *papertrader.Portfolio
	result      *group
	positions   map[string]struct{ symbol, strategy string }
	tradeCursor int
	cashCursor  int
}

func replay(cfg config, samples []point, v variant, from, to time.Time, costs int) (result, error) {
	return replayAccounts(cfg, samples, v, from, to, costs, []accountSpec{{Capital: cfg.Cash}})
}

func replayAccounts(cfg config, samples []point, v variant, from, to time.Time, costs int, specs []accountSpec) (result, error) {
	g := groups{newGroup(), map[string]*group{}, map[string]*group{}, map[string]*group{}}
	accounts := make([]replayAccount, 0, len(specs))
	accountGroups := make(map[string]*group)
	for _, spec := range specs {
		p := papertrader.NewPortfolioAt(from)
		p.InitialEquity, p.CurrentEquity, p.CashBalance = spec.Capital, spec.Capital, spec.Capital
		p.DailyStats.StartingEquity = spec.Capital
		p.FeeRate, p.Slippage = cfg.Fee*float64(costs), cfg.Slippage*float64(costs)
		p.ETHLeverageCap, p.StopCooldown, p.ReplayExitPolicy = v.ETHCap, time.Duration(v.CooldownHours)*time.Hour, v.ExitPolicy
		p.ReplayETHLeverageCeiling = spec.HistoricalETHCeiling
		account := replayAccount{spec: spec, portfolio: p, positions: make(map[string]struct{ symbol, strategy string })}
		if spec.Name != "" {
			account.result = newGroup()
			account.result.Capital = spec.Capital
			accountGroups[spec.Name] = account.result
		}
		accounts = append(accounts, account)
	}
	allGroups := func() []*group {
		items := g.all()
		for _, account := range accounts {
			if account.result != nil {
				items = append(items, account.result)
			}
		}
		return items
	}
	queued := make(map[string][]signalStamp)
	var days []string
	overlap, simultaneousETH := 0, 0
	var trades []papertrader.ClosedTrade
	var funding []papertrader.CashEvent
	for _, sample := range samples {
		if sample.at.Before(from) || !sample.at.Before(to) {
			continue
		}
		snapshot := choose(sample.snapshot, v, queued)
		if len(accounts) == 1 {
			p := accounts[0].portfolio
			for _, asset := range snapshot.Assets {
				if pos := p.Positions[asset.Symbol]; asset.Symbol == "ETH-USDT-SWAP" && pos != nil {
					for _, reading := range asset.Readings {
						for _, s := range reading.Signals {
							if book(s.Strategy) != book(pos.Strategy) {
								overlap++
							}
						}
					}
				}
			}
		}

		for i := range accounts {
			account := &accounts[i]
			p := account.portfolio
			if _, err := papertrader.SyncPaper(context.Background(), snapshot, p, sample.at, account.spec.Symbols, account.spec.Strategies); err != nil {
				return result{}, fmt.Errorf("%s/%s at %s: %w", v.Name, account.spec.Name, sample.at, err)
			}
			for _, pos := range p.Positions {
				account.positions[pos.ID] = struct{ symbol, strategy string }{pos.Symbol, pos.Strategy}
			}
			for _, trade := range p.ClosedTrades[account.tradeCursor:] {
				items := g.matching(trade.Symbol, trade.Strategy)
				if account.result != nil {
					items = append(items, account.result)
				}
				if account.spec.Name != "" {
					trade.ID = account.spec.Name + "/" + trade.ID
					trade.PositionID = account.spec.Name + "/" + trade.PositionID
				}
				trades = append(trades, trade)
				for _, part := range items {
					part.Realized += trade.PnL
					part.Trades[trade.PositionID] += trade.PnL
					part.Completed[trade.PositionID] = !trade.Partial
				}
			}
			for _, event := range p.CashEvents[account.cashCursor:] {
				a := account.positions[event.PositionID]
				items := g.matching(a.symbol, a.strategy)
				if account.result != nil {
					items = append(items, account.result)
				}
				if account.spec.Name != "" {
					event.ID = account.spec.Name + "/" + event.ID
					event.PositionID = account.spec.Name + "/" + event.PositionID
				}
				funding = append(funding, event)
				for _, part := range items {
					amount := n(event.Amount)
					part.Realized += amount
					part.Trades[event.PositionID] += amount
				}
			}
			account.tradeCursor, account.cashCursor = len(p.ClosedTrades), len(p.CashEvents)
		}
		for _, part := range allGroups() {
			part.Open, part.Mark = 0, 0
		}
		ethAccounts := 0
		for _, account := range accounts {
			p := account.portfolio
			if p.Positions["ETH-USDT-SWAP"] != nil {
				ethAccounts++
			}
			for _, key := range positionKeys(p) {
				pos := p.Positions[key]
				items := g.matching(pos.Symbol, pos.Strategy)
				if account.result != nil {
					items = append(items, account.result)
				}
				for _, part := range items {
					part.Mark += pos.UnrealizedPnL
					part.Open++
				}
			}
		}
		if ethAccounts > 1 {
			simultaneousETH++
		}
		for _, part := range allGroups() {
			capital := part.Capital
			if capital == 0 {
				capital = cfg.Cash
			}
			equity := capital + part.Realized + part.Mark
			part.Peak = max(capital, part.Peak, equity)
			part.MaxDD = max(part.MaxDD, (part.Peak-equity)/part.Peak)
		}
		next := sample.at.Add(time.Duration(cfg.ProtectionStep) * time.Minute)
		if next.UTC().Day() == sample.at.UTC().Day() && next.Before(to) {
			continue
		}
		day := sample.at.Format("2006-01-02")
		days = append(days, day)
		for _, part := range allGroups() {
			part.Series[day] = part.Realized + part.Mark
		}

	}
	groupMetrics := func(groups map[string]*group) map[string]metrics {
		output := make(map[string]metrics, len(groups))
		for key, item := range groups {
			config := cfg
			if item.Capital > 0 {
				config.Cash = item.Capital
			}
			output[key] = measure(config, item, days)
		}
		return output
	}
	equity := make(map[string]float64, len(g.total.Series))
	for date, pnl := range g.total.Series {
		equity[date] = cfg.Cash + pnl
	}
	if len(accounts) == 1 && accounts[0].spec.Name == "" {
		trades = accounts[0].portfolio.ClosedTrades
		funding = accounts[0].portfolio.CashEvents
	}
	var perAccount map[string]metrics
	if len(accountGroups) > 0 {
		perAccount = groupMetrics(accountGroups)
	}
	return result{Variant: v, CostMultiplier: costs, Metrics: measure(cfg, g.total, days),
		ByBook: groupMetrics(g.books), ByAsset: groupMetrics(g.assets), ByStrategy: groupMetrics(g.strategies),
		DailyEquity: equity, Trades: trades, Funding: funding, ETHOverlapSignals: overlap, ByAccount: perAccount, SimultaneousETHMarks: simultaneousETH}, nil
}

func measure(cfg config, g *group, days []string) metrics {
	m := metrics{Open: g.Open, MaxDD: g.MaxDD}
	if len(days) == 0 {
		return m
	}
	prev, mean, downside := cfg.Cash, 0.0, 0.0
	returns := make([]float64, 0, len(days))
	for _, day := range days {
		equity := cfg.Cash + g.Series[day]
		r := (equity - prev) / prev
		returns = append(returns, r)
		mean += r
		if r < 0 {
			downside += r * r
		}
		prev = equity
	}
	m.Net = prev - cfg.Cash
	mean /= float64(len(returns))
	var variance float64
	for _, r := range returns {
		variance += (r - mean) * (r - mean)
	}
	if variance > 0 && len(returns) > 1 {
		sharpe := math.Sqrt(365) * mean / math.Sqrt(variance/float64(len(returns)-1))
		m.Sharpe = &sharpe
	}
	if downside > 0 {
		sortino := math.Sqrt(365) * mean / math.Sqrt(downside/float64(len(returns)))
		m.Sortino = &sortino
	}
	if m.MaxDD > 0 && prev > 0 {
		calmar := (math.Pow(prev/cfg.Cash, 365/float64(len(days))) - 1) / m.MaxDD
		m.Calmar = &calmar
	}
	var gain, loss float64
	keys := make([]string, 0, len(g.Trades))
	for id := range g.Trades {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	for _, id := range keys {
		if !g.Completed[id] {
			continue
		}
		m.Trades++
		pnl := g.Trades[id]
		gain += math.Max(0, pnl)
		loss += math.Max(0, -pnl)
	}
	if loss > 0 {
		pf := gain / loss
		m.PF = &pf
	}
	m.Pass = m.Trades >= cfg.MinTrades && (loss == 0 && gain > 0 || m.PF != nil && *m.PF > cfg.MinPF) &&
		m.Sharpe != nil && *m.Sharpe > cfg.MinSharpe && m.Sortino != nil && *m.Sortino >= cfg.MinSortino && m.MaxDD < cfg.MaxDD
	return m
}

func positionKeys(p *papertrader.Portfolio) []string {
	keys := make([]string, 0, len(p.Positions))
	for key := range p.Positions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
