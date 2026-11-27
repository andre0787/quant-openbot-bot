package main

import (
	"bufio"
	"fmt"
	"strings"
	"testing"
)

func TestCausalSamplesAndSequenceRecovery(t *testing.T) {
	const symbol = "ETH-USDT-SWAP"
	const start = int64(100000)
	l := func(action string, offset int, seq, prev int, bids, asks string) string {
		return fmt.Sprintf(`{"instId":%q,"action":%q,"ts":"%d","seqId":%d,"prevSeqId":%d,"bids":%s,"asks":%s}`,
			symbol, action, start+int64(offset), seq, prev, bids, asks)
	}
	rows := []string{
		l("snapshot", 1, 1, -1, `[["99","1"],["98","3"]]`, `[["100","2"]]`),
		l("update", 1000, 2, 1, `[["99","0"]]`, `[]`),
		l("update", 1000, 3, 2, `[["99.5","4"]]`, `[]`),
		l("update", 2001, 5, 4, `[]`, `[["100","7"]]`),
		l("update", 4000, 6, 5, `[]`, `[]`),
		l("snapshot", 5000, 7, -1, `[["90","3"]]`, `[["91","4"]]`),
	}
	data, err := extract(bufio.NewReader(strings.NewReader(strings.Join(rows, "\n"))), symbol, start, 1000, 1500)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{1000: "99.5", 2000: "99.5", 5000: "90", 6000: "90"}
	if data.SequenceDiscontinuities != 1 || data.EventsWithoutValidBook != 2 || data.DuplicateTimestamps != 1 || len(data.Quotes) != len(want) {
		t.Fatalf("unexpected stats %+v", data)
	}
	for _, q := range data.Quotes {
		if q.Source > q.At || want[q.At-start] != q.Bid {
			t.Fatalf("bad sampling %+v", q)
		}
	}
}
