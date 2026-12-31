package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRevokedSessionDoesNotResurrectAcrossRestartWithFixedSecret(t *testing.T) {
	fixedSecret := []byte("fixed-nas-session-secret-32-bytes-0123456789")

	reqWith := func(c *http.Cookie) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/", nil)
		r.AddCookie(c)
		return r
	}

	// Process 1: sign in -> logout -> sign in again.
	m1 := NewManager("admin", "strong-password-12345", fixedSecret, time.Hour, "auto")
	c1, err := m1.IssueCookie(false)
	if err != nil {
		t.Fatalf("IssueCookie(c1): %v", err)
	}
	if !m1.IsAuthenticated(reqWith(c1)) {
		t.Fatal("c1 should be valid on m1 before logout")
	}

	m1.RevokeAllSessions()
	if m1.IsAuthenticated(reqWith(c1)) {
		t.Fatal("c1 must be rejected on m1 immediately after RevokeAllSessions")
	}

	c2, err := m1.IssueCookie(false)
	if err != nil {
		t.Fatalf("IssueCookie(c2): %v", err)
	}
	if !m1.IsAuthenticated(reqWith(c2)) {
		t.Fatal("c2 should be valid on m1 after re-login")
	}

	// Process 2 (simulated container restart with the exact same fixed secret):
	// Previously revoked c1 AND pre-restart c2 must both be rejected; a fresh session works.
	m2 := NewManager("admin", "strong-password-12345", fixedSecret, time.Hour, "auto")
	if m2.IsAuthenticated(reqWith(c1)) {
		t.Fatal("revoked cookie c1 resurrected after restart with same fixed secret")
	}
	if m2.IsAuthenticated(reqWith(c2)) {
		t.Fatal("pre-restart cookie c2 unexpectedly remained valid after restart")
	}

	c3, err := m2.IssueCookie(false)
	if err != nil {
		t.Fatalf("IssueCookie(c3): %v", err)
	}
	if !m2.IsAuthenticated(reqWith(c3)) {
		t.Fatal("new cookie c3 should be valid on m2")
	}
	m2.RevokeAllSessions()
	if m2.IsAuthenticated(reqWith(c3)) {
		t.Fatal("c3 must be rejected on m2 after RevokeAllSessions")
	}

	// Process 3 (another restart with the exact same fixed secret):
	// No prior cookie can ever match or reuse an old generation.
	m3 := NewManager("admin", "strong-password-12345", fixedSecret, time.Hour, "auto")
	for name, old := range map[string]*http.Cookie{"c1": c1, "c2": c2, "c3": c3} {
		if m3.IsAuthenticated(reqWith(old)) {
			t.Fatalf("old cookie %s unexpectedly accepted after second restart", name)
		}
	}
	c4, err := m3.IssueCookie(false)
	if err != nil {
		t.Fatalf("IssueCookie(c4): %v", err)
	}
	if !m3.IsAuthenticated(reqWith(c4)) {
		t.Fatal("fresh cookie c4 should be valid on m3")
	}
}
