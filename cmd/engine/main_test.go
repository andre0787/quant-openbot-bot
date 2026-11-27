package main

import (
	"os"
	"testing"
)

func TestNotifierConfiguration(t *testing.T) {
	t.Setenv("OPENBOT_WEBHOOK_URL", "")
	if n, err := loadNotifier(); err != nil || n != nil {
		t.Fatal(n, err)
	}
	t.Setenv("OPENBOT_WEBHOOK_URL", "https://signal.openbot.run/v1/webhooks/test")
	t.Setenv("OPENBOT_WEBHOOK_SECRET_FILE", t.TempDir()+"/missing")
	if _, err := loadNotifier(); err == nil {
		t.Fatal("missing secret accepted")
	}
	path := t.TempDir() + "/secret"
	if err := os.WriteFile(path, []byte("test-secret-not-used-externally"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENBOT_WEBHOOK_SECRET_FILE", path)
	if n, err := loadNotifier(); err != nil || n == nil {
		t.Fatal(n, err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadNotifier(); err == nil {
		t.Fatal("shared-readable secret accepted")
	}
}
