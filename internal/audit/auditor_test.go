package audit

import (
	"context"
	"testing"
)

func TestAuditorDeltaNeutralAndSqueezeInvariants(t *testing.T) {
	aud := NewAuditor("http://127.0.0.1:8080", "nonexistent-main.json", "nonexistent-eth.json")
	rep, err := aud.RunFullAudit(context.Background())
	if err != nil {
		t.Fatalf("unexpected error running audit: %v", err)
	}

	// Verify that Delta-Neutral checks exist and pass
	foundDN := false
	for _, c := range rep.Checks {
		if c.Pillar == "Estratégia Delta-Neutral" && c.Name == "Invariante Delta Zeroing (Δ = 0.00)" {
			foundDN = true
			if c.Status != StatusPass {
				t.Errorf("expected Delta Zeroing to be PASS, got %s", c.Status)
			}
		}
	}
	if !foundDN {
		t.Errorf("expected Delta-Neutral check to be present")
	}

	// Verify that Squeeze Engine checks exist and pass
	foundSqueeze := false
	for _, c := range rep.Checks {
		if c.Pillar == "Squeeze Engine & Filtros Técnicos" {
			foundSqueeze = true
			if c.Status != StatusPass {
				t.Errorf("expected Squeeze check to be PASS, got %s", c.Status)
			}
		}
	}
	if !foundSqueeze {
		t.Errorf("expected Squeeze Engine checks to be present")
	}

	// Verify quantitative model opinions
	if len(rep.ModelOpinions) < 4 {
		t.Errorf("expected at least 4 model opinions, got %d", len(rep.ModelOpinions))
	}
}
