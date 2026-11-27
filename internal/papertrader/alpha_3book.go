package papertrader

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/monitor"
	"quant-openbot-bot/internal/risk"
)

const (
	AlphaRotationStrategy = "BTC-Gated Momentum Rotation (12H)"
	AlphaPairsStrategy    = "StatArb Crypto Pairs Core8"
)

// NewAlpha3BookPortfolioAt initializes a $1,000 paper portfolio dedicated to the
// OOS-approved 3-Book Orthogonal Alpha architecture (1/3 RegimeMR-1H,
// 1/3 BTC-Gated Momentum Rotation, 1/3 StatArb Crypto Pairs Core8) using
// Post-Only Maker fee accounting (0.02% maker, 0.02% protective stop slippage).
func NewAlpha3BookPortfolioAt(now time.Time) *Portfolio {
	p := NewPortfolioAt(now)
	p.PortfolioMode = "alpha-3book"
	p.MaxMarginPct = 35.0
	p.CurrentMarginCapPct = 35.0
	p.MinFreeCashPct = 65.0
	p.TrendMarginPct = 35.0
	p.DCAMarginPct = 0.0
	p.MarginPerTrade = 15.0
	p.MaxParallel = 24
	p.FeeRate = 0.0002 // OKX Post-Only Maker (0.02% per leg)
	p.Slippage = 0.0002
	p.PairPositions = make(map[string]*PairPosition)
	return p
}

// SyncAlpha3Book deterministically executes the 3-Book Orthogonal Alpha portfolio
// against a validated live monitor.Snapshot.
func SyncAlpha3Book(ctx context.Context, snapshot monitor.Snapshot, p *Portfolio, now time.Time) ([]Notification, error) {
	if snapshot.CheckedAt.IsZero() {
		return nil, fmt.Errorf("snapshot vazio ou checked_at zero")
	}
	now = now.UTC()
	if !positive(p.FeeRate+1) || p.FeeRate < 0 || !positive(p.Slippage+1) || p.Slippage < 0 || p.Slippage >= 1 {
		return nil, fmt.Errorf("parâmetros de execução inválidos")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	staleSignals := snapshot.CheckedAt.Before(now.Add(-2*monitor.Interval)) || snapshot.CheckedAt.After(now.Add(time.Second))
	if staleSignals {
		hasProtection := len(p.Positions) > 0 || len(p.PairPositions) > 0
		for _, pos := range p.Positions {
			hasProtection = hasProtection && snapshot.Quotes[pos.Symbol].Valid(now)
		}
		for _, pair := range p.PairPositions {
			hasProtection = hasProtection && snapshot.Quotes[pair.SymbolA].Valid(now) && snapshot.Quotes[pair.SymbolB].Valid(now)
		}
		if !hasProtection {
			return nil, fmt.Errorf("snapshot fora da janela de frescor")
		}
	}
	if snapshot.Error != "" && len(snapshot.Quotes) == 0 {
		return nil, fmt.Errorf("erro no monitor: %s", snapshot.Error)
	}

	p.PortfolioMode = "alpha-3book"
	if p.PairPositions == nil {
		p.PairPositions = make(map[string]*PairPosition)
	}
	if p.ConsumedSignals == nil {
		p.ConsumedSignals = make(map[string]time.Time)
	}

	todayUTC := now.Format("2006-01-02")
	if p.DailyStats.Date != todayUTC {
		p.DayEquityPeak = p.CurrentEquity
		p.DailyStats = DailyStats{
			Date:           todayUTC,
			StartingEquity: p.CurrentEquity,
		}
	}
	p.DayEquityPeak = max(p.DayEquityPeak, p.CurrentEquity)

	if !staleSignals && snapshot.Error == "" && snapshot.MarginRegime != nil {
		regime := *snapshot.MarginRegime
		p.MarketMargin = &regime
	}
	marginCap := min(35.0, p.MaxMarginPct)
	if marginCap <= 0 {
		marginCap = 35.0
	}
	defensive := p.ActiveRegimeMode == string(risk.RegimeDefensiveStorm)
	if regime := p.MarketMargin; regime != nil {
		marginCap = min(marginCap, regime.TotalMarginCapPct)
		defensive = defensive || regime.Regime == risk.RegimeDefensiveStorm
	}
	// Reserve 1/3 of global margin cap per orthogonal sub-book (capped at 35% global).
	subBookMarginCap := dec(p.CurrentEquity).Mul(dec(marginCap)).Div(hundred).Div(dec(3))

	assetBySymbol := make(map[string]monitor.Asset, len(snapshot.Assets))
	for _, a := range snapshot.Assets {
		assetBySymbol[a.Symbol] = a
	}

	var notifications []Notification
	missingProtection := false

	// -------------------------------------------------------------------------
	// 1. Manage Open Single-Leg Positions (RegimeMR-1H & BTC-Gated Rotation)
	// -------------------------------------------------------------------------
	openKeys := make([]string, 0, len(p.Positions))
	for k := range p.Positions {
		openKeys = append(openKeys, k)
	}
	sort.Strings(openKeys)
	for _, key := range openKeys {
		pos := p.Positions[key]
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
		pos.CurrentPrice = currPrice
		pos.UnrealizedPnL = p.EstimateExitPnL(pos, currPrice)
		if pos.Side == "LONG" && currPrice > pos.PeakPrice {
			pos.PeakPrice = currPrice
		} else if pos.Side == "SHORT" && (pos.PeakPrice == 0 || currPrice < pos.PeakPrice) {
			pos.PeakPrice = currPrice
		}
		if pos.Margin > 0 {
			pos.UnrealizedPnLPct = number(dec(pos.UnrealizedPnL).Div(dec(pos.Margin)).Mul(hundred))
		}

		closed := false
		exitPrice := 0.0
		reason := ""

		// Stop-Loss check (gap-through protective exit)
		if pos.StopLoss > 0 && ((pos.Side == "LONG" && currPrice <= pos.StopLoss) || (pos.Side == "SHORT" && currPrice >= pos.StopLoss)) {
			closed = true
			exitPrice = exitPriceAt(currPrice, p.Slippage, pos.TickSize, pos.Side)
			if pos.BreakevenTriggered {
				reason = "Stop de proteção acionado"
			} else {
				reason = "Stop Loss Atingido"
			}
		}
		// Fixed Take-Profit check (RegimeMR-1H @ +1.6R)
		if !closed && pos.TakeProfit > 0 && ((pos.Side == "LONG" && currPrice >= pos.TakeProfit) || (pos.Side == "SHORT" && currPrice <= pos.TakeProfit)) {
			closed = true
			exitPrice = exitPriceAt(pos.TakeProfit, 0, pos.TickSize, pos.Side) // Maker TP fill
			reason = "Alvo Atingido (Take Profit +1.6R)"
		}
		// Breakeven check (RegimeMR-1H @ +0.75R or early Trailing Breakeven on momentum loss)
		if !closed && pos.BreakevenPrice > 0 && !pos.BreakevenTriggered {
			hitBE := (pos.Side == "LONG" && currPrice >= pos.BreakevenPrice) || (pos.Side == "SHORT" && currPrice <= pos.BreakevenPrice)
			earlyBE := false
			if !hitBE && strings.Contains(pos.Strategy, "RegimeMR") {
				riskDist := math.Abs(pos.EntryPrice - pos.InitialStopLoss)
				if riskDist > 0 {
					dirSign := number(direction(pos.Side))
					currGain := (currPrice - pos.EntryPrice) * dirSign
					peakGain := (pos.PeakPrice - pos.EntryPrice) * dirSign
					peakR := peakGain / riskDist
					// Early Trailing Breakeven triggered if trade gained partial profit (>= +0.35R) and:
					// 1. Price retraced >= 35% from peak profit, OR
					// 2. 1H reading indicates momentum loss (RSI rollover, volume exhaustion, or HIGH_VOL_PAUSE)
					if peakR >= 0.35 && currGain > 0 {
						if currGain <= 0.65*peakGain {
							earlyBE = true
						}
						if asset, ok := assetBySymbol[pos.Symbol]; ok {
							for _, r := range asset.Readings {
								if r.Timeframe == "1H" && r.Status == "Avaliado" {
									if (pos.Side == "LONG" && r.RSI14 > 0 && r.RSI14 < 48) ||
										(pos.Side == "SHORT" && r.RSI14 > 52) ||
										(r.VolumeZScore < -0.5 && currGain < peakGain) ||
										r.Regime == "HIGH_VOL_PAUSE" {
										earlyBE = true
										break
									}
								}
							}
						}
					}
				}
			}
			if hitBE || earlyBE {
				pos.StopLoss = breakEven(pos, p.FeeRate, p.Slippage)
				pos.BreakevenTriggered = true
				notifications = append(notifications, Notification{
					Type:     NotifyBreakeven,
					Message:  formatBreakevenMessage(pos),
					Position: pos,
				})
			}
		}
		// Time-Stop check (16h for RegimeMR-1H)
		if !closed && pos.MaxHoldingHours > 0 && now.Sub(pos.EntryTime) >= time.Duration(pos.MaxHoldingHours)*time.Hour {
			closed = true
			exitPrice = exitPriceAt(currPrice, p.Slippage, pos.TickSize, pos.Side)
			reason = "Time-Stop Expirado (Liberação de Margem)"
		}

		if closed {
			ct := p.recordExit(pos, exitPrice, reason, now, false)
			delete(p.Positions, key)
			notifications = append(notifications, Notification{
				Type:    NotifyClose,
				Message: formatCloseMessage(ct, p),
				Trade:   &ct,
			})
		}
	}

	// -------------------------------------------------------------------------
	// 2. Manage Open StatArb Core8 Pair Positions
	// -------------------------------------------------------------------------
	pairEvalMap := make(map[string]monitor.PairSignal, len(snapshot.PairSignals))
	for _, ps := range snapshot.PairSignals {
		pairEvalMap[ps.PairID] = ps
	}
	pairKeys := make([]string, 0, len(p.PairPositions))
	for k := range p.PairPositions {
		pairKeys = append(pairKeys, k)
	}
	sort.Strings(pairKeys)
	for _, key := range pairKeys {
		pair := p.PairPositions[key]
		p.applyPairFunding(pair, snapshot.Funding, now)
		qa, okA := snapshot.Quotes[pair.SymbolA]
		qb, okB := snapshot.Quotes[pair.SymbolB]
		if !okA || !okB || !qa.Valid(now) || !qb.Valid(now) {
			missingProtection = true
			continue
		}
		pxA := number(qa.Bid)
		if pair.SideA == "SHORT" {
			pxA = number(qa.Ask)
		}
		pxB := number(qb.Bid)
		if pair.SideB == "SHORT" {
			pxB = number(qb.Ask)
		}
		pair.CurrentPriceA = pxA
		pair.CurrentPriceB = pxB

		pnl, fees := p.estimatePairPnL(pair, pxA, pxB, false)
		pair.UnrealizedPnL = pnl
		if pair.Margin > 0 {
			pair.UnrealizedPnLPct = number(dec(pnl).Div(dec(pair.Margin)).Mul(hundred))
		}

		if staleSignals || snapshot.Error != "" {
			continue
		}
		ev, hasEval := pairEvalMap[pair.PairID]
		hitExit, hitStop, hitTime := false, false, false
		if hasEval {
			pair.CurrentZ = ev.ZScore
			hitExit = (pair.Dir == -1 && ev.ZScore <= 0.2) || (pair.Dir == 1 && ev.ZScore >= -0.2)
			hitStop = math.Abs(ev.ZScore) >= 3.5
		}
		hitTime = pair.MaxHoldingHours > 0 && now.Sub(pair.EntryTime) >= time.Duration(pair.MaxHoldingHours)*time.Hour
		if hitStop || hitExit || hitTime {
			reason := "StatArb Reversão à Média (|Z| <= 0.2)"
			isStop := false
			if hitStop {
				reason = "StatArb Stop-Loss (|Z| >= 3.5)"
				isStop = true
			} else if hitTime {
				reason = "StatArb Time-Stop (48h)"
			}
			realized, totalFees := p.estimatePairPnL(pair, pxA, pxB, isStop)
			_ = fees
			p.CashBalance = number(dec(p.CashBalance).Add(dec(pair.Margin)).Add(dec(realized)))
			p.AllocatedMargin = number(dec(p.AllocatedMargin).Sub(dec(pair.Margin)))
			ct := ClosedTrade{
				ID:         pair.ID,
				PositionID: pair.ID,
				Fees:       totalFees,
				Symbol:     pair.PairID,
				Class:      "StatArb Pairs",
				Timeframe:  "1H",
				Strategy:   AlphaPairsStrategy,
				Side:       fmt.Sprintf("%s/%s", pair.SideA, pair.SideB),
				EntryTime:  pair.EntryTime,
				ExitTime:   now,
				EntryPrice: pair.EntryZ,
				ExitPrice:  pair.CurrentZ,
				Margin:     pair.Margin,
				Leverage:   pair.Leverage,
				PnL:        realized,
				ReturnPct:  number(dec(realized).Div(dec(pair.Margin)).Mul(hundred)),
				Reason:     reason,
			}
			p.ClosedTrades = append(p.ClosedTrades, ct)
			p.DailyStats.RealizedPnL = number(dec(p.DailyStats.RealizedPnL).Add(dec(realized)))
			p.DailyStats.TradesCount++
			if realized > 0 {
				p.DailyStats.Wins++
			} else {
				p.DailyStats.Losses++
			}
			delete(p.PairPositions, key)
			notifications = append(notifications, Notification{
				Type:  NotifyClose,
				Trade: &ct,
				Message: fmt.Sprintf("🎯 [ALPHA 3-BOOK] Par StatArb Encerrado\n• Par: %s (%s)\n• Motivo: %s (Z: %.2f -> %.2f)\n• PnL Líquido: %s$%.2f (%.2f%% sobre margem $%.2f)\n• Capital Total: $%.2f",
					pair.PairID, ct.Side, reason, pair.EntryZ, pair.CurrentZ,
					ternarySign(realized), realized, ct.ReturnPct, pair.Margin, p.CurrentEquity),
			})
		}
	}

	p.markEquity()
	p.DayEquityPeak = max(p.DayEquityPeak, p.CurrentEquity)
	throttle := p.throttle()
	if p.KillSwitch {
		for _, key := range openKeys {
			pos := p.Positions[key]
			if pos == nil || !executableProtectionQuote(snapshot.Quotes[pos.Symbol], pos, now) {
				continue
			}
			ct, err := p.ClosePosition(key, pos.CurrentPrice, "Kill switch de drawdown", now)
			if err != nil {
				return nil, err
			}
			notifications = append(notifications, Notification{Type: NotifyClose, Trade: ct, Message: formatCloseMessage(*ct, p)})
		}
		p.markEquity()
		p.updateReconciliationFlag()
		return notifications, nil
	}

	if staleSignals || snapshot.Error != "" || missingProtection || throttle <= 0 || p.RequiresReconciliation {
		p.markEquity()
		p.updateReconciliationFlag()
		return notifications, nil
	}


	subAllocated := func(prefix string) decimal.Decimal {
		sum := decimal.Zero
		for k, pos := range p.Positions {
			if strings.HasPrefix(k, prefix) {
				sum = sum.Add(dec(pos.Margin))
			}
		}
		return sum
	}
	totalMarginAllowed := dec(p.CurrentEquity).Mul(dec(marginCap)).Div(hundred)

	// -------------------------------------------------------------------------
	// 3. Book 1 Entry: RegimeMR-1H (Crypto-11, ADX < 22, BB 2.0 + RSI 32/68)
	// -------------------------------------------------------------------------
	mrAlloc := subAllocated("MR:")
	for _, sym := range backtest.Crypto11Symbols {
		key := "MR:" + sym
		if p.Positions[key] != nil {
			continue
		}
		asset, ok := assetBySymbol[sym]
		if !ok || asset.Status != "Avaliado" {
			continue
		}
		quote := snapshot.Quotes[sym]
		if !asset.Spec.Valid(quote, now) {
			continue
		}
		var mrSig *monitor.Signal
		var mrReading *monitor.Reading
		for idx := range asset.Readings {
			r := &asset.Readings[idx]
			if r.Timeframe != "1H" || r.Status != "Avaliado" || r.Regime == "HIGH_VOL_PAUSE" || r.ClosedAt.IsZero() {
				continue
			}
			if now.Sub(r.ClosedAt) >= time.Hour || r.ClosedAt.After(now) {
				continue
			}
			for sIdx := range r.Signals {
				if strings.Contains(r.Signals[sIdx].Strategy, "RegimeMR") {
					mrSig = &r.Signals[sIdx]
					mrReading = r
					break
				}
			}
		}
		if mrSig == nil || mrReading == nil || !positive(mrSig.ReferenceStop) {
			continue
		}
		consKey := "MR/" + sym + "/1H"
		if !mrReading.ClosedAt.After(p.ConsumedSignals[consKey]) {
			continue
		}
		entryPrice := mrSig.ReferencePrice
		if mrSig.Side == "LONG" {
			entryPrice = min(mrSig.ReferencePrice, number(quote.Ask))
		} else {
			entryPrice = max(mrSig.ReferencePrice, number(quote.Bid))
		}
		entry := tickPrice(dec(entryPrice), asset.Spec.Tick, mrSig.Side == "LONG")
		stop := tickPrice(dec(mrSig.ReferenceStop), asset.Spec.Tick, mrSig.Side == "SHORT")
		if !entry.IsPositive() || !stop.IsPositive() || (entry.GreaterThan(stop)) != (mrSig.Side == "LONG") {
			continue
		}
		riskDist := entry.Sub(stop).Abs()
		signedRisk := riskDist.Mul(direction(mrSig.Side))
		bePrice := number(entry.Add(signedRisk.Mul(dec(0.75))))
		tpPrice := number(entry.Add(signedRisk.Mul(dec(1.6))))
		spread := quote.Ask.Sub(quote.Bid)
		friction := dec(2).Mul(dec(p.FeeRate).Add(dec(p.Slippage))).Add(spread.Div(entry))
		if dec(tpPrice).Sub(entry).Abs().Div(entry).LessThan(friction.Mul(dec(2.5))) {
			continue
		}
		// Risk <= 0.5% of equity per trade (below 0.75% Hard Risk Guardian)
		budget := dec(p.CurrentEquity).Mul(dec(0.005)).Mul(dec(throttle))
		lev := 3.0
		marginTarget := dec(p.CurrentEquity).Mul(dec(0.03))
		if mrAlloc.Add(marginTarget).GreaterThan(subBookMarginCap) ||
			dec(p.AllocatedMargin).Add(marginTarget).GreaterThan(totalMarginAllowed) ||
			dec(p.CashBalance).LessThan(marginTarget) {
			continue
		}
		unitLoss := riskDist.Add(entry.Add(stop).Mul(dec(p.FeeRate + p.Slippage)))
		if !unitLoss.IsPositive() {
			continue
		}
		maxNotional := marginTarget.Mul(dec(lev))
		marginLots, _ := maxNotional.QuoRem(entry.Mul(asset.Spec.Lot), 0)
		riskLots, _ := budget.QuoRem(unitLoss.Mul(asset.Spec.Lot), 0)
		qty := decimal.Min(marginLots, riskLots).Mul(asset.Spec.Lot)
		if qty.LessThan(asset.Spec.MinSize) {
			continue
		}
		notional := number(qty.Mul(entry))
		margin := number(dec(notional).Div(dec(lev)))
		pos := &Position{
			ID:                 fmt.Sprintf("ALPHA-MR-%s-%d", sym, mrReading.ClosedAt.Unix()),
			Symbol:             sym,
			Class:              asset.Class,
			Timeframe:          "1H",
			Strategy:           mrSig.Strategy,
			StrategyKey:        strategyKey(mrSig.Strategy),
			Side:               mrSig.Side,
			EntryTime:          now,
			EntryPrice:         number(entry),
			StopLoss:           number(stop),
			InitialStopLoss:    number(stop),
			TakeProfit:         tpPrice,
			BreakevenPrice:     bePrice,
			MaxHoldingHours:    16,
			Margin:             margin,
			Leverage:           lev,
			Notional:           notional,
			Size:               number(qty),
			CurrentPrice:       number(entry),
			PeakPrice:          number(entry),
			TickSize:           number(asset.Spec.Tick),
			LotSize:            number(asset.Spec.Lot),
			MinSize:            number(asset.Spec.MinSize),
			EntrySpread:        number(spread),
			ATRAtEntry:         mrReading.ATRFraction * number(entry),
		}
		p.CashBalance = number(dec(p.CashBalance).Sub(dec(margin)))
		p.AllocatedMargin = number(dec(p.AllocatedMargin).Add(dec(margin)))
		mrAlloc = mrAlloc.Add(dec(margin))
		p.ConsumedSignals[consKey] = mrReading.ClosedAt.UTC()
		p.Positions[key] = pos
		notifications = append(notifications, Notification{
			Type:     NotifyOpen,
			Position: pos,
			Message:  formatOpenMessage(pos, mrReading.ClosedAt),
		})
	}

	// -------------------------------------------------------------------------
	// 4. Book 2: BTC-Gated Momentum Rotation (12H UTC Rebalance, 2x lev)
	// -------------------------------------------------------------------------
	btcHighVol := false
	if btcAsset, ok := assetBySymbol["BTC-USDT-SWAP"]; ok {
		for _, r := range btcAsset.Readings {
			// Intraday readings (1H, 2H, 4H)
			if r.Regime == "HIGH_VOL_PAUSE" ||
				math.Abs(r.VolumeZScore) >= 3.0 ||
				r.ATRPercentile >= 99.7 ||
				r.ATRFraction >= 0.05 {
				btcHighVol = true
				break
			}
		}
	}
	if btcHighVol {
		// Systemic Circuit Breaker triggered: liquidate existing rotation positions
		// to reduce exposure and maintain 100% in cash.
		for _, key := range openKeys {
			if !strings.HasPrefix(key, "ROT:") {
				continue
			}
			pos := p.Positions[key]
			if pos == nil {
				continue
			}
			q := snapshot.Quotes[pos.Symbol]
			if !executableProtectionQuote(q, pos, now) {
				continue
			}
			px := number(q.Bid)
			if pos.Side == "SHORT" {
				px = number(q.Ask)
			}
			ex := exitPriceAt(px, p.Slippage, pos.TickSize, pos.Side)
			ct := p.recordExit(pos, ex, "Disjuntor Sistêmico BTC HIGH_VOL_PAUSE (> 3σ)", now, false)
			delete(p.Positions, key)
			notifications = append(notifications, Notification{
				Type:    NotifyClose,
				Trade:   &ct,
				Message: formatCloseMessage(ct, p),
			})
		}
	}

	rebalBucket := now.Truncate(12 * time.Hour)
	if !defensive && !btcHighVol && rebalBucket.After(p.LastRotationRebalance) {
		desiredMap := make(map[string]monitor.RotationSignal, len(snapshot.RotationSignals))
		for _, rs := range snapshot.RotationSignals {
			desiredMap[rs.Symbol] = rs
		}
		// Close rotated-out or flipped legs
		for _, key := range openKeys {
			if !strings.HasPrefix(key, "ROT:") {
				continue
			}
			pos := p.Positions[key]
			if pos == nil {
				continue
			}
			want, exists := desiredMap[pos.Symbol]
			if !exists || want.Side != pos.Side {
				q := snapshot.Quotes[pos.Symbol]
				if !executableProtectionQuote(q, pos, now) {
					continue
				}
				px := number(q.Bid)
				if pos.Side == "SHORT" {
					px = number(q.Ask)
				}
				ex := exitPriceAt(px, p.Slippage, pos.TickSize, pos.Side)
				ct := p.recordExit(pos, ex, "Rotação 12H (Rebalanceamento)", now, false)
				delete(p.Positions, key)
				notifications = append(notifications, Notification{Type: NotifyClose, Trade: &ct, Message: formatCloseMessage(ct, p)})
			}
		}
		rotAlloc := subAllocated("ROT:")
		nSlots := max(3, len(snapshot.RotationSignals))
		for _, rs := range snapshot.RotationSignals {
			key := "ROT:" + rs.Symbol
			if p.Positions[key] != nil {
				continue
			}
			asset, ok := assetBySymbol[rs.Symbol]
			quote := snapshot.Quotes[rs.Symbol]
			if !ok || !asset.Spec.Valid(quote, now) {
				continue
			}
			px := quote.Ask
			if rs.Side == "SHORT" {
				px = quote.Bid
			}
			entry := tickPrice(px, asset.Spec.Tick, rs.Side == "LONG")
			vt := math.Min(1.5, math.Max(0.3, 0.50/math.Max(rs.AnnVol, 0.15)))
			// Cap per-slot margin within 1/3 sub-book ceiling at 2x leverage.
			lev := 2.0
			slotNotional := subBookMarginCap.Mul(dec(lev)).Div(decimal.NewFromInt(int64(nSlots))).Mul(dec(vt))
			maxSlotNotional := subBookMarginCap.Sub(rotAlloc).Mul(dec(lev))
			if slotNotional.GreaterThan(maxSlotNotional) {
				slotNotional = maxSlotNotional
			}
			marginReq := slotNotional.Div(dec(lev))
			if rotAlloc.Add(marginReq).GreaterThan(subBookMarginCap) ||
				dec(p.AllocatedMargin).Add(marginReq).GreaterThan(totalMarginAllowed) ||
				dec(p.CashBalance).LessThan(marginReq) {
				continue
			}
			qty := tickPrice(slotNotional.Div(entry), asset.Spec.Lot, false)
			if qty.LessThan(asset.Spec.MinSize) {
				continue
			}
			notional := number(qty.Mul(entry))
			margin := number(dec(notional).Div(dec(lev)))
			// Protective 4-ATR emergency stop (<= 0.75% equity risk)
			atrFrac := 0.02
			for _, r := range asset.Readings {
				if r.Timeframe == "1H" && r.ATRFraction > 0 {
					atrFrac = r.ATRFraction
					break
				}
			}
			stopFrac := math.Min(0.10, math.Max(0.015, 3.5*atrFrac))
			sl := number(tickPrice(entry.Mul(one.Sub(dec(stopFrac).Mul(direction(rs.Side)))), asset.Spec.Tick, rs.Side == "SHORT"))
			pos := &Position{
				ID:              fmt.Sprintf("ALPHA-ROT-%s-%d", rs.Symbol, rebalBucket.Unix()),
				Symbol:          rs.Symbol,
				Class:           asset.Class,
				Timeframe:       "1H",
				Strategy:        AlphaRotationStrategy,
				StrategyKey:     "btc-gated-rotation",
				Side:            rs.Side,
				EntryTime:       now,
				EntryPrice:      number(entry),
				StopLoss:        sl,
				InitialStopLoss: sl,
				Margin:          margin,
				Leverage:        lev,
				Notional:        notional,
				Size:            number(qty),
				CurrentPrice:    number(entry),
				PeakPrice:       number(entry),
				TickSize:        number(asset.Spec.Tick),
				LotSize:         number(asset.Spec.Lot),
				MinSize:         number(asset.Spec.MinSize),
			}
			p.CashBalance = number(dec(p.CashBalance).Sub(dec(margin)))
			p.AllocatedMargin = number(dec(p.AllocatedMargin).Add(dec(margin)))
			rotAlloc = rotAlloc.Add(dec(margin))
			p.Positions[key] = pos
			notifications = append(notifications, Notification{
				Type:     NotifyOpen,
				Position: pos,
				Message:  formatOpenMessage(pos, rs.ClosedAt),
			})
		}
		p.LastRotationRebalance = rebalBucket
	}

	// -------------------------------------------------------------------------
	// 5. Book 3: StatArb Crypto Pairs Core8 (Causal OLS Beta, Z 1.8 / 0.2 / 3.5)
	// -------------------------------------------------------------------------
	if !defensive && len(p.PairPositions) < 6 {
		pairsAlloc := decimal.Zero
		for _, pair := range p.PairPositions {
			pairsAlloc = pairsAlloc.Add(dec(pair.Margin))
		}
		// Sort strongest |Z| candidates first.
		cands := append([]monitor.PairSignal(nil), snapshot.PairSignals...)
		sort.Slice(cands, func(i, j int) bool {
			return math.Abs(cands[i].ZScore) > math.Abs(cands[j].ZScore)
		})
		for _, ps := range cands {
			if len(p.PairPositions) >= 6 {
				break
			}
			if ps.Dir == 0 || p.PairPositions[ps.PairID] != nil {
				continue
			}
			assetA, okA := assetBySymbol[ps.SymbolA]
			assetB, okB := assetBySymbol[ps.SymbolB]
			qA, qokA := snapshot.Quotes[ps.SymbolA]
			qB, qokB := snapshot.Quotes[ps.SymbolB]
			if !okA || !okB || !qokA || !qokB || !assetA.Spec.Valid(qA, now) || !assetB.Spec.Valid(qB, now) {
				continue
			}
			sideA, sideB := "LONG", "SHORT"
			pxA, pxB := qA.Ask, qB.Bid
			if ps.Dir < 0 {
				sideA, sideB = "SHORT", "LONG"
				pxA, pxB = qA.Bid, qB.Ask
			}
			enA := tickPrice(pxA, assetA.Spec.Tick, sideA == "LONG")
			enB := tickPrice(pxB, assetB.Spec.Tick, sideB == "LONG")

			// Dynamic Bid-Ask Spread Filter: reject illiquid or wide spreads (> 15 bps per leg)
			spreadA := qA.Ask.Sub(qA.Bid)
			spreadB := qB.Ask.Sub(qB.Bid)
			relSpreadA := spreadA.Div(enA)
			relSpreadB := spreadB.Div(enB)
			maxPairSpread := decimal.NewFromFloat(0.0015) // 15 bps max spread
			if relSpreadA.GreaterThan(maxPairSpread) || relSpreadB.GreaterThan(maxPairSpread) {
				continue
			}

			// Friction Asymmetry Hurdle: combined round-trip fees (maker/taker) + slippage + spreads
			fricA := dec(2).Mul(dec(p.FeeRate).Add(dec(p.Slippage))).Add(relSpreadA)
			fricB := dec(2).Mul(dec(p.FeeRate).Add(dec(p.Slippage))).Add(relSpreadB)
			totalFriction := fricA.Add(fricB)

			// |Z| must overcome combined friction hurdle (|Z| expected reversion >= 2.5x friction)
			// In Core8 StatArb, mean reversion target is |Z| <= 0.2. Expected reversion distance = |Z| - 0.2.
			// Baseline residual spread volatility is at least 0.8% (0.008). Expected return = (|Z| - 0.2) * 0.008.
			// Dynamic Z threshold: |Z| >= 1.8 + totalFriction * 100 AND expectedReturn >= 2.5 * totalFriction.
			absZ := math.Abs(ps.ZScore)
			zHurdle := 1.8 + number(totalFriction.Mul(hundred))
			expectedReversionReturn := dec(absZ - 0.2).Mul(decimal.NewFromFloat(0.008))
			if absZ < zHurdle || expectedReversionReturn.LessThan(totalFriction.Mul(dec(2.5))) {
				continue
			}
			legNotional := dec(p.CurrentEquity).Mul(dec(0.055)) // ~$55 per leg on $1,000 (~$55 margin at 2x)
			bScale := math.Min(1.5, math.Max(0.5, ps.Beta))
			szA := tickPrice(legNotional.Div(enA), assetA.Spec.Lot, false)
			szB := tickPrice(legNotional.Mul(dec(bScale)).Div(enB), assetB.Spec.Lot, false)
			if szA.LessThan(assetA.Spec.MinSize) || szB.LessThan(assetB.Spec.MinSize) {
				continue
			}
			notional := szA.Mul(enA).Add(szB.Mul(enB))
			lev := 2.0
			margin := notional.Div(dec(lev))
			if pairsAlloc.Add(margin).GreaterThan(subBookMarginCap) ||
				dec(p.AllocatedMargin).Add(margin).GreaterThan(totalMarginAllowed) ||
				dec(p.CashBalance).LessThan(margin) {
				continue
			}
			pairPos := &PairPosition{
				ID:              fmt.Sprintf("ALPHA-PAIR-%s-%d", strings.ReplaceAll(ps.PairID, "/", "_"), ps.ClosedAt.Unix()),
				PairID:          ps.PairID,
				SymbolA:         ps.SymbolA,
				SymbolB:         ps.SymbolB,
				Dir:             ps.Dir,
				Beta:            ps.Beta,
				EntryZ:          ps.ZScore,
				CurrentZ:        ps.ZScore,
				EntryTime:       now,
				SideA:           sideA,
				SideB:           sideB,
				EntryPriceA:     number(enA),
				EntryPriceB:     number(enB),
				CurrentPriceA:   number(enA),
				CurrentPriceB:   number(enB),
				SizeA:           number(szA),
				SizeB:           number(szB),
				TickSizeA:       number(assetA.Spec.Tick),
				TickSizeB:       number(assetB.Spec.Tick),
				Margin:          number(margin),
				Leverage:        lev,
				Notional:        number(notional),
				MaxHoldingHours: 48,
			}
			p.CashBalance = number(dec(p.CashBalance).Sub(margin))
			p.AllocatedMargin = number(dec(p.AllocatedMargin).Add(margin))
			pairsAlloc = pairsAlloc.Add(margin)
			p.PairPositions[ps.PairID] = pairPos
			notifications = append(notifications, Notification{
				ID:   string(NotifyOpen) + "/" + pairPos.ID,
				Type: NotifyOpen,
				Message: fmt.Sprintf("🧬 [ALPHA 3-BOOK] Novo Par StatArb Aberto\n• Par: %s (%s / %s)\n• Z-Score: %.2f | Beta OLS: %.2f | Corr: %.2f\n• Margem: $%.2f (2.0x) | Time-Stop: 48h",
					pairPos.PairID, pairPos.SideA, pairPos.SideB, pairPos.EntryZ, pairPos.Beta, ps.Corr, pairPos.Margin),
			})
		}
	}

	p.markEquity()
	p.updateReconciliationFlag()
	return notifications, nil
}

func (p *Portfolio) applyPairFunding(pair *PairPosition, settlements map[string][]monitor.FundingSettlement, now time.Time) {
	if pair == nil || len(settlements) == 0 {
		return
	}
	settle := func(sym, side string, sz float64, lastAt time.Time) time.Time {
		after := pair.EntryTime
		if lastAt.After(after) {
			after = lastAt
		}
		for _, ev := range settlements[sym] {
			if !ev.At.After(after) || ev.At.After(now) || !ev.Price.IsPositive() {
				continue
			}
			amount := dec(sz).Mul(ev.Price).Mul(ev.Rate).Mul(direction(side)).Neg()
			p.CashEvents = append(p.CashEvents, CashEvent{
				ID: pair.ID + "/" + sym + "/funding/" + ev.At.UTC().Format(time.RFC3339Nano),
				Kind: "FUNDING", At: ev.At.UTC(), PositionID: pair.ID, Amount: amount,
			})
			p.CashBalance = number(dec(p.CashBalance).Add(amount))
			pair.AccruedFunding = number(dec(pair.AccruedFunding).Add(amount))
			if ev.At.UTC().Format("2006-01-02") == p.DailyStats.Date {
				p.DailyStats.RealizedPnL = number(dec(p.DailyStats.RealizedPnL).Add(amount))
			}
			after = ev.At.UTC()
		}
		return after
	}
	pair.LastFundingA = settle(pair.SymbolA, pair.SideA, pair.SizeA, pair.LastFundingA)
	pair.LastFundingB = settle(pair.SymbolB, pair.SideB, pair.SizeB, pair.LastFundingB)
}

func (p *Portfolio) estimatePairPnL(pair *PairPosition, pxA, pxB float64, isStop bool) (float64, float64) {
	slip := 0.0
	if isStop {
		slip = p.Slippage
	}
	exA := exitPriceAt(pxA, slip, pair.TickSizeA, pair.SideA)
	exB := exitPriceAt(pxB, slip, pair.TickSizeB, pair.SideB)
	grossA := dec(exA).Sub(dec(pair.EntryPriceA)).Mul(dec(pair.SizeA)).Mul(direction(pair.SideA))
	grossB := dec(exB).Sub(dec(pair.EntryPriceB)).Mul(dec(pair.SizeB)).Mul(direction(pair.SideB))
	fees := dec(pair.EntryPriceA).Mul(dec(pair.SizeA)).Add(dec(exA).Mul(dec(pair.SizeA))).
		Add(dec(pair.EntryPriceB).Mul(dec(pair.SizeB))).Add(dec(exB).Mul(dec(pair.SizeB))).
		Mul(dec(p.FeeRate))
	net := grossA.Add(grossB).Sub(fees)
	return number(net), number(fees)
}

func ternarySign(v float64) string {
	if v >= 0 {
		return "+"
	}
	return ""
}
