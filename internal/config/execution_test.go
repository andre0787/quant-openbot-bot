package config

import "testing"

func TestExecutionModeDefaultsToPaper(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.ExecutionMode != "paper" || c.CredentialsFile != "" {
		t.Fatalf("unexpected mode %+v", c)
	}
}

func TestExecutionModeRequiresDualConfirmation(t *testing.T) {
	t.Setenv("EXECUTION_MODE", "okx-demo")
	if _, err := Load(); err == nil {
		t.Fatal("mode without confirmation accepted")
	}
	t.Setenv("VENUE_EXECUTION_CONFIRM", "lighter-testnet")
	if _, err := Load(); err == nil {
		t.Fatal("mismatched confirmation accepted")
	}
	t.Setenv("VENUE_EXECUTION_CONFIRM", "okx-demo")
	t.Setenv("VENUE_CREDENTIALS_FILE", "/tmp/creds.json")
	c, err := Load()
	if err != nil || c.ExecutionMode != "okx-demo" || c.CredentialsFile != "/tmp/creds.json" {
		t.Fatalf("c=%+v err=%v", c, err)
	}
}

func TestExecutionModeRejectsUnknown(t *testing.T) {
	t.Setenv("EXECUTION_MODE", "binance-live")
	if _, err := Load(); err == nil {
		t.Fatal("unknown mode accepted")
	}
}

func TestExecutionTimeoutIsClamped(t *testing.T) {
	t.Setenv("EXECUTION_TIMEOUT_SECONDS", "3600")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.ExecutionTimeout != 60 {
		t.Fatalf("timeout = %v", c.ExecutionTimeout)
	}
}
