package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSignedRetryAndDebounce(t *testing.T) {
	secret := []byte("test-signing-key-never-used-externally")
	sender, err := New("https://signal.openbot.run/v1/webhooks/test", secret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sender.now = func() time.Time { return now }
	count := 0
	id := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		body, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, secret)
		mac.Write([]byte(r.Header.Get("x-openbot-timestamp") + "." + r.Header.Get("x-openbot-delivery-id") + "."))
		mac.Write(body)
		if r.Header.Get("x-openbot-signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			t.Error("signature mismatch")
		}
		if id == "" {
			id = r.Header.Get("x-openbot-delivery-id")
		} else if id != r.Header.Get("x-openbot-delivery-id") {
			t.Error("retry changed delivery")
		}
		if count == 1 {
			w.WriteHeader(503)
		} else {
			w.WriteHeader(202)
		}
	}))
	defer server.Close()
	sender.url = server.URL
	if err = sender.Send(context.Background(), "BTC-USDC", "PERIODIC"); err == nil {
		t.Fatal("failed response accepted")
	}
	// Retry with empty reason bypasses debounce; should reuse same delivery ID.
	if err = sender.Send(context.Background(), "BTC-USDC", ""); err != nil {
		t.Fatal(err)
	}
	// Debounce: same reason within cooldown should be skipped.
	if err = sender.Send(context.Background(), "BTC-USDC", "PERIODIC"); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("expected 2 deliveries (initial + retry), got %d", count)
	}
}
func TestInvalidConfiguration(t *testing.T) {
	if _, err := New("http://attacker.invalid", []byte("short")); err == nil {
		t.Fatal("unsafe endpoint accepted")
	}
}
