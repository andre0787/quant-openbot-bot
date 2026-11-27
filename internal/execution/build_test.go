package execution

import (
	"os"
	"path/filepath"
	"testing"

	"quant-openbot-bot/internal/config"
)

func writeCreds(t *testing.T, mode string, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "creds.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBuildPaperNeedsNoCredentials(t *testing.T) {
	v, err := Build(config.Config{ExecutionMode: "paper"})
	if err != nil || v != nil {
		t.Fatalf("v=%v err=%v", v, err)
	}
}

func TestBuildRejectsLoosePermissions(t *testing.T) {
	p := writeCreds(t, "okx-demo", `{"api_key":"a","secret_key":"b","passphrase":"c"}`)
	if err := os.Chmod(p, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(config.Config{ExecutionMode: "okx-demo", CredentialsFile: p}); err == nil {
		t.Fatal("world-readable credentials accepted")
	}
}

func TestBuildRejectsIncompleteCredentials(t *testing.T) {
	p := writeCreds(t, "okx-demo", `{"api_key":"a"}`)
	if _, err := Build(config.Config{ExecutionMode: "okx-demo", CredentialsFile: p}); err == nil {
		t.Fatal("incomplete credentials accepted")
	}
}

func TestBuildValidatesEachVenue(t *testing.T) {
	okxPath := writeCreds(t, "okx", `{"api_key":"a","secret_key":"b","passphrase":"c"}`)
	v, err := Build(config.Config{ExecutionMode: "okx-demo", CredentialsFile: okxPath})
	if err != nil || v.Name() != "okx-demo" {
		t.Fatalf("okx: v=%v err=%v", v, err)
	}
	bad := writeCreds(t, "lighter", `{"api_private_key":"not-a-key","account_index":1,"api_key_index":0}`)
	if _, err := Build(config.Config{ExecutionMode: "lighter-testnet", CredentialsFile: bad}); err == nil {
		t.Fatal("invalid Lighter key accepted")
	}
}
