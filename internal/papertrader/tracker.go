package papertrader

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/config"
	"quant-openbot-bot/internal/monitor"
	"quant-openbot-bot/internal/risk"
)

func NewPortfolio() *Portfolio {
	return NewPortfolioAt(monitor.UTCClock{}.Now())
}

func NewPortfolioAt(now time.Time) *Portfolio {
	now = now.UTC()
	return &Portfolio{
		SchemaVersion:       1,
		InitialEquity:       1000.0,
		CurrentEquity:       1000.0,
		CashBalance:         1000.0,
		AllocatedMargin:     0.0,
		MaxMarginPct:        25.0,
		CurrentMarginCapPct: 25,
		MinFreeCashPct:      75,
		TrendMarginPct:      18.0,
		DCAMarginPct:        7.0,
		AllocatedDCAMargin:  0.0,
		DCASymbols:          OfficialDCASymbols,
		MaxParallel:         15,
		MarginPerTrade:      10.0,
		FeeRate:             0.0005,
		Slippage:            0.0002,
		Positions:           make(map[string]*Position),
		ClosedTrades:        make([]ClosedTrade, 0),
		DailyStats: DailyStats{
			Date:           now.Format("2006-01-02"),
			StartingEquity: 1000.0,
			RealizedPnL:    0.0,
			TradesCount:    0,
			Wins:           0,
			Losses:         0,
		},
		UpdatedAt: now,
	}
}

func LoadPortfolio(path string) (*Portfolio, error) {
	return LoadPortfolioAt(path, monitor.UTCClock{}.Now())
}

func LoadPortfolioAt(path string, now time.Time) (*Portfolio, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewPortfolioAt(now), nil
		}
		return nil, fmt.Errorf("reading portfolio file: %w", err)
	}
	return decodePortfolio(data, now)
}

func decodePortfolio(data []byte, now time.Time) (*Portfolio, error) {
	var p Portfolio
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("decoding portfolio JSON: %w", err)
	}
	if p.SchemaVersion > 1 {
		return nil, fmt.Errorf("schema de portfolio desconhecido: %d", p.SchemaVersion)
	}
	legacy := p.SchemaVersion == 0
	if legacy {
		original := p.DailyStats
		p.LegacyDaily = &original
	}
	p.SchemaVersion = 1
	if p.Positions == nil {
		p.Positions = make(map[string]*Position)
	}
	if p.PairPositions == nil {
		p.PairPositions = make(map[string]*PairPosition)
	}
	if p.ClosedTrades == nil {
		p.ClosedTrades = make([]ClosedTrade, 0)
	}
	if p.ConsumedSignals == nil {
		p.ConsumedSignals = make(map[string]time.Time)
		for _, pos := range p.Positions {
			if pos == nil {
				return nil, fmt.Errorf("posição nula na carteira")
			}
			pos.StrategyKey = strategyKey(pos.Strategy)
			pos.EntryTime = pos.EntryTime.UTC()
			if legacy {
				pos.LastFundingAt = now.UTC()
			}
			if frame, err := time.ParseDuration(strings.ToLower(pos.Timeframe)); err == nil && frame > 0 {
				p.ConsumedSignals[positionSignalKey(pos)] = pos.EntryTime.UTC().Truncate(frame)
			}
		}
	}
	if p.MaxMarginPct <= 0 {
		p.ApplyDynamicRegime(risk.NewDynamicMarginRegimeController().EvaluateRegime(risk.MarketRegimeInput{}))
	}
	if p.TrendMarginPct <= 0 {
		p.TrendMarginPct = 25.0
	}
	if p.DCAMarginPct <= 0 {
		p.DCAMarginPct = 10.0
	}
	if len(p.DCASymbols) == 0 {
		p.DCASymbols = OfficialDCASymbols
	}
	if p.MaxParallel < 15 {
		p.MaxParallel = 15
	}
	if p.CurrentMarginCapPct <= 0 {
		p.CurrentMarginCapPct = p.MaxMarginPct
	}
	if p.MinFreeCashPct <= 0 {
		p.MinFreeCashPct = 100.0 - p.CurrentMarginCapPct
	}
	p.rebuildDaily()
	p.updateReconciliationFlag()
	return &p, nil
}

// ApplyDynamicRegime adapts the portfolio's margin ceiling and strategy sub-budgets
// in strict accordance with the evaluated market regime.
func (p *Portfolio) ApplyDynamicRegime(alloc risk.DynamicMarginAllocation) {
	p.ActiveRegimeMode = string(alloc.Regime)
	p.CurrentMarginCapPct = alloc.TotalMarginCapPct
	p.MaxMarginPct = alloc.TotalMarginCapPct
	p.TrendMarginPct = alloc.TrendMarginPct
	p.DCAMarginPct = alloc.DCAMarginPct
	p.MinFreeCashPct = alloc.MinFreeCashPct
}

func SavePortfolio(path string, p *Portfolio) error {
	return SavePortfolioAt(path, p, monitor.UTCClock{}.Now())
}

func SavePortfolioAt(path string, p *Portfolio, now time.Time) error {
	return savePortfolioAt(path, p, now, false)
}

func savePortfolioAt(path string, p *Portfolio, now time.Time, createOnly bool) error {
	p.UpdatedAt = now.UTC()
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling portfolio JSON: %w", err)
	}
	return writeState(path, data, createOnly)
}

type CandidateSignal struct {
	Spec           monitor.InstrumentSpec
	Quote          monitor.Quote
	Regime         string
	ATRFraction    float64
	Symbol         string
	Class          string
	OIUSD          float64
	Timeframe      string
	Strategy       string
	Side           string
	ReferencePrice float64
	ReferenceStop  float64
	ClosedAt       time.Time
}

func strategyPriority(strat string) int {
	switch {
	case strings.Contains(strat, "RegimeMR"):
		return 18
	case strings.Contains(strat, "SOL Especialista"):
		return 15
	case strings.Contains(strat, "Alavancado"):
		return 14
	case strings.Contains(strat, "EMA Trend"):
		return 12
	case strings.Contains(strat, "Momento composto"):
		return 10
	case strings.Contains(strat, "Donchian 55"):
		return 8
	case strings.Contains(strat, "Donchian 40"):
		return 6
	case strings.Contains(strat, "Momentum"):
		return 4
	case strings.Contains(strat, "True Squeeze Fire"), strings.Contains(strat, "Liquidity Sweep"):
		return 0
	default:
		return 1
	}
}

// isDisabledByDefault blocks empirically unprofitable legacy strategies (PF < 0.70 OOS)
// unless explicitly requested by caller filters.
func isDisabledByDefault(strat string) bool {
	return strings.Contains(strat, "True Squeeze Fire") || strings.Contains(strat, "Liquidity Sweep")
}

func isClusterA(symbol string) bool {
	return strings.Contains(symbol, "ARB") || strings.Contains(symbol, "UNI") ||
		strings.Contains(symbol, "INJ") || strings.Contains(symbol, "LINK")
}

func isClusterB(symbol string) bool {
	return strings.Contains(symbol, "HYPE") || strings.Contains(symbol, "XRP") ||
		strings.Contains(symbol, "CRV") || strings.Contains(symbol, "AERO") ||
		strings.Contains(symbol, "ZEC")
}

func linkShortAllowed(assets []monitor.Asset) bool {
	for _, asset := range assets {
		if !strings.Contains(asset.Symbol, "LINK") {
			continue
		}
		for _, r := range asset.Readings {
			if r.Timeframe == "4H" && r.Status == "Avaliado" {
				return !r.CloseAboveEMA200 && r.RSI14 > 0 && r.RSI14 <= 45.0
			}
		}
	}
	return false
}

// stopOnlyStrategy marks strategies whose backtest exits only on the stop or a
// signal flip: no breakeven move and no take profit, matching the simulator.
func stopOnlyStrategy(strategy string) bool {
	return strategyKey(strategy) == "eth-leveraged"
}

func Sync(ctx context.Context, snapshot monitor.Snapshot, p *Portfolio, now time.Time) ([]Notification, error) {
	return SyncFiltered(ctx, snapshot, p, now, nil, nil)
}

// SyncPaper is the PAPER entry point shared by the CLI and topology replay.
func SyncPaper(ctx context.Context, snapshot monitor.Snapshot, p *Portfolio, now time.Time, symbols, strategies []string) ([]Notification, error) {
	if len(symbols) == 0 {
		symbols = OfficialSymbols
	}
	return SyncFiltered(ctx, snapshot, p, now, symbols, strategies)
}

// SyncFiltered is Sync restricted to a symbol allowlist and/or strategy name
// substrings (case-insensitive). Empty filters mean no restriction.
func SyncFiltered(ctx context.Context, snapshot monitor.Snapshot, p *Portfolio, now time.Time, symbols, strategies []string) ([]Notification, error) {
	if snapshot.CheckedAt.IsZero() {
		return nil, fmt.Errorf("snapshot vazio ou checked_at zero")
	}
	now = now.UTC()
	if !positive(p.FeeRate+1) || p.FeeRate < 0 || !positive(p.Slippage+1) || p.Slippage < 0 || p.Slippage >= 1 {
		return nil, fmt.Errorf("parâmetros de execução inválidos")
	}
	staleSignals := snapshot.CheckedAt.Before(now.Add(-2*monitor.Interval)) || snapshot.CheckedAt.After(now.Add(time.Second))
	if staleSignals {
		hasProtection := false
		for _, pos := range p.Positions {
			hasProtection = hasProtection || snapshot.Quotes[pos.Symbol].Valid(now)
		}
		if !hasProtection {
			return nil, fmt.Errorf("snapshot fora da janela de frescor")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if snapshot.Error != "" && len(snapshot.Quotes) == 0 {
		return nil, fmt.Errorf("erro no monitor: %s", snapshot.Error)
	}

	todayUTC := now.Format("2006-01-02")
	if p.DailyStats.Date != todayUTC {
		p.DayEquityPeak = p.CurrentEquity
		p.DailyStats = DailyStats{
			Date:           todayUTC,
			StartingEquity: p.CurrentEquity,
			RealizedPnL:    0.0,
			TradesCount:    0,
			Wins:           0,
			Losses:         0,
		}
	}

	p.DayEquityPeak = max(p.DayEquityPeak, p.CurrentEquity)
	if !staleSignals && snapshot.Error == "" && snapshot.MarginRegime != nil {
		regime := *snapshot.MarginRegime
		p.MarketMargin = &regime
	}
	marginCap, trendCap, reserve := min(35, p.MaxMarginPct), p.TrendMarginPct, p.MinFreeCashPct
	defensive := p.ActiveRegimeMode == string(risk.RegimeDefensiveStorm)
	if regime := p.MarketMargin; regime != nil {
		marginCap = min(marginCap, regime.TotalMarginCapPct)
		trendCap = min(trendCap, regime.TrendMarginPct)
		reserve = max(reserve, regime.MinFreeCashPct)
		defensive = defensive || regime.Regime == risk.RegimeDefensiveStorm
	}
	reversalMap := make(map[string]string)
	anyReversal := make(map[string]string)
	ethNeutral := make(map[string]time.Time)
	if p.ConsumedSignals == nil {
		p.ConsumedSignals = make(map[string]time.Time)
	}
	var candidates []CandidateSignal

	symbolOK := func(sym string) bool {
		if len(symbols) == 0 {
			return true
		}
		for _, s := range symbols {
			if strings.EqualFold(strings.TrimSpace(s), sym) {
				return true
			}
		}
		return false
	}
	strategyOK := func(name string) bool {
		if len(strategies) == 0 {
			return !isDisabledByDefault(name)
		}
		lower := strings.ToLower(name)
		for _, s := range strategies {
			if strings.Contains(lower, strings.ToLower(strings.TrimSpace(s))) {
				return true
			}
		}
		return false
	}

	for _, asset := range snapshot.Assets {
		for _, reading := range asset.Readings {
			if !staleSignals && snapshot.Error == "" && reading.Status == "Avaliado" {
				if p.ReplayExitPolicy.ETHNeutral {
					if state, ok := reading.StrategyStates["eth-leveraged"]; ok && state == 0 {
						ethNeutral[asset.Symbol] = reading.ClosedAt
					}
				}
				for _, sig := range reading.Signals {
					closedAt := reading.ClosedAt
					if closedAt.IsZero() {
						continue
					}
					span, err := time.ParseDuration(strings.ToLower(reading.Timeframe))
					if err != nil || span <= 0 || closedAt.After(now) || now.Sub(closedAt) >= span {
						continue
					}

					if (sig.Side == "LONG" || sig.Side == "SHORT") && sig.Strategy != "" && positive(sig.ReferencePrice) {
						if symbolOK(asset.Symbol) && strategyOK(sig.Strategy) {
							candidates = append(candidates, CandidateSignal{
								Symbol: asset.Symbol,
								Spec:   asset.Spec, Quote: snapshot.Quotes[asset.Symbol], Regime: reading.Regime, ATRFraction: reading.ATRFraction,
								Class:          asset.Class,
								OIUSD:          asset.OIUSD,
								Timeframe:      reading.Timeframe,
								Strategy:       sig.Strategy,
								Side:           sig.Side,
								ReferencePrice: sig.ReferencePrice,
								ReferenceStop:  sig.ReferenceStop,
								ClosedAt:       reading.ClosedAt,
							})
						}
						key := signalKey(asset.Symbol, reading.Timeframe, sig.Strategy)
						if p.ReplayExitPolicy.AnyStrategyReversal && closedAt.After(p.ConsumedSignals[key]) {
							if previous, ok := anyReversal[asset.Symbol]; ok && previous != sig.Side {
								anyReversal[asset.Symbol] = ""
							} else {
								anyReversal[asset.Symbol] = sig.Side
							}
						}
						if closedAt.After(p.ConsumedSignals[key]) {
							if previous, exists := reversalMap[key]; exists && previous != sig.Side {
								reversalMap[key] = ""
							} else {
								reversalMap[key] = sig.Side
							}
						}
					}
				}
			}
		}
	}

	var notifications []Notification

	p.applyDeltaNeutralFunding(snapshot.Funding, now)

	// 1. Check open positions
	symbolsOpen := make([]string, 0, len(p.Positions))
	for sym := range p.Positions {
		symbolsOpen = append(symbolsOpen, sym)
	}
	sort.Strings(symbolsOpen)
	missingProtection := false
	for _, sym := range symbolsOpen {
		pos := p.Positions[sym]
		p.applyFunding(pos, snapshot.Funding[pos.Symbol], now)
		quote := snapshot.Quotes[pos.Symbol]
		if !executableProtectionQuote(quote, pos, now) {
			missingProtection = true
			continue
		}
		currPrice := number(quote.Bid)
		if pos.Side == "SHORT" {
			currPrice = number(quote.Ask)
		}
		wasScaled := pos.ScaleOutDone
		pos.CurrentPrice = currPrice
		if pos.Side == "LONG" {
			pos.UnrealizedPnL = p.EstimateExitPnL(pos, currPrice)
			if currPrice > pos.PeakPrice {
				pos.PeakPrice = currPrice
			}
		} else {
			pos.UnrealizedPnL = p.EstimateExitPnL(pos, currPrice)
			if pos.PeakPrice == 0 || currPrice < pos.PeakPrice {
				pos.PeakPrice = currPrice
			}
		}
		if pos.Margin > 0 {
			pos.UnrealizedPnLPct = number(dec(pos.UnrealizedPnL).Div(dec(pos.Margin)).Mul(hundred))
		}

		// Check Take Profit (+2.5 R); stop-only strategies have no target.
		closed := false
		exitPrice := 0.0
		reason := ""

		// Check Stop Loss
		if !closed {
			if pos.Side == "LONG" && currPrice <= pos.StopLoss {
				closed = true
				exitPrice = exitPriceAt(currPrice, p.Slippage, pos.TickSize, pos.Side)
				if pos.BreakevenTriggered {
					reason = "Stop de proteção acionado"
				} else {
					reason = "Stop Loss Atingido"
				}
			} else if pos.Side == "SHORT" && currPrice >= pos.StopLoss {
				closed = true
				exitPrice = exitPriceAt(currPrice, p.Slippage, pos.TickSize, pos.Side)
				if pos.BreakevenTriggered {
					reason = "Stop de proteção acionado"
				} else {
					reason = "Stop Loss Atingido"
				}
			}
		}

		if !closed && pos.TakeProfit > 0 && !stopOnlyStrategy(pos.Strategy) {
			if pos.Side == "LONG" && currPrice >= pos.TakeProfit {
				closed = true
				exitPrice = exitPriceAt(pos.TakeProfit, p.Slippage, pos.TickSize, pos.Side)
				reason = "Alvo Atingido (Take Profit +2.5R)"
			} else if pos.Side == "SHORT" && currPrice <= pos.TakeProfit {
				closed = true
				exitPrice = exitPriceAt(pos.TakeProfit, p.Slippage, pos.TickSize, pos.Side)
				reason = "Alvo Atingido (Take Profit +2.5R)"
			}
		}

		// Check Scale-Out (50% at 1.5R) if TP not hit
		if !closed && !pos.ScaleOutDone && pos.Target1Price > 0 && !stopOnlyStrategy(pos.Strategy) {
			hitTarget1 := false
			if pos.Side == "LONG" && currPrice >= pos.Target1Price {
				hitTarget1 = true
			} else if pos.Side == "SHORT" && currPrice <= pos.Target1Price {
				hitTarget1 = true
			}
			partialSize := dec(pos.Size).Mul(dec(0.5))
			if pos.LotSize > 0 {
				partialSize = tickPrice(partialSize, dec(pos.LotSize), false)
			}
			hitTarget1 = hitTarget1 && partialSize.IsPositive() && partialSize.GreaterThanOrEqual(dec(pos.MinSize)) &&
				dec(pos.Size).Sub(partialSize).GreaterThanOrEqual(dec(pos.MinSize))
			if hitTarget1 {
				fraction := partialSize.Div(dec(pos.Size))
				partial := *pos
				partial.Size = number(partialSize)
				partial.Margin = number(dec(pos.Margin).Mul(fraction))
				partial.Notional = number(dec(pos.Notional).Mul(fraction))
				partialExitPrice := exitPriceAt(pos.Target1Price, p.Slippage, pos.TickSize, pos.Side)
				trade := p.recordExit(&partial, partialExitPrice, "Saída parcial +1,5R", now, true)
				pnl := trade.PnL
				pos.Size = number(dec(pos.Size).Sub(dec(partial.Size)))
				pos.Margin = number(dec(pos.Margin).Sub(dec(partial.Margin)))
				pos.Notional = number(dec(pos.Notional).Sub(dec(partial.Notional)))
				pos.AccruedFunding = number(dec(pos.AccruedFunding).Mul(one.Sub(fraction)))
				pos.UnrealizedPnL = p.EstimateExitPnL(pos, currPrice)
				pos.UnrealizedPnLPct = number(dec(pos.UnrealizedPnL).Div(dec(pos.Margin)).Mul(hundred))
				pos.ScaleOutDone = true
				pos.StopLoss = breakEven(pos, p.FeeRate, p.Slippage)
				pos.BreakevenTriggered = true

				msg := formatScaleOutMessage(pos, pnl, partialExitPrice)
				notifications = append(notifications, Notification{
					Type:     NotifyScaleOut,
					Message:  msg,
					Position: pos,
					Trade:    &trade,
				})
			}
		}

		// Check Breakeven (+0.75 R); stop-only strategies never move the stop.
		if !closed && pos.BreakevenPrice > 0 && !pos.BreakevenTriggered && !stopOnlyStrategy(pos.Strategy) {
			hitBE := false
			if pos.Side == "LONG" && currPrice >= pos.BreakevenPrice {
				hitBE = true
			} else if pos.Side == "SHORT" && currPrice <= pos.BreakevenPrice {
				hitBE = true
			}
			if hitBE {
				pos.StopLoss = breakEven(pos, p.FeeRate, p.Slippage)
				pos.BreakevenTriggered = true
				msg := formatBreakevenMessage(pos)
				notifications = append(notifications, Notification{
					Type:     NotifyBreakeven,
					Message:  msg,
					Position: pos,
				})
			}
		}

		// Check Time-Stop (stagnant positions without scale-out > MaxHoldingHours)
		if !closed && !stopOnlyStrategy(pos.Strategy) && pos.MaxHoldingHours > 0 && !pos.ScaleOutDone {
			if now.Sub(pos.EntryTime) >= time.Duration(pos.MaxHoldingHours)*time.Hour {
				closed = true
				if pos.Side == "LONG" {
					exitPrice = exitPriceAt(currPrice, p.Slippage, pos.TickSize, pos.Side)
				} else {
					exitPrice = exitPriceAt(currPrice, p.Slippage, pos.TickSize, pos.Side)
				}
				reason = "Time-Stop Expirado (Liberação de Margem)"
			}
		}

		// Reversal requires a fresh opposite signal of the opening strategy.
		if !closed {
			revSide := reversalMap[positionSignalKey(pos)]
			if revSide == "" && p.ReplayExitPolicy.AnyStrategyReversal {
				revSide = anyReversal[pos.Symbol]
			}
			if revSide != "" && revSide != pos.Side {
				// Matrix Rule 4: Mandatory hysteresis lock for NEAR
				// Require BOTH minimum 1 hour holding time AND price move >= 0.5% before allowing a signal flip
				suppressReversal := false
				if strings.Contains(pos.Symbol, "NEAR") {
					movePct := math.Abs(currPrice-pos.EntryPrice) / pos.EntryPrice
					if now.Sub(pos.EntryTime) < 1*time.Hour || movePct < 0.005 {
						suppressReversal = true
					}
				}
				if !suppressReversal {
					closed = true
					exitPrice = exitPriceAt(currPrice, p.Slippage, pos.TickSize, pos.Side)
					reason = fmt.Sprintf("Reversão de Sinal (%s -> %s)", pos.Side, revSide)
				}
			} else if p.ReplayExitPolicy.ETHNeutral && stopOnlyStrategy(pos.Strategy) && ethNeutral[pos.Symbol].After(pos.EntryTime) {
				closed = true
				exitPrice = exitPriceAt(currPrice, p.Slippage, pos.TickSize, pos.Side)
				reason = "Experimento: saída ETH no neutro"
			}
		}

		if !closed && wasScaled && !stopOnlyStrategy(pos.Strategy) {
			distance := dec(pos.EntryPrice).Sub(dec(pos.InitialStopLoss)).Abs()
			if isClusterA(pos.Symbol) && pos.ATRAtEntry > 0 {
				distance = dec(pos.ATRAtEntry).Mul(dec(1.5))
			}
			if distance.IsPositive() {
				trail := dec(pos.PeakPrice).Sub(distance.Mul(direction(pos.Side)))
				trail = tickPrice(trail, dec(pos.TickSize), pos.Side == "SHORT")
				if pos.Side == "LONG" {
					pos.StopLoss = max(pos.StopLoss, number(trail))
				} else {
					pos.StopLoss = min(pos.StopLoss, number(trail))
				}
			}
		}

		if closed {
			ct := p.recordExit(pos, exitPrice, reason, now, false)
			if p.StopCooldown > 0 && (reason == "Stop Loss Atingido" || reason == "Stop de proteção acionado") {
				if p.StopCooldownUntil == nil {
					p.StopCooldownUntil = make(map[string]time.Time)
				}
				p.StopCooldownUntil[pos.Symbol] = now.Add(p.StopCooldown)
			}
			delete(p.Positions, sym)

			msg := formatCloseMessage(ct, p)
			notifications = append(notifications, Notification{
				Type:    NotifyClose,
				Message: msg,
				Trade:   &ct,
			})
		}
	}

	p.markEquity()
	p.DayEquityPeak = max(p.DayEquityPeak, p.CurrentEquity)
	throttle := p.throttle()
	if p.KillSwitch {
		for _, sym := range symbolsOpen {
			pos := p.Positions[sym]
			if pos == nil || !executableProtectionQuote(snapshot.Quotes[pos.Symbol], pos, now) {
				continue
			}
			ct, err := p.ClosePosition(sym, pos.CurrentPrice, "Kill switch de drawdown", now)
			if err != nil {
				return nil, err
			}
			notifications = append(notifications, Notification{Type: NotifyClose, Trade: ct, Message: formatCloseMessage(*ct, p)})
		}
	}

	// 2. Open new positions if slots are available
	freeSlots := p.MaxParallel - len(p.Positions)
	if freeSlots > 0 && len(candidates) > 0 && throttle > 0 && !missingProtection && snapshot.Error == "" && !defensive && !p.RequiresReconciliation {
		// BTC Compass Trend Gate: check BTC 4H reading specifically for bullish trend (never bearish TrendAligned)
		btcTrendChecked := false
		btcIsBullish := false
		for _, asset := range snapshot.Assets {
			if asset.Symbol == "BTC-USDT-SWAP" || asset.Symbol == "BTC-USDC" {
				for _, r := range asset.Readings {
					if r.Timeframe == "4H" && r.Status == "Avaliado" {
						btcTrendChecked = true
						if r.EMA200 > 0 {
							if r.BullishTrend || (r.Regime == "BULL_TREND" && r.CloseAboveEMA200) {
								btcIsBullish = true
							}
						} else if r.BullishTrend || r.Regime == "BULL_TREND" {
							btcIsBullish = true
						}
						break
					}
				}
			}
		}

		// Sort candidates so higher-tier strategies (e.g. EMA Trend, Donchian 55) are preferred
		sort.Slice(candidates, func(i, j int) bool {
			pi, pj := strategyPriority(candidates[i].Strategy), strategyPriority(candidates[j].Strategy)
			if pi != pj {
				return pi > pj
			}
			if candidates[i].OIUSD != candidates[j].OIUSD {
				return candidates[i].OIUSD > candidates[j].OIUSD
			}
			left, right := candidates[i], candidates[j]
			if key, other := signalKey(left.Symbol, left.Timeframe, left.Strategy), signalKey(right.Symbol, right.Timeframe, right.Strategy); key != other {
				return key < other
			}
			return left.ClosedAt.After(right.ClosedAt)
		})

		// Filter out symbols that are already open
		var eligible []CandidateSignal
		seen := make(map[string]bool)
		for _, c := range candidates {
			key := signalKey(c.Symbol, c.Timeframe, c.Strategy)
			if !symbolOK(c.Symbol) || !monitor.Approved(c.Symbol) || !c.Spec.Valid(c.Quote, now) ||
				!regimeAllows(c.Strategy, c.Regime) || !positive(c.ATRFraction) || c.Quote.At.Before(c.ClosedAt) {
				continue
			}
			if !c.ClosedAt.After(p.ConsumedSignals[key]) || reversalMap[key] != c.Side ||
				now.Before(p.StopCooldownUntil[c.Symbol]) {
				continue
			}
			// Matrix Rule 1.1: LINK Long preferential bias (block shorts unless 4H confirms bearish below EMA200 & RSI<=45)
			if strings.Contains(c.Symbol, "LINK") && c.Side == "SHORT" && !linkShortAllowed(snapshot.Assets) {
				continue
			}
			// Matrix Rule 3: BTC Compass Trend Gate for Altcoin Longs (RegimeMR exempted in RANGE_GRID)
			if btcTrendChecked && !btcIsBullish && c.Side == "LONG" && monitor.AssetClass(c.Symbol) == "Cripto" &&
				!strings.Contains(c.Symbol, "BTC") && !strings.Contains(c.Symbol, "ETH") &&
				!strings.Contains(c.Strategy, "RegimeMR") {
				continue
			}
			if p.hasOpenSymbol(c.Symbol) {
				continue
			}
			if seen[c.Symbol] {
				continue
			}
			seen[c.Symbol] = true
			eligible = append(eligible, c)
		}

		// Sort eligible candidates by Open Interest USD descending
		sort.SliceStable(eligible, func(i, j int) bool {
			return eligible[i].OIUSD > eligible[j].OIUSD
		})

		for i := 0; i < len(eligible) && freeSlots > 0; i++ {
			c := eligible[i]
			margin := p.MarginPerTrade
			if p.CashBalance < margin {
				break
			}
			if dec(p.AllocatedMargin).Add(dec(margin)).GreaterThan(dec(p.CurrentEquity).Mul(dec(marginCap)).Div(hundred)) ||
				dec(p.AllocatedMargin).Sub(dec(p.AllocatedDCAMargin)).Add(dec(margin)).GreaterThan(dec(p.CurrentEquity).Mul(dec(trendCap)).Div(hundred)) ||
				dec(p.CashBalance).Sub(dec(margin)).LessThan(dec(p.CurrentEquity).Mul(dec(reserve)).Div(hundred)) {
				break
			}

			leverage := 2.0
			if strings.Contains(c.Strategy, "Momento") || strings.Contains(c.Strategy, "EMA") || strings.Contains(c.Strategy, "Squeeze") {
				leverage = 2.5
			} else if strings.Contains(c.Strategy, "SOL Especialista") {
				leverage = 4.0
			}
			quotePrice := c.Quote.Ask
			if c.Side == "SHORT" {
				quotePrice = c.Quote.Bid
			}
			entry := quotePrice.Mul(one.Add(dec(p.Slippage).Mul(direction(c.Side))))
			entry = tickPrice(entry, c.Spec.Tick, c.Side == "LONG")
			entryPrice := number(entry)
			if !positive(c.ReferenceStop) {
				continue
			}
			stopLoss := number(tickPrice(dec(c.ReferenceStop), c.Spec.Tick, c.Side == "SHORT"))
			if !positive(entryPrice) || !positive(stopLoss) {
				continue
			}

			if stopOnlyStrategy(c.Strategy) {
				// Same rule as the backtest: leverage is the largest value whose
				// liquidation stays behind the stop (liq x2 stop, 0.5% maint).
				stopFrac := math.Abs(entryPrice-stopLoss) / entryPrice
				ceiling := config.MaxLeverage
				if p.ReplayETHLeverageCeiling > 0 {
					ceiling = p.ReplayETHLeverageCeiling
				}
				if p.ETHLeverageCap > 0 {
					ceiling = min(ceiling, p.ETHLeverageCap)
				}
				leverage = backtest.StopBasedLeverage(stopFrac, 2.0, 0.005, ceiling)
			} else {
				// Standard strategies capped at 5x
				if leverage > 5.0 {
					leverage = 5.0
				}
			}

			// Hard Risk Guardian Enforcement:
			// Strict Risk per trade: maximum 0.75% of equity (or fixed trade margin cap)
			riskDist := math.Abs(entryPrice - stopLoss)
			if !positive(riskDist) || (entryPrice > stopLoss) != (c.Side == "LONG") {
				continue
			}
			spread := c.Quote.Ask.Sub(c.Quote.Bid)
			fundingReserve := decimal.Zero
			if c.Spec.FundingIntervalHours > 0 {
				fundingReserve = c.Spec.Funding.Abs().Mul(dec(72).Div(dec(c.Spec.FundingIntervalHours)).Ceil())
			}
			adverseStop := dec(stopLoss).Sub(spread.Mul(direction(c.Side)))
			if !adverseStop.IsPositive() {
				continue
			}
			stopFill := exitPriceAt(number(adverseStop), p.Slippage, number(c.Spec.Tick), c.Side)
			unitLoss := entry.Sub(dec(stopFill)).Abs().Add(entry.Add(dec(stopFill)).Mul(dec(p.FeeRate))).Add(entry.Mul(fundingReserve))
			budget := p.positionBudget(c, throttle)
			volatility := decimal.Min(one, dec(0.02).Div(dec(c.ATRFraction)))
			notionalLimit := dec(margin).Mul(dec(leverage)).Mul(volatility)
			if kelly, ok := p.fractionKelly(c); ok {
				notionalLimit = decimal.Min(notionalLimit, dec(p.CurrentEquity).Mul(kelly))
			}
			if !budget.IsPositive() || !notionalLimit.IsPositive() {
				continue
			}
			marginLots, _ := notionalLimit.QuoRem(entry.Mul(c.Spec.Lot), 0)
			riskLots, _ := budget.QuoRem(unitLoss.Mul(c.Spec.Lot), 0)
			quantity := decimal.Min(marginLots, riskLots).Mul(c.Spec.Lot)
			quotedSize := c.Quote.AskSize
			if c.Side == "SHORT" {
				quotedSize = c.Quote.BidSize
			}
			if quotedSize != nil {
				quantity = decimal.Min(quantity, tickPrice(*quotedSize, c.Spec.Lot, false))
			}
			if quantity.LessThan(c.Spec.MinSize) {
				continue
			}
			size := number(quantity)
			notional := number(quantity.Mul(entry))
			margin = number(dec(notional).Div(dec(leverage)))

			if !positive(size) || !positive(margin) {
				continue
			}
			var bePrice, t1Price, tpPrice float64
			stopOnly := stopOnlyStrategy(c.Strategy)
			beMult := 0.75
			t1Mult := 1.5
			tpMult := 2.5

			if stopOnly {
				beMult = 0
				t1Mult = 0
				tpMult = 0
			} else if strings.Contains(c.Strategy, "RegimeMR") {
				// RegimeMR-1H: BE @ +0.75R, fixed TP @ +1.6R, no partials
				beMult = 0.75
				t1Mult = 0.0
				tpMult = 1.6
			} else if isClusterA(c.Symbol) {
				// Cluster A: Breakout & Momentum (ARB, UNI, INJ, LINK) -> BE @ +1.0R, partial scale-out @ +2.0R, TP @ +3.0R
				beMult = 1.0
				t1Mult = 2.0
				tpMult = 3.0
			} else if isClusterB(c.Symbol) {
				// Cluster B: Mean Reversion & Short Scalp -> TP fixed at +1.5R, BE @ +0.75R, no partials
				beMult = 0.75
				t1Mult = 0.0
				tpMult = 1.5
			} else {
				isHighBeta := strings.Contains(c.Symbol, "NEAR") || strings.Contains(c.Symbol, "SUI") ||
					strings.Contains(c.Symbol, "TIA") || strings.Contains(c.Symbol, "SOL") ||
					strings.Contains(c.Symbol, "DOGE")
				if isHighBeta {
					beMult = 1.1
				}
			}

			signedRisk := entry.Sub(dec(stopLoss)).Abs().Mul(direction(c.Side))
			if beMult > 0 {
				bePrice = number(entry.Add(signedRisk.Mul(dec(beMult))))
			}
			if t1Mult > 0 {
				t1Price = number(entry.Add(signedRisk.Mul(dec(t1Mult))))
			}
			if tpMult > 0 {
				tpPrice = number(entry.Add(signedRisk.Mul(dec(tpMult))))
				if !positive(tpPrice) {
					continue
				}
			}

			// Cost-Aware Gate: expected return must be at least 2.5x total friction
			totalFriction := dec(2).Mul(dec(p.FeeRate).Add(dec(p.Slippage))).Add(spread.Div(entry)).Add(fundingReserve)
			expectedReturn := dec(tpPrice).Sub(entry).Abs().Div(entry)
			if stopOnly {
				// Stop-only trend strategies require at least 2.5R trend payoff potential >= 2.5x friction
				expectedReturn = entry.Sub(dec(stopLoss)).Abs().Mul(dec(2.5)).Div(entry)
			}
			if expectedReturn.LessThan(totalFriction.Mul(dec(2.5))) {
				continue
			}

			pos := &Position{
				TickSize: number(c.Spec.Tick), LotSize: number(c.Spec.Lot), MinSize: number(c.Spec.MinSize), FundingCostReserve: number(fundingReserve), EntrySpread: number(spread),
				ATRAtEntry:         c.ATRFraction * entryPrice,
				ID:                 signalKey(c.Symbol, c.Timeframe, c.Strategy) + "/" + c.ClosedAt.UTC().Format(time.RFC3339Nano),
				Symbol:             c.Symbol,
				Class:              monitor.AssetClass(c.Symbol),
				Timeframe:          c.Timeframe,
				Strategy:           c.Strategy,
				StrategyKey:        strategyKey(c.Strategy),
				Side:               c.Side,
				EntryTime:          now,
				EntryPrice:         entryPrice,
				StopLoss:           stopLoss,
				InitialStopLoss:    stopLoss,
				TakeProfit:         tpPrice,
				Target1Price:       t1Price,
				MaxHoldingHours:    holdingHours(c.Symbol, c.Strategy),
				BreakevenTriggered: false,
				BreakevenPrice:     bePrice,
				Margin:             margin,
				Leverage:           leverage,
				Notional:           notional,
				Size:               size,
				CurrentPrice:       entryPrice,
				UnrealizedPnL:      0.0,
				UnrealizedPnLPct:   0.0,
				PeakPrice:          entryPrice,
			}

			p.CashBalance = number(dec(p.CashBalance).Sub(dec(margin)))
			p.AllocatedMargin = number(dec(p.AllocatedMargin).Add(dec(margin)))
			p.ConsumedSignals[signalKey(c.Symbol, c.Timeframe, c.Strategy)] = c.ClosedAt.UTC()
			p.Positions[c.Symbol] = pos
			mark := c.Quote.Bid
			if c.Side == "SHORT" {
				mark = c.Quote.Ask
			}
			pos.CurrentPrice = number(mark)
			pos.UnrealizedPnL = p.EstimateExitPnL(pos, pos.CurrentPrice)
			pos.UnrealizedPnLPct = number(dec(pos.UnrealizedPnL).Div(dec(pos.Margin)).Mul(hundred))
			p.markEquity()
			freeSlots--

			msg := formatOpenMessage(pos, c.ClosedAt)
			notifications = append(notifications, Notification{
				Type:     NotifyOpen,
				Message:  msg,
				Position: pos,
			})
		}
	}

	p.markEquity()

	return notifications, nil
}

func FetchSnapshot(ctx context.Context, monitorURL string) (monitor.Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, monitorURL, nil)
	if err != nil {
		return monitor.Snapshot{}, err
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return monitor.Snapshot{}, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return monitor.Snapshot{}, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return monitor.Snapshot{}, fmt.Errorf("reading body: %w", err)
	}
	var snap monitor.Snapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		return monitor.Snapshot{}, fmt.Errorf("decoding snapshot JSON: %w", err)
	}
	return snap, nil
}

func formatOpenMessage(p *Position, candleClosed time.Time) string {
	spLocation, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil || spLocation == nil {
		spLocation = time.UTC
	}
	var timeStr string
	if !candleClosed.IsZero() {
		timeStr = candleClosed.In(spLocation).Format("02/01 15:04")
	} else {
		timeStr = p.EntryTime.In(spLocation).Format("02/01 15:04")
	}

	riskPct := math.Abs(p.EntryPrice-p.StopLoss) / p.EntryPrice * 100.0
	riskDist := math.Abs(p.EntryPrice - p.InitialStopLoss)
	beLine := "• Trailing Breakeven: Desativado (Stop-Only / Reversão)"
	if p.BreakevenPrice > 0 && riskDist > 0 {
		beR := math.Abs(p.BreakevenPrice-p.EntryPrice) / riskDist
		beLine = fmt.Sprintf("• Trailing Breakeven: $%.4f (+%.2f R)", p.BreakevenPrice, beR)
	}
	t1Line := "• Alvo Parcial 1: Desativado (Alvo Único / Stop-Only)"
	if p.Target1Price > 0 && riskDist > 0 {
		t1R := math.Abs(p.Target1Price-p.EntryPrice) / riskDist
		t1Line = fmt.Sprintf("• Alvo Parcial 1 (Scale-Out 50%%): $%.4f (+%.2f R)", p.Target1Price, t1R)
	}
	tpLine := "• Alvo Final / Take Profit: Stop-Only / Reversão de Sinal"
	if p.TakeProfit > 0 && riskDist > 0 {
		tpR := math.Abs(p.TakeProfit-p.EntryPrice) / riskDist
		tpLine = fmt.Sprintf("• Alvo Final / Take Profit: $%.4f (+%.2f R)", p.TakeProfit, tpR)
	}
	tsLine := "• Time-Stop Limite: Dinâmico / Rebalanceamento"
	if p.MaxHoldingHours > 0 {
		tsLine = fmt.Sprintf("• Time-Stop Limite: %dh", p.MaxHoldingHours)
	}

	return fmt.Sprintf(`🚀 [QUANT ENGINE] Nova Posição Aberta
• Ativo: %s (%s)
• Operação: %s (%s)
• Preço Entrada: $%.4f
• Margem Alocada: $%.2f · Alavancagem: %.1fx (Nocional: $%.2f)
• Stop Loss Inicial: $%.4f (Risco: -%.2f%%)
%s
%s
%s
%s
• Estratégia: %s (%s)
• Horário: %s`,
		p.Symbol, p.Class,
		p.Side, p.Side,
		p.EntryPrice,
		p.Margin, p.Leverage, p.Notional,
		p.StopLoss, riskPct,
		beLine,
		t1Line,
		tpLine,
		tsLine,
		p.Strategy, p.Timeframe,
		timeStr,
	)
}

func formatScaleOutMessage(p *Position, pnl float64, exitPrice float64) string {
	sign := "+"
	if pnl < 0 {
		sign = ""
	}
	t1R := 1.5
	if riskDist := math.Abs(p.EntryPrice - p.InitialStopLoss); riskDist > 0 && p.Target1Price > 0 {
		t1R = math.Abs(p.Target1Price-p.EntryPrice) / riskDist
	}
	return fmt.Sprintf(`⚡ [QUANT ENGINE] Realização Parcial (Scale-Out 50%% @ %.2fR)
• Ativo: %s (%s)
• Operação: %s
• Preço da Parcial: $%.4f
• PnL Parcial Realizado: %s$%.2f
• Stop Loss Ajustado (Breakeven com Custos): $%.4f
• Posição Remanescente: Margem $%.2f · Nocional $%.2f
• Status: Risco 100%% eliminado · Lucro garantido no caixa`,
		t1R,
		p.Symbol, p.Timeframe,
		p.Side,
		exitPrice,
		sign, pnl,
		p.StopLoss,
		p.Margin, p.Notional,
	)
}

func formatBreakevenMessage(p *Position) string {
	beR := 0.75
	if riskDist := math.Abs(p.EntryPrice - p.InitialStopLoss); riskDist > 0 && p.BreakevenPrice > 0 {
		beR = math.Abs(p.BreakevenPrice-p.EntryPrice) / riskDist
	}
	return fmt.Sprintf(`🛡️ [QUANT ENGINE] Risco Zerado (Breakeven)
• Ativo: %s (%s)
• Operação: %s
• Preço Atual: $%.4f (+%.2f R atingido)
• Stop Loss movido para o preço de entrada ($%.4f)
• Status: Operação sem risco de perda · Margem protegida`,
		p.Symbol, p.Timeframe,
		p.Side,
		p.CurrentPrice, beR,
		p.EntryPrice,
	)
}

func formatCloseMessage(ct ClosedTrade, p *Portfolio) string {
	sign := "+"
	if ct.PnL < 0 {
		sign = ""
	}
	retSign := "+"
	if ct.ReturnPct < 0 {
		retSign = ""
	}

	return fmt.Sprintf(`🎯 [QUANT ENGINE] Operação Encerrada
• Ativo: %s (%s)
• Operação: %s
• Motivo da Saída: %s
• Preço de Entrada: $%.4f -> Preço de Saída: $%.4f
• PnL Líquido: %s$%.2f (%s%.2f%% sobre margem de $%.2f)
• Saldo Atualizado: $%.2f (Capital Total: $%.2f)
• Slots Disponíveis: %d / %d`,
		ct.Symbol, ct.Timeframe,
		ct.Side,
		ct.Reason,
		ct.EntryPrice, ct.ExitPrice,
		sign, ct.PnL, retSign, ct.ReturnPct, ct.Margin,
		p.CashBalance, p.CurrentEquity,
		p.MaxParallel-len(p.Positions), p.MaxParallel,
	)
}

func (p *Portfolio) ClosePosition(sym string, currentMarketPrice float64, reason string, now time.Time) (*ClosedTrade, error) {
	pos, exists := p.Positions[sym]
	if !exists {
		return nil, fmt.Errorf("posicao para %s nao encontrada", sym)
	}
	if !positive(currentMarketPrice) {
		return nil, fmt.Errorf("preço inválido para %s", sym)
	}
	ct := p.recordExit(pos, exitPriceAt(currentMarketPrice, p.Slippage, pos.TickSize, pos.Side), reason, now, false)
	delete(p.Positions, sym)
	p.markEquity()
	return &ct, nil
}

func strategyKey(name string) string {
	label := strings.ToLower(strings.Join(strings.Fields(name), " "))
	switch label {
	case "eth alavancado":
		return "eth-leveraged"
	case "sol especialista breakout":
		return "sol-especialista"
	case "regimemr 1h (adx<22 bb+rsi)":
		return "regime-mr-1h"
	case "donchian 20/10":
		return "donchian-20-10"
	case "donchian 40/20":
		return "donchian-40-20"
	case "donchian 40/20 + momentum":
		return "donchian-40-20-momentum"
	case "donchian 55/20 atr 3.0":
		return "donchian-55-20"
	case "momento composto 6,5":
		return "composite-65"
	case "ema trend 9/100":
		return "ema-9-100"
	case "liquidity sweep (openmarket)":
		return "liquidity-sweep"
	case "true squeeze fire (ignição precoce)":
		return "squeeze-fire"
	default:
		return label
	}
}

func signalKey(symbol, frame, strategy string) string {
	return symbol + "/" + strings.ToUpper(frame) + "/" + strategyKey(strategy)
}

func (p *Portfolio) recordExit(pos *Position, price float64, reason string, now time.Time, partial bool) ClosedTrade {
	fees := roundTripFees(pos, price, p.FeeRate)
	pnl := markedPnL(pos, price).Sub(fees)
	margin := dec(pos.Margin)
	p.CashBalance = number(dec(p.CashBalance).Add(margin).Add(pnl))
	p.AllocatedMargin = number(dec(p.AllocatedMargin).Sub(margin))
	id := pos.ID
	if partial {
		id += "/partial"
	}
	trade := ClosedTrade{
		ID: id, PositionID: pos.ID, Partial: partial, Fees: number(fees),
		Symbol: pos.Symbol, Class: pos.Class, Timeframe: pos.Timeframe,
		Strategy: pos.Strategy, Side: pos.Side, EntryTime: pos.EntryTime,
		ExitTime: now.UTC(), EntryPrice: pos.EntryPrice, ExitPrice: price,
		Margin: pos.Margin, Leverage: pos.Leverage, PnL: number(pnl), Reason: reason,
	}
	if margin.IsPositive() {
		trade.ReturnPct = number(pnl.Div(margin).Mul(hundred))
	}
	p.ClosedTrades = append(p.ClosedTrades, trade)
	p.DailyStats.RealizedPnL = number(dec(p.DailyStats.RealizedPnL).Add(pnl))
	p.DailyStats.TradesCount++
	if pnl.IsPositive() {
		p.DailyStats.Wins++
	} else {
		p.DailyStats.Losses++
	}
	return trade
}

// SetupDeltaNeutral structures and activates a Cash & Carry (spot long + perp short 1x) position.
func (p *Portfolio) SetupDeltaNeutral(symbol, spotSym, perpSym string, capital, price, fundingRate8h float64, now time.Time) error {
	if !positive(capital) || !positive(price) || math.IsNaN(fundingRate8h) || math.IsInf(fundingRate8h, 0) || (p.DeltaNeutral != nil && p.DeltaNeutral.Status == "ACTIVE") {
		return fmt.Errorf("configuração delta-neutral inválida")
	}
	if p.CashBalance < capital {
		return fmt.Errorf("saldo insuficiente para delta neutral: cash=%.2f, required=%.2f", p.CashBalance, capital)
	}
	half := number(dec(capital).Div(dec(2)))
	qty := number(dec(half).Div(dec(price)))
	apr := fundingRate8h * 3.0 * 365.0 * 100.0 // 3 funding settlements per day in percentage (e.g. 16.42%)

	p.CashBalance = number(dec(p.CashBalance).Sub(dec(capital)))
	p.DeltaNeutral = &DeltaNeutralPosition{
		ID:               fmt.Sprintf("DN-%s-%d", symbol, now.Unix()),
		Symbol:           symbol,
		SpotSymbol:       spotSym,
		PerpSymbol:       perpSym,
		AllocatedCapital: capital,
		SpotLegUSD:       half,
		PerpLegUSD:       half,
		EntryPrice:       price,
		SpotQuantity:     qty,
		PerpQuantity:     qty,
		Delta:            0.0,
		FundingRate8hPct: fundingRate8h,
		EstimatedAPR:     apr,
		AccumulatedYield: 0.0,
		Status:           "ACTIVE",
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	return nil
}

func FormatDailyReport(p *Portfolio) string {
	pnlSign := "+"
	if p.DailyStats.RealizedPnL < 0 {
		pnlSign = ""
	}

	dnInfo := ""
	if p.DeltaNeutral != nil && p.DeltaNeutral.Status == "ACTIVE" {
		dnInfo = fmt.Sprintf("\n• Delta-Neutral (Funding Arb): $%.2f alocado em %s (APR est.: %.2f%% | Yield: +$%.2f)",
			p.DeltaNeutral.AllocatedCapital, p.DeltaNeutral.Symbol, p.DeltaNeutral.EstimatedAPR, p.DeltaNeutral.AccumulatedYield)
	}

	rec := p.Reconcile()
	return fmt.Sprintf(`📊 [QUANT ENGINE] Relatório de Risco e Desempenho
• Saldo Líquido: $%.2f | Margem em Uso: $%.2f%s
• Capital Total: $%.2f (PnL Realizado Hoje: %s$%.2f)
• Posições Abertas no Momento: %d / %d slots
• Total de Operações Fechadas Hoje: %d (Vitórias: %d | Derrotas: %d)
• Divergência de caixa: $%s | Divergência de margem: $%s`,
		p.CashBalance, p.AllocatedMargin, dnInfo,
		p.CurrentEquity, pnlSign, p.DailyStats.RealizedPnL,
		len(p.Positions), p.MaxParallel,
		p.DailyStats.TradesCount, p.DailyStats.Wins, p.DailyStats.Losses,
		rec.CashDifference.StringFixed(2), rec.MarginDifference.StringFixed(2),
	)
}

func regimeAllows(strategy, regime string) bool {
	if strings.Contains(strategy, "RegimeMR") {
		return regime != "HIGH_VOL_PAUSE" && regime != ""
	}
	switch regime {
	case "BULL_TREND", "BEAR_TREND":
		return true
	case "RANGE_GRID", "LOW_VOL":
		return strings.Contains(strategy, "Liquidity Sweep") || strings.Contains(strategy, "True Squeeze Fire")
	default:
		return false
	}
}

func positionSignalKey(pos *Position) string {
	key := pos.StrategyKey
	if key == "" {
		key = strategyKey(pos.Strategy)
	}
	return pos.Symbol + "/" + strings.ToUpper(pos.Timeframe) + "/" + key
}

func (p *Portfolio) hasOpenSymbol(symbol string) bool {
	for _, pos := range p.Positions {
		if pos.Symbol == symbol {
			return true
		}
	}
	return false
}

func holdingHours(symbol, strategy string) int {
	if stopOnlyStrategy(strategy) {
		return 0
	}
	if strings.Contains(strategy, "RegimeMR") {
		return 16
	}
	if isClusterB(symbol) {
		return 12
	}
	return 72
}

func (p *Portfolio) CloseNotification(trade ClosedTrade) Notification {
	return Notification{Type: NotifyClose, Trade: &trade, Message: formatCloseMessage(trade, p)}
}

func executableProtectionQuote(quote monitor.Quote, pos *Position, now time.Time) bool {
	size := quote.BidSize
	if pos.Side == "SHORT" {
		size = quote.AskSize
	}
	return quote.Valid(now) && (size == nil || size.GreaterThanOrEqual(dec(pos.Size)))
}
