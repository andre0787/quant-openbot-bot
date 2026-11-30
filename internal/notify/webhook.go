// Package notify delivers strategy signals using the OpenBot webhook contract.
// Signals are persisted in SQLite via PendingSignalStore so retries survive restarts.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PendingSignalStore is the storage interface for durable webhook signals.
// Implemented by storage.Store.SavePendingSignal / GetPendingSignal / DeletePendingSignal / UpdateSignalAttempt.
type PendingSignalStore interface {
	SavePendingSignal(id, symbol, reason string, body []byte, deliveryID, createdAt string) error
	GetPendingSignal(symbol, reason string) (id string, body []byte, deliveryID string, err error)
	DeletePendingSignal(id string) error
	UpdateSignalAttempt(id, attemptedAt string) error
}

// SignalPayload defines the contract expected by the OpenBot QuantStrategist routine.
// Fields are sent as strings to preserve decimal precision across JSON transport.
type SignalPayload struct {
	Type       string            `json:"type"`
	OccurredAt string            `json:"occurredAt"`
	Data       map[string]string `json:"data"`
}

// SignalData holds the structured fields required by the QuantStrategist routine.
// All values are strings; decimals use their plain decimal representation (e.g. "1234.56").
type SignalData struct {
	Symbol   string // e.g. "ZEC-USDT-SWAP"
	Strategy string // e.g. "GenBreakout"
	Side     string // "LONG" or "SHORT"
	Price    string // current/reference price, decimal string
	Size     string // position size in base coin, decimal string
	RiskPct  string // risk percentage per trade, decimal string (e.g. "0.50")
	PnL      string // realized PnL on EXIT signals, decimal string; empty on ENTRY
	Reason   string // human-readable reason for the signal
}
type Sender struct {
	mu         sync.Mutex
	url        string
	secret     []byte
	client     *http.Client
	store      PendingSignalStore
	lastSent   map[string]time.Time
	lastBody   map[string][]byte // cached signal body for retry with same delivery ID
	lastDelID  map[string]string // cached delivery ID for retry
	now        func() time.Time
}

func New(endpoint string, secret []byte) (*Sender, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host != "signal.openbot.run" || u.User != nil || len(secret) < 16 {
		return nil, errors.New("invalid OpenBot webhook configuration")
	}
	return &Sender{url: endpoint, secret: append([]byte(nil), secret...), client: &http.Client{Timeout: 5 * time.Second}, lastSent: make(map[string]time.Time), lastBody: make(map[string][]byte), lastDelID: make(map[string]string), now: time.Now}, nil
}

// SetStore enables durable signal persistence. Without a store, signals are
// fire-and-forget (no retry across restarts).
func (s *Sender) SetStore(store PendingSignalStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store = store
}

// mapReasonToSignalType maps the engine's reason string to one of the signal types
// accepted by the OpenBot QuantStrategist routine: ENTRY, EXIT, SCALE_OUT, TIME_STOP, KILL_SWITCH.
// Covers both orchestrator-level triggers (RSI_LOW, VOLUME_SPIKE, etc.) and papertrader
// exit reasons (Stop Loss, Take Profit, Time-Stop, Reversão). Unknown reasons return
// empty string so the routine can reject/handle them explicitly.
func mapReasonToSignalType(reason string) string {
	r := strings.ToLower(strings.TrimSpace(reason))
	switch r {
	// Orchestrator entry triggers
	case "rsi_low", "volume_spike", "periodic", "entry", "open_long", "open_short", "new_position":
		return "ENTRY"
	// Orchestrator short/exit trigger
	case "rsi_high":
		return "EXIT"
	// Papertrader exit reasons (Portuguese)
	case "stop loss atingido", "stop de proteção acionado":
		return "EXIT"
	case "alvo atingido (take profit +2.5r)", "alvo atingido":
		return "EXIT"
	case "time-stop expirado (liberação de margem)", "time-stop expirado":
		return "TIME_STOP"
	case "reversão de sinal", "experimento: saída eth no neutro":
		return "EXIT"
	// Generic English keywords
	case "exit", "close", "close_all", "take_profit", "stop_loss":
		return "EXIT"
	case "scale_out", "partial_exit", "scaleout":
		return "SCALE_OUT"
	case "time_stop", "timeout", "max_holding":
		return "TIME_STOP"
	case "kill_switch", "killswitch", "emergency":
		return "KILL_SWITCH"
	default:
		return ""
	}
}

// SendFull delivers a fully-populated signal matching the QuantStrategist routine contract.
// Use this when strategy, side, price, size and riskPct are available from the caller.
func (s *Sender) SendFull(ctx context.Context, d SignalData) error {
	return s.sendInternal(ctx, d.Symbol, d.Reason, d)
}

// Send delivers a signal with HMAC authentication. On failure, the signal is
// persisted in SQLite (if store is set) for retry on next call or after restart.
// The 30-minute cooldown per symbol+reason prevents duplicate notifications.
// Deprecated: prefer SendFull for signals that carry strategy/side/price/size/riskPct.
func (s *Sender) Send(ctx context.Context, symbol, reason string) error {
	return s.sendInternal(ctx, symbol, reason, SignalData{})
}

func (s *Sender) sendInternal(ctx context.Context, symbol, reason string, full SignalData) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()

	// Check cooldown. Empty reason bypasses debounce (used for explicit retries).
	if reason != "" && now.Sub(s.lastSent[symbol+reason]) < 30*time.Minute {
		return nil
	}

	// Try to load existing pending signal from store
	var body []byte
	var deliveryID string
	var signalID string
	if s.store != nil {
		id, b, did, err := s.store.GetPendingSignal(symbol, reason)
		if err != nil {
			return fmt.Errorf("loading pending signal: %w", err)
		}
		if b != nil {
			body = b
			deliveryID = did
			signalID = id
		}
	}

	// For explicit retries (reason==""), reuse cached body from the original send
	// so the delivery ID stays identical. Cache is keyed by symbol alone.
	if reason == "" && s.lastBody[symbol] != nil {
		body = s.lastBody[symbol]
		deliveryID = s.lastDelID[symbol]
		signalID = deliveryID
	}

	// Create new signal if none pending
	if body == nil {
		// Build data map from full SignalData when available, otherwise use legacy fields.
		strategy, side, price, size, riskPct, pnl := full.Strategy, full.Side, full.Price, full.Size, full.RiskPct, full.PnL
		data := map[string]string{
			"symbol":   symbol,
			"strategy": strategy,
			"side":     side,
			"price":    price,
			"size":     size,
			"riskPct":  riskPct,
			"pnl":      pnl,
			"reason":   reason,
		}
		// Map reason to QuantStrategist-accepted signal types.
		// The routine rejects "quant.signal"; only ENTRY, EXIT, SCALE_OUT, TIME_STOP, KILL_SWITCH are valid.
		sigType := mapReasonToSignalType(reason)
		sig := SignalPayload{Type: sigType, OccurredAt: now.Format(time.RFC3339Nano), Data: data}
		var err error
		body, err = json.Marshal(sig)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(body)
		deliveryID = "quant-" + hex.EncodeToString(digest[:])
		signalID = deliveryID

		// Cache by symbol for potential retry with empty reason
		s.lastBody[symbol] = body
		s.lastDelID[symbol] = deliveryID

		// Persist before sending
		if s.store != nil {
			if err := s.store.SavePendingSignal(signalID, symbol, reason, body, deliveryID, now.Format(time.RFC3339Nano)); err != nil {
				return fmt.Errorf("persisting signal: %w", err)
			}
		}
	}

	// Sign and send
	timestamp := strconv.FormatInt(now.Unix(), 10)
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(timestamp + "." + deliveryID + "."))
	mac.Write(body)
	req, err := http.NewRequestWithContext(ctx, "POST", s.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-openbot-timestamp", timestamp)
	req.Header.Set("x-openbot-delivery-id", deliveryID)
	req.Header.Set("x-openbot-signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))

	resp, err := s.client.Do(req)
	if err != nil {
		// Update attempt timestamp for retry
		if s.store != nil {
			_ = s.store.UpdateSignalAttempt(signalID, now.Format(time.RFC3339Nano))
		}
		return errors.New("OpenBot signal transport failed; pending retry")
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	// Update cooldown regardless of success/failure to prevent duplicate sends.
	s.lastSent[symbol+reason] = now

	if resp.StatusCode != 200 && resp.StatusCode != 202 {
		if s.store != nil {
			_ = s.store.UpdateSignalAttempt(signalID, now.Format(time.RFC3339Nano))
		}
		return fmt.Errorf("OpenBot signal HTTP %d; pending retry", resp.StatusCode)
	}

	// Success: remove pending signal and update cooldown
	if s.store != nil {
		_ = s.store.DeletePendingSignal(signalID)
	}
	s.lastSent[symbol+reason] = now
	return nil
}
