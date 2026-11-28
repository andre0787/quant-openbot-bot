package backtest

import (
	"math"
	"sort"

	"quant-openbot-bot/internal/models"
)

// CryptoPair defines a cointegrated/correlated pair (A, B) for StatArb.
type CryptoPair struct {
	A, B string
}

// Core8Pairs lists the 8 empirically validated crypto pairs from the 11-crypto universe.
var Core8Pairs = []CryptoPair{
	{"ETH-USDT-SWAP", "BTC-USDT-SWAP"},
	{"SOL-USDT-SWAP", "ETH-USDT-SWAP"},
	{"SOL-USDT-SWAP", "BTC-USDT-SWAP"},
	{"ARB-USDT-SWAP", "UNI-USDT-SWAP"},
	{"NEAR-USDT-SWAP", "SUI-USDT-SWAP"},
	{"LINK-USDT-SWAP", "INJ-USDT-SWAP"},
	{"HYPE-USDT-SWAP", "SOL-USDT-SWAP"},
	{"PYTH-USDT-SWAP", "ARB-USDT-SWAP"},
}

// PairsStatArbConfig parameterizes causal OLS pair trading.
type PairsStatArbConfig struct {
	LookbackH     int
	ZEntry        float64
	ZExit         float64
	ZStop         float64
	MaxHoldH      int
	MinBeta       float64
	MaxBeta       float64
	MinCorr       float64
	NotionalLeg   float64
	MaxPairsOpen  int
	FeeRate       float64
	Slippage      float64
	InitialEquity float64
}

// DefaultPairsStatArbConfig returns the frozen IS-calibrated parameters for Core8 Pairs.
func DefaultPairsStatArbConfig() PairsStatArbConfig {
	return PairsStatArbConfig{
		LookbackH:     72,
		ZEntry:        2.2,
		ZExit:         0.2,
		ZStop:         3.5,
		MaxHoldH:      48,
		MinBeta:       0.2,
		MaxBeta:       3.0,
		MinCorr:       0.65,
		NotionalLeg:   60.0,
		MaxPairsOpen:  4,
		FeeRate:       0.001,
		Slippage:      0.0002,
		InitialEquity: 1000.0,
	}
}

// BTCGatedRotationConfig parameterizes volatility-normalized momentum rotation gated by BTC 4H ADX & EMA200.
type BTCGatedRotationConfig struct {
	LookbackH      int
	VolH           int
	RebalanceH     int
	TopK           int
	BotK           int
	BTCADXMin      float64
	TargetGrossLev float64
	MaxMarginPct   float64
	FeeRate        float64
	Slippage       float64
	InitialEquity  float64
}

// DefaultBTCGatedRotationConfig returns the frozen IS-calibrated parameters for BTC-Gated Momentum Rotation.
func DefaultBTCGatedRotationConfig() BTCGatedRotationConfig {
	return BTCGatedRotationConfig{
		LookbackH:      48,
		VolH:           72,
		RebalanceH:     12,
		TopK:           3,
		BotK:           3,
		BTCADXMin:      20.0,
		TargetGrossLev: 1.0,
		MaxMarginPct:   0.35,
		FeeRate:        0.0,
		Slippage:       0.0002,
		InitialEquity:  1000.0,
	}
}

// AlphaRunMetrics captures rigorous OOS metrics matching the promotion gates.
type AlphaRunMetrics struct {
	NetPnL       float64
	ProfitFactor float64
	Sharpe       float64
	Sortino      float64
	Calmar       float64
	MaxDDPct     float64
	WinRatePct   float64
	Trades       int
	PassesGates  bool
	EquityCurve  []float64
	Timestamps   []int64
	TradePnLs    []float64
}

// PassesPromotionGates checks strict backtest-expert OOS gates.
func (m AlphaRunMetrics) PassesPromotionGates(minTrades int) bool {
	return m.Trades >= minTrades &&
		m.ProfitFactor >= 1.25 &&
		m.Sharpe >= 1.0 &&
		m.Sortino >= 1.5 &&
		m.MaxDDPct < 10.0
}

// PairSignalSnapshot represents one causal pair evaluation at bar close i.
type PairSignalSnapshot struct {
	Pair CryptoPair
	Dir  int // 1 = Long A / Short B, -1 = Short A / Long B, 0 = flat
	Beta float64
	Corr float64
	Z    float64
}

// EvaluatePairWindow computes causal OLS beta, correlation, and z-score on log prices
// over a trailing window of length LookbackH+1 (prices[0..LookbackH], where stats use
// prices[0..LookbackH-1] and z-score evaluates prices[LookbackH]).
func EvaluatePairWindow(logA, logB []float64, cfg PairsStatArbConfig) (beta, corr, z float64, ok bool) {
	if len(logA) != len(logB) || len(logA) < 10 {
		return 0, 0, 0, false
	}
	n := len(logA)
	m := n - 1
	da := make([]float64, m-1)
	db := make([]float64, m-1)
	for i := 1; i < m; i++ {
		da[i-1] = logA[i] - logA[i-1]
		db[i-1] = logB[i] - logB[i-1]
	}
	meanA, meanB := meanSlice(da), meanSlice(db)
	var cov, varA, varB float64
	for i := range da {
		xa, xb := da[i]-meanA, db[i]-meanB
		cov += xa * xb
		varA += xa * xa
		varB += xb * xb
	}
	if varB <= 1e-12 || varA <= 1e-12 {
		return 0, 0, 0, false
	}
	beta = cov / varB
	corr = cov / math.Sqrt(varA*varB)
	if beta < cfg.MinBeta || beta > cfg.MaxBeta || corr < cfg.MinCorr {
		return beta, corr, 0, false
	}
	spread := make([]float64, n)
	for i := 0; i < n; i++ {
		spread[i] = logA[i] - beta*logB[i]
	}
	histMean := meanSlice(spread[:m])
	var histVar float64
	for i := 0; i < m; i++ {
		d := spread[i] - histMean
		histVar += d * d
	}
	sd := math.Sqrt(histVar / float64(m))
	if sd <= 1e-8 {
		return beta, corr, 0, false
	}
	z = (spread[n-1] - histMean) / sd
	return beta, corr, z, true
}

func meanSlice(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var s float64
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

// ComputeRotationDesired evaluates BTC-Gated Momentum Rotation signals at bar index i1h.
// Returns desired map symbol -> side (+1 or -1) and annualized volatility map.
func ComputeRotationDesired(closesBySymbol map[string][]float64, symbols []string, btcCloses []float64, btcEMA200 []float64, btc4HADX float64, i1h int, cfg BTCGatedRotationConfig) (map[string]int, map[string]float64) {
	desired := make(map[string]int)
	vols := make(map[string]float64)
	if i1h < max(cfg.LookbackH, cfg.VolH, 200)+1 || i1h >= len(btcCloses) || i1h >= len(btcEMA200) {
		return desired, vols
	}
	if math.IsNaN(btcEMA200[i1h]) || btc4HADX < cfg.BTCADXMin {
		return desired, vols
	}
	btcBull := btcCloses[i1h] > btcEMA200[i1h]
	btcBear := btcCloses[i1h] < btcEMA200[i1h]
	if !btcBull && !btcBear {
		return desired, vols
	}

	type rankItem struct {
		score  float64
		symbol string
		mom    float64
	}
	var scored []rankItem
	for _, sym := range symbols {
		arr := closesBySymbol[sym]
		if i1h >= len(arr) || arr[i1h-cfg.LookbackH] <= 0 || arr[i1h] <= 0 {
			continue
		}
		rets := make([]float64, cfg.VolH)
		valid := true
		for k := 0; k < cfg.VolH; k++ {
			p0, p1 := arr[i1h-cfg.VolH+k], arr[i1h-cfg.VolH+k+1]
			if p0 <= 0 || p1 <= 0 {
				valid = false
				break
			}
			rets[k] = math.Log(p1 / p0)
		}
		if !valid {
			continue
		}
		m := meanSlice(rets)
		var vsum float64
		for _, r := range rets {
			d := r - m
			vsum += d * d
		}
		vol := math.Sqrt(vsum / float64(len(rets)))
		if vol <= 1e-8 {
			continue
		}
		mom := math.Log(arr[i1h] / arr[i1h-cfg.LookbackH])
		vols[sym] = vol * math.Sqrt(24*365)
		scored = append(scored, rankItem{
			score:  mom / (vol * math.Sqrt(float64(cfg.LookbackH))),
			symbol: sym,
			mom:    mom,
		})
	}
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].symbol < scored[j].symbol
	})
	if btcBull {
		limit := min(cfg.TopK, len(scored))
		for k := 0; k < limit; k++ {
			if scored[k].mom > 0 {
				desired[scored[k].symbol] = 1
			}
		}
	} else if btcBear {
		start := max(0, len(scored)-cfg.BotK)
		for k := start; k < len(scored); k++ {
			if scored[k].mom < 0 {
				desired[scored[k].symbol] = -1
			}
		}
	}
	return desired, vols
}

// ResampleHourlyTo4H aggregates closed 1H candles into closed 4H candles aligned to UTC 4H boundaries.
func ResampleHourlyTo4H(bars []models.Candle) []models.Candle {
	if len(bars) == 0 {
		return nil
	}
	const fourHoursMs = 4 * 3600 * 1000
	var out []models.Candle
	var cur models.Candle
	var curBucket int64 = -1
	count := 0
	for _, b := range bars {
		bucket := (b.Timestamp / fourHoursMs) * fourHoursMs
		if bucket != curBucket {
			if count == 4 {
				out = append(out, cur)
			}
			curBucket = bucket
			cur = models.Candle{
				Timestamp: bucket,
				Open:      b.Open,
				High:      b.High,
				Low:       b.Low,
				Close:     b.Close,
				Volume:    b.Volume,
			}
			count = 1
		} else {
			if b.High > cur.High {
				cur.High = b.High
			}
			if b.Low < cur.Low {
				cur.Low = b.Low
			}
			cur.Close = b.Close
			cur.Volume += b.Volume
			count++
		}
	}
	if count == 4 {
		out = append(out, cur)
	}
	return out
}

// ComputeAlphaMetrics calculates daily-UTC Sharpe, Sortino, Calmar, PF, and MaxDD from a high-frequency equity curve.
func ComputeAlphaMetrics(eqCurve []float64, tsMs []int64, tradePnls []float64, initialEquity float64, minTrades int) AlphaRunMetrics {
	m := AlphaRunMetrics{
		Trades:      len(tradePnls),
		EquityCurve: eqCurve,
		Timestamps:  tsMs,
		TradePnLs:   tradePnls,
	}
	if len(eqCurve) == 0 || initialEquity <= 0 {
		return m
	}
	m.NetPnL = eqCurve[len(eqCurve)-1] - initialEquity

	peak := initialEquity
	for _, eq := range eqCurve {
		if eq > peak {
			peak = eq
		}
		if peak > 0 {
			dd := (peak - eq) / peak * 100
			if dd > m.MaxDDPct {
				m.MaxDDPct = dd
			}
		}
	}

	var grossWin, grossLoss float64
	wins := 0
	for _, p := range tradePnls {
		if p > 0 {
			grossWin += p
			wins++
		} else if p < 0 {
			grossLoss += -p
		}
	}
	if len(tradePnls) > 0 {
		m.WinRatePct = float64(wins) / float64(len(tradePnls)) * 100
	}
	if grossLoss > 0 {
		m.ProfitFactor = grossWin / grossLoss
	} else if grossWin > 0 {
		m.ProfitFactor = 99.0
	}

	// Daily UTC returns
	const dayMs = 24 * 3600 * 1000
	type dayEq struct {
		day int64
		eq  float64
	}
	var days []dayEq
	for i, eq := range eqCurve {
		day := tsMs[i] / dayMs
		if len(days) == 0 || days[len(days)-1].day != day {
			days = append(days, dayEq{day: day, eq: eq})
		} else {
			days[len(days)-1].eq = eq
		}
	}
	if len(days) > 1 {
		rets := make([]float64, 0, len(days))
		prev := initialEquity
		for _, d := range days {
			if prev > 0 {
				rets = append(rets, d.eq/prev-1)
			}
			prev = d.eq
		}
		if len(rets) > 1 {
			mean := meanSlice(rets)
			var sumSq, downSq float64
			for _, r := range rets {
				d := r - mean
				sumSq += d * d
				if r < 0 {
					downSq += r * r
				}
			}
			sd := math.Sqrt(sumSq / float64(len(rets)-1))
			if sd > 0 {
				m.Sharpe = (mean / sd) * math.Sqrt(365)
			}
			downSD := math.Sqrt(downSq / float64(len(rets)))
			if downSD > 0 {
				m.Sortino = (mean / downSD) * math.Sqrt(365)
			} else if mean > 0 {
				m.Sortino = 99.0
			}
		}
		annRetPct := (eqCurve[len(eqCurve)-1]/initialEquity - 1) * (365.0 / float64(len(days))) * 100
		if m.MaxDDPct > 0 {
			m.Calmar = annRetPct / m.MaxDDPct
		}
	}
	m.PassesGates = m.PassesPromotionGates(minTrades)
	return m
}

// Crypto11Symbols lists the 11 liquid crypto perpetuals validated for the 3-Book Orthogonal Alpha portfolio.
var Crypto11Symbols = []string{
	"BTC-USDT-SWAP", "ETH-USDT-SWAP", "SOL-USDT-SWAP", "SUI-USDT-SWAP",
	"UNI-USDT-SWAP", "LINK-USDT-SWAP", "ARB-USDT-SWAP", "HYPE-USDT-SWAP",
	"NEAR-USDT-SWAP", "INJ-USDT-SWAP", "PYTH-USDT-SWAP",
}

// LiveRotationDecision is one asset target produced by BTC-Gated Momentum Rotation.
type LiveRotationDecision struct {
	Symbol         string
	Side           string // "LONG" or "SHORT"
	AnnVol         float64
	ReferencePrice float64
}

// EvaluateLiveRotation evaluates causal BTC-Gated Momentum Rotation over aligned closed 1H bars
// and closed BTC 4H bars. Returns desired positions plus BTC 4H ADX and regime flags.
func EvaluateLiveRotation(bars1H map[string][]models.Candle, btc4HBars []models.Candle, cfg BTCGatedRotationConfig) (decisions []LiveRotationDecision, btc4HADX float64, btcBull, btcBear bool) {
	btcBars := bars1H["BTC-USDT-SWAP"]
	if len(btcBars) < 202 || len(btc4HBars) < 30 {
		return nil, 0, false, false
	}
	btcCloses := closes(btcBars)
	btcEMA200 := emaSeries(btcCloses, 200)
	adx4, _, _ := adxSeries(btc4HBars, 14)
	for i := len(adx4) - 1; i >= 0; i-- {
		if !math.IsNaN(adx4[i]) {
			btc4HADX = adx4[i]
			break
		}
	}
	i1h := len(btcBars) - 1
	if math.IsNaN(btcEMA200[i1h]) {
		return nil, btc4HADX, false, false
	}
	btcBull = btcCloses[i1h] > btcEMA200[i1h] && btc4HADX >= cfg.BTCADXMin
	btcBear = btcCloses[i1h] < btcEMA200[i1h] && btc4HADX >= cfg.BTCADXMin

	// Align all Crypto11 closes to the trailing window ending at BTC's latest closed timestamp.
	// ClosedCandles returns the most recent N closed 1H candles ending at the same hour boundary.
	closesBySym := make(map[string][]float64, len(Crypto11Symbols))
	minLen := len(btcBars)
	for _, sym := range Crypto11Symbols {
		arr := bars1H[sym]
		if len(arr) < max(cfg.LookbackH, cfg.VolH, 200)+2 {
			continue
		}
		if len(arr) < minLen {
			minLen = len(arr)
		}
	}
	if minLen < max(cfg.LookbackH, cfg.VolH, 200)+2 {
		return nil, btc4HADX, btcBull, btcBear
	}
	btcTail := btcCloses[len(btcCloses)-minLen:]
	emaTail := btcEMA200[len(btcEMA200)-minLen:]
	var syms []string
	for _, sym := range Crypto11Symbols {
		arr := bars1H[sym]
		if len(arr) >= minLen {
			c := closes(arr[len(arr)-minLen:])
			closesBySym[sym] = c
			syms = append(syms, sym)
		}
	}
	desired, vols := ComputeRotationDesired(closesBySym, syms, btcTail, emaTail, btc4HADX, minLen-1, cfg)
	for _, sym := range syms {
		sideInt := desired[sym]
		if sideInt == 0 {
			continue
		}
		side := "LONG"
		if sideInt < 0 {
			side = "SHORT"
		}
		c := closesBySym[sym]
		decisions = append(decisions, LiveRotationDecision{
			Symbol:         sym,
			Side:           side,
			AnnVol:         vols[sym],
			ReferencePrice: c[len(c)-1],
		})
	}
	return decisions, btc4HADX, btcBull, btcBear
}

// LivePairEval is one causal Core8 pair evaluation over closed 1H bars.
type LivePairEval struct {
	Pair   CryptoPair
	Dir    int // +1 Long A/Short B, -1 Short A/Long B, 0 flat/invalid
	Beta   float64
	Corr   float64
	ZScore float64
	PriceA float64
	PriceB float64
}

// EvaluateLivePairs evaluates all Core8 pairs over aligned closed 1H bars.
func EvaluateLivePairs(bars1H map[string][]models.Candle, cfg PairsStatArbConfig) []LivePairEval {
	need := cfg.LookbackH + 1
	out := make([]LivePairEval, 0, len(Core8Pairs))
	for _, pair := range Core8Pairs {
		ba, bb := bars1H[pair.A], bars1H[pair.B]
		if len(ba) < need || len(bb) < need {
			continue
		}
		// Align by timestamp intersection over the trailing bars.
		mapB := make(map[int64]float64, len(bb))
		for _, b := range bb {
			if b.Close > 0 {
				mapB[b.Timestamp] = b.Close
			}
		}
		var alignedA, alignedB []float64
		for _, a := range ba {
			if a.Close <= 0 {
				continue
			}
			if bc, ok := mapB[a.Timestamp]; ok {
				alignedA = append(alignedA, math.Log(a.Close))
				alignedB = append(alignedB, math.Log(bc))
			}
		}
		if len(alignedA) < need {
			continue
		}
		la := alignedA[len(alignedA)-need:]
		lb := alignedB[len(alignedB)-need:]
		beta, corr, z, valid := EvaluatePairWindow(la, lb, cfg)
		dir := 0
		if valid && math.Abs(z) >= cfg.ZEntry && math.Abs(z) < cfg.ZStop-0.5 {
			if z > 0 {
				dir = -1
			} else {
				dir = 1
			}
		}
		out = append(out, LivePairEval{
			Pair:   pair,
			Dir:    dir,
			Beta:   beta,
			Corr:   corr,
			ZScore: z,
			PriceA: math.Exp(la[len(la)-1]),
			PriceB: math.Exp(lb[len(lb)-1]),
		})
	}
	return out
}
