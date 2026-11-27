package backtest

import (
	"compress/gzip"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"quant-openbot-bot/internal/models"
)

func TestRunPortfolioMissingBarValuationPreservesEquity(t *testing.T) {
	// BTC trades every day; AAPL skips day 3 & 4 (weekend).
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	var btc, aapl []models.Candle
	for d := 0; d < 12; d++ {
		ts := base.AddDate(0, 0, d).UnixMilli()
		btc = append(btc, models.Candle{Timestamp: ts, Open: 100, High: 101, Low: 99, Close: 100, Volume: 1000})
		if d == 3 || d == 4 {
			continue // weekend gap for equity perp
		}
		px := 100.0 + float64(d)*2.0
		aapl = append(aapl, models.Candle{Timestamp: ts, Open: px, High: px + 1, Low: px - 1, Close: px, Volume: 1000})
	}

	out := RunPortfolio(
		[]DailySeries{{Symbol: "BTC", Bars: btc}, {Symbol: "AAPL", Bars: aapl}},
		CrossSectional{Lookback: 2, TopK: 1, Rebalance: 1, StartTs: base.AddDate(0, 0, 2).UnixMilli()},
		Options{InitialEquity: 1000, FeeRate: 0.0005, Slippage: 0.0002},
	)
	if out.MaxDDPct > 20.0 || out.ReturnPct < -20.0 {
		t.Fatalf("missing bar valuation artifact detected: ReturnPct=%.2f%% MaxDD=%.2f%%", out.ReturnPct, out.MaxDDPct)
	}
}

func TestRegimeMRSignalsCausalNoLookahead(t *testing.T) {
	bars := make([]models.Candle, 120)
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for i := range bars {
		osc := 100.0 + 2.0*math.Sin(float64(i)*0.4)
		bars[i] = models.Candle{
			Timestamp: base.Add(time.Duration(i) * time.Hour).UnixMilli(),
			Open:      osc, High: osc + 0.8, Low: osc - 0.8, Close: osc, Volume: 1000,
		}
	}
	prefix := RegimeMRSignals("TEST", bars[:90], DefaultRegimeMRConfig())
	// Mutate future bars dramatically after index 89.
	mutated := append([]models.Candle(nil), bars...)
	for i := 90; i < len(mutated); i++ {
		mutated[i].Close *= 2.5
		mutated[i].High *= 2.5
	}
	full := RegimeMRSignals("TEST", mutated, DefaultRegimeMRConfig())
	for i := 0; i < 90; i++ {
		if prefix.Target[i] != full.Target[i] || math.Abs(prefix.Stop[i]-full.Stop[i]) > 1e-12 {
			t.Fatalf("look-ahead bias detected at bar %d: prefix=(%d,%f) full=(%d,%f)",
				i, prefix.Target[i], prefix.Stop[i], full.Target[i], full.Stop[i])
		}
	}
}

func TestThreeBookAlphaOOSFromAuditData(t *testing.T) {
	auditDir := filepath.Join("..", "..", "audit")
	if _, err := os.Stat(filepath.Join(auditDir, "study.json")); err != nil {
		t.Skip("audit dataset not present")
	}

	crypto11 := []string{
		"BTC-USDT-SWAP", "ETH-USDT-SWAP", "SOL-USDT-SWAP", "SUI-USDT-SWAP",
		"UNI-USDT-SWAP", "LINK-USDT-SWAP", "ARB-USDT-SWAP", "HYPE-USDT-SWAP",
		"NEAR-USDT-SWAP", "INJ-USDT-SWAP", "PYTH-USDT-SWAP",
	}

	type rawDataset struct {
		Catalog struct {
			Lot     string `json:"lotSz"`
			MinSize string `json:"minSz"`
			CtVal   string `json:"ctVal"`
		} `json:"catalog_current"`
		Candles [][]string `json:"candles"`
		Funding []struct {
			At   string `json:"fundingTime"`
			Rate string `json:"realizedRate"`
		} `json:"funding"`
	}
	type tsPriceTuple []json.RawMessage
	type spreadEntry struct {
		P75 float64 `json:"bps_p75"`
	}

	readGZ := func(path string, target any) {
		t.Helper()
		f, err := os.Open(path)
		if err != nil {
			t.Fatalf("open %s: %v", path, err)
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			t.Fatalf("gzip %s: %v", path, err)
		}
		defer gz.Close()
		if err := json.NewDecoder(gz).Decode(target); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
	}

	var spMap map[string]spreadEntry
	readGZ(filepath.Join(auditDir, "spreads_before_dev.json.gz"), &spMap)

	type assetData struct {
		bars     []models.Candle
		lot      float64
		minSz    float64
		halfSp   float64
		protMap  map[int64]float64
		fundMap  map[int64]float64
		markMap  map[int64]float64
		close1h  []float64
		closeMap map[int64]int
	}
	univ := make(map[string]*assetData, len(crypto11))
	tsSet := make(map[int64]bool)

	parsePairList := func(rows []tsPriceTuple) map[int64]float64 {
		out := make(map[int64]float64, len(rows))
		for _, pair := range rows {
			if len(pair) < 2 {
				continue
			}
			var ts int64
			var pxStr string
			_ = json.Unmarshal(pair[0], &ts)
			_ = json.Unmarshal(pair[1], &pxStr)
			px, _ := strconv.ParseFloat(pxStr, 64)
			if ts > 0 && px > 0 {
				out[ts] = px
			}
		}
		return out
	}

	for _, sym := range crypto11 {
		short := strings.TrimSuffix(sym, "-USDT-SWAP")
		var ds rawDataset
		readGZ(filepath.Join(auditDir, "data", short+".json.gz"), &ds)
		var pfRows []tsPriceTuple
		readGZ(filepath.Join(auditDir, "protection", short+".json.gz"), &pfRows)
		var mfRows []tsPriceTuple
		readGZ(filepath.Join(auditDir, "marks", short+".json.gz"), &mfRows)

		lot, _ := strconv.ParseFloat(ds.Catalog.Lot, 64)
		minSz, _ := strconv.ParseFloat(ds.Catalog.MinSize, 64)
		ctVal, _ := strconv.ParseFloat(ds.Catalog.CtVal, 64)
		if ctVal <= 0 {
			ctVal = 1
		}
		lot *= ctVal
		minSz *= ctVal

		p75 := spMap[short].P75
		if p75 < 1.0 {
			p75 = 1.0
		}
		protMap := parsePairList(pfRows)
		for ts := range protMap {
			tsSet[ts] = true
		}
		ad := &assetData{
			lot:      lot,
			minSz:    minSz,
			halfSp:   (p75 / 10000.0) / 2.0,
			protMap:  protMap,
			fundMap:  make(map[int64]float64, len(ds.Funding)),
			markMap:  parsePairList(mfRows),
			closeMap: make(map[int64]int, len(ds.Candles)),
		}
		for _, row := range ds.Candles {
			ts, _ := strconv.ParseInt(row[0], 10, 64)
			o, _ := strconv.ParseFloat(row[1], 64)
			h, _ := strconv.ParseFloat(row[2], 64)
			l, _ := strconv.ParseFloat(row[3], 64)
			c, _ := strconv.ParseFloat(row[4], 64)
			v, _ := strconv.ParseFloat(row[5], 64)
			ad.bars = append(ad.bars, models.Candle{Timestamp: ts, Open: o, High: h, Low: l, Close: c, Volume: v})
			ad.close1h = append(ad.close1h, c)
			ad.closeMap[ts+3600*1000] = len(ad.bars) - 1
		}
		for _, f := range ds.Funding {
			ts, _ := strconv.ParseInt(f.At, 10, 64)
			r, _ := strconv.ParseFloat(f.Rate, 64)
			ad.fundMap[ts] = r
		}
		univ[sym] = ad
	}

	var protTS []int64
	for ts := range tsSet {
		protTS = append(protTS, ts)
	}
	sort.Slice(protTS, func(i, j int) bool { return protTS[i] < protTS[j] })

	oosStart := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC).UnixMilli()
	oosEnd := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC).UnixMilli()
	var oosTS []int64
	for _, ts := range protTS {
		if ts >= oosStart && ts < oosEnd {
			oosTS = append(oosTS, ts)
		}
	}

	// Precompute RegimeMR-1H signals and BTC 4H ADX/EMA200.
	mrSignals := make(map[string]SymbolSignals, len(crypto11))
	closesBySym := make(map[string][]float64, len(crypto11))
	for _, sym := range crypto11 {
		mrSignals[sym] = RegimeMRSignals(sym, univ[sym].bars, DefaultRegimeMRConfig())
		closesBySym[sym] = univ[sym].close1h
	}
	btcBars := univ["BTC-USDT-SWAP"].bars
	btcEMA200 := emaSeries(closes(btcBars), 200)
	btc4H := ResampleHourlyTo4H(btcBars)
	btc4HADX, _, _ := adxSeries(btc4H, 14)
	btc4HADXMap := make(map[int64]float64, len(btc4H))
	for i, b := range btc4H {
		if !math.IsNaN(btc4HADX[i]) {
			btc4HADXMap[b.Timestamp+4*3600*1000] = btc4HADX[i]
		}
	}

	runThreeBook := func(feeRate, slipRate float64) AlphaRunMetrics {
		// Book 1: RegimeMR-1H ($1000 scaled to 1/3 weight at combine)
		type mrPos struct {
			side                          int
			entryPx, size, margin         float64
			stop, bePx, tpPx, fundingAccr float64
			beTriggered                   bool
			entryT                        int64
		}
		mrCash := 1000.0
		mrOpen := make(map[string]*mrPos)
		mrEq := make([]float64, len(oosTS))
		var mrPnls []float64

		// Book 2: BTC-Gated Momentum Rotation
		type rotPos struct {
			side                          int
			entryPx, size, margin, fund   float64
		}
		rotCfg := DefaultBTCGatedRotationConfig()
		rotCfg.FeeRate, rotCfg.Slippage = feeRate, slipRate
		rotCash := 1000.0
		rotOpen := make(map[string]*rotPos)
		rotEq := make([]float64, len(oosTS))
		var rotPnls []float64
		var lastRebal int64

		// Book 3: StatArb Crypto Pairs Core8
		type pairPos struct {
			pair                       CryptoPair
			dir                        int
			beta, margin               float64
			sideA, sideB               int
			szA, szB, enA, enB         float64
			fundA, fundB               float64
			entryT                     int64
		}
		pCfg := DefaultPairsStatArbConfig()
		pCfg.FeeRate, pCfg.Slippage = feeRate, slipRate
		pCash := 1000.0
		pOpen := make(map[CryptoPair]*pairPos)
		pEq := make([]float64, len(oosTS))
		var pPnls []float64

		execPx := func(mid, hs float64, side int, isEntry bool) float64 {
			if (isEntry && side > 0) || (!isEntry && side < 0) {
				return mid * (1 + hs) * (1 + slipRate)
			}
			return mid * (1 - hs) * (1 - slipRate)
		}

		for step, t := range oosTS {
			// --- Book 1: RegimeMR-1H ---
			for sym, pos := range mrOpen {
				ad := univ[sym]
				if fr, ok := ad.fundMap[t]; ok {
					mpx := ad.markMap[t]
					if mpx <= 0 {
						mpx = ad.protMap[t]
					}
					pos.fundingAccr += -float64(pos.side) * pos.size * mpx * fr
				}
				mid := ad.protMap[t]
				if mid <= 0 {
					continue
				}
				closeTrade := false
				exPx := execPx(mid, ad.halfSp, pos.side, false)
				if (pos.side > 0 && mid <= pos.stop) || (pos.side < 0 && mid >= pos.stop) {
					closeTrade = true
				} else if (pos.side > 0 && mid >= pos.tpPx) || (pos.side < 0 && mid <= pos.tpPx) {
					closeTrade = true
				} else if !pos.beTriggered && ((pos.side > 0 && mid >= pos.bePx) || (pos.side < 0 && mid <= pos.bePx)) {
					pos.beTriggered = true
					pos.stop = pos.entryPx * (1 + float64(pos.side)*(2*feeRate+0.0001))
				}
				if !closeTrade && (t-pos.entryT) >= 16*3600*1000 {
					closeTrade = true
				}
				if closeTrade {
					gross := float64(pos.side) * (exPx - pos.entryPx) * pos.size
					fees := (pos.entryPx + exPx) * feeRate * pos.size
					net := gross + pos.fundingAccr - fees
					mrCash += pos.margin + net
					mrPnls = append(mrPnls, net)
					delete(mrOpen, sym)
				}
			}
			if idx, ok := univ["BTC-USDT-SWAP"].closeMap[t]; ok {
				for _, sym := range crypto11 {
					if mrOpen[sym] != nil {
						continue
					}
					sig := mrSignals[sym]
					if idx >= len(sig.Target) || sig.Target[idx] == 0 {
						continue
					}
					ad := univ[sym]
					mid := ad.protMap[t]
					if mid <= 0 {
						continue
					}
					side := sig.Target[idx]
					enPx := execPx(mid, ad.halfSp, side, true)
					stopFrac := sig.Stop[idx]
					riskDist := enPx * stopFrac
					tpDist := 1.6 * riskDist
					friction := 2*(feeRate+slipRate) + 2*ad.halfSp
					if tpDist/enPx < 2.5*friction {
						continue
					}
					eqNow := mrCash
					for _, p := range mrOpen {
						eqNow += p.margin
					}
					allocNow := eqNow - mrCash
					margin := 40.0
					if allocNow+margin > eqNow*0.35 || mrCash < margin {
						continue
					}
					riskUSD := eqNow * 0.005
					maxByMargin := (margin * 3.0) / enPx
					maxByRisk := riskUSD / (riskDist + enPx*2*(feeRate+ad.halfSp+slipRate))
					sz := math.Floor(math.Min(maxByMargin, maxByRisk)/ad.lot) * ad.lot
					if sz < ad.minSz {
						continue
					}
					margin = (sz * enPx) / 3.0
					mrCash -= margin
					slPx := enPx * (1 - float64(side)*stopFrac)
					bePx := enPx + float64(side)*0.75*riskDist
					tpPx := enPx + float64(side)*tpDist
					mrOpen[sym] = &mrPos{
						side: side, entryPx: enPx, size: sz, margin: margin,
						stop: slPx, bePx: bePx, tpPx: tpPx, entryT: t,
					}
				}
			}
			var mrU, mrM float64
			for sym, pos := range mrOpen {
				ad := univ[sym]
				exPx := execPx(ad.protMap[t], ad.halfSp, pos.side, false)
				mrU += float64(pos.side)*(exPx-pos.entryPx)*pos.size + pos.fundingAccr - (pos.entryPx+exPx)*feeRate*pos.size
				mrM += pos.margin
			}
			mrEq[step] = mrCash + mrM + mrU

			// --- Book 2: BTC-Gated Rotation ---
			for sym, pos := range rotOpen {
				ad := univ[sym]
				if fr, ok := ad.fundMap[t]; ok {
					mpx := ad.markMap[t]
					if mpx <= 0 {
						mpx = ad.protMap[t]
					}
					pos.fund += -float64(pos.side) * pos.size * mpx * fr
				}
			}
			if idx, ok := univ["BTC-USDT-SWAP"].closeMap[t]; ok && (lastRebal == 0 || t-lastRebal >= int64(rotCfg.RebalanceH)*3600*1000) {
				lastRebal = t
				t4 := (t / (4 * 3600 * 1000)) * (4 * 3600 * 1000)
				desired, vols := ComputeRotationDesired(closesBySym, crypto11, closes(btcBars), btcEMA200, btc4HADXMap[t4], idx, rotCfg)
				for sym, pos := range rotOpen {
					if desired[sym] != pos.side {
						ad := univ[sym]
						exPx := execPx(ad.protMap[t], ad.halfSp, pos.side, false)
						net := float64(pos.side)*(exPx-pos.entryPx)*pos.size + pos.fund - (pos.entryPx+exPx)*feeRate*pos.size
						rotCash += pos.margin + net
						rotPnls = append(rotPnls, net)
						delete(rotOpen, sym)
					}
				}
				if len(desired) > 0 {
					eqNow := rotCash
					for _, p := range rotOpen {
						eqNow += p.margin
					}
					perSlot := math.Min(eqNow*rotCfg.TargetGrossLev/float64(len(desired)), eqNow*rotCfg.MaxMarginPct*2.0/float64(len(desired)))
					for _, sym := range crypto11 {
						side := desired[sym]
						if side == 0 || rotOpen[sym] != nil {
							continue
						}
						ad := univ[sym]
						enPx := execPx(ad.protMap[t], ad.halfSp, side, true)
						vt := math.Min(1.5, math.Max(0.3, 0.50/math.Max(vols[sym], 0.15)))
						notional := perSlot * vt
						margin := notional / 2.0
						allocNow := eqNow - rotCash
						if allocNow+margin > eqNow*rotCfg.MaxMarginPct || rotCash < margin {
							continue
						}
						sz := math.Floor((notional/enPx)/ad.lot) * ad.lot
						if sz < ad.minSz {
							continue
						}
						margin = (sz * enPx) / 2.0
						rotCash -= margin
						rotOpen[sym] = &rotPos{side: side, entryPx: enPx, size: sz, margin: margin}
					}
				}
			}
			var rotU, rotM float64
			for sym, pos := range rotOpen {
				ad := univ[sym]
				exPx := execPx(ad.protMap[t], ad.halfSp, pos.side, false)
				rotU += float64(pos.side)*(exPx-pos.entryPx)*pos.size + pos.fund - (pos.entryPx+exPx)*feeRate*pos.size
				rotM += pos.margin
			}
			rotEq[step] = rotCash + rotM + rotU

			// --- Book 3: StatArb Pairs Core8 ---
			for _, p := range pOpen {
				for _, leg := range []struct {
					sym  string
					side int
					sz   float64
					fund *float64
				}{{p.pair.A, p.sideA, p.szA, &p.fundA}, {p.pair.B, p.sideB, p.szB, &p.fundB}} {
					ad := univ[leg.sym]
					if fr, ok := ad.fundMap[t]; ok {
						mpx := ad.markMap[t]
						if mpx <= 0 {
							mpx = ad.protMap[t]
						}
						*leg.fund += -float64(leg.side) * leg.sz * mpx * fr
					}
				}
			}
			if idx, ok := univ["BTC-USDT-SWAP"].closeMap[t]; ok && idx >= pCfg.LookbackH+5 {
				for key, p := range pOpen {
					la := make([]float64, pCfg.LookbackH+1)
					lb := make([]float64, pCfg.LookbackH+1)
					for k := 0; k <= pCfg.LookbackH; k++ {
						la[k] = math.Log(univ[key.A].close1h[idx-pCfg.LookbackH+k])
						lb[k] = math.Log(univ[key.B].close1h[idx-pCfg.LookbackH+k])
					}
					spread := make([]float64, len(la))
					for k := range la {
						spread[k] = la[k] - p.beta*lb[k]
					}
					m := meanSlice(spread[:len(spread)-1])
					var vs float64
					for _, x := range spread[:len(spread)-1] {
						vs += (x - m) * (x - m)
					}
					zNow := (spread[len(spread)-1] - m) / (math.Sqrt(vs/float64(len(spread)-1)) + 1e-12)
					hitExit := (p.dir == -1 && zNow <= pCfg.ZExit) || (p.dir == 1 && zNow >= -pCfg.ZExit)
					hitStop := math.Abs(zNow) >= pCfg.ZStop
					hitTime := (t - p.entryT) >= int64(pCfg.MaxHoldH)*3600*1000
					if hitStop || hitExit || hitTime {
						exA := execPx(univ[key.A].protMap[t], univ[key.A].halfSp, p.sideA, false)
						exB := execPx(univ[key.B].protMap[t], univ[key.B].halfSp, p.sideB, false)
						pnl := p.fundA + p.fundB +
							float64(p.sideA)*(exA-p.enA)*p.szA - (p.enA+exA)*feeRate*p.szA +
							float64(p.sideB)*(exB-p.enB)*p.szB - (p.enB+exB)*feeRate*p.szB
						pCash += p.margin + pnl
						pPnls = append(pPnls, pnl)
						delete(pOpen, key)
					}
				}
				if len(pOpen) < pCfg.MaxPairsOpen {
					for _, pair := range Core8Pairs {
						if pOpen[pair] != nil || len(pOpen) >= pCfg.MaxPairsOpen {
							continue
						}
						la := make([]float64, pCfg.LookbackH+1)
						lb := make([]float64, pCfg.LookbackH+1)
						for k := 0; k <= pCfg.LookbackH; k++ {
							la[k] = math.Log(univ[pair.A].close1h[idx-pCfg.LookbackH+k])
							lb[k] = math.Log(univ[pair.B].close1h[idx-pCfg.LookbackH+k])
						}
						beta, _, z, valid := EvaluatePairWindow(la, lb, pCfg)
						if !valid || math.Abs(z) < pCfg.ZEntry || math.Abs(z) >= pCfg.ZStop-0.5 {
							continue
						}
						dSign := 1
						if z > 0 {
							dSign = -1
						}
						sideA, sideB := dSign, -dSign
						enA := execPx(univ[pair.A].protMap[t], univ[pair.A].halfSp, sideA, true)
						enB := execPx(univ[pair.B].protMap[t], univ[pair.B].halfSp, sideB, true)
						szA := math.Floor((pCfg.NotionalLeg/enA)/univ[pair.A].lot) * univ[pair.A].lot
						bScale := math.Min(1.5, math.Max(0.5, beta))
						szB := math.Floor((pCfg.NotionalLeg*bScale/enB)/univ[pair.B].lot) * univ[pair.B].lot
						if szA < univ[pair.A].minSz || szB < univ[pair.B].minSz {
							continue
						}
						margin := (szA*enA + szB*enB) / 2.0
						if pCash < margin {
							continue
						}
						pCash -= margin
						pOpen[pair] = &pairPos{
							pair: pair, dir: dSign, beta: beta, margin: margin,
							sideA: sideA, sideB: sideB, szA: szA, szB: szB, enA: enA, enB: enB, entryT: t,
						}
					}
				}
			}
			var pU, pM float64
			for _, p := range pOpen {
				exA := execPx(univ[p.pair.A].protMap[t], univ[p.pair.A].halfSp, p.sideA, false)
				exB := execPx(univ[p.pair.B].protMap[t], univ[p.pair.B].halfSp, p.sideB, false)
				pU += p.fundA + p.fundB +
					float64(p.sideA)*(exA-p.enA)*p.szA - (p.enA+exA)*feeRate*p.szA +
					float64(p.sideB)*(exB-p.enB)*p.szB - (p.enB+exB)*feeRate*p.szB
				pM += p.margin
			}
			pEq[step] = pCash + pM + pU
		}

		combEq := make([]float64, len(oosTS))
		for i := range oosTS {
			combEq[i] = (mrEq[i] + rotEq[i] + pEq[i]) / 3.0
		}
		var allPnls []float64
		for _, x := range mrPnls {
			allPnls = append(allPnls, x/3.0)
		}
		for _, x := range rotPnls {
			allPnls = append(allPnls, x/3.0)
		}
		for _, x := range pPnls {
			allPnls = append(allPnls, x/3.0)
		}
		return ComputeAlphaMetrics(combEq, oosTS, allPnls, 1000.0, 100)
	}

	nom := runThreeBook(0.0, 0.0002)
	stress := runThreeBook(0.0, 0.0004)
	t.Logf("3-Book Go OOS Nominal (Lighter 0%%): PnL=$%.2f PF=%.2f Sharpe=%.2f Sortino=%.2f MaxDD=%.2f%% Trades=%d",
		nom.NetPnL, nom.ProfitFactor, nom.Sharpe, nom.Sortino, nom.MaxDDPct, nom.Trades)
	t.Logf("3-Book Go OOS 2x Stress (Lighter 0%%): PnL=$%.2f PF=%.2f Sharpe=%.2f Sortino=%.2f MaxDD=%.2f%% Trades=%d",
		stress.NetPnL, stress.ProfitFactor, stress.Sharpe, stress.Sortino, stress.MaxDDPct, stress.Trades)

	if !nom.PassesGates || !stress.PassesGates {
		t.Fatalf("expected 3-Book Go OOS to pass all promotion gates under Nominal and 2x Stress; nom=%+v stress=%+v", nom.PassesGates, stress.PassesGates)
	}
}
