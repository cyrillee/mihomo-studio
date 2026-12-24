package substore

import (
	"errors"
	"strings"
	"testing"
)

func TestPublishStabilityRestartRotateAndRevoke(t *testing.T) {
	dir := t.TempDir()
	baseURL := "https://sub.example.test:8443/"

	st, err := Open(dir, baseURL)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if st.Status().Published || st.Status().Active {
		t.Fatalf("expected unpublished initial state, got %+v", st.Status())
	}

	// Rotate before any publish fails cleanly
	if _, err := st.Rotate(); !errors.Is(err, ErrNotPublished) {
		t.Fatalf("Rotate before publish = %v, want ErrNotPublished", err)
	}

	// First publish mints an unguessable 256-bit URL-safe token and saves exact YAML bytes
	yamlV1 := "mode: rule\n# exact comment & dialer-proxy preserved\nproxies: []\n"
	s1, err := st.Publish([]byte(yamlV1))
	if err != nil {
		t.Fatalf("Publish v1: %v", err)
	}
	if !s1.Published || !s1.Active || !s1.BaseURLConfigured {
		t.Fatalf("unexpected status after publish v1: %+v", s1)
	}
	if !strings.HasPrefix(s1.URL, "https://sub.example.test:8443/sub/") {
		t.Fatalf("unexpected URL format: %q", s1.URL)
	}
	tok1 := strings.TrimPrefix(s1.Path, "/sub/")
	if len(tok1) < 40 {
		t.Fatalf("token too short (%d chars)", len(tok1))
	}

	// Second publish updates YAML while keeping the EXACT same token & URL
	yamlV2 := "mode: global\nproxies: []\n"
	s2, err := st.Publish([]byte(yamlV2))
	if err != nil {
		t.Fatalf("Publish v2: %v", err)
	}
	if s2.URL != s1.URL || s2.Path != s1.Path {
		t.Fatalf("expected stable URL across publishes: v1=%q v2=%q", s1.URL, s2.URL)
	}
	if s2.Revision != 2 {
		t.Fatalf("expected revision 2, got %d", s2.Revision)
	}

	// Simulate container restart by opening a brand new Store on the same directory
	reopened, err := Open(dir, baseURL)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	sr := reopened.Status()
	if sr.URL != s1.URL || !sr.Active || sr.Revision != 2 {
		t.Fatalf("state did not survive restart: %+v", sr)
	}
	gotBytes, _, err := reopened.ReadForToken(tok1)
	if err != nil {
		t.Fatalf("ReadForToken after restart: %v", err)
	}
	if string(gotBytes) != yamlV2 {
		t.Fatalf("published bytes mismatch after restart: got %q want %q", string(gotBytes), yamlV2)
	}

	// Wrong/empty token rejected
	if _, _, err := reopened.ReadForToken(""); !errors.Is(err, ErrUnauthorizedToken) {
		t.Fatalf("empty token err = %v, want ErrUnauthorizedToken", err)
	}
	if _, _, err := reopened.ReadForToken("wrong-token"); !errors.Is(err, ErrUnauthorizedToken) {
		t.Fatalf("wrong token err = %v, want ErrUnauthorizedToken", err)
	}

	// Rotate invalidates old token immediately and enables new token
	sRot, err := reopened.Rotate()
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	tok2 := strings.TrimPrefix(sRot.Path, "/sub/")
	if tok2 == tok1 || !sRot.Active {
		t.Fatalf("expected distinct active token after rotate")
	}
	if _, _, err := reopened.ReadForToken(tok1); !errors.Is(err, ErrUnauthorizedToken) {
		t.Fatalf("old token should be rejected after rotate, got %v", err)
	}
	if got, _, err := reopened.ReadForToken(tok2); err != nil || string(got) != yamlV2 {
		t.Fatalf("new token should serve exact YAML, err=%v", err)
	}

	// Revoke invalidates active token immediately
	sRev, err := reopened.Revoke()
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if sRev.Active || sRev.URL != "" || sRev.Path != "" {
		t.Fatalf("expected inactive status without URL after revoke: %+v", sRev)
	}
	if _, _, err := reopened.ReadForToken(tok2); !errors.Is(err, ErrUnauthorizedToken) {
		t.Fatalf("revoked token should be rejected, got %v", err)
	}

	// Re-publishing after revoke mints a brand-new token (never revives tok1 or tok2)
	s3, err := reopened.Publish([]byte(yamlV1))
	if err != nil {
		t.Fatalf("Publish after revoke: %v", err)
	}
	tok3 := strings.TrimPrefix(s3.Path, "/sub/")
	if tok3 == tok1 || tok3 == tok2 || !s3.Active {
		t.Fatalf("expected fresh token after revoke+publish")
	}
}
