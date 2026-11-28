package okx

import (
	"testing"

	"quant-openbot-bot/internal/models"
)

func TestParseOKXBookMessageValid(t *testing.T) {
	msg := []byte(`{
		"arg": {"channel": "books5", "instId": "SOL-USDT-SWAP"},
		"data": [{
			"bids": [
				["100.5", "10", "", "5"],
				["100.4", "20", "", "3"],
				["100.3", "15", "", "2"]
			],
			"asks": [
				["100.6", "8", "", "4"],
				["100.7", "12", "", "6"],
				["100.8", "25", "", "1"]
			],
			"ts": "1700000000000"
		}]
	}`)

	snap, err := parseOKXBookMessage(msg, "SOL-USDT-SWAP")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if snap.Symbol != "SOL-USDT" {
		t.Fatalf("symbol = %q, want SOL-USDT", snap.Symbol)
	}
	if len(snap.Bids) != 3 {
		t.Fatalf("bids count = %d, want 3", len(snap.Bids))
	}
	if len(snap.Asks) != 3 {
		t.Fatalf("asks count = %d, want 3", len(snap.Asks))
	}
	if snap.Bids[0].Price != 100.5 || snap.Bids[0].Size != 10 {
		t.Fatalf("best bid = %+v", snap.Bids[0])
	}
	if snap.Asks[0].Price != 100.6 || snap.Asks[0].Size != 8 {
		t.Fatalf("best ask = %+v", snap.Asks[0])
	}
	if snap.Timestamp.UnixMilli() != 1700000000000 {
		t.Fatalf("timestamp = %v", snap.Timestamp)
	}
}

func TestParseOKXBookMessageInvalidJSON(t *testing.T) {
	_, err := parseOKXBookMessage([]byte("not json"), "BTC-USDT-SWAP")
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestParseOKXBookMessageWrongChannel(t *testing.T) {
	msg := []byte(`{
		"arg": {"channel": "tickers", "instId": "BTC-USDT-SWAP"},
		"data": [{"last": "100"}]
	}`)
	_, err := parseOKXBookMessage(msg, "BTC-USDT-SWAP")
	if err == nil {
		t.Fatal("expected error for non-books5 channel")
	}
}

func TestParseOKXBookMessageWrongInstID(t *testing.T) {
	msg := []byte(`{
		"arg": {"channel": "books5", "instId": "ETH-USDT-SWAP"},
		"data": [{"bids": [["100","1","","1"]], "asks": [["101","1","","1"]], "ts": "1700000000000"}]
	}`)
	_, err := parseOKXBookMessage(msg, "BTC-USDT-SWAP")
	if err == nil {
		t.Fatal("expected error for wrong instId")
	}
}

func TestParseOKXBookMessageSkipsInvalidLevels(t *testing.T) {
	msg := []byte(`{
		"arg": {"channel": "books5", "instId": "BTC-USDT-SWAP"},
		"data": [{
			"bids": [
				["100.5", "10", "", "5"],
				["invalid", "10", "", "5"],
				["100.3", "bad", "", "2"],
				["-1", "5", "", "1"]
			],
			"asks": [
				["100.6", "8", "", "4"]
			],
			"ts": "1700000000000"
		}]
	}`)
	snap, err := parseOKXBookMessage(msg, "BTC-USDT-SWAP")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(snap.Bids) != 1 {
		t.Fatalf("bids count = %d, want 1 (invalid levels skipped)", len(snap.Bids))
	}
	if snap.Bids[0].Price != 100.5 {
		t.Fatalf("bid price = %f, want 100.5", snap.Bids[0].Price)
	}
}

func TestParseOKXBookMessageEmptyData(t *testing.T) {
	msg := []byte(`{
		"arg": {"channel": "books5", "instId": "BTC-USDT-SWAP"},
		"data": []
	}`)
	_, err := parseOKXBookMessage(msg, "BTC-USDT-SWAP")
	if err == nil {
		t.Fatal("expected error for empty data")
	}
}

func TestSwapID(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"SOL-USDT", "SOL-USDT-SWAP"},
		{"BTC-USDT-SWAP", "BTC-USDT-SWAP"},
		{"ETH-USDC", "ETH-USDC-SWAP"},
	}
	for _, tt := range tests {
		got := swapID(tt.input)
		if got != tt.want {
			t.Errorf("swapID(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

// mockWSConn implements wsConn for testing the read loop logic without a real connection.
type mockWSConn struct {
	messages [][]byte
	idx      int
	closed   bool
	written  [][]byte
}

func (m *mockWSConn) ReadMessage() (int, []byte, error) {
	if m.idx >= len(m.messages) {
		return 0, nil, nil
	}
	msg := m.messages[m.idx]
	m.idx++
	return 1, msg, nil
}

func (m *mockWSConn) WriteMessage(_ int, data []byte) error {
	m.written = append(m.written, data)
	return nil
}

func (m *mockWSConn) Close() error {
	m.closed = true
	return nil
}

func (m *mockWSConn) SetReadDeadline(_ interface{}) error {
	return nil
}

func TestSubscribeOrderBookRejectsEmptySymbol(t *testing.T) {
	c := NewDemo(Credentials{})
	_, err := c.SubscribeOrderBook(nil, "")
	if err == nil {
		t.Fatal("expected error for empty symbol")
	}
}

func TestParseOKXBookMessageImbalanceCalculation(t *testing.T) {
	msg := []byte(`{
		"arg": {"channel": "books5", "instId": "BTC-USDT-SWAP"},
		"data": [{
			"bids": [
				["100.0", "100", "", "10"],
				["99.9", "200", "", "5"]
			],
			"asks": [
				["100.1", "50", "", "8"],
				["100.2", "100", "", "3"]
			],
			"ts": "1700000000000"
		}]
	}`)
	snap, err := parseOKXBookMessage(msg, "BTC-USDT-SWAP")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	// Verify bids are sorted descending by price (best first)
	if snap.Bids[0].Price < snap.Bids[1].Price {
		t.Fatal("bids should be sorted best-first (descending)")
	}
	// Verify asks are sorted ascending by price (best first)
	if snap.Asks[0].Price > snap.Asks[1].Price {
		t.Fatal("asks should be sorted best-first (ascending)")
	}
	// Spread check (use tolerance for float64 comparison)
	spread := snap.Asks[0].Price - snap.Bids[0].Price
	if spread < 0.099 || spread > 0.101 {
		t.Fatalf("spread = %f, want ~0.1", spread)
	}
}

func TestOrderBookSnapshotTypeExists(t *testing.T) {
	// Compile-time check that OrderBookSnapshot is properly defined
	var _ models.OrderBookSnapshot
}