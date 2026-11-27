package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAuditCommand(t *testing.T) {
	tmpDir := t.TempDir()
	htmlPath := filepath.Join(tmpDir, "audit.html")

	var buf bytes.Buffer
	err := auditCommand(context.Background(), []string{"-html-out", htmlPath}, &buf)
	if err != nil {
		t.Fatalf("auditCommand failed: %v", err)
	}

	outStr := buf.String()
	if len(outStr) == 0 {
		t.Fatalf("expected output from auditCommand")
	}

	// Verify HTML was written
	htmlBytes, err := os.ReadFile(htmlPath)
	if err != nil {
		t.Fatalf("failed to read generated HTML: %v", err)
	}
	if len(htmlBytes) < 500 {
		t.Fatalf("generated HTML is too short: %d bytes", len(htmlBytes))
	}
}
