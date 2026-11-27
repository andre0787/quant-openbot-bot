package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"quant-openbot-bot/internal/monitor"
)

type datedSpec struct {
	Symbol           string
	From             time.Time
	Until            time.Time
	Tick             decimal.Decimal
	LotContracts     decimal.Decimal `json:"lot_contracts"`
	MinimumContracts decimal.Decimal `json:"minimum_contracts"`
	BasePerContract  decimal.Decimal `json:"base_per_contract"`
	Sources          []string
}

type datedSpecs map[string][]datedSpec

func loadDatedSpecs(path string) (datedSpecs, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rows []datedSpec
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	timeline := make(datedSpecs)
	for _, row := range rows {
		if !monitor.Approved(row.Symbol) || row.From.IsZero() || !row.From.Before(row.Until) ||
			!row.Tick.IsPositive() || !row.LotContracts.IsPositive() || !row.MinimumContracts.IsPositive() ||
			!row.BasePerContract.IsPositive() || len(row.Sources) == 0 {
			return nil, fmt.Errorf("cadastro histórico incompleto: %s", row.Symbol)
		}
		for _, source := range row.Sources {
			if !strings.HasPrefix(source, "https://www.okx.com/") {
				return nil, fmt.Errorf("fonte histórica precisa ser uma página oficial OKX: %s", row.Symbol)
			}
		}
		for _, prior := range timeline[row.Symbol] {
			if row.From.Before(prior.Until) && prior.From.Before(row.Until) {
				return nil, fmt.Errorf("cadastros históricos sobrepostos: %s", row.Symbol)
			}
		}
		timeline[row.Symbol] = append(timeline[row.Symbol], row)
	}
	return timeline, nil
}

func (d datedSpecs) at(symbol string, at time.Time) (datedSpec, bool) {
	for _, row := range d[symbol] {
		if !at.Before(row.From) && at.Before(row.Until) {
			return row, true
		}
	}
	return datedSpec{}, false
}

type l2Day struct {
	Symbol                string `json:"symbol"`
	Start                 int64  `json:"start_ms"`
	Step                  int64  `json:"step_ms"`
	ArchiveSHA256         string `json:"archive_sha256"`
	EventsWithoutSequence int64  `json:"events_without_sequence"`
	Quotes                []struct {
		At           int64 `json:"at_ms"`
		Source       int64 `json:"source_ms"`
		Bid          decimal.Decimal
		Ask          decimal.Decimal
		BidContracts decimal.Decimal `json:"bid_contracts"`
		AskContracts decimal.Decimal `json:"ask_contracts"`
	}
}

type observedQuotes struct {
	dir   string
	specs datedSpecs
}

func (input *observedQuotes) load(symbol, ticker string, points map[time.Time]*monitor.Snapshot, coverage *coverage) error {
	dir := filepath.Join(input.dir, ticker)
	files, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		coverage.MissingProtectionSamples = len(points)
		return nil
	}
	if err != nil {
		return err
	}
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json.gz") {
			continue
		}
		day, err := time.Parse(time.DateOnly, strings.TrimSuffix(file.Name(), ".json.gz"))
		if err != nil {
			return err
		}
		if points[day] == nil {
			continue
		}
		result, err := readL2Day(filepath.Join(dir, file.Name()))
		if err != nil {
			return err
		}
		if result.Symbol != symbol || result.Start != day.UnixMilli() || result.Step != 30000 || len(result.ArchiveSHA256) != 64 {
			return fmt.Errorf("dia/instrumento L2 divergente: %s/%s", ticker, file.Name())
		}
		coverage.ObservedDays++
		coverage.EventsWithoutSequence += result.EventsWithoutSequence
		previous := int64(0)
		for _, q := range result.Quotes {
			at := time.UnixMilli(q.At).UTC()
			if q.At <= previous || q.Source < result.Start || q.Source > q.At || q.At-q.Source > 30000 ||
				at.Before(day) || !at.Before(day.Add(24*time.Hour)) || !q.Bid.IsPositive() || q.Ask.LessThan(q.Bid) ||
				!q.BidContracts.IsPositive() || !q.AskContracts.IsPositive() {
				return fmt.Errorf("cotação L2 inválida ou posterior: %s/%s", ticker, file.Name())
			}
			previous = q.At
			point := points[at]
			if point == nil {
				continue
			}
			coverage.ProtectionSamples++
			spec, ok := input.specs.at(symbol, at)
			if !ok {
				continue
			}
			coverage.SpecAndQuoteSamples++
			bidSize, askSize := q.BidContracts.Mul(spec.BasePerContract), q.AskContracts.Mul(spec.BasePerContract)
			point.Quotes[symbol] = monitor.Quote{Bid: q.Bid, Ask: q.Ask, At: at, BidSize: &bidSize, AskSize: &askSize}
		}
	}
	coverage.MissingProtectionSamples = len(points) - coverage.ProtectionSamples
	coverage.Eligible = coverage.SpecAndQuoteSamples > 0
	return nil
}

func readL2Day(path string) (l2Day, error) {
	var result l2Day
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return result, errors.Join(err, file.Close())
	}
	err = json.NewDecoder(compressed).Decode(&result)
	if err == nil {
		_, err = io.Copy(io.Discard, compressed)
	}
	return result, errors.Join(err, compressed.Close(), file.Close())
}
