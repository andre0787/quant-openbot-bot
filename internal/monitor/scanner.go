// Package monitor evaluates strategies against public market data.
package monitor

import (
	"context"
	"fmt"
	"github.com/shopspring/decimal"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"quant-openbot-bot/internal/backtest"
	"quant-openbot-bot/internal/indicators"
	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/risk"
	"quant-openbot-bot/internal/venues/okx"
)

const Interval = 5 * time.Minute

type Market interface {
	MarketInstruments(context.Context) ([]okx.MarketInstrument, error)
	OpenInterestUSD(context.Context) (map[string]float64, error)
	ClosedCandles(context.Context, string, string, int) ([]models.Candle, error)
}

type Signal struct {
	Strategy       string  `json:"strategy"`
	Side           string  `json:"side"`
	ReferencePrice float64 `json:"reference_price"`
	ReferenceStop  float64 `json:"reference_stop"`
}

type Reading struct {
	ADX              float64        `json:"adx,omitempty"`
	RSI14            float64        `json:"rsi14,omitempty"`
	ATR14            float64        `json:"atr14,omitempty"`
	ATRPercentile    float64        `json:"atr_percentile,omitempty"`
	EMA200           float64        `json:"ema200,omitempty"`
	CloseAboveEMA200 bool           `json:"close_above_ema200,omitempty"`
	BullishTrend     bool           `json:"bullish_trend,omitempty"`
	VolumeZScore     float64        `json:"volume_zscore,omitempty"`
	TrendAligned     bool           `json:"trend_aligned,omitempty"`
	StrategyStates   map[string]int `json:"strategy_states,omitempty"`
	Regime           string         `json:"regime,omitempty"`
	ATRFraction      float64        `json:"atr_fraction,omitempty"`
	Timeframe        string         `json:"timeframe"`
	ClosedAt         time.Time      `json:"closed_at,omitempty"`
	ClosePrice       float64        `json:"close_price,omitempty"`
	Status           string         `json:"status"`
	Signals          []Signal       `json:"signals,omitempty"`
}

type Asset struct {
	Spec     InstrumentSpec `json:"instrument_spec"`
	Status   string         `json:"status"`
	Symbol   string         `json:"symbol"`
	Class    string         `json:"class"`
	OIUSD    float64        `json:"open_interest_usd"`
	Readings []Reading      `json:"readings"`
}

type RotationSignal struct {
	Symbol         string    `json:"symbol"`
	Side           string    `json:"side"`
	AnnVol         float64   `json:"ann_vol"`
	ReferencePrice float64   `json:"reference_price"`
	ClosedAt       time.Time `json:"closed_at"`
}

type PairSignal struct {
	PairID   string    `json:"pair_id"`
	SymbolA  string    `json:"symbol_a"`
	SymbolB  string    `json:"symbol_b"`
	Side     string    `json:"side"` // "LONG_A_SHORT_B", "SHORT_A_LONG_B", "FLAT"
	Dir      int       `json:"dir"`
	Beta     float64   `json:"beta"`
	Corr     float64   `json:"corr"`
	ZScore   float64   `json:"z_score"`
	PriceA   float64   `json:"price_a"`
	PriceB   float64   `json:"price_b"`
	ClosedAt time.Time `json:"closed_at"`
}

type Snapshot struct {
	MarginRegime    *risk.DynamicMarginAllocation  `json:"margin_regime,omitempty"`
	Funding         map[string][]FundingSettlement `json:"funding_settlements,omitempty"`
	Quotes          map[string]Quote               `json:"protection_quotes,omitempty"`
	RotationSignals []RotationSignal               `json:"rotation_signals,omitempty"`
	PairSignals     []PairSignal                   `json:"pair_signals,omitempty"`
	BTC4HADX        float64                        `json:"btc_4h_adx,omitempty"`
	BTCBull         bool                           `json:"btc_bull,omitempty"`
	BTCBear         bool                           `json:"btc_bear,omitempty"`
	CheckedAt       time.Time                      `json:"checked_at"`
	Assets          []Asset                        `json:"assets"`
	Evaluated       int                            `json:"evaluated"`
	Ready           int                            `json:"ready"`
	Error           string                         `json:"error,omitempty"`
}

type Scanner struct {
	market Market
	clock  Clock
	latest atomic.Pointer[Snapshot]
	quotes atomic.Pointer[map[string]Quote]
}

func New(market Market) *Scanner { return NewWithClock(market, UTCClock{}) }

func NewWithClock(market Market, clock Clock) *Scanner { return &Scanner{market: market, clock: clock} }

func (s *Scanner) Snapshot() Snapshot {
	if snap := s.latest.Load(); snap != nil {
		view := *snap
		if quotes := s.quotes.Load(); quotes != nil {
			view.Quotes = *quotes
		}
		return view
	}
	return Snapshot{}
}

func (s *Scanner) Scan(ctx context.Context) Snapshot {
	cycle, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	snap := s.scan(cycle, s.clock.Now().UTC())
	snap.CheckedAt = s.clock.Now().UTC()
	s.latest.Store(&snap)
	return snap
}

func (s *Scanner) scan(ctx context.Context, now time.Time) Snapshot {
	instruments, catalogErr := s.market.MarketInstruments(ctx)
	oi, oiErr := s.market.OpenInterestUSD(ctx)
	snap := Snapshot{}
	if catalogErr != nil || oiErr != nil {
		snap.Error = "Catálogo ou open interest da OKX indisponível"
	}
	catalog := make(map[string]okx.MarketInstrument, len(instruments))
	for _, inst := range instruments {
		catalog[inst.Symbol] = inst
	}
	snap.Assets = catalogAssets(catalog, oi)
	pace := time.NewTicker(100 * time.Millisecond)
	defer pace.Stop()
	frames := []string{"1H", "2H", "4H"}
	bars1H := make(map[string][]models.Candle, len(snap.Assets))
	var btc4HBars []models.Candle
	aborted := false
	for i, asset := range snap.Assets {
		if aborted {
			break
		}
		if asset.Status != "Em avaliação" {
			continue
		}
		ready := 0
		for _, frame := range frames {
			reading := Reading{Timeframe: frame, Status: "Consulta pendente"}
			select {
			case <-ctx.Done():
				snap.Error = "Ciclo parcial. Prazo de consulta atingido."
				aborted = true
			case <-pace.C:
				bars, err := s.market.ClosedCandles(ctx, asset.Symbol, frame, 300)
				if err == nil {
					if frame == "1H" {
						bars1H[asset.Symbol] = bars
					} else if frame == "4H" && asset.Symbol == "BTC-USDT-SWAP" {
						btc4HBars = bars
					}
					reading = EvaluateClosedBars(asset.Symbol, frame, bars, now)
				} else {
					reading.Status = "Dados indisponíveis"
				}
			}
			snap.Assets[i].Readings = append(snap.Assets[i].Readings, reading)
			if reading.Status == "Avaliado" {
				ready++
				snap.Evaluated++
			}
			if aborted {
				break
			}
		}
		if ready >= 2 {
			snap.Ready++
			snap.Assets[i].Status = "Avaliado"
		} else {
			snap.Assets[i].Status = "Leituras incompletas"
		}
	}
	EvaluateAlphaSnapshot(&snap, bars1H, btc4HBars, now)
	s.attachExecution(ctx, &snap, catalog)
	snap.SetMarketRegime()
	return snap
}

// EvaluateAlphaSnapshot populates BTC-Gated Momentum Rotation and StatArb Core8 Pair signals
// from closed 1H and BTC 4H candles without look-ahead bias.
func EvaluateAlphaSnapshot(snap *Snapshot, bars1H map[string][]models.Candle, btc4HBars []models.Candle, now time.Time) {
	if snap == nil {
		return
	}
	closed1H := now.UTC().Truncate(time.Hour)
	rotDecisions, adx4, bull, bear := backtest.EvaluateLiveRotation(bars1H, btc4HBars, backtest.DefaultBTCGatedRotationConfig())
	snap.BTC4HADX = adx4
	snap.BTCBull = bull
	snap.BTCBear = bear
	snap.RotationSignals = make([]RotationSignal, 0, len(rotDecisions))
	for _, d := range rotDecisions {
		snap.RotationSignals = append(snap.RotationSignals, RotationSignal{
			Symbol:         d.Symbol,
			Side:           d.Side,
			AnnVol:         d.AnnVol,
			ReferencePrice: d.ReferencePrice,
			ClosedAt:       closed1H,
		})
	}
	pairEvals := backtest.EvaluateLivePairs(bars1H, backtest.DefaultPairsStatArbConfig())
	snap.PairSignals = make([]PairSignal, 0, len(pairEvals))
	for _, pe := range pairEvals {
		side := "FLAT"
		if pe.Dir > 0 {
			side = "LONG_A_SHORT_B"
		} else if pe.Dir < 0 {
			side = "SHORT_A_LONG_B"
		}
		snap.PairSignals = append(snap.PairSignals, PairSignal{
			PairID:   pe.Pair.A + "/" + pe.Pair.B,
			SymbolA:  pe.Pair.A,
			SymbolB:  pe.Pair.B,
			Side:     side,
			Dir:      pe.Dir,
			Beta:     pe.Beta,
			Corr:     pe.Corr,
			ZScore:   pe.ZScore,
			PriceA:   pe.PriceA,
			PriceB:   pe.PriceB,
			ClosedAt: closed1H,
		})
	}
}

const (
	ethSymbol = "ETH-USDT-SWAP"
	solSymbol = "SOL-USDT-SWAP"
)

// assessETH1H mirrors the parameters chosen by the ETH-only leveraged study
// (docs/qa/eth-alavancado-1h.json): composite score 6.5/3.5, ATR stop 3.0,
// long and short.
func assessETH1H(bars []models.Candle, err error, now time.Time) Reading {
	r := Reading{Timeframe: "1H", Status: "Dados indisponíveis"}
	if err != nil {
		return r
	}
	if len(bars) < 201 {
		r.Status = "Histórico insuficiente"
		return r
	}
	for i, bar := range bars {
		if bar.Open <= 0 || bar.Low <= 0 || bar.Close <= 0 || bar.High < max(bar.Open, bar.Close) || bar.Low > min(bar.Open, bar.Close) || bar.Volume < 0 || (i > 0 && bar.Timestamp <= bars[i-1].Timestamp) {
			r.Status = "Histórico inválido"
			return r
		}
	}
	const span = time.Hour
	r.ClosedAt = time.UnixMilli(bars[len(bars)-1].Timestamp).UTC().Add(span)
	r.ClosePrice = bars[len(bars)-1].Close
	if !r.ClosedAt.Equal(now.Truncate(span)) {
		r.Status = "Aguardando candle fechado recente"
		return r
	}
	sig := backtest.PrepareSignals(ethSymbol, bars).ApplyConfig(backtest.ScoreConfig{
		Threshold: 6.5, ExitScore: 3.5, ATRMult: 3.0, AllowShort: true, Regime: true,
	})
	i := len(bars) - 1
	r.StrategyStates = map[string]int{"eth-leveraged": int(sig.Target[i])}
	if sig.Target[i] != 0 && sig.Target[i] != sig.Target[i-1] {
		price := bars[i].Close
		stop := price * (1 - float64(sig.Target[i])*sig.Stop[i])
		side := "LONG"
		if sig.Target[i] < 0 {
			side = "SHORT"
		}
		r.Signals = append(r.Signals, Signal{
			Strategy: "ETH Alavancado", Side: side,
			ReferencePrice: price, ReferenceStop: stop,
		})
	}

	setRegime(&r, bars)
	r.Status = "Avaliado"
	return r
}

// assessSOL1H implements the specialized SOL 1H Breakout with Pullback Confirmation strategy:
// Entry: Breakout of 20-bar High/Low when Trend EMA200 confirms and a retest/pullback occurs.
// Risk: 3.0x ATR Stop Loss, Breakeven at +1.1R, Take Profit at +2.0R, trailing stop agile.
func assessSOL1H(bars []models.Candle, err error, now time.Time) Reading {
	r := Reading{Timeframe: "1H", Status: "Dados indisponíveis"}
	if err != nil {
		return r
	}
	if len(bars) < 201 {
		r.Status = "Histórico insuficiente"
		return r
	}
	for i, bar := range bars {
		if bar.Open <= 0 || bar.Low <= 0 || bar.Close <= 0 || bar.High < max(bar.Open, bar.Close) || bar.Low > min(bar.Open, bar.Close) || bar.Volume < 0 || (i > 0 && bar.Timestamp <= bars[i-1].Timestamp) {
			r.Status = "Histórico inválido"
			return r
		}
	}
	const span = time.Hour
	r.ClosedAt = time.UnixMilli(bars[len(bars)-1].Timestamp).UTC().Add(span)
	r.ClosePrice = bars[len(bars)-1].Close
	if !r.ClosedAt.Equal(now.Truncate(span)) {
		r.Status = "Aguardando candle fechado recente"
		return r
	}

	n := len(bars)
	closes := make([]float64, n)
	for i, b := range bars {
		closes[i] = b.Close
	}
	ema200 := indicators.CalculateEMA(closes, 200)
	ema21 := indicators.CalculateEMA(closes, 21)
	atr := indicators.CalculateATR(bars, 14)
	if atr <= 0 {
		r.Status = "ATR inválido"
		return r
	}

	lastBar := bars[n-1]
	// Check 20-bar Donchian channel
	lookback := 20
	hh := -1.0
	ll := 1e9
	for j := n - 1 - lookback; j < n-1; j++ {
		if bars[j].High > hh {
			hh = bars[j].High
		}
		if bars[j].Low < ll {
			ll = bars[j].Low
		}
	}

	// Breakout + Pullback confirmation:
	// Bullish: Close > hh OR (lastBar.Low <= ema21 && lastBar.Close > ema21) above EMA200
	if lastBar.Close > ema200 {
		if (lastBar.Close > hh) || (lastBar.Low <= ema21 && lastBar.Close > ema21 && lastBar.Close > closes[n-2]) {
			stop := lastBar.Close - 3.0*atr
			r.Signals = append(r.Signals, Signal{
				Strategy:       "SOL Especialista Breakout",
				Side:           "LONG",
				ReferencePrice: lastBar.Close,
				ReferenceStop:  stop,
			})
		}
	} else if lastBar.Close < ema200 {
		if (lastBar.Close < ll) || (lastBar.High >= ema21 && lastBar.Close < ema21 && lastBar.Close < closes[n-2]) {
			stop := lastBar.Close + 3.0*atr
			r.Signals = append(r.Signals, Signal{
				Strategy:       "SOL Especialista Breakout",
				Side:           "SHORT",
				ReferencePrice: lastBar.Close,
				ReferenceStop:  stop,
			})
		}
	}

	setRegime(&r, bars)
	r.Status = "Avaliado"
	return r
}

func catalogAssets(catalog map[string]okx.MarketInstrument, oi map[string]float64) []Asset {
	assets := make([]Asset, 0, len(officialSymbols))
	for _, symbol := range officialSymbols {
		volume := oi[symbol]
		if math.IsNaN(volume) || math.IsInf(volume, 0) || volume < 0 {
			volume = 0
		}
		asset := Asset{Symbol: symbol, Class: AssetClass(symbol), OIUSD: volume, Status: "Instrumento indisponível"}
		if catalog[symbol].State == "live" {
			asset.Status = "Em avaliação"
		}
		assets = append(assets, asset)
	}
	return assets
}

func assess(symbol, frame string, span time.Duration, bars []models.Candle, err error, now time.Time) Reading {
	r := Reading{Timeframe: frame, Status: "Dados indisponíveis"}
	if err != nil {
		return r
	}
	if len(bars) < 201 {
		r.Status = "Histórico insuficiente"
		return r
	}
	for i, bar := range bars {
		if bar.Open <= 0 || bar.Low <= 0 || bar.Close <= 0 || bar.High < max(bar.Open, bar.Close) || bar.Low > min(bar.Open, bar.Close) || bar.Volume < 0 || (i > 0 && bar.Timestamp <= bars[i-1].Timestamp) {
			r.Status = "Histórico inválido"
			return r
		}
	}
	r.ClosedAt = time.UnixMilli(bars[len(bars)-1].Timestamp).UTC().Add(span)
	r.ClosePrice = bars[len(bars)-1].Close
	if !r.ClosedAt.Equal(now.Truncate(span)) {
		r.Status = "Aguardando candle fechado recente"
		return r
	}
	momentum := backtest.PrepareSignals(symbol, bars)
	base := backtest.DefaultBreakoutConfig()
	base.EntryLookback, base.ExitLookback = 20, 10
	fast := backtest.BreakoutSignals(symbol, bars, base)
	base = backtest.DefaultBreakoutConfig()
	standard := backtest.BreakoutSignals(symbol, bars, base)
	base.ATRMult = 2.5
	confirmed := backtest.ConfirmBreakout(backtest.BreakoutSignals(symbol, bars, base), momentum, 6)
	composite := momentum.ApplyConfig(backtest.ScoreConfig{Threshold: 6.5, ExitScore: 3.5, ATRMult: 2.5, AllowShort: true, Regime: true})

	emaPlan := backtest.EMATrend{Fast: 9, Slow: 100, ATRMult: 2.0}.Plan(bars)
	emaTrend := backtest.SymbolSignals{
		Symbol: symbol,
		Bars:   bars,
		Target: emaPlan.Target,
		Stop:   emaPlan.StopFrac,
	}

	d55Cfg := backtest.DefaultBreakoutConfig()
	d55Cfg.EntryLookback, d55Cfg.ExitLookback = 55, 20
	d55Cfg.ATRMult = 3.0
	donchian55 := backtest.BreakoutSignals(symbol, bars, d55Cfg)

	for _, v := range []struct {
		name string
		run  backtest.SymbolSignals
	}{
		{"Donchian 20/10", fast},
		{"Donchian 40/20", standard},
		{"Donchian 40/20 + Momentum", confirmed},
		{"Momento composto 6,5", composite},
		{"EMA Trend 9/100", emaTrend},
		{"Donchian 55/20 ATR 3.0", donchian55},
	} {
		i := len(bars) - 1
		if v.run.Target[i] != 0 && v.run.Target[i] != v.run.Target[i-1] {
			price := bars[i].Close
			stop := price * (1 - float64(v.run.Target[i])*v.run.Stop[i])
			side := "LONG"
			if v.run.Target[i] < 0 {
				side = "SHORT"
			}
			r.Signals = append(r.Signals, Signal{Strategy: v.name, Side: side, ReferencePrice: price, ReferenceStop: stop})
		}
	}

	bullSweep, bearSweep := indicators.DetectLiquiditySweep(bars, 20)
	lastBar := bars[len(bars)-1]
	atr := indicators.CalculateATR(bars, 14)
	if atr > 0 {
		if bullSweep {
			stopPrice := lastBar.High + 0.5*atr
			r.Signals = append(r.Signals, Signal{
				Strategy:       "Liquidity Sweep (OpenMarket)",
				Side:           "SHORT",
				ReferencePrice: lastBar.Close,
				ReferenceStop:  stopPrice,
			})
		} else if bearSweep {
			stopPrice := lastBar.Low - 0.5*atr
			r.Signals = append(r.Signals, Signal{
				Strategy:       "Liquidity Sweep (OpenMarket)",
				Side:           "LONG",
				ReferencePrice: lastBar.Close,
				ReferenceStop:  stopPrice,
			})
		}
	}

	// True Squeeze Fire (Bollinger Bands Squeeze + Keltner Channels como ignição precoce)
	if len(bars) >= 25 && atr > 0 {
		hadPriorSqueeze := false
		for lookback := 1; lookback <= 6; lookback++ {
			idx := len(bars) - 1 - lookback
			if idx >= 20 {
				sqOn, _, _ := indicators.CalculateSqueeze(bars[:idx+1], 20, 2.0, 14, 1.5)
				if sqOn {
					hadPriorSqueeze = true
					break
				}
			}
		}

		currSqOn, currRatio, _ := indicators.CalculateSqueeze(bars, 20, 2.0, 14, 1.5)
		squeezeFired := hadPriorSqueeze && !currSqOn && currRatio > 1.0

		if squeezeFired {
			// Tier validation: Tier 1 operates with regular momentum;
			// Tier 2 requires institutional volume expansion (VolumeZScore >= 1.2) or strong trend (ADX >= 25).
			isTier1 := false
			tier1Symbols := []string{"BTC", "ETH", "SOL", "LINK", "TIA", "NVDA", "AAPL", "TSLA", "XAU"}
			for _, t1 := range tier1Symbols {
				if strings.Contains(symbol, t1) {
					isTier1 = true
					break
				}
			}

			tierAllowed := true
			if !isTier1 {
				volZ := indicators.CalculateVolumeZScore(bars, 20)
				adx, _, _ := indicators.CalculateADX(bars, 14)
				if volZ < 1.2 && adx < 25.0 {
					tierAllowed = false
				}
			}

			if tierAllowed {
				closes := make([]float64, len(bars))
				for idx, b := range bars {
					closes[idx] = b.Close
				}
				ema21 := indicators.CalculateEMA(closes, 21)
				ema200 := indicators.CalculateEMA(closes, 200)
				_, _, macdHist, _ := indicators.CalculateMACD(bars, 12, 26, 9)

				if lastBar.Close > ema21 && macdHist > 0 && lastBar.Close > ema200 {
					stopPrice := lastBar.Close - 3.5*atr
					r.Signals = append(r.Signals, Signal{
						Strategy:       "True Squeeze Fire (Ignição Precoce)",
						Side:           "LONG",
						ReferencePrice: lastBar.Close,
						ReferenceStop:  stopPrice,
					})
				} else if lastBar.Close < ema21 && macdHist < 0 && lastBar.Close < ema200 {
					stopPrice := lastBar.Close + 3.5*atr
					r.Signals = append(r.Signals, Signal{
						Strategy:       "True Squeeze Fire (Ignição Precoce)",
						Side:           "SHORT",
						ReferencePrice: lastBar.Close,
						ReferenceStop:  stopPrice,
					})
				}
			}
		}
	}

	if frame == "1H" {
		if side, stop, ok := backtest.LatestRegimeMRSignal(bars, backtest.DefaultRegimeMRConfig()); ok {
			sideStr := "LONG"
			if side < 0 {
				sideStr = "SHORT"
			}
			r.Signals = append(r.Signals, Signal{
				Strategy:       backtest.RegimeMRStrategyName,
				Side:           sideStr,
				ReferencePrice: lastBar.Close,
				ReferenceStop:  stop,
			})
		}
	}

	setRegime(&r, bars)
	r.Status = "Avaliado"
	return r
}

// assessSOL1H implements the specialized SOL 1H Breakout with Pullback Confirmation strategy:

type executionMarket interface {
	SwapQuotes(context.Context) ([]okx.Quote, error)
	SwapFunding(context.Context, string) (string, time.Duration, error)
}

func (s *Scanner) attachExecution(ctx context.Context, snap *Snapshot, catalog map[string]okx.MarketInstrument) {
	market, ok := s.market.(executionMarket)
	if !ok {
		return
	}
	alphaSyms := make(map[string]bool, len(snap.RotationSignals)+2*len(snap.PairSignals))
	for _, rs := range snap.RotationSignals {
		alphaSyms[rs.Symbol] = true
	}
	for _, ps := range snap.PairSignals {
		alphaSyms[ps.SymbolA] = true
		alphaSyms[ps.SymbolB] = true
	}
	for i := range snap.Assets {
		asset := &snap.Assets[i]
		inst := catalog[asset.Symbol]
		if inst.State != "live" || inst.ContractType != "linear" || inst.Settlement != "USDT" ||
			inst.ContractCurrency+"-USDT-SWAP" != asset.Symbol {
			continue
		}
		tick, e1 := decimal.NewFromString(inst.Tick)
		lot, e2 := decimal.NewFromString(inst.Lot)
		minimum, e3 := decimal.NewFromString(inst.MinSize)
		contract, e4 := decimal.NewFromString(inst.ContractValue)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !contract.IsPositive() {
			continue
		}
		asset.Spec = InstrumentSpec{Tick: tick, Lot: lot.Mul(contract), MinSize: minimum.Mul(contract)}
		var hasSignal bool
		for _, reading := range asset.Readings {
			hasSignal = hasSignal || len(reading.Signals) > 0
		}
		if hasSignal || alphaSyms[asset.Symbol] || asset.Symbol == ethSymbol || asset.Symbol == "BTC-USDT-SWAP" {
			if value, interval, err := market.SwapFunding(ctx, asset.Symbol); err == nil {
				if rate, err := decimal.NewFromString(value); err == nil {
					asset.Spec.Funding = &rate
					asset.Spec.FundingIntervalHours = interval.Hours()
				}
			}
		}
	}
	quotes, err := s.refreshQuotes(ctx, market)
	if err != nil {
		snap.Error = "Cotações de proteção indisponíveis"
		return
	}
	snap.Quotes = quotes
	if source, ok := s.market.(interface {
		RecentSettledFunding(context.Context, string) ([]okx.SettledFunding, error)
		MarkCloses(context.Context, string) (map[int64]string, error)
	}); ok {
		snap.Funding = make(map[string][]FundingSettlement)
		if previous := s.latest.Load(); previous != nil {
			cutoff := s.clock.Now().UTC().Add(-48 * time.Hour)
			for symbol, events := range previous.Funding {
				for _, event := range events {
					if event.At.After(cutoff) {
						snap.Funding[symbol] = append(snap.Funding[symbol], event)
					}
				}
			}
		}
		for _, asset := range snap.Assets {
			quote, ok := snap.Quotes[asset.Symbol]
			if !ok || !quote.Valid(s.clock.Now().UTC()) {
				continue
			}
			rows, err := source.RecentSettledFunding(ctx, asset.Symbol)
			if err != nil {
				continue
			}
			events := snap.Funding[asset.Symbol]
			var marks map[int64]string
			for _, row := range rows {
				rate, e1 := decimal.NewFromString(row.Rate)
				ts, e2 := strconv.ParseInt(row.Timestamp, 10, 64)
				if e1 != nil || e2 != nil {
					continue
				}
				at := time.UnixMilli(ts).UTC()
				if at.After(quote.At) || quote.At.Sub(at) > 48*time.Hour {
					continue
				}
				duplicate := false
				for _, event := range events {
					duplicate = duplicate || event.At.Equal(at)
				}
				if duplicate {
					continue
				}
				if marks == nil {
					marks, err = source.MarkCloses(ctx, asset.Symbol)
					if err != nil {
						break
					}
				}
				mark, err := decimal.NewFromString(marks[ts])
				if err != nil || !mark.IsPositive() {
					continue
				}
				events = append(events, FundingSettlement{At: at, Rate: rate, Price: mark})
			}

			sort.Slice(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })
			snap.Funding[asset.Symbol] = events
		}
	}
}

func (s *Scanner) RefreshProtection(ctx context.Context) error {
	market, ok := s.market.(executionMarket)
	if !ok {
		return nil
	}
	_, err := s.refreshQuotes(ctx, market)
	return err
}

func (s *Scanner) refreshQuotes(ctx context.Context, market executionMarket) (map[string]Quote, error) {
	rows, err := market.SwapQuotes(ctx)
	if err != nil {
		return nil, err
	}
	quotes := make(map[string]Quote, len(rows))
	for _, row := range rows {
		bid, e1 := decimal.NewFromString(row.Bid)
		ask, e2 := decimal.NewFromString(row.Ask)
		ts, e3 := strconv.ParseInt(row.Timestamp, 10, 64)
		if e1 == nil && e2 == nil && e3 == nil {
			quotes[row.Symbol] = Quote{Bid: bid, Ask: ask, At: time.UnixMilli(ts).UTC()}
		}
	}
	if len(quotes) == 0 {
		return nil, fmt.Errorf("nenhuma cotação pública válida")
	}
	s.quotes.Store(&quotes)
	return quotes, nil
}

// EvaluateClosedBars is shared by the monitor and historical replay. The
// caller supplies only bars whose close boundary has passed.
func EvaluateClosedBars(symbol, frame string, bars []models.Candle, now time.Time) Reading {
	if frame == "1H" {
		switch symbol {
		case ethSymbol:
			r := assessETH1H(bars, nil, now)
			appendRegimeMR(&r, bars)
			return r
		case solSymbol:
			r := assessSOL1H(bars, nil, now)
			appendRegimeMR(&r, bars)
			return r
		}
	}
	span, err := time.ParseDuration(strings.ToLower(frame))
	if err != nil || span <= 0 {
		return Reading{Timeframe: frame, Status: "Timeframe inválido"}
	}
	return assess(symbol, frame, span, bars, nil, now)
}

func appendRegimeMR(r *Reading, bars []models.Candle) {
	if r.Status != "Avaliado" || len(bars) == 0 {
		return
	}
	if side, stop, ok := backtest.LatestRegimeMRSignal(bars, backtest.DefaultRegimeMRConfig()); ok {
		sideStr := "LONG"
		if side < 0 {
			sideStr = "SHORT"
		}
		r.Signals = append(r.Signals, Signal{
			Strategy:       backtest.RegimeMRStrategyName,
			Side:           sideStr,
			ReferencePrice: bars[len(bars)-1].Close,
			ReferenceStop:  stop,
		})
	}
}
