package lighter

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"quant-openbot-bot/internal/models"
)

const (
	lighterPingInterval = 55 * time.Second
	lighterMaxBackoff   = 30 * time.Second
	wsGUID              = "258EAFA5-E914-47DA-95CA-5AB5DC11B65A"
)

// wsConn abstracts a websocket connection for testability.
type wsConn interface {
	ReadMessage() (messageType int, p []byte, err error)
	WriteMessage(messageType int, data []byte) error
	Close() error
	SetReadDeadline(t time.Time) error
}

// SubscribeOrderBook subscribes to real-time L2 orderbook updates via Lighter
// public websocket. It implements venues.OrderBookSubscriber.
func (c *Client) SubscribeOrderBook(ctx context.Context, symbol string) (<-chan models.OrderBookSnapshot, error) {
	if symbol == "" {
		return nil, errors.New("symbol required")
	}
	marketID, err := c.resolveMarketID(ctx, symbol)
	if err != nil {
		return nil, fmt.Errorf("resolve market id: %w", err)
	}
	wsEndpoint := TestnetWSStream
	if strings.Contains(c.base, "mainnet") {
		wsEndpoint = MainnetWSStream
	}
	ch := make(chan models.OrderBookSnapshot, 16)
	go c.wsLoop(ctx, wsEndpoint, marketID, ch)
	return ch, nil
}

// resolveMarketID looks up the numeric market_id for a given symbol via REST.
func (c *Client) resolveMarketID(ctx context.Context, symbol string) (int64, error) {
	markets, err := c.Markets(ctx)
	if err != nil {
		return 0, err
	}
	target := strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(symbol)), "-USDC")
	for _, m := range markets {
		if m.Symbol == target && m.Type == "perp" && m.Status == "active" {
			return m.ID, nil
		}
	}
	return 0, fmt.Errorf("market not found for symbol %s", symbol)
}

// wsLoop manages the websocket lifecycle with automatic reconnection.
func (c *Client) wsLoop(ctx context.Context, endpoint string, marketID int64, out chan<- models.OrderBookSnapshot) {
	defer close(out)
	backoff := time.Second
	var lastNonce int64 = -1
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		err := c.wsSession(ctx, endpoint, marketID, out, &lastNonce)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Error("lighter websocket error", "market_id", marketID, "error", err)
		}
		// Reset nonce on disconnect so we resubscribe for a fresh snapshot.
		lastNonce = -1
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > lighterMaxBackoff {
			backoff = lighterMaxBackoff
		}
	}
}

// wsSession runs one websocket connection session: connect, subscribe, read loop.
func (c *Client) wsSession(ctx context.Context, endpoint string, marketID int64, out chan<- models.OrderBookSnapshot, lastNonce *int64) error {
	conn, err := dialLighterWS(ctx, endpoint)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()

	channel := fmt.Sprintf("order_book/%d", marketID)
	sub := map[string]string{
		"type":    "subscribe",
		"channel": channel,
	}
	subData, err := json.Marshal(sub)
	if err != nil {
		return fmt.Errorf("marshal subscribe: %w", err)
	}
	if err := conn.WriteMessage(1, subData); err != nil {
		return fmt.Errorf("send subscribe: %w", err)
	}

	pingDone := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(lighterPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-pingDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				pingMsg, _ := json.Marshal(map[string]string{"type": "ping"})
				if writeErr := conn.WriteMessage(1, pingMsg); writeErr != nil {
					return
				}
			}
		}
	}()
	defer func() {
		close(pingDone)
		wg.Wait()
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if err := conn.SetReadDeadline(time.Now().Add(130 * time.Second)); err != nil {
			return fmt.Errorf("set read deadline: %w", err)
		}
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return fmt.Errorf("read: %w", err)
		}
		snap, parseErr := parseLighterBookMessage(msg, marketID, lastNonce)
		if parseErr != nil {
			// Non-fatal parse errors (pong, unknown type) are skipped silently.
			// Fatal errors (nonce gap) trigger reconnect by returning.
			if errors.Is(parseErr, errNonceGap) {
				return parseErr
			}
			continue
		}
		select {
		case out <- snap:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

var errNonceGap = errors.New("order book nonce gap detected; resubscribing")

// --- Lighter message parsing ---

type lighterLevel struct {
	Price string `json:"price"`
	Size  string `json:"size"`
}

type lighterBookPayload struct {
	Asks       []lighterLevel `json:"asks"`
	Bids       []lighterLevel `json:"bids"`
	Nonce      int64          `json:"nonce"`
	BeginNonce int64          `json:"begin_nonce,omitempty"`
}

type lighterWSMessage struct {
	Type     string             `json:"type"`
	Channel  string             `json:"channel,omitempty"`
	OrderBook *lighterBookPayload `json:"order_book,omitempty"`
}

// parseLighterBookMessage parses a Lighter websocket order_book message into an OrderBookSnapshot.
// For update messages, it validates nonce continuity and returns errNonceGap on mismatch.
func parseLighterBookMessage(msg []byte, expectedMarketID int64, lastNonce *int64) (models.OrderBookSnapshot, error) {
	var raw lighterWSMessage
	if err := json.Unmarshal(msg, &raw); err != nil {
		return models.OrderBookSnapshot{}, err
	}

	switch raw.Type {
	case "pong", "subscribed":
		return models.OrderBookSnapshot{}, errors.New("non-data message")
	case "subscribed/order_book":
		if raw.OrderBook == nil {
			return models.OrderBookSnapshot{}, errors.New("subscribed/order_book missing order_book payload")
		}
		snap, err := convertLighterBook(raw.OrderBook, expectedMarketID)
		if err != nil {
			return models.OrderBookSnapshot{}, err
		}
		*lastNonce = raw.OrderBook.Nonce
		return snap, nil
	case "update/order_book":
		if raw.OrderBook == nil {
			return models.OrderBookSnapshot{}, errors.New("update/order_book missing order_book payload")
		}
		// Validate nonce continuity.
		if *lastNonce >= 0 && raw.OrderBook.BeginNonce != *lastNonce {
			return models.OrderBookSnapshot{}, fmt.Errorf("%w: expected begin_nonce=%d got %d", errNonceGap, *lastNonce, raw.OrderBook.BeginNonce)
		}
		snap, err := convertLighterBook(raw.OrderBook, expectedMarketID)
		if err != nil {
			return models.OrderBookSnapshot{}, err
		}
		*lastNonce = raw.OrderBook.Nonce
		return snap, nil
	default:
		return models.OrderBookSnapshot{}, fmt.Errorf("unknown message type: %s", raw.Type)
	}
}

// convertLighterBook converts a Lighter order_book payload to an OrderBookSnapshot.
// Prices and sizes are strings representing scaled integers; we parse them as float64
// for the DepthLevel struct (which uses float64 per existing convention in the codebase).
func convertLighterBook(ob *lighterBookPayload, marketID int64) (models.OrderBookSnapshot, error) {
	bids := make([]models.DepthLevel, 0, len(ob.Bids))
	for _, b := range ob.Bids {
		price, size, ok := parseLighterLevel(b)
		if !ok || size <= 0 {
			continue
		}
		bids = append(bids, models.DepthLevel{Price: price, Size: size})
	}
	asks := make([]models.DepthLevel, 0, len(ob.Asks))
	for _, a := range ob.Asks {
		price, size, ok := parseLighterLevel(a)
		if !ok || size <= 0 {
			continue
		}
		asks = append(asks, models.DepthLevel{Price: price, Size: size})
	}

	return models.OrderBookSnapshot{
		Symbol:    fmt.Sprintf("MARKET-%d", marketID),
		Bids:      bids,
		Asks:      asks,
		Timestamp: time.Now().UTC(),
		Sequence:  ob.Nonce,
	}, nil
}

// parseLighterLevel parses a price/size pair from Lighter's string-encoded levels.
// Returns (price, size, valid). Invalid or zero-size levels are filtered.
func parseLighterLevel(l lighterLevel) (float64, float64, bool) {
	price, errP := strconv.ParseFloat(l.Price, 64)
	size, errS := strconv.ParseFloat(l.Size, 64)
	if errP != nil || errS != nil {
		return 0, 0, false
	}
	if math.IsNaN(price) || math.IsNaN(size) || math.IsInf(price, 0) || math.IsInf(size, 0) {
		return 0, 0, false
	}
	if price <= 0 || size < 0 {
		return 0, 0, false
	}
	return price, size, true
}

// --- Minimal stdlib websocket client (RFC 6455) ---

type stdlibWS struct {
	conn   net.Conn
	reader *bufio.Reader
	mu     sync.Mutex
}

func dialLighterWS(ctx context.Context, urlStr string) (*stdlibWS, error) {
	u, err := url.Parse(urlStr)
	if err != nil {
		return nil, err
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		if u.Scheme == "wss" {
			host += ":443"
		} else {
			host += ":80"
		}
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	if u.Scheme == "wss" {
		rawConn, dialErr := dialer.DialContext(ctx, "tcp", host)
		if dialErr != nil {
			return nil, dialErr
		}
		tlsConn := tls.Client(rawConn, &tls.Config{ServerName: u.Hostname()})
		if handshakeErr := tlsConn.HandshakeContext(ctx); handshakeErr != nil {
			rawConn.Close()
			return nil, handshakeErr
		}
		conn = tlsConn
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", host)
		if err != nil {
			return nil, err
		}
	}

	keyBytes := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, keyBytes); err != nil {
		conn.Close()
		return nil, err
	}
	wsKey := base64.StdEncoding.EncodeToString(keyBytes)

	path := u.RequestURI()
	if path == "" {
		path = "/"
	}

	req := fmt.Sprintf("GET %s HTTP/1.1\r\n"+
		"Host: %s\r\n"+
		"Upgrade: websocket\r\n"+
		"Connection: Upgrade\r\n"+
		"Sec-WebSocket-Key: %s\r\n"+
		"Sec-WebSocket-Version: 13\r\n"+
		"\r\n", path, u.Host, wsKey)

	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, err
	}

	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("websocket handshake read: %w", err)
	}
	resp.Body.Close()

	if resp.StatusCode != 101 {
		conn.Close()
		return nil, fmt.Errorf("websocket handshake: HTTP %d", resp.StatusCode)
	}

	h := sha1.New()
	h.Write([]byte(wsKey + wsGUID))
	expectedAccept := base64.StdEncoding.EncodeToString(h.Sum(nil))
	if resp.Header.Get("Sec-WebSocket-Accept") != expectedAccept {
		conn.Close()
		return nil, errors.New("websocket handshake: invalid Sec-WebSocket-Accept")
	}

	return &stdlibWS{conn: conn, reader: reader}, nil
}

func (w *stdlibWS) SetReadDeadline(t time.Time) error {
	return w.conn.SetReadDeadline(t)
}

func (w *stdlibWS) Close() error {
	return w.conn.Close()
}

func (w *stdlibWS) ReadMessage() (int, []byte, error) {
	var payload []byte
	var msgType int
	for {
		header := make([]byte, 2)
		if _, err := io.ReadFull(w.reader, header); err != nil {
			return 0, nil, err
		}
		opcode := int(header[0] & 0x0F)
		masked := (header[1] & 0x80) != 0
		length := uint64(header[1] & 0x7F)

		switch length {
		case 126:
			ext := make([]byte, 2)
			if _, err := io.ReadFull(w.reader, ext); err != nil {
				return 0, nil, err
			}
			length = uint64(ext[0])<<8 | uint64(ext[1])
		case 127:
			ext := make([]byte, 8)
			if _, err := io.ReadFull(w.reader, ext); err != nil {
				return 0, nil, err
			}
			length = uint64(ext[0])<<56 | uint64(ext[1])<<48 | uint64(ext[2])<<40 | uint64(ext[3])<<32 |
				uint64(ext[4])<<24 | uint64(ext[5])<<16 | uint64(ext[6])<<8 | uint64(ext[7])
		}

		if length > 1<<20 {
			return 0, nil, errors.New("frame too large")
		}

		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(w.reader, mask[:]); err != nil {
				return 0, nil, err
			}
		}

		data := make([]byte, length)
		if _, err := io.ReadFull(w.reader, data); err != nil {
			return 0, nil, err
		}

		if masked {
			for i := range data {
				data[i] ^= mask[i%4]
			}
		}

		switch opcode {
		case 0: // continuation
			payload = append(payload, data...)
		case 1, 2: // text, binary
			msgType = opcode
			payload = data
		case 8: // close
			return 8, data, io.EOF
		case 9: // ping - respond with pong
			w.mu.Lock()
			pongFrame := []byte{0x8A, byte(len(data))}
			pongFrame = append(pongFrame, data...)
			_, writeErr := w.conn.Write(pongFrame)
			w.mu.Unlock()
			if writeErr != nil {
				return 0, nil, writeErr
			}
			continue
		case 10: // pong
			return 10, data, nil
		default:
			return 0, nil, fmt.Errorf("unknown opcode %d", opcode)
		}

		fin := (header[0] & 0x80) != 0
		if fin {
			return msgType, payload, nil
		}
	}
}

func (w *stdlibWS) WriteMessage(messageType int, data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	var frame []byte
	opcode := byte(messageType)
	length := len(data)

	frame = append(frame, 0x80|opcode)

	if length < 126 {
		frame = append(frame, 0x80|byte(length))
	} else if length < 65536 {
		frame = append(frame, 0x80|126)
		frame = append(frame, byte(length>>8), byte(length))
	} else {
		frame = append(frame, 0x80|127)
		for i := 7; i >= 0; i-- {
			frame = append(frame, byte(length>>(uint(i)*8)))
		}
	}

	mask := make([]byte, 4)
	if _, err := io.ReadFull(rand.Reader, mask); err != nil {
		return err
	}
	frame = append(frame, mask...)

	masked := make([]byte, length)
	for i := range data {
		masked[i] = data[i] ^ mask[i%4]
	}
	frame = append(frame, masked...)

	_, err := w.conn.Write(frame)
	return err
}