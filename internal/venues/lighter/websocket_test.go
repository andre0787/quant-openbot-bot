package lighter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"quant-openbot-bot/internal/models"
)

func TestParseLighterBookMessageSnapshot(t *testing.T) {
	msg := []byte(`{
		"type": "subscribed/order_book",
		"channel": "order_book/0",
		"order_book": {
			"bids": [
				{"price": "100.5", "size": "10"},
				{"price": "100.4", "size": "20"},
				{"price": "100.3", "size": "15"}
			],
			"asks": [
				{"price": "100.6", "size": "8"},
				{"price": "100.7", "size": "12"},
				{"price": "100.8", "size": "25"}
			],
			"nonce": 42
		}
	}`)

	var lastNonce int64 = -1
	snap, err := parseLighterBookMessage(msg, 0, &lastNonce)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if snap.Symbol != "MARKET-0" {
		t.Fatalf("symbol = %q, want MARKET-0", snap.Symbol)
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
	if snap.Sequence != 42 {
		t.Fatalf("sequence = %d, want 42", snap.Sequence)
	}
	if lastNonce != 42 {
		t.Fatalf("lastNonce = %d, want 42", lastNonce)
	}
}

func TestParseLighterBookMessageUpdate(t *testing.T) {
	snapshotMsg := []byte(`{
		"type": "subscribed/order_book",
		"order_book": {"bids": [{"price": "100", "size": "10"}], "asks": [{"price": "101", "size": "5"}], "nonce": 10}
	}`)
	updateMsg := []byte(`{
		"type": "update/order_book",
		"order_book": {"bids": [{"price": "99.9", "size": "20"}], "asks": [], "nonce": 11, "begin_nonce": 10}
	}`)

	var lastNonce int64 = -1
	_, err := parseLighterBookMessage(snapshotMsg, 0, &lastNonce)
	if err != nil {
		t.Fatalf("snapshot parse error: %v", err)
	}
	if lastNonce != 10 {
		t.Fatalf("lastNonce after snapshot = %d, want 10", lastNonce)
	}

	snap, err := parseLighterBookMessage(updateMsg, 0, &lastNonce)
	if err != nil {
		t.Fatalf("update parse error: %v", err)
	}
	if len(snap.Bids) != 1 || snap.Bids[0].Price != 99.9 {
		t.Fatalf("update bids = %+v", snap.Bids)
	}
	if lastNonce != 11 {
		t.Fatalf("lastNonce after update = %d, want 11", lastNonce)
	}
}

func TestParseLighterBookMessageNonceGap(t *testing.T) {
	snapshotMsg := []byte(`{
		"type": "subscribed/order_book",
		"order_book": {"bids": [{"price": "100", "size": "10"}], "asks": [], "nonce": 10}
	}`)
	gapMsg := []byte(`{
		"type": "update/order_book",
		"order_book": {"bids": [], "asks": [], "nonce": 15, "begin_nonce": 12}
	}`)

	var lastNonce int64 = -1
	_, err := parseLighterBookMessage(snapshotMsg, 0, &lastNonce)
	if err != nil {
		t.Fatalf("snapshot parse error: %v", err)
	}

	_, err = parseLighterBookMessage(gapMsg, 0, &lastNonce)
	if err == nil {
		t.Fatal("expected nonce gap error")
	}
	if !errors.Is(err, errNonceGap) {
		t.Fatalf("error = %v, want errNonceGap", err)
	}
}

func TestParseLighterBookMessageSkipsZeroSize(t *testing.T) {
	msg := []byte(`{
		"type": "subscribed/order_book",
		"order_book": {
			"bids": [
				{"price": "100.5", "size": "10"},
				{"price": "100.4", "size": "0"},
				{"price": "invalid", "size": "5"}
			],
			"asks": [
				{"price": "100.6", "size": "8"}
			],
			"nonce": 1
		}
	}`)

	var lastNonce int64 = -1
	snap, err := parseLighterBookMessage(msg, 0, &lastNonce)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(snap.Bids) != 1 {
		t.Fatalf("bids count = %d, want 1 (zero-size and invalid skipped)", len(snap.Bids))
	}
	if snap.Bids[0].Price != 100.5 {
		t.Fatalf("bid price = %f, want 100.5", snap.Bids[0].Price)
	}
}

func TestParseLighterBookMessageInvalidJSON(t *testing.T) {
	var lastNonce int64 = -1
	_, err := parseLighterBookMessage([]byte("not json"), 0, &lastNonce)
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestParseLighterBookMessageNonDataTypes(t *testing.T) {
	var lastNonce int64 = -1
	for _, msgType := range []string{"pong", "subscribed"} {
		msg, _ := json.Marshal(map[string]string{"type": msgType})
		_, err := parseLighterBookMessage(msg, 0, &lastNonce)
		if err == nil {
			t.Fatalf("expected error for message type %s", msgType)
		}
	}
}

func TestSubscribeOrderBookRejectsEmptySymbol(t *testing.T) {
	c := &Client{base: TestnetRESTBase, http: &http.Client{Timeout: time.Second}}
	_, err := c.SubscribeOrderBook(context.Background(), "")
	if err == nil {
		t.Fatal("expected error for empty symbol")
	}
}

func TestResolveMarketID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := `{"code": 200, "order_book_details": [
			{"symbol": "SOL", "market_id": 0, "market_type": "perp", "status": "active"},
			{"symbol": "BTC", "market_id": 1, "market_type": "perp", "status": "active"},
			{"symbol": "ETH", "market_id": 2, "market_type": "spot", "status": "active"}
		]}`
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(resp))
	}))
	defer server.Close()

	c := &Client{base: server.URL, http: server.Client()}
	id, err := c.resolveMarketID(context.Background(), "SOL-USDC")
	if err != nil {
		t.Fatalf("resolveMarketID error: %v", err)
	}
	if id != 0 {
		t.Fatalf("market_id = %d, want 0", id)
	}

	id, err = c.resolveMarketID(context.Background(), "BTC")
	if err != nil {
		t.Fatalf("resolveMarketID error: %v", err)
	}
	if id != 1 {
		t.Fatalf("market_id = %d, want 1", id)
	}

	_, err = c.resolveMarketID(context.Background(), "NONEXISTENT")
	if err == nil {
		t.Fatal("expected error for nonexistent market")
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

func TestOrderBookSnapshotTypeExists(t *testing.T) {
	var _ models.OrderBookSnapshot
}

func TestConvertLighterBookTimestampUTC(t *testing.T) {
	ob := &lighterBookPayload{
		Bids:  []lighterLevel{{Price: "100", Size: "10"}},
		Asks:  []lighterLevel{{Price: "101", Size: "5"}},
		Nonce: 1,
	}
	snap, err := convertLighterBook(ob, 0)
	if err != nil {
		t.Fatalf("convertLighterBook error: %v", err)
	}
	if snap.Timestamp.Location() != time.UTC {
		t.Fatalf("timestamp location = %v, want UTC", snap.Timestamp.Location())
	}
	if !strings.HasPrefix(snap.Symbol, "MARKET-") {
		t.Fatalf("symbol = %q, want MARKET-* prefix", snap.Symbol)
	}
}