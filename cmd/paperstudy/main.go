// paperstudy replays public market observations through the PAPER transition.
package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"quant-openbot-bot/internal/models"
	"quant-openbot-bot/internal/monitor"
	"quant-openbot-bot/internal/papertrader"
)

type config struct {
	FoldBoundary   time.Time `json:"development_fold_boundary"`
	OffHoursSpread float64   `json:"off_hours_spread_multiplier"`
	ProtectionStep int       `json:"protection_step_minutes"`

	Warmup      time.Time
	Development time.Time `json:"development_start"`
	Selection   time.Time
	End         time.Time `json:"holdout_end"`
	Cash        float64   `json:"starting_cash"`
	Fee         float64
	Slippage    float64
	SpreadBPS   float64 `json:"spread_floor_bps"`
	MinTrades   int     `json:"min_trades"`
	MinPF       float64 `json:"min_pf"`
	MinSharpe   float64 `json:"min_sharpe"`
	MinSortino  float64 `json:"min_sortino"`
	MaxDD       float64 `json:"max_drawdown"`
}

type dataset struct {
	Symbol  string
	Catalog struct {
		Tick       decimal.Decimal `json:"tickSz"`
		Lot        decimal.Decimal `json:"lotSz"`
		Minimum    decimal.Decimal `json:"minSz"`
		Contract   decimal.Decimal `json:"ctVal"`
		Listed     string          `json:"listTime"`
		Settlement string          `json:"settleCcy"`
		Type       string          `json:"ctType"`
	} `json:"catalog_current"`
	Candles [][]string
	Funding []struct {
		At   string          `json:"fundingTime"`
		Rate decimal.Decimal `json:"realizedRate"`
	}
	Errors map[string]string
}

type coverage struct {
	ObservedDays             int   `json:",omitempty"`
	EventsWithoutSequence    int64 `json:",omitempty"`
	SpecAndQuoteSamples      int   `json:",omitempty"`
	ObservedSpreadP75        float64
	SpreadSamples            int
	FundingWithoutMark       int
	MarkSamples              int
	ProtectionSamples        int
	MissingProtectionSamples int
	Symbol                   string
	Bars                     int
	Funding                  int
	First                    time.Time
	Last                     time.Time
	MissingHours             int
	Eligible                 bool
	Errors                   map[string]string
}

type variant struct {
	Name          string
	ETHCap        float64
	Book          string
	NoSweep       bool
	Confirm       bool
	CooldownHours int
	ExitPolicy    papertrader.ReplayExitPolicy
}

type metrics struct {
	Net     float64
	Sharpe  *float64
	Sortino *float64
	Calmar  *float64
	PF      *float64
	MaxDD   float64
	Trades  int
	Open    int
	Pass    bool
}

type result struct {
	ByAccount            map[string]metrics `json:",omitempty"`
	SimultaneousETHMarks int                `json:",omitempty"`
	ETHOverlapSignals    int
	Variant              variant
	CostMultiplier       int
	Metrics              metrics
	ByBook               map[string]metrics
	ByAsset              map[string]metrics
	ByStrategy           map[string]metrics
	DailyEquity          map[string]float64
	Trades               []papertrader.ClosedTrade
	Funding              []papertrader.CashEvent
}

type point struct {
	snapshot monitor.Snapshot
	at       time.Time
}

func main() {
	args := os.Args[1:]
	compare, observed := false, false
	if len(args) > 0 {
		switch args[0] {
		case "compare":
			compare = true
			args = args[1:]
		case "observed":
			observed = true
			args = args[1:]
		case "compare-observed":
			compare, observed = true, true
			args = args[1:]
		}
	}
	if (!observed && len(args) != 5) || (observed && len(args) != 6) {
		fmt.Fprintln(os.Stderr, "uso: paperstudy [compare|observed|compare-observed] study.json candles proteção marks spread.json.gz [dated-specs.json]")
		os.Exit(2)
	}
	var specs string
	if observed {
		specs = args[5]
	}
	if err := run(args[0], args[1], args[2], args[3], args[4], compare, specs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path, dataDir, protectionDir, markDir, spreadPath string, compare bool, specPath string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	if !cfg.Warmup.Before(cfg.Development) || !cfg.Development.Before(cfg.Selection) ||
		!cfg.Selection.Before(cfg.End) || cfg.SpreadBPS <= 0 || cfg.Cash <= 0 || cfg.ProtectionStep != 5 || cfg.OffHoursSpread < 1 || !cfg.Development.Before(cfg.FoldBoundary) || !cfg.FoldBoundary.Before(cfg.Selection) {
		return fmt.Errorf("parâmetros temporais ou de execução inválidos")
	}
	var observed *observedQuotes
	if specPath != "" {
		dates, err := loadDatedSpecs(specPath)
		if err != nil {
			return err
		}
		observed = &observedQuotes{dir: protectionDir, specs: dates}
	}
	timeline, inventory, err := observations(cfg, dataDir, protectionDir, markDir, spreadPath, observed)
	if err != nil {
		return err
	}
	if compare {
		return compareTopologies(cfg, timeline, inventory, observed != nil)
	}
	variants := []variant{
		{Name: "origem", ETHCap: 5},
		{Name: "controle: reversão de qualquer estratégia", ETHCap: 5, ExitPolicy: papertrader.ReplayExitPolicy{AnyStrategyReversal: true}},
		{Name: "experimento: ETH sai no neutro", ETHCap: 5, ExitPolicy: papertrader.ReplayExitPolicy{ETHNeutral: true}},
		{Name: "sem Liquidity Sweep", ETHCap: 5, NoSweep: true},
		{Name: "candle adicional", ETHCap: 5, Confirm: true},
		{Name: "cooldown após stop 4h", ETHCap: 5, CooldownHours: 4},
		{Name: "ETH teto 1x", ETHCap: 1},
		{Name: "ETH teto 2x", ETHCap: 2},
		{Name: "ETH teto 3x", ETHCap: 3},
		{Name: "somente ETH dedicado", ETHCap: 5, Book: "eth"},
		{Name: "sem ETH dedicado", ETHCap: 5, Book: "directional"},
	}
	var development []result
	folds := make(map[string][]metrics)
	frozen := variants[0]
	best := math.Inf(-1)
	for _, v := range variants {
		nominal, err := replay(cfg, timeline, v, cfg.Development, cfg.Selection, 1)
		if err != nil {
			return err
		}
		stress, err := replay(cfg, timeline, v, cfg.Development, cfg.Selection, 2)
		if err != nil {
			return err
		}
		development = append(development, nominal, stress)
		for _, window := range [][2]time.Time{{cfg.Development, cfg.FoldBoundary}, {cfg.FoldBoundary, cfg.Selection}} {
			fold, err := replay(cfg, timeline, v, window[0], window[1], 2)
			if err != nil {
				return err
			}
			folds[v.Name] = append(folds[v.Name], fold.Metrics)
		}
		// Select only from development and retain the approved default if none pass.
		if v.ExitPolicy == (papertrader.ReplayExitPolicy{}) && nominal.Metrics.Pass && stress.Metrics.Pass && *stress.Metrics.Sharpe > best {
			frozen, best = v, *stress.Metrics.Sharpe
		}
	}
	var holdout []result
	for _, multiplier := range []int{1, 2} {
		r, err := replay(cfg, timeline, frozen, cfg.Selection, cfg.End, multiplier)
		if err != nil {
			return err
		}
		holdout = append(holdout, r)
	}
	mode := ""
	if observed != nil {
		mode = "observed-verified-dated-spec"
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		QuoteMode              string `json:",omitempty"`
		Coverage               []coverage
		Parameters             config
		Selected               variant
		Development            []result
		DevelopmentStressFolds map[string][]metrics
		Holdout                []result
		PromotionApproved      bool
	}{mode, inventory, cfg, frozen, development, folds, holdout, false})
}

func loadDataset(path string) (dataset, error) {
	var data dataset
	f, err := os.Open(path)
	if err != nil {
		return data, err
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		return data, joinClose(err, f.Close())
	}
	err = json.NewDecoder(z).Decode(&data)
	return data, joinClose(err, z.Close(), f.Close())
}

func joinClose(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func d(v float64) decimal.Decimal { return decimal.NewFromFloat(v) }
func n(v decimal.Decimal) float64 { return v.InexactFloat64() }

func observations(cfg config, dir, protectionDir, markDir, spreadPath string, observed *observedQuotes) ([]point, []coverage, error) {
	points := make(map[time.Time]*monitor.Snapshot)
	for at := cfg.Development; at.Before(cfg.End); at = at.Add(time.Duration(cfg.ProtectionStep) * time.Minute) {
		points[at] = &monitor.Snapshot{CheckedAt: at, Quotes: make(map[string]monitor.Quote), Funding: make(map[string][]monitor.FundingSettlement)}
	}
	var ny *time.Location
	var spreads map[string]spreadCalibration
	if observed == nil {
		var err error
		ny, err = time.LoadLocation("America/New_York")
		if err != nil {
			return nil, nil, err
		}
		spreads, err = loadSpreads(spreadPath, cfg.Development)
		if err != nil {
			return nil, nil, err
		}
	}
	var inventory []coverage
	for _, symbol := range monitor.OfficialSymbols() {
		ticker := strings.Split(symbol, "-")[0]
		data, err := loadDataset(filepath.Join(dir, ticker+".json.gz"))
		if err != nil {
			return nil, nil, err
		}
		if data.Symbol != symbol {
			return nil, nil, fmt.Errorf("símbolo no arquivo %s: %s", ticker, data.Symbol)
		}
		item := coverage{Symbol: symbol, Bars: len(data.Candles), Funding: len(data.Funding), Errors: data.Errors}
		var listed time.Time
		if observed != nil {
			if err := observed.load(symbol, ticker, points, &item); err != nil {
				return nil, nil, err
			}
		} else {
			calibration, ok := spreads[ticker]
			if !ok {
				return nil, nil, fmt.Errorf("falta spread calibrado: %s", symbol)
			}
			item.ObservedSpreadP75, item.SpreadSamples = calibration.P75, calibration.Observations
			listMS, err := strconv.ParseInt(data.Catalog.Listed, 10, 64)
			item.Eligible = err == nil && listMS > 0 && data.Catalog.Settlement == "USDT" &&
				data.Catalog.Type == "linear" && data.Catalog.Tick.IsPositive() && data.Catalog.Lot.IsPositive() && data.Catalog.Minimum.IsPositive() && data.Catalog.Contract.IsPositive()
			listed = time.UnixMilli(listMS).UTC()
			protection, err := loadPrices(filepath.Join(protectionDir, ticker+".json.gz"))
			if err != nil {
				return nil, nil, err
			}
			item.ProtectionSamples = len(protection)
			item.MissingProtectionSamples = len(points) - len(protection)
			if item.Eligible {
				for at, price := range protection {
					snapshot := points[at]
					if snapshot == nil || at.Before(listed) {
						continue
					}
					spread := max(cfg.SpreadBPS, calibration.P75)
					if outsideUnderlyingSession(symbol, at.In(ny)) {
						spread *= cfg.OffHoursSpread
					}
					halfSpread := d(spread).Div(d(20000))
					tick := data.Catalog.Tick
					bid := price.Mul(d(1).Sub(halfSpread)).Div(tick).Floor().Mul(tick)
					ask := price.Mul(d(1).Add(halfSpread)).Div(tick).Ceil().Mul(tick)
					snapshot.Quotes[symbol] = monitor.Quote{Bid: bid, Ask: ask, At: at}
				}
			}
		}
		var bars []models.Candle
		rates := make(map[time.Time]decimal.Decimal)
		for _, row := range data.Funding {
			ms, err := strconv.ParseInt(row.At, 10, 64)
			if err != nil {
				return nil, nil, err
			}
			rates[time.UnixMilli(ms).UTC()] = row.Rate
		}
		marks, err := loadPrices(filepath.Join(markDir, ticker+".json.gz"))
		if err != nil {
			return nil, nil, err
		}
		item.MarkSamples = len(marks)
		for at, rate := range rates {
			snapshot := points[at]
			if snapshot == nil {
				continue
			}
			price, ok := marks[at]
			if !ok {
				item.FundingWithoutMark++
				continue
			}
			snapshot.Funding[symbol] = []monitor.FundingSettlement{{At: at, Rate: rate, Price: price}}
		}
		var latestRate *decimal.Decimal
		var latestFunding time.Time
		var fundingInterval time.Duration
		for _, row := range data.Candles {
			candle, err := parseBar(row)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", symbol, err)
			}
			at := time.UnixMilli(candle.Timestamp).UTC()
			if at.Before(cfg.Warmup) {
				continue
			}
			if item.First.IsZero() {
				item.First = at
			}
			if !item.Last.IsZero() && !at.After(item.Last) {
				return nil, nil, fmt.Errorf("candles fora da ordem para %s", symbol)
			}
			item.Last = at

			snapshot := points[at]
			var spec monitor.InstrumentSpec
			eligible := snapshot != nil
			if observed != nil {
				record, ok := observed.specs.at(symbol, at)
				eligible = eligible && ok
				if ok {
					spec = monitor.InstrumentSpec{Tick: record.Tick, Lot: record.LotContracts.Mul(record.BasePerContract),
						MinSize: record.MinimumContracts.Mul(record.BasePerContract)}
				}
			} else {
				eligible = eligible && item.Eligible && !at.Before(listed)
				spec = monitor.InstrumentSpec{Tick: data.Catalog.Tick, Lot: data.Catalog.Lot.Mul(data.Catalog.Contract),
					MinSize: data.Catalog.Minimum.Mul(data.Catalog.Contract)}
			}
			if eligible {

				// A rate settled at this instant is only used for the entry
				// gate after the settlement has become observable.
				if latestRate != nil && latestFunding.Before(at) && at.Sub(latestFunding) <= 24*time.Hour {
					spec.Funding = latestRate
					spec.FundingIntervalHours = fundingInterval.Hours()
				}
				asset := monitor.Asset{Symbol: symbol, Class: monitor.AssetClass(symbol), Spec: spec}
				for _, frame := range []int{1, 2, 4} {
					if at.Hour()%frame != 0 || (frame == 1 && ticker != "ETH" && ticker != "SOL") {
						continue
					}
					history := aggregate(bars, frame, at)
					asset.Readings = append(asset.Readings, monitor.EvaluateClosedBars(symbol, fmt.Sprintf("%dH", frame), history, at))
				}
				snapshot.Assets = append(snapshot.Assets, asset)
			}
			if rate, ok := rates[at]; ok {
				if !latestFunding.IsZero() {
					fundingInterval = at.Sub(latestFunding)
				}
				currentRate := rate
				latestRate, latestFunding = &currentRate, at
			}
			bars = append(bars, candle)
		}
		item.MissingHours = max(0, int(cfg.End.Sub(cfg.Warmup)/time.Hour)-len(bars))
		inventory = append(inventory, item)
	}
	timeline := make([]point, 0, len(points))
	for at, snapshot := range points {
		snapshot.SetMarketRegime()
		timeline = append(timeline, point{*snapshot, at})
	}
	sort.Slice(timeline, func(i, j int) bool { return timeline[i].at.Before(timeline[j].at) })
	return timeline, inventory, nil
}

func parseBar(row []string) (models.Candle, error) {
	if len(row) < 9 || row[8] != "1" {
		return models.Candle{}, fmt.Errorf("candle não confirmado")
	}
	ts, err := strconv.ParseInt(row[0], 10, 64)
	if err != nil {
		return models.Candle{}, err
	}
	nums := make([]float64, 5)
	for i := range nums {
		nums[i], err = strconv.ParseFloat(row[i+1], 64)
		if err != nil || math.IsNaN(nums[i]) || math.IsInf(nums[i], 0) {
			return models.Candle{}, fmt.Errorf("candle inválido")
		}
	}
	return models.Candle{Timestamp: ts, Open: nums[0], High: nums[1], Low: nums[2], Close: nums[3], Volume: nums[4]}, nil
}

func aggregate(bars []models.Candle, hours int, at time.Time) []models.Candle {
	var reverse []models.Candle
	span := time.Duration(hours) * time.Hour
	for end, i := at, len(bars); i >= hours && len(reverse) < 300; end, i = end.Add(-span), i-hours {
		chunk := bars[i-hours : i]
		start := end.Add(-span)
		bar := chunk[0]
		for j, candle := range chunk {
			if candle.Timestamp != start.Add(time.Duration(j)*time.Hour).UnixMilli() {
				return reverseBars(reverse)
			}
			if j == 0 {
				continue
			}
			bar.High = max(bar.High, candle.High)
			bar.Low = min(bar.Low, candle.Low)
			bar.Close = candle.Close
			bar.Volume += candle.Volume
		}
		reverse = append(reverse, bar)
	}
	return reverseBars(reverse)
}

func reverseBars(bars []models.Candle) []models.Candle {
	for i, j := 0, len(bars)-1; i < j; i, j = i+1, j-1 {
		bars[i], bars[j] = bars[j], bars[i]
	}
	return bars
}

func loadPrices(path string) (map[time.Time]decimal.Decimal, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, joinClose(err, f.Close())
	}
	var rows [][]json.RawMessage
	err = json.NewDecoder(z).Decode(&rows)
	if err := joinClose(err, z.Close(), f.Close()); err != nil {
		return nil, err
	}
	points := make(map[time.Time]decimal.Decimal, len(rows))
	for _, row := range rows {
		if len(row) != 2 {
			return nil, fmt.Errorf("observação inválida: %s", path)
		}
		var ts int64
		var price decimal.Decimal
		if err := json.Unmarshal(row[0], &ts); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(row[1], &price); err != nil {
			return nil, err
		}
		if !price.IsPositive() || ts%300000 != 0 {
			return nil, fmt.Errorf("preço/timestamp inválido: %s", path)
		}
		points[time.UnixMilli(ts).UTC()] = price
	}
	return points, nil
}

func outsideUnderlyingSession(symbol string, at time.Time) bool {
	minute := at.Hour()*60 + at.Minute()
	switch monitor.AssetClass(symbol) {
	case "Ações e índices":
		return at.Weekday() == time.Saturday || at.Weekday() == time.Sunday || minute < 570 || minute >= 960
	case "Commodities":
		return at.Weekday() == time.Saturday || (at.Weekday() == time.Sunday && minute < 1080) ||
			(at.Weekday() == time.Friday && minute >= 1020) || (minute >= 1020 && minute < 1080)
	default:
		return false
	}
}

type spreadCalibration struct {
	P75          float64                                         `json:"bps_p75"`
	Observations int                                             `json:"observations"`
	Archives     map[string]struct{ Quotes [][]json.RawMessage } `json:"archives"`
}

func loadSpreads(path string, limit time.Time) (map[string]spreadCalibration, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, joinClose(err, f.Close())
	}
	var calibration map[string]spreadCalibration
	err = json.NewDecoder(z).Decode(&calibration)
	if err := joinClose(err, z.Close(), f.Close()); err != nil {
		return nil, err
	}
	for symbol, row := range calibration {
		if row.Observations < 10 || row.P75 <= 0 {
			return nil, fmt.Errorf("spread insuficiente: %s", symbol)
		}
		var spreads []decimal.Decimal
		for _, archive := range row.Archives {
			for _, q := range archive.Quotes {
				if len(q) != 3 {
					return nil, fmt.Errorf("cotação inválida: %s", symbol)
				}
				var ms int64
				var bid, ask decimal.Decimal
				if err := json.Unmarshal(q[0], &ms); err != nil {
					return nil, err
				}
				if err := json.Unmarshal(q[1], &bid); err != nil {
					return nil, err
				}
				if err := json.Unmarshal(q[2], &ask); err != nil {
					return nil, err
				}
				if !time.UnixMilli(ms).Before(limit) || !bid.IsPositive() || ask.LessThan(bid) {
					return nil, fmt.Errorf("cotação posterior à janela de calibração ou inválida: %s", symbol)
				}
				spreads = append(spreads, ask.Sub(bid).Mul(d(10000)).Div(bid))
			}
		}
		sort.Slice(spreads, func(i, j int) bool { return spreads[i].LessThan(spreads[j]) })
		if len(spreads) != row.Observations || math.Abs(n(spreads[(3*len(spreads)+3)/4-1])-row.P75) > 1e-10 {
			return nil, fmt.Errorf("percentil de spread divergente: %s", symbol)
		}
	}
	return calibration, nil
}
