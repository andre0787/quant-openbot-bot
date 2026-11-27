package main

import (
	"bufio"
	"container/heap"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const priceScale = 10000000000
const dayMillis = 86400000

type priceHeap []int64

func (h priceHeap) Len() int           { return len(h) }
func (h priceHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h priceHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *priceHeap) Push(item any)     { *h = append(*h, item.(int64)) }
func (h *priceHeap) Pop() any {
	last := (*h)[len(*h)-1]
	*h = (*h)[:len(*h)-1]
	return last
}

type side struct {
	signed int64
	levels map[int64]string
	prices priceHeap
}

func newSide(sign int64) side {
	return side{signed: sign, levels: make(map[int64]string, 500)}
}

func priceKey(value string) (int64, error) {
	whole, fraction, _ := strings.Cut(value, ".")
	if whole == "" || len(fraction) > 10 {
		return 0, fmt.Errorf("invalid price precision in %q", value)
	}
	num, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || num < 0 || num >= math.MaxInt64/priceScale {
		return 0, fmt.Errorf("invalid price %q", value)
	}
	if fraction != "" {
		frac, err := strconv.ParseUint(fraction, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid price %q", value)
		}
		for i := len(fraction); i < 10; i++ {
			frac *= 10
		}
		num = num*priceScale + int64(frac)
	} else {
		num *= priceScale
	}
	if num <= 0 {
		return 0, fmt.Errorf("nonpositive price")
	}
	return num, nil
}

func priceString(key int64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%d.%010d", key/priceScale, key%priceScale), "0"), ".")
}

func (s *side) apply(rows [][]string) error {
	for _, row := range rows {
		if len(row) < 2 {
			return fmt.Errorf("invalid book level")
		}
		price, err := priceKey(row[0])
		if err != nil {
			return err
		}
		qty, err := strconv.ParseFloat(row[1], 64)
		if err != nil || qty < 0 || math.IsNaN(qty) || math.IsInf(qty, 0) {
			return fmt.Errorf("invalid quantity %q", row[1])
		}
		price *= s.signed
		if qty == 0 {
			delete(s.levels, price)
			continue
		}
		if _, exists := s.levels[price]; !exists {
			heap.Push(&s.prices, price)
		}
		s.levels[price] = row[1]
	}
	// Stale heap entries are discarded at the top and compacted periodically.
	if len(s.prices) > 4*len(s.levels)+400 {
		s.prices = s.prices[:0]
		for price := range s.levels {
			s.prices = append(s.prices, price)
		}
		heap.Init(&s.prices)
	}
	return nil
}

func (s *side) best() (int64, string) {
	for len(s.prices) > 0 {
		price := s.prices[0]
		if qty, ok := s.levels[price]; ok {
			return price * s.signed, qty
		}
		heap.Pop(&s.prices)
	}
	return 0, ""
}

type event struct {
	Symbol  string `json:"instId"`
	Action  string
	Stamp   string       `json:"ts"`
	Seq     *json.Number `json:"seqId"`
	PrevSeq *json.Number `json:"prevSeqId"`
	Bids    [][]string
	Asks    [][]string
}

type quote struct {
	At           int64  `json:"at_ms"`
	Source       int64  `json:"source_ms"`
	Bid          string `json:"bid"`
	Ask          string `json:"ask"`
	BidContracts string `json:"bid_contracts"`
	AskContracts string `json:"ask_contracts"`
}

type result struct {
	Symbol                  string  `json:"symbol"`
	Start                   int64   `json:"start_ms"`
	Step                    int64   `json:"step_ms"`
	MaxAge                  int64   `json:"max_age_ms"`
	ArchiveSHA256           string  `json:"archive_sha256"`
	CompressedBytes         int64   `json:"compressed_bytes"`
	UncompressedBytes       int64   `json:"uncompressed_bytes"`
	ParseMilliseconds       int64   `json:"parse_ms"`
	Events                  int64   `json:"events"`
	Snapshots               int64   `json:"snapshots"`
	EventsWithoutSequence   int64   `json:"events_without_sequence"`
	SequenceDiscontinuities int     `json:"sequence_discontinuities"`
	TimeRegressions         int     `json:"time_regressions"`
	DuplicateTimestamps     int     `json:"duplicate_timestamps"`
	EventsWithoutValidBook  int64   `json:"events_without_valid_book"`
	CrossedOrEmpty          int64   `json:"crossed_or_empty"`
	FirstEvent              int64   `json:"first_event_ms"`
	LastEvent               int64   `json:"last_event_ms"`
	UnsequencedLongGaps     int     `json:"unsequenced_long_gaps,omitempty"`
	LargestGap              int64   `json:"largest_gap_ms"`
	MissingSamples          int     `json:"missing_samples"`
	Quotes                  []quote `json:"quotes"`
}

func extract(reader *bufio.Reader, symbol string, start, step, age int64) (result, error) {
	out := result{Symbol: symbol, Start: start, Step: step, MaxAge: age, Quotes: make([]quote, 0, dayMillis/step)}
	end := start + dayMillis
	var lastSeq *json.Number
	previous, observed, next := int64(0), int64(0), start
	bids, asks := newSide(-1), newSide(1)
	valid := false
	emitBefore := func(at int64) {
		for next < at && next < end {
			bid, bidQty := bids.best()
			ask, askQty := asks.best()
			if valid && observed <= next && next-observed <= age && bid > 0 && ask >= bid {
				out.Quotes = append(out.Quotes, quote{next, observed, priceString(bid), priceString(ask), bidQty, askQty})
			} else {
				out.MissingSamples++
			}
			next += step
		}
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		var e event
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			return out, fmt.Errorf("event %d: %w", out.Events+1, err)
		}
		stamp, err := strconv.ParseInt(e.Stamp, 10, 64)
		if err != nil || stamp < start || stamp >= end || e.Symbol != symbol {
			return out, fmt.Errorf("event %d outside archive scope", out.Events+1)
		}
		out.Events++
		if previous == 0 {
			out.FirstEvent = stamp
		}
		if stamp < previous {
			out.TimeRegressions++
			valid = false
			continue
		}
		if stamp == previous {
			out.DuplicateTimestamps++
		}
		if previous != 0 && stamp-previous > out.LargestGap {
			out.LargestGap = stamp - previous
		}
		gap := previous != 0 && stamp-previous > 2*age
		out.LastEvent, previous = stamp, stamp
		emitBefore(stamp)
		if gap && (lastSeq == nil || e.PrevSeq == nil) && e.Action == "update" {
			out.UnsequencedLongGaps++
			valid = false
		}
		if e.Seq == nil || e.PrevSeq == nil {
			out.EventsWithoutSequence++
		}
		switch e.Action {
		case "snapshot":
			out.Snapshots++
			bids, asks = newSide(-1), newSide(1)
			valid = true
		case "update":
			if lastSeq != nil && e.PrevSeq != nil && *e.PrevSeq != *lastSeq {
				out.SequenceDiscontinuities++
				valid = false
			}
		default:
			return out, fmt.Errorf("unexpected action %q", e.Action)
		}
		lastSeq = e.Seq
		if !valid {
			out.EventsWithoutValidBook++
			continue
		}
		if err := bids.apply(e.Bids); err != nil {
			return out, err
		}
		if err := asks.apply(e.Asks); err != nil {
			return out, err
		}
		bid, _ := bids.best()
		ask, _ := asks.best()
		if bid == 0 || ask < bid {
			out.CrossedOrEmpty++
		}
		observed = stamp
	}
	if err := scanner.Err(); err != nil {
		return out, err
	}
	if out.Snapshots < 1 {
		return out, fmt.Errorf("no initializable book snapshot")
	}
	emitBefore(end)
	return out, nil
}
