// Package notify delivers strategy signals using the OpenBot webhook contract.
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
	"sync"
	"time"
)

type Signal struct {
	Type       string            `json:"type"`
	OccurredAt string            `json:"occurredAt"`
	Data       map[string]string `json:"data"`
}
type Sender struct {
	mu       sync.Mutex
	url      string
	secret   []byte
	client   *http.Client
	pending  []byte
	delivery string
	lastSent map[string]time.Time
	now      func() time.Time
}

func New(endpoint string, secret []byte) (*Sender, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host != "signal.openbot.run" || u.User != nil || len(secret) < 16 {
		return nil, errors.New("invalid OpenBot webhook configuration")
	}
	return &Sender{url: endpoint, secret: append([]byte(nil), secret...), client: &http.Client{Timeout: 5 * time.Second}, lastSent: make(map[string]time.Time), now: time.Now}, nil
}

// Send retains an unsuccessful delivery ID and exact body for retry. A restart
// loses this in-memory pending signal; market triggers will be evaluated again.
func (s *Sender) Send(ctx context.Context, symbol, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if s.pending == nil {
		if reason == "" || now.Sub(s.lastSent[symbol+reason]) < 30*time.Minute {
			return nil
		}
		body, err := json.Marshal(Signal{Type: "quant.signal", OccurredAt: now.Format(time.RFC3339Nano), Data: map[string]string{"symbol": symbol, "reason": reason}})
		if err != nil {
			return err
		}
		digest := sha256.Sum256(body)
		s.delivery = "quant-" + hex.EncodeToString(digest[:])
		s.pending = body
	}
	timestamp := strconv.FormatInt(now.Unix(), 10)
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(timestamp + "." + s.delivery + "."))
	mac.Write(s.pending)
	req, err := http.NewRequestWithContext(ctx, "POST", s.url, bytes.NewReader(s.pending))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-openbot-timestamp", timestamp)
	req.Header.Set("x-openbot-delivery-id", s.delivery)
	req.Header.Set("x-openbot-signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := s.client.Do(req)
	if err != nil {
		return errors.New("OpenBot signal transport failed; pending retry")
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != 200 && resp.StatusCode != 202 {
		return fmt.Errorf("OpenBot signal HTTP %d; pending retry", resp.StatusCode)
	}
	var sent Signal
	if err := json.Unmarshal(s.pending, &sent); err != nil {
		return err
	}
	s.lastSent[sent.Data["symbol"]+sent.Data["reason"]] = now
	s.pending = nil
	s.delivery = ""
	return nil
}
