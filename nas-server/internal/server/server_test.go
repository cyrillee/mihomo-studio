package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mihomo-studio-nas/internal/auth"
	"mihomo-studio-nas/internal/config"
	"mihomo-studio-nas/internal/mihomo"
	"mihomo-studio-nas/internal/substore"
)

type fakeRunner struct {
	mu          sync.Mutex
	version     string
	result      mihomo.Result
	err         error
	lastConfig  []byte
	validateFn  func([]byte) (mihomo.Result, error)
}

func (f *fakeRunner) Validate(_ context.Context, cfg []byte) (mihomo.Result, error) {
	f.mu.Lock()
	f.lastConfig = append([]byte(nil), cfg...)
	fn := f.validateFn
	res, err := f.result, f.err
	f.mu.Unlock()
	if fn != nil {
		return fn(cfg)
	}
	return res, err
}

func (f *fakeRunner) LastConfig() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.lastConfig)
}

func (f *fakeRunner) Version(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.version, nil
}

type testRig struct {
	admin   http.Handler
	sub     http.Handler
	store   *substore.Store
	cfg     *config.Config
	dataDir string
	logBuf  *bytes.Buffer
	logger  *slog.Logger
}

func newTestRig(t *testing.T, runner mihomo.Runner, username string, baseURL string) *testRig {
	t.Helper()
	staticDir := t.TempDir()
	dataDir := t.TempDir()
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
		SubPort:                "8081",
		AuthUsername:           username,
		AuthPassword:           "nas-secret-password-999",
		SessionSecret:          []byte("0123456789abcdef0123456789abcdef"),
		SessionTTL:             time.Hour,
		CookieSecure:           "auto",
		StaticDir:              staticDir,
		DataDir:                dataDir,
		SubBaseURL:             baseURL,
		MihomoValidateTimeout:  5 * time.Second,
		ValidateMaxBytes:       4096,
		ValidateMaxConcurrency: 2,
		ValidateRatePerMin:     60,
		LoginRatePerMin:        10,
		SubRatePerMin:          60,
		LogLevel:               slog.LevelInfo,
	}

	store, err := substore.Open(dataDir, baseURL)
	if err != nil {
		t.Fatalf("substore.Open: %v", err)
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return &testRig{
		admin:   New(cfg, runner, store, logger),
		sub:     NewSubscription(cfg, store, logger),
		store:   store,
		cfg:     cfg,
		dataDir: dataDir,
		logBuf:  &logBuf,
		logger:  logger,
	}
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
	rig := newTestRig(t, &fakeRunner{
		version: "Mihomo Meta v1.19.35 linux amd64",
		result:  mihomo.Result{Valid: true, ExitCode: 0, Diagnostics: []mihomo.Diagnostic{}},
	}, "", "https://sub.example.test:8443")
	h := rig.admin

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

	// 4. Unauthenticated admin & subscription-management APIs all return 401
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/mihomo/version"},
		{http.MethodPost, "/api/v1/mihomo/validate"},
		{http.MethodGet, "/api/v1/geosite"},
		{http.MethodGet, "/api/v1/local-sub"},
		{http.MethodGet, "/api/v1/local-sub/content"},
		{http.MethodGet, "/api/v1/local-sub/history"},
		{http.MethodGet, "/api/v1/local-sub/history/1"},
		{http.MethodPost, "/api/v1/local-sub/publish"},
		{http.MethodPost, "/api/v1/local-sub/rotate"},
		{http.MethodPost, "/api/v1/local-sub/revoke"},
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
	badLogin.Header.Set("Origin", "http://nas.local:8080")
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

	// 7. Cross-origin POST rejected with 403 across validate, publish, rotate, revoke
	for _, p := range []string{
		"/api/v1/mihomo/validate",
		"/api/v1/local-sub/publish",
		"/api/v1/local-sub/rotate",
		"/api/v1/local-sub/revoke",
	} {
		csrfReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080"+p, strings.NewReader(`{"config":"mode: rule\n"}`))
		csrfReq.AddCookie(cookie)
		csrfReq.Header.Set("Content-Type", "application/json")
		csrfReq.Header.Set("Origin", "https://evil.example")
		w = httptest.NewRecorder()
		h.ServeHTTP(w, csrfReq)
		if w.Code != http.StatusForbidden {
			t.Fatalf("cross-origin %s status=%d, want 403", p, w.Code)
		}
	}

	// 8. Oversized payload returns 413
	bigPayload := `{"config":"` + strings.Repeat("a", 5000) + `"}`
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

	// 10. Logs must never contain the NAS password
	if strings.Contains(rig.logBuf.String(), "nas-secret-password-999") {
		t.Fatalf("logs leaked admin password:\n%s", rig.logBuf.String())
	}
	_ = io.Discard
}

func TestSubscriptionPublishValidationPreservationIsolationAndLogs(t *testing.T) {
	runner := &fakeRunner{
		version: "Mihomo Meta v1.19.35 linux amd64",
		validateFn: func(cfg []byte) (mihomo.Result, error) {
			if strings.Contains(string(cfg), "mode: invalid") {
				return mihomo.Result{
					Valid:    false,
					ExitCode: 1,
					Stdout:   "level=error msg=\"invalid mode\"",
					Diagnostics: []mihomo.Diagnostic{
						{Line: 1, Severity: "error", Message: "invalid mode"},
					},
				}, nil
			}
			return mihomo.Result{Valid: true, ExitCode: 0, Diagnostics: []mihomo.Diagnostic{}}, nil
		},
	}

	rig := newTestRig(t, runner, "", "https://sub.example.test:8443")
	cookie := loginCookie(t, rig.admin, "", "nas-secret-password-999")

	// 1. Publish valid YAML v1 -> exact bytes validated & persisted, stable URL returned
	yamlV1 := "mode: rule\nproxy-providers:\n  sub1:\n    type: http\n    url: https://provider.example.test/?token=YAML_SUB_SECRET_V1\n"
	pubBody, _ := json.Marshal(map[string]string{"config": yamlV1})
	req := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-sub/publish", bytes.NewReader(pubBody))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://nas.local:8080")
	w := httptest.NewRecorder()
	rig.admin.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("publish v1 status=%d body=%s", w.Code, w.Body.String())
	}
	if runner.LastConfig() != yamlV1 {
		t.Fatalf("server did not validate exact submitted YAML")
	}

	var pubResp struct {
		Published    bool            `json:"published"`
		Subscription substore.Status `json:"subscription"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &pubResp); err != nil {
		t.Fatalf("decode publish response: %v", err)
	}
	if !pubResp.Published || !pubResp.Subscription.Active {
		t.Fatalf("unexpected publish response: %+v", pubResp)
	}
	if !strings.HasPrefix(pubResp.Subscription.URL, "https://sub.example.test:8443/sub/") {
		t.Fatalf("unexpected subscription URL: %q", pubResp.Subscription.URL)
	}
	tok1 := strings.TrimPrefix(pubResp.Subscription.Path, "/sub/")

	// 2. Download via isolated subscription listener WITHOUT admin cookie -> 200 exact bytes
	dlReq := httptest.NewRequest(http.MethodGet, "http://sub.local:8081/sub/"+tok1, nil)
	dlReq.RemoteAddr = "10.0.0.5:12345"
	w = httptest.NewRecorder()
	rig.sub.ServeHTTP(w, dlReq)
	if w.Code != http.StatusOK {
		t.Fatalf("download with valid token status=%d body=%s", w.Code, w.Body.String())
	}
	if w.Body.String() != yamlV1 {
		t.Fatalf("downloaded YAML mismatch: got %q want %q", w.Body.String(), yamlV1)
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "yaml") {
		t.Fatalf("unexpected Content-Type: %q", w.Header().Get("Content-Type"))
	}

	// 2b. Second-browser authenticated admin load via GET /api/v1/local-sub/content (no subscription token required)
	contentReq := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub/content", nil)
	contentReq.AddCookie(cookie)
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, contentReq)
	if w.Code != http.StatusOK {
		t.Fatalf("admin load published content status=%d body=%s", w.Code, w.Body.String())
	}
	var loaded substore.PublishedContent
	if err := json.Unmarshal(w.Body.Bytes(), &loaded); err != nil {
		t.Fatalf("decode published content: %v", err)
	}
	if loaded.Config != yamlV1 || loaded.Revision != 1 {
		t.Fatalf("loaded published content mismatch: %+v", loaded)
	}

	// 3. Publish INVALID YAML -> 422 with preservedPrevious=true; old published YAML stays untouched!
	badYAML := "mode: invalid\nsecret: BAD_YAML_SECRET_999\n"
	badBody, _ := json.Marshal(map[string]string{"config": badYAML})
	req = httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-sub/publish", bytes.NewReader(badBody))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://nas.local:8080")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid publish status=%d body=%s, want 422", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"preservedPrevious":true`) {
		t.Fatalf("expected preservedPrevious=true in response: %s", w.Body.String())
	}

	// Verify download still returns exact yamlV1
	dlReq = httptest.NewRequest(http.MethodGet, "http://sub.local:8081/sub/"+tok1, nil)
	w = httptest.NewRecorder()
	rig.sub.ServeHTTP(w, dlReq)
	if w.Code != http.StatusOK || w.Body.String() != yamlV1 {
		t.Fatalf("old published YAML was not preserved after invalid publish: status=%d body=%q", w.Code, w.Body.String())
	}

	// 4. Re-publish valid YAML v2 -> stable URL/token preserved, download returns v2
	yamlV2 := "mode: global\nproxies: []\n"
	pubBody2, _ := json.Marshal(map[string]string{"config": yamlV2})
	req = httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-sub/publish", bytes.NewReader(pubBody2))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://nas.local:8080")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("publish v2 status=%d body=%s", w.Code, w.Body.String())
	}
	var pubResp2 struct {
		Subscription substore.Status `json:"subscription"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &pubResp2)
	if pubResp2.Subscription.URL != pubResp.Subscription.URL {
		t.Fatalf("URL changed across re-publish: %q vs %q", pubResp2.Subscription.URL, pubResp.Subscription.URL)
	}

	// 5. Simulate restart: fresh substore + fresh subscription handler on the same dataDir
	restartedStore, err := substore.Open(rig.dataDir, rig.cfg.SubBaseURL)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	restartedSub := NewSubscription(rig.cfg, restartedStore, rig.logger)
	dlReq = httptest.NewRequest(http.MethodGet, "http://sub.local:8081/sub/"+tok1, nil)
	w = httptest.NewRecorder()
	restartedSub.ServeHTTP(w, dlReq)
	if w.Code != http.StatusOK || w.Body.String() != yamlV2 {
		t.Fatalf("download after restart failed: status=%d body=%q", w.Code, w.Body.String())
	}

	// 6. Missing / wrong / extra-segment tokens rejected with 404
	for _, p := range []string{"/sub", "/sub/", "/sub/wrong-token-123", "/sub/" + tok1 + "/extra"} {
		r := httptest.NewRequest(http.MethodGet, "http://sub.local:8081"+p, nil)
		w = httptest.NewRecorder()
		rig.sub.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatalf("subscription listener %s status=%d, want 404", p, w.Code)
		}
	}

	// 7. Subscription listener MUST reject all admin UI & admin API paths
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/login"},
		{http.MethodGet, "/client-config-editor"},
		{http.MethodGet, "/assets/app.js"},
		{http.MethodGet, "/healthz"},
		{http.MethodGet, "/api/v1/local-sub"},
		{http.MethodGet, "/api/v1/local-sub/content"},
		{http.MethodPost, "/api/v1/local-sub/publish"},
		{http.MethodPost, "/api/v1/local-sub/rotate"},
		{http.MethodPost, "/api/v1/local-sub/revoke"},
		{http.MethodGet, "/api/v1/mihomo/version"},
		{http.MethodPost, "/api/v1/mihomo/validate"},
		{http.MethodPost, "/api/v1/local-auth/login"},
	} {
		r := httptest.NewRequest(tc.method, "http://sub.local:8081"+tc.path, nil)
		r.AddCookie(cookie) // even with a valid admin cookie, subscription port must never expose admin routes!
		w = httptest.NewRecorder()
		rig.sub.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatalf("subscription port leaked admin path %s %s: status=%d, want 404", tc.method, tc.path, w.Code)
		}
	}

	// 8. Rotate token -> old token rejected, new token works
	rotReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-sub/rotate", nil)
	rotReq.AddCookie(cookie)
	rotReq.Header.Set("Origin", "http://nas.local:8080")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, rotReq)
	if w.Code != http.StatusOK {
		t.Fatalf("rotate status=%d body=%s", w.Code, w.Body.String())
	}
	var rotStatus substore.Status
	_ = json.Unmarshal(w.Body.Bytes(), &rotStatus)
	tok2 := strings.TrimPrefix(rotStatus.Path, "/sub/")
	if tok2 == "" || tok2 == tok1 {
		t.Fatalf("rotate did not mint a distinct token")
	}

	// Old token rejected immediately
	w = httptest.NewRecorder()
	rig.sub.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://sub.local:8081/sub/"+tok1, nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("old token after rotate status=%d, want 404", w.Code)
	}
	// New token works
	w = httptest.NewRecorder()
	rig.sub.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://sub.local:8081/sub/"+tok2, nil))
	if w.Code != http.StatusOK || w.Body.String() != yamlV2 {
		t.Fatalf("new token after rotate failed: status=%d", w.Code)
	}

	// 9. Revoke token -> active token immediately rejected
	revReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-sub/revoke", nil)
	revReq.AddCookie(cookie)
	revReq.Header.Set("Origin", "http://nas.local:8080")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, revReq)
	if w.Code != http.StatusOK {
		t.Fatalf("revoke status=%d body=%s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	rig.sub.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://sub.local:8081/sub/"+tok2, nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("revoked token status=%d, want 404", w.Code)
	}

	// 10. Logs MUST NEVER contain admin password, subscription tokens, or YAML secrets
	logs := rig.logBuf.String()
	for _, secret := range []string{
		"nas-secret-password-999",
		tok1,
		tok2,
		"YAML_SUB_SECRET_V1",
		"BAD_YAML_SECRET_999",
	} {
		if strings.Contains(logs, secret) {
			t.Fatalf("logs leaked secret %q:\n%s", secret, logs)
		}
	}
	if !strings.Contains(logs, "/sub/<redacted>") {
		t.Fatalf("expected redacted /sub/<redacted> path in subscription access logs:\n%s", logs)
	}
}

func TestHistoryEndpointsAuthIsolationValidationAndRetention(t *testing.T) {
	runner := &fakeRunner{
		version: "Mihomo Meta v1.19.35 linux amd64",
		result:  mihomo.Result{Valid: true, ExitCode: 0, Diagnostics: []mihomo.Diagnostic{}},
	}
	rig := newTestRig(t, runner, "", "https://sub.example.test:8443")
	cookie := loginCookie(t, rig.admin, "", "nas-secret-password-999")

	// 1. Empty history before any publish
	req := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub/history", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	rig.admin.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("empty history status=%d body=%s", w.Code, w.Body.String())
	}
	var emptyResp struct {
		Items          []substore.HistorySummary `json:"items"`
		ActiveRevision int                       `json:"activeRevision"`
		MaxEntries     int                       `json:"maxEntries"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &emptyResp); err != nil {
		t.Fatalf("decode empty history: %v", err)
	}
	if len(emptyResp.Items) != 0 || emptyResp.MaxEntries != substore.MaxHistoryEntries {
		t.Fatalf("unexpected empty history: %+v", emptyResp)
	}

	// 2. Publish 2 named revisions (YAML never contains metadata name)
	yaml1 := "mode: rule\n# SECRET_HIST_YAML_1\nproxies: []\n"
	yaml2 := "mode: rule\n# SECRET_HIST_YAML_2\nproxies: []\n"
	publishNamed := func(cfg, name string) (int, string) {
		body, _ := json.Marshal(map[string]string{"config": cfg, "name": name})
		pReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-sub/publish", bytes.NewReader(body))
		pReq.AddCookie(cookie)
		pReq.Header.Set("Content-Type", "application/json")
		pReq.Header.Set("Origin", "http://nas.local:8080")
		pw := httptest.NewRecorder()
		rig.admin.ServeHTTP(pw, pReq)
		return pw.Code, pw.Body.String()
	}

	code1, body1 := publishNamed(yaml1, "家庭主力配置")
	if code1 != http.StatusOK {
		t.Fatalf("publish 1 status=%d body=%s", code1, body1)
	}
	var p1 struct {
		Subscription substore.Status `json:"subscription"`
	}
	_ = json.Unmarshal([]byte(body1), &p1)
	tok := strings.TrimPrefix(p1.Subscription.Path, "/sub/")

	code2, body2 := publishNamed(yaml2, "公司测试配置")
	if code2 != http.StatusOK {
		t.Fatalf("publish 2 status=%d body=%s", code2, body2)
	}

	// 3. Invalid publish (422) must NOT add a history entry or change active rev/token
	runner.result = mihomo.Result{
		Valid:       false,
		ExitCode:    1,
		Diagnostics: []mihomo.Diagnostic{{Line: 1, Severity: "error", Message: "bad yaml"}},
	}
	codeBad, _ := publishNamed("mode: broken\n", "Bad Attempt")
	if codeBad != http.StatusUnprocessableEntity {
		t.Fatalf("invalid publish status=%d, want 422", codeBad)
	}
	runner.result = mihomo.Result{Valid: true, ExitCode: 0, Diagnostics: []mihomo.Diagnostic{}}

	// 4. List history: newest-first, rev 2 current, rev 1 historical, NO token/YAML/gen- path
	req = httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub/history", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("history list status=%d body=%s", w.Code, w.Body.String())
	}
	rawList := w.Body.String()
	for _, forbidden := range []string{tok, "SECRET_HIST_YAML_1", "SECRET_HIST_YAML_2", "gen-1-", "gen-2-"} {
		if strings.Contains(rawList, forbidden) {
			t.Fatalf("history metadata list leaked %q: %s", forbidden, rawList)
		}
	}
	var listResp struct {
		Items          []substore.HistorySummary `json:"items"`
		ActiveRevision int                       `json:"activeRevision"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode history list: %v", err)
	}
	if len(listResp.Items) != 2 || listResp.ActiveRevision != 2 {
		t.Fatalf("unexpected list response: %+v", listResp)
	}
	if listResp.Items[0].Revision != 2 || !listResp.Items[0].Current || listResp.Items[0].Name != "公司测试配置" {
		t.Fatalf("unexpected newest history item: %+v", listResp.Items[0])
	}
	if listResp.Items[1].Revision != 1 || listResp.Items[1].Current || listResp.Items[1].Name != "家庭主力配置" {
		t.Fatalf("unexpected older history item: %+v", listResp.Items[1])
	}

	// 5. Read historical rev 1 -> exact YAML + name, active subscription & token UNCHANGED
	req = httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub/history/1", nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("history/1 status=%d body=%s", w.Code, w.Body.String())
	}
	var rev1 substore.PublishedContent
	if err := json.Unmarshal(w.Body.Bytes(), &rev1); err != nil {
		t.Fatalf("decode history/1: %v", err)
	}
	if rev1.Config != yaml1 || rev1.Name != "家庭主力配置" || rev1.Revision != 1 || rev1.Current {
		t.Fatalf("unexpected history/1 content: %+v", rev1)
	}
	if strings.Contains(w.Body.String(), tok) {
		t.Fatalf("history/1 response must never include download token")
	}

	// Active download still serves rev 2 on the exact same token
	dlW := httptest.NewRecorder()
	rig.sub.ServeHTTP(dlW, httptest.NewRequest(http.MethodGet, "http://sub.local:8081/sub/"+tok, nil))
	if dlW.Code != http.StatusOK || dlW.Body.String() != yaml2 {
		t.Fatalf("active download changed after reading history: status=%d body=%q", dlW.Code, dlW.Body.String())
	}

	// 6. Malformed revision IDs rejected (400) and missing revision rejected (404)
	for _, badRev := range []string{"0", "01", "-1", "abc", "1/extra", "state.json"} {
		bReq := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub/history/"+badRev, nil)
		bReq.AddCookie(cookie)
		bw := httptest.NewRecorder()
		rig.admin.ServeHTTP(bw, bReq)
		if bw.Code != http.StatusBadRequest {
			t.Fatalf("malformed revision %q status=%d, want 400", badRev, bw.Code)
		}
	}
	mReq := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub/history/999", nil)
	mReq.AddCookie(cookie)
	mw := httptest.NewRecorder()
	rig.admin.ServeHTTP(mw, mReq)
	if mw.Code != http.StatusNotFound {
		t.Fatalf("missing revision status=%d, want 404", mw.Code)
	}

	// 7. Subscription listener MUST reject all history endpoints with 404
	for _, p := range []string{"/api/v1/local-sub/history", "/api/v1/local-sub/history/1", "/api/v1/local-sub/history/2"} {
		sw := httptest.NewRecorder()
		rig.sub.ServeHTTP(sw, httptest.NewRequest(http.MethodGet, "http://sub.local:8081"+p, nil))
		if sw.Code != http.StatusNotFound {
			t.Fatalf("subscription port %s status=%d, want 404", p, sw.Code)
		}
	}

	// 8. Logs contain zero tokens, passwords, YAML secrets, or custom names
	logs := rig.logBuf.String()
	for _, secret := range []string{tok, "nas-secret-password-999", "SECRET_HIST_YAML_1", "SECRET_HIST_YAML_2", "家庭主力配置", "公司测试配置"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("logs leaked %q:\n%s", secret, logs)
		}
	}
}

func TestSafeNextPathPreventsOpenRedirect(t *testing.T) {
	cases := map[string]string{
		"":                              "/",
		"https://evil.example":          "/",
		"//evil.example/path":           "/",
		"/\t/evil.example":              "/",
		"/\n/evil.example":              "/",
		"/\r/evil.example":              "/",
		"/\x00/evil.example":            "/",
		"/\\evil.example":               "/",
		"/login":                        "/",
		"/login?next=/":                 "/",
		"/client-config-editor":         "/client-config-editor",
		"/client-config-editor?loadRev=1": "/client-config-editor?loadRev=1",
	}
	for in, want := range cases {
		if got := auth.SafeNextPath(in); got != want {
			t.Errorf("SafeNextPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecurityHardeningAuthCSRFProxyRevocationAndLogs(t *testing.T) {
	runner := &fakeRunner{
		version: "Mihomo Meta v1.19.35 linux amd64",
		result:  mihomo.Result{Valid: true, ExitCode: 0, Diagnostics: []mihomo.Diagnostic{}},
	}
	rig := newTestRig(t, runner, "", "https://sub.example.test:8443")
	rig.cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("172.30.240.1/32")}
	rig.cfg.LoginRatePerMin = 3
	// Rebuild handlers with updated TrustedProxies and LoginRatePerMin.
	rig.admin = New(rig.cfg, runner, rig.store, rig.logger)
	rig.sub = NewSubscription(rig.cfg, rig.store, rig.logger)

	// 1. Login page emits per-request CSP nonce matching the script tag.
	loginPageReq := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/login", nil)
	w1 := httptest.NewRecorder()
	rig.admin.ServeHTTP(w1, loginPageReq)
	csp1 := w1.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp1, "script-src 'nonce-") || strings.Contains(csp1, "cdn.jsdelivr.net") {
		t.Fatalf("unexpected /login CSP: %q", csp1)
	}
	w2 := httptest.NewRecorder()
	rig.admin.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "http://nas.local:8080/login", nil))
	if w1.Header().Get("Content-Security-Policy") == w2.Header().Get("Content-Security-Policy") {
		t.Fatal("expected distinct per-request CSP nonces on /login")
	}

	// 2. Untrusted peer spoofing X-Forwarded-Proto: https MUST NOT get Secure=true cookie
	//    and MUST NOT bypass rate limiting via spoofed X-Forwarded-For.
	spoofBody := `{"password":"nas-secret-password-999"}`
	spoofReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-auth/login", strings.NewReader(spoofBody))
	spoofReq.RemoteAddr = "192.168.1.99:40001"
	spoofReq.Header.Set("Content-Type", "application/json")
	spoofReq.Header.Set("Origin", "http://nas.local:8080")
	spoofReq.Header.Set("X-Forwarded-Proto", "https")
	spoofReq.Header.Set("X-Forwarded-For", "198.51.100.1")
	w := httptest.NewRecorder()
	rig.admin.ServeHTTP(w, spoofReq)
	if w.Code != http.StatusOK {
		t.Fatalf("direct HTTP login failed: status=%d body=%s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName && c.Secure {
			t.Fatal("untrusted peer spoofed X-Forwarded-Proto and obtained Secure=true cookie")
		}
	}

	// 3. Trusted reverse proxy with X-Forwarded-Proto: https, http sets Secure=true cookie
	//    and rejects HTTP Origin downgrade on verified HTTPS requests.
	downgradeReq := httptest.NewRequest(http.MethodPost, "http://nas.example.test/api/v1/local-auth/login", strings.NewReader(spoofBody))
	downgradeReq.RemoteAddr = "172.30.240.1:50001"
	downgradeReq.Header.Set("Content-Type", "application/json")
	downgradeReq.Header.Set("Origin", "http://nas.example.test")
	downgradeReq.Header.Set("X-Forwarded-Proto", "https, http")
	downgradeReq.Header.Set("X-Forwarded-For", "203.0.113.10")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, downgradeReq)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for HTTP Origin on verified HTTPS proxy request, got %d", w.Code)
	}

	proxyLoginReq := httptest.NewRequest(http.MethodPost, "http://nas.example.test/api/v1/local-auth/login", strings.NewReader(spoofBody))
	proxyLoginReq.RemoteAddr = "172.30.240.1:50002"
	proxyLoginReq.Header.Set("Content-Type", "application/json")
	proxyLoginReq.Header.Set("Origin", "https://nas.example.test")
	proxyLoginReq.Header.Set("Sec-Fetch-Site", "same-origin")
	proxyLoginReq.Header.Set("X-Forwarded-Proto", "https, http")
	proxyLoginReq.Header.Set("X-Forwarded-For", "203.0.113.10")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, proxyLoginReq)
	if w.Code != http.StatusOK {
		t.Fatalf("trusted HTTPS proxy login failed: status=%d body=%s", w.Code, w.Body.String())
	}
	var httpsCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName {
			httpsCookie = c
		}
	}
	if httpsCookie == nil || !httpsCookie.Secure || !httpsCookie.HttpOnly || httpsCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("trusted HTTPS proxy cookie attributes invalid: %+v", httpsCookie)
	}

	// 4. Authenticated SPA response carries strict script-src 'self' CSP without unsafe-inline.
	spaReq := httptest.NewRequest(http.MethodGet, "http://nas.example.test/", nil)
	spaReq.AddCookie(httpsCookie)
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, spaReq)
	if w.Code != http.StatusOK {
		t.Fatalf("authenticated SPA status=%d, want 200", w.Code)
	}
	spaCSP := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(spaCSP, "script-src 'self'") || strings.Contains(spaCSP, "script-src 'self' 'unsafe-inline'") {
		t.Fatalf("unexpected SPA CSP: %q", spaCSP)
	}

	// 5. Missing Origin/Referer AND bad Sec-Fetch-Site MUST be rejected (403); non-JSON Content-Type rejected (415).
	noOriginReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-sub/rotate", nil)
	noOriginReq.AddCookie(httpsCookie)
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, noOriginReq)
	if w.Code != http.StatusForbidden {
		t.Fatalf("POST without Origin/Referer status=%d, want 403", w.Code)
	}

	sameSiteReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-sub/rotate", nil)
	sameSiteReq.AddCookie(httpsCookie)
	sameSiteReq.Header.Set("Origin", "http://nas.local:8080")
	sameSiteReq.Header.Set("Sec-Fetch-Site", "same-site")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, sameSiteReq)
	if w.Code != http.StatusForbidden {
		t.Fatalf("Sec-Fetch-Site: same-site status=%d, want 403", w.Code)
	}

	badCTReq := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/mihomo/validate", strings.NewReader(`{"config":"mode: rule\n"}`))
	badCTReq.AddCookie(httpsCookie)
	badCTReq.Header.Set("Origin", "http://nas.local:8080")
	badCTReq.Header.Set("Content-Type", "text/plain")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, badCTReq)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-JSON Content-Type on validate status=%d, want 415", w.Code)
	}

	// 6. Unauthenticated logout MUST NOT revoke active admin session; authenticated logout MUST revoke it server-side.
	unauthOut := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-auth/logout", nil)
	unauthOut.Header.Set("Origin", "http://nas.local:8080")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, unauthOut)
	if w.Code != http.StatusOK {
		t.Fatalf("unauth logout status=%d", w.Code)
	}
	stillValid := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub", nil)
	stillValid.AddCookie(httpsCookie)
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, stillValid)
	if w.Code != http.StatusOK {
		t.Fatalf("unauthenticated logout unexpectedly revoked active session: status=%d", w.Code)
	}

	authOut := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-auth/logout", nil)
	authOut.AddCookie(httpsCookie)
	authOut.Header.Set("Origin", "http://nas.local:8080")
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, authOut)
	if w.Code != http.StatusOK {
		t.Fatalf("auth logout status=%d", w.Code)
	}
	// Replaying the old cookie after logout MUST be rejected with 401.
	replayReq := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub", nil)
	replayReq.AddCookie(httpsCookie)
	w = httptest.NewRecorder()
	rig.admin.ServeHTTP(w, replayReq)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("replayed cookie after logout status=%d, want 401", w.Code)
	}

	// Simulate server restart with the exact same fixed SessionSecret:
	// the revoked cookie MUST NOT resurrect, and a fresh login MUST work cleanly.
	restartedAdmin := New(rig.cfg, runner, rig.store, rig.logger)
	replayAfterRestart := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub", nil)
	replayAfterRestart.AddCookie(httpsCookie)
	w = httptest.NewRecorder()
	restartedAdmin.ServeHTTP(w, replayAfterRestart)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked cookie resurrected after restart with same fixed SessionSecret: status=%d, want 401", w.Code)
	}
	freshAfterRestart := loginCookie(t, restartedAdmin, "", "nas-secret-password-999")
	freshCheck := httptest.NewRequest(http.MethodGet, "http://nas.local:8080/api/v1/local-sub", nil)
	freshCheck.AddCookie(freshAfterRestart)
	w = httptest.NewRecorder()
	restartedAdmin.ServeHTTP(w, freshCheck)
	if w.Code != http.StatusOK {
		t.Fatalf("fresh login after restart failed: status=%d", w.Code)
	}

	// 7. Per-IP login rate limit enforces 429 even when untrusted peer varies X-Forwarded-For.
	for i := 0; i < 4; i++ {
		lr := httptest.NewRequest(http.MethodPost, "http://nas.local:8080/api/v1/local-auth/login", strings.NewReader(`{"password":"bad"}`))
		lr.RemoteAddr = "192.168.1.200:5555"
		lr.Header.Set("Content-Type", "application/json")
		lr.Header.Set("Origin", "http://nas.local:8080")
		lr.Header.Set("X-Forwarded-For", "198.51.100."+string(rune('1'+i)))
		w = httptest.NewRecorder()
		rig.admin.ServeHTTP(w, lr)
		if i == 3 && w.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429 on 4th login attempt from untrusted peer spoofing XFF, got %d", w.Code)
		}
	}

	// 8. Subscription listener MUST redact malformed paths (//sub/<tok>, /Sub/<tok>) and emit sandbox CSP.
	fakeTok := "SENSITIVE_MALFORMED_PATH_TOKEN_ABC123"
	for _, badPath := range []string{"//sub/" + fakeTok, "/Sub/" + fakeTok, "/other/" + fakeTok} {
		sr := httptest.NewRequest(http.MethodGet, "http://sub.local:8081"+badPath, nil)
		sw := httptest.NewRecorder()
		rig.sub.ServeHTTP(sw, sr)
		if sw.Code != http.StatusNotFound {
			t.Fatalf("malformed sub path %q status=%d, want 404", badPath, sw.Code)
		}
		if sw.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
			t.Fatalf("unexpected subscription CSP: %q", sw.Header().Get("Content-Security-Policy"))
		}
	}
	if strings.Contains(rig.logBuf.String(), fakeTok) {
		t.Fatalf("subscription listener logs leaked token from malformed path:\n%s", rig.logBuf.String())
	}
}
