package okx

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
	"log"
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
	okxWSEndpoint   = "wss://ws.okx.com:8443/ws/v5/public"
	okxPingInterval = 25 * time.Second
	okxMaxBackoff   = 30 * time.Second
	wsGUID          = "258EAFA5-E914-47DA-95CA-5AB5DC11B65A"
)

// wsConn abstracts a websocket connection for testability.
type wsConn interface {
	ReadMessage() (messageType int, p []byte, err error)
	WriteMessage(messageType int, data []byte) error
	Close() error
	SetReadDeadline(t time.Time) error
}

// SubscribeOrderBook subscribes to real-time L2 orderbook updates via OKX
// public websocket. It implements venues.OrderBookSubscriber.
func (c *Client) SubscribeOrderBook(ctx context.Context, symbol string) (<-chan models.OrderBookSnapshot, error) {
	if symbol == "" {
		return nil, errors.New("symbol required")
	}
	instID := swapID(symbol)
	ch := make(chan models.OrderBookSnapshot, 16)
	go c.wsLoop(ctx, instID, ch)
	return ch, nil
}

// wsLoop manages the websocket lifecycle with automatic reconnection.
func (c *Client) wsLoop(ctx context.Context, instID string, out chan<- models.OrderBookSnapshot) {
	defer close(out)
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		err := c.wsSession(ctx, instID, out)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("okx websocket error for %s: %v", instID, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > okxMaxBackoff {
			backoff = okxMaxBackoff
		}
	}
}

// wsSession runs one websocket connection session: connect, subscribe, read loop.
func (c *Client) wsSession(ctx context.Context, instID string, out chan<- models.OrderBookSnapshot) error {
	conn, err := dialWS(ctx, okxWSEndpoint)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()

	sub := map[string]any{
		"op": "subscribe",
		"args": []map[string]string{
			{"channel": "books5", "instId": instID},
		},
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
		ticker := time.NewTicker(okxPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-pingDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if writeErr := conn.WriteMessage(1, []byte("ping")); writeErr != nil {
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
		if err := conn.SetReadDeadline(time.Now().Add(35 * time.Second)); err != nil {
			return fmt.Errorf("set read deadline: %w", err)
		}
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return fmt.Errorf("read: %w", err)
		}
		if string(msg) == "pong" {
			continue
		}
		snap, parseErr := parseOKXBookMessage(msg, instID)
		if parseErr != nil {
			continue
		}
		select {
		case out <- snap:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// --- Minimal stdlib websocket client (RFC 6455) ---

type stdlibWS struct {
	conn   net.Conn
	reader *bufio.Reader
	mu     sync.Mutex
}

func dialWS(ctx context.Context, urlStr string) (*stdlibWS, error) {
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

// --- OKX message parsing ---

type okxBookMessage struct {
	Arg struct {
		Channel string `json:"channel"`
		InstID  string `json:"instId"`
	} `json:"arg"`
	Data []struct {
		Bids [][]string `json:"bids"`
		Asks [][]string `json:"asks"`
		Ts   string     `json:"ts"`
	} `json:"data"`
}

// parseOKXBookMessage parses an OKX websocket books5 message into an OrderBookSnapshot.
func parseOKXBookMessage(msg []byte, expectedInstID string) (models.OrderBookSnapshot, error) {
	var raw okxBookMessage
	if err := json.Unmarshal(msg, &raw); err != nil {
		return models.OrderBookSnapshot{}, err
	}
	if len(raw.Data) == 0 || raw.Arg.Channel != "books5" {
		return models.OrderBookSnapshot{}, errors.New("not a books5 data message")
	}
	if raw.Arg.InstID != expectedInstID {
		return models.OrderBookSnapshot{}, fmt.Errorf("unexpected instId %s", raw.Arg.InstID)
	}

	d := raw.Data[0]
	bids := make([]models.DepthLevel, 0, len(d.Bids))
	for _, b := range d.Bids {
		if len(b) < 2 {
			continue
		}
		price, errP := strconv.ParseFloat(b[0], 64)
		size, errS := strconv.ParseFloat(b[1], 64)
		if errP != nil || errS != nil || math.IsNaN(price) || math.IsNaN(size) || price <= 0 || size <= 0 {
			continue
		}
		bids = append(bids, models.DepthLevel{Price: price, Size: size})
	}
	asks := make([]models.DepthLevel, 0, len(d.Asks))
	for _, a := range d.Asks {
		if len(a) < 2 {
			continue
		}
		price, errP := strconv.ParseFloat(a[0], 64)
		size, errS := strconv.ParseFloat(a[1], 64)
		if errP != nil || errS != nil || math.IsNaN(price) || math.IsNaN(size) || price <= 0 || size <= 0 {
			continue
		}
		asks = append(asks, models.DepthLevel{Price: price, Size: size})
	}

	tsMs, err := strconv.ParseInt(d.Ts, 10, 64)
	if err != nil {
		tsMs = time.Now().UTC().UnixMilli()
	}

	symbol := strings.TrimSuffix(expectedInstID, "-SWAP")

	return models.OrderBookSnapshot{
		Symbol:    symbol,
		Bids:      bids,
		Asks:      asks,
		Timestamp: time.UnixMilli(tsMs).UTC(),
	}, nil
}

