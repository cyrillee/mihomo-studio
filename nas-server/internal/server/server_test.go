package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mihomo-studio-nas/internal/auth"
	"mihomo-studio-nas/internal/config"
	"mihomo-studio-nas/internal/mihomo"
)

type fakeRunner struct {
	version string
	result  mihomo.Result
	err     error
}

func (f *fakeRunner) Validate(context.Context, []byte) (mihomo.Result, error) {
	return f.result, f.err
}

func (f *fakeRunner) Version(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.version, nil
}

func newTestServer(t *testing.T, runner mihomo.Runner, username string) (http.Handler, *bytes.Buffer) {
	t.Helper()
	staticDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(staticDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<!doctype html><html><body>Mihomo Studio</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "assets", "app.js"), []byte("console.log('ok');"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Port:                   "8080",
		AuthUsername:           username,
		AuthPassword:           "nas-secret-password-999",
		SessionSecret:          []byte("0123456789abcdef0123456789abcdef"),
		SessionTTL:             time.Hour,
		CookieSecure:           "auto",
		StaticDir:              staticDir,
		MihomoValidateTimeout:  5 * time.Second,
		ValidateMaxBytes:       1024,
		ValidateMaxConcurrency: 2,
		ValidateRatePerMin:     30,
		LoginRatePerMin:        5,
		LogLevel:               slog.LevelInfo,
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return New(cfg, runner, logger), &logBuf
}

func loginCookie(t *testing.T, h http.Handler, username, password string) *http.Cookie {
	t.Helper()
	body, _ := json.Marshal(map[string]string{
		"username": username,
		"password": password,
		"next":     "/client-config-editor",
	})
	req := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://nas.local:8080")
	req.RemoteAddr = "192.168.1.50:54321"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login failed: status=%d body=%s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName {
			return c
		}
	}
	t.Fatal("login response missing session cookie")
	return nil
}

func TestAuthProtectsPagesAssetsAndAPI(t *testing.T) {
	h, logBuf := newTestServer(t, &fakeRunner{
		version: "Mihomo Meta v1.19.35 linux amd64",
		result:  mihomo.Result{Valid: true, ExitCode: 0, Diagnostics: []mihomo.Diagnostic{}},
	}, "")

	// 1. /healthz works without auth
	req := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/healthz", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", w.Code)
	}

	// 2. Unauthenticated page redirects to /login
	req = httptest.NewRequest(http.MethodGet, "http://nas.local:8080/client-config-editor", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "/login") {
		t.Fatalf("unauth page status=%d loc=%q, want 302 /login", w.Code, w.Header().Get("Location"))
	}

	// 3. Unauthenticated asset returns 401
	req = httptest.NewRequest(http.MethodGet, "http://nas.local:8080/assets/app.js", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth asset status=%d, want 401", w.Code)
	}

	// 4. Unauthenticated API returns 401
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/mihomo/version"},
		{http.MethodPost, "/api/v1/mihomo/validate"},
		{http.MethodGet, "/api/v1/geosite"},
	} {
		req = httptest.NewRequest(tc.method, "http://nas.local:8080"+tc.path, nil)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauth %s %s status=%d, want 401", tc.method, tc.path, w.Code)
		}
	}

	// 5. Wrong password rejected
	badLogin := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-auth/login", strings.NewReader(`{"password":"wrong"}`))
	badLogin.Header.Set("Content-Type", "application/json")
	badLogin.RemoteAddr = "192.168.1.60:1234"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, badLogin)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status=%d, want 401", w.Code)
	}

	// 6. Valid login grants access to SPA, assets, geosite, version, and validate
	cookie := loginCookie(t, h, "", "nas-secret-password-999")
	if !cookie.HttpOnly {
		t.Fatal("session cookie must be HttpOnly")
	}

	req = httptest.NewRequest(http.MethodGet, "http://nas.local:8080/client-config-editor", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Mihomo Studio") {
		t.Fatalf("auth SPA fallback failed: status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/geosite", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"category-ads-all"`) {
		t.Fatalf("geosite endpoint failed: status=%d", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/mihomo/version", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "v1.19.35") {
		t.Fatalf("version endpoint failed: status=%d body=%s", w.Code, w.Body.String())
	}

	// 7. Cross-origin POST rejected with 403
	csrfReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/mihomo/validate", strings.NewReader(`{"config":"mode: rule\n"}`))
	csrfReq.AddCookie(cookie)
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfReq.Header.Set("Origin", "https://evil.example")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, csrfReq)
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin validate status=%d, want 403", w.Code)
	}

	// 8. Same-origin validate succeeds and oversized payload returns 413
	valReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/mihomo/validate", strings.NewReader(`{"config":"mode: rule\nsecret: TOP_SECRET_YAML_VAL\n"}`))
	valReq.AddCookie(cookie)
	valReq.Header.Set("Content-Type", "application/json")
	valReq.Header.Set("Origin", "http://nas.local:8080")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, valReq)
	if w.Code != http.StatusOK {
		t.Fatalf("same-origin validate status=%d body=%s", w.Code, w.Body.String())
	}

	bigPayload := `{"config":"` + strings.Repeat("a", 2048) + `"}`
	bigReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/mihomo/validate", strings.NewReader(bigPayload))
	bigReq.AddCookie(cookie)
	bigReq.Header.Set("Content-Type", "application/json")
	bigReq.Header.Set("Origin", "http://nas.local:8080")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, bigReq)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized validate status=%d, want 413", w.Code)
	}

	// 9. Logout clears cookie
	outReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-auth/logout", nil)
	outReq.AddCookie(cookie)
	outReq.Header.Set("Origin", "http://nas.local:8080")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, outReq)
	if w.Code != http.StatusOK {
		t.Fatalf("logout status=%d, want 200", w.Code)
	}
	cleared := false
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("expected logout to clear session cookie")
	}

	// 10. Logs must never contain the NAS password or YAML secrets
	logs := logBuf.String()
	for _, secret := range []string{"nas-secret-password-999", "TOP_SECRET_YAML_VAL"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("logs leaked secret %q:\n%s", secret, logs)
		}
	}
	_ = io.Discard
}

func TestSafeNextPathPreventsOpenRedirect(t *testing.T) {
	cases := map[string]string{
		"":                      "/",
		"https://evil.example":  "/",
		"//evil.example/path":   "/",
		"/login":                "/",
		"/client-config-editor": "/client-config-editor",
	}
	for in, want := range cases {
		if got := auth.SafeNextPath(in); got != want {
			t.Errorf("SafeNextPath(%q) = %q, want %q", in, got, want)
		}
	}
}
