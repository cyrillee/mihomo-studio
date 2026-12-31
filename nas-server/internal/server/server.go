package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mihomo-studio-nas/internal/auth"
	"mihomo-studio-nas/internal/config"
	"mihomo-studio-nas/internal/geosite"
	"mihomo-studio-nas/internal/mihomo"
	"mihomo-studio-nas/internal/ratelimit"
	"mihomo-studio-nas/internal/substore"
)

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// Server holds shared dependencies for both the Admin HTTP listener and the
// isolated Subscription-Only HTTP listener.
type Server struct {
	cfg                *config.Config
	logger             *slog.Logger
	auth               *auth.Manager
	runner             mihomo.Runner
	store              *substore.Store
	loginLimiter       *ratelimit.Limiter
	globalLoginLimiter *ratelimit.Limiter
	validateLimiter    *ratelimit.Limiter
	subLimiter         *ratelimit.Limiter
	staticDir          string
}

func newServer(cfg *config.Config, runner mihomo.Runner, store *substore.Store, logger *slog.Logger) *Server {
	globalLoginLimit := cfg.LoginRatePerMin * 3
	if globalLoginLimit < 30 {
		globalLoginLimit = 30
	}
	return &Server{
		cfg:    cfg,
		logger: logger,
		auth: auth.NewManager(
			cfg.AuthUsername,
			cfg.AuthPassword,
			cfg.SessionSecret,
			cfg.SessionTTL,
			cfg.CookieSecure,
		),
		runner:             runner,
		store:              store,
		loginLimiter:       ratelimit.New(cfg.LoginRatePerMin, time.Minute),
		globalLoginLimiter: ratelimit.New(globalLoginLimit, time.Minute),
		validateLimiter:    ratelimit.New(cfg.ValidateRatePerMin, time.Minute),
		subLimiter:         ratelimit.New(cfg.SubRatePerMin, time.Minute),
		staticDir:          cfg.StaticDir,
	}
}

// New builds the Admin HTTP handler (UI, local auth gate, validation, and
// authenticated subscription publishing/management). It never serves public
// subscription downloads.
func New(cfg *config.Config, runner mihomo.Runner, store *substore.Store, logger *slog.Logger) http.Handler {
	s := newServer(cfg, runner, store, logger)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/login", s.handleLoginPage)
	mux.HandleFunc("/api/v1/local-auth/status", s.handleAuthStatus)
	mux.HandleFunc("/api/v1/local-auth/login", s.handleAuthLogin)
	mux.HandleFunc("/api/v1/local-auth/logout", s.handleAuthLogout)
	mux.HandleFunc("/api/v1/mihomo/validate", s.requireAPIAuth(s.handleMihomoValidate))
	mux.HandleFunc("/api/v1/mihomo/version", s.requireAPIAuth(s.handleMihomoVersion))
	mux.HandleFunc("/api/v1/geosite", s.requireAPIAuth(s.handleGeosite))
	mux.HandleFunc("/api/v1/local-sub", s.requireAPIAuth(s.handleLocalSubStatus))
	mux.HandleFunc("/api/v1/local-sub/content", s.requireAPIAuth(s.handleLocalSubContent))
	mux.HandleFunc("/api/v1/local-sub/history", s.requireAPIAuth(s.handleLocalSubHistoryList))
	mux.HandleFunc("/api/v1/local-sub/history/", s.requireAPIAuth(s.handleLocalSubHistoryItem))
	mux.HandleFunc("/api/v1/local-sub/publish", s.requireAPIAuth(s.handleLocalSubPublish))
	mux.HandleFunc("/api/v1/local-sub/rotate", s.requireAPIAuth(s.handleLocalSubRotate))
	mux.HandleFunc("/api/v1/local-sub/revoke", s.requireAPIAuth(s.handleLocalSubRevoke))
	mux.HandleFunc("/api/", s.handleAPINotFound)
	mux.HandleFunc("/", s.handleStaticSPA)

	return s.withMiddleware("admin", mux)
}

// NewSubscription builds the isolated Subscription-Only HTTP handler bound to
// SUB_PORT. It serves ONLY `GET/HEAD /sub/<token>` for Clash/OpenClash/Stash
// clients without admin login, and rejects every admin UI, API, or other path
// (including bare `/sub`) with 404.
func NewSubscription(cfg *config.Config, store *substore.Store, logger *slog.Logger) http.Handler {
	s := newServer(cfg, nil, store, logger)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/sub/") {
			s.handleSubscriptionDownload(w, r)
			return
		}
		s.handleSubscriptionNotFound(w, r)
	})

	return s.withMiddleware("subscription", handler)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(p []byte) (int, error) {
	if sr.status == 0 {
		sr.status = http.StatusOK
	}
	n, err := sr.ResponseWriter.Write(p)
	sr.bytes += n
	return n, err
}

func redactLogPath(listenerName, p string) string {
	if listenerName == "subscription" {
		if strings.HasPrefix(p, "/sub/") {
			return "/sub/<redacted>"
		}
		return "<redacted>"
	}
	if strings.Contains(strings.ToLower(p), "/sub/") {
		return "/sub/<redacted>"
	}
	return p
}

func (s *Server) withMiddleware(listenerName string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := newRequestID()
		w.Header().Set("X-Request-ID", reqID)
		setSecurityHeaders(w, listenerName)

		sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("panic recovered",
					slog.String("listener", listenerName),
					slog.String("request_id", reqID),
				)
				if listenerName == "subscription" {
					http.Error(sr, "internal server error", http.StatusInternalServerError)
				} else {
					writeError(sr, reqID, http.StatusInternalServerError, "internal_error", "internal server error")
				}
			}
			// Never log query strings, subscription tokens, request bodies, cookies, or credentials.
			s.logger.Info("http_request",
				slog.String("listener", listenerName),
				slog.String("request_id", reqID),
				slog.String("method", r.Method),
				slog.String("path", redactLogPath(listenerName, r.URL.Path)),
				slog.Int("status", sr.status),
				slog.Int("bytes", sr.bytes),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
				slog.String("ip", s.clientIP(r)),
			)
		}()

		next.ServeHTTP(sr, r)
	})
}

func setSecurityHeaders(w http.ResponseWriter, listenerName string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	if listenerName == "subscription" {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	} else {
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data:; connect-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.auth.RenderLoginPage(w, r)
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, w.Header().Get("X-Request-ID"), http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated":    s.auth.IsAuthenticated(r),
		"usernameRequired": s.auth.UsernameRequired(),
		"localMode":        true,
	})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Next     string `json:"next"`
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodPost {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	isHTTPS := s.isHTTPSRequest(r)
	if !auth.IsSameOrigin(r, isHTTPS) {
		writeError(w, reqID, http.StatusForbidden, "forbidden", "cross-origin request rejected")
		return
	}
	if allowed, retryAfter := s.loginLimiter.Allow(s.clientIP(r)); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
		writeError(w, reqID, http.StatusTooManyRequests, "rate_limited", "too many login attempts")
		return
	}
	if allowed, retryAfter := s.globalLoginLimiter.Allow("global"); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
		writeError(w, reqID, http.StatusTooManyRequests, "rate_limited", "too many login attempts")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req loginRequest
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "application/json") {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, reqID, http.StatusBadRequest, "bad_request", "invalid login payload")
			return
		}
	} else {
		if err := r.ParseForm(); err != nil {
			writeError(w, reqID, http.StatusBadRequest, "bad_request", "invalid login form")
			return
		}
		req.Username = r.FormValue("username")
		req.Password = r.FormValue("password")
		req.Next = r.FormValue("next")
	}

	if !s.auth.VerifyCredentials(req.Username, req.Password) {
		writeError(w, reqID, http.StatusUnauthorized, "unauthorized", "invalid credentials")
		return
	}

	cookie, err := s.auth.IssueCookie(isHTTPS)
	if err != nil {
		writeError(w, reqID, http.StatusInternalServerError, "internal_error", "failed to create session")
		return
	}
	http.SetCookie(w, cookie)
	w.Header().Set("Cache-Control", "no-store")
	nextPath := auth.SafeNextPath(req.Next)

	if strings.HasPrefix(ct, "application/json") || strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": true,
			"next":          nextPath,
		})
		return
	}
	http.Redirect(w, r, nextPath, http.StatusFound)
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodPost {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	isHTTPS := s.isHTTPSRequest(r)
	if !auth.IsSameOrigin(r, isHTTPS) {
		writeError(w, reqID, http.StatusForbidden, "forbidden", "cross-origin request rejected")
		return
	}
	// Only revoke server-side sessions when the caller presents a valid session
	// so unauthenticated requests cannot force-logout an active administrator.
	if s.auth.IsAuthenticated(r) {
		s.auth.RevokeAllSessions()
	}
	http.SetCookie(w, s.auth.ClearCookie(isHTTPS))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) requireAPIAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reqID := w.Header().Get("X-Request-ID")
		if !s.auth.IsAuthenticated(r) {
			w.Header().Set("Cache-Control", "no-store")
			writeError(w, reqID, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !auth.IsSameOrigin(r, s.isHTTPSRequest(r)) {
			writeError(w, reqID, http.StatusForbidden, "forbidden", "cross-origin request rejected")
			return
		}
		next(w, r)
	}
}

type validateRequest struct {
	Config *string `json:"config"`
	Name   string  `json:"name,omitempty"`
}

func (s *Server) decodeConfigBody(w http.ResponseWriter, r *http.Request, reqID string) ([]byte, bool) {
	cfg, _, ok := s.decodePublishBody(w, r, reqID)
	return cfg, ok
}

func (s *Server) decodePublishBody(w http.ResponseWriter, r *http.Request, reqID string) ([]byte, string, bool) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if !strings.HasPrefix(ct, "application/json") {
		writeError(w, reqID, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return nil, "", false
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.ValidateMaxBytes)
	var req validateRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, reqID, http.StatusRequestEntityTooLarge, "bad_request", "config payload exceeds size limit")
			return nil, "", false
		}
		writeError(w, reqID, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return nil, "", false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeError(w, reqID, http.StatusBadRequest, "bad_request", "unexpected trailing JSON data")
		return nil, "", false
	}
	if req.Config == nil || strings.TrimSpace(*req.Config) == "" {
		writeError(w, reqID, http.StatusBadRequest, "bad_request", "config must not be empty")
		return nil, "", false
	}
	return []byte(*req.Config), req.Name, true
}

func (s *Server) handleMihomoValidate(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodPost {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if allowed, retryAfter := s.validateLimiter.Allow(s.clientIP(r)); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
		writeError(w, reqID, http.StatusTooManyRequests, "rate_limited", "validation rate limit exceeded, please retry shortly")
		return
	}

	cfgBytes, ok := s.decodeConfigBody(w, r, reqID)
	if !ok {
		return
	}

	result, err := s.runner.Validate(r.Context(), cfgBytes)
	if err != nil {
		if errors.Is(err, mihomo.ErrBinaryMissing) {
			writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "mihomo binary is not available on this deployment")
			return
		}
		if errors.Is(err, mihomo.ErrBusy) {
			writeError(w, reqID, http.StatusTooManyRequests, "rate_limited", "validator is busy, please try again")
			return
		}
		// Never log config content; log only sanitized operational error.
		s.logger.Warn("mihomo_validate_error",
			slog.String("request_id", reqID),
			slog.String("reason", mihomo.SanitizeOutput(err.Error(), "")),
		)
		writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "could not complete mihomo -t validation")
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleMihomoVersion(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodGet {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	version, err := s.runner.Version(r.Context())
	if err != nil {
		if errors.Is(err, mihomo.ErrBinaryMissing) {
			writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "mihomo binary is not available on this deployment")
			return
		}
		writeError(w, reqID, http.StatusInternalServerError, "internal_error", "failed to inspect mihomo version")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"version":   version,
		"checkedAt": time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleGeosite(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodGet {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	names := geosite.List()
	writeJSON(w, http.StatusOK, map[string]any{
		"names": names,
		"total": len(names),
	})
}

// ---- Authenticated Admin Subscription Management ---------------------------

func (s *Server) handleLocalSubStatus(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodGet {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if s.store == nil {
		writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "subscription storage is not configured")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.store.Status())
}

func (s *Server) handleLocalSubContent(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodGet {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if s.store == nil {
		writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "subscription storage is not configured")
		return
	}
	content, err := s.store.ReadPublished()
	if err != nil {
		if errors.Is(err, substore.ErrNotPublished) {
			writeError(w, reqID, http.StatusNotFound, "not_published", "no configuration has been published yet")
			return
		}
		s.logger.Error("local_sub_content_read_error",
			slog.String("request_id", reqID),
		)
		writeError(w, reqID, http.StatusInternalServerError, "storage_error", "failed to load published configuration")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, content)
}

func (s *Server) handleLocalSubHistoryList(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodGet {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if s.store == nil {
		writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "subscription storage is not configured")
		return
	}
	st := s.store.Status()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"items":          s.store.ListHistory(),
		"activeRevision": st.Revision,
		"maxEntries":     substore.MaxHistoryEntries,
	})
}

func parseStrictRevision(raw string) (int, bool) {
	if len(raw) == 0 || len(raw) > 9 || raw[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func (s *Server) handleLocalSubHistoryItem(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodGet {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if s.store == nil {
		writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "subscription storage is not configured")
		return
	}

	rawRev := strings.TrimPrefix(r.URL.Path, "/api/v1/local-sub/history/")
	rev, ok := parseStrictRevision(rawRev)
	if !ok {
		writeError(w, reqID, http.StatusBadRequest, "bad_request", "invalid revision identifier")
		return
	}

	content, err := s.store.ReadRevision(rev, s.cfg.ValidateMaxBytes)
	if err != nil {
		if errors.Is(err, substore.ErrRevisionNotFound) {
			writeError(w, reqID, http.StatusNotFound, "not_found", "published revision not found")
			return
		}
		s.logger.Error("local_sub_history_read_error",
			slog.String("request_id", reqID),
			slog.Int("revision", rev),
		)
		writeError(w, reqID, http.StatusInternalServerError, "storage_error", "failed to load published revision")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, content)
}

func (s *Server) handleLocalSubPublish(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodPost {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if s.store == nil {
		writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "subscription storage is not configured")
		return
	}
	if allowed, retryAfter := s.validateLimiter.Allow(s.clientIP(r)); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
		writeError(w, reqID, http.StatusTooManyRequests, "rate_limited", "publish rate limit exceeded, please retry shortly")
		return
	}

	cfgBytes, cfgName, ok := s.decodePublishBody(w, r, reqID)
	if !ok {
		return
	}

	// Revalidate the EXACT submitted YAML server-side with real `mihomo -t`
	// before touching disk. Any failure preserves the previous published YAML.
	result, err := s.runner.Validate(r.Context(), cfgBytes)
	if err != nil {
		if errors.Is(err, mihomo.ErrBinaryMissing) {
			writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "mihomo binary is not available; publish refused and previous config preserved")
			return
		}
		if errors.Is(err, mihomo.ErrBusy) {
			writeError(w, reqID, http.StatusTooManyRequests, "rate_limited", "validator is busy, please try again")
			return
		}
		s.logger.Warn("local_sub_publish_validate_error",
			slog.String("request_id", reqID),
			slog.String("reason", mihomo.SanitizeOutput(err.Error(), "")),
		)
		writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "could not complete mihomo -t validation; previous config preserved")
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	if !result.Valid {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"published":         false,
			"preservedPrevious": s.store.HasPublished(),
			"validation":        result,
			"error": errorDetail{
				Code:      "validation_failed",
				Message:   "mihomo -t validation failed; previously published subscription was preserved",
				RequestID: reqID,
			},
		})
		return
	}

	status, err := s.store.Publish(cfgBytes, cfgName)
	if err != nil {
		s.logger.Error("local_sub_publish_write_error",
			slog.String("request_id", reqID),
			slog.String("reason", mihomo.SanitizeOutput(err.Error(), "")),
		)
		writeError(w, reqID, http.StatusInternalServerError, "storage_error", "failed to persist published YAML; previous config preserved")
		return
	}

	s.logger.Info("local_sub_published",
		slog.String("request_id", reqID),
		slog.Int("revision", status.Revision),
		slog.Int("size_bytes", status.SizeBytes),
	)

	writeJSON(w, http.StatusOK, map[string]any{
		"published":    true,
		"validation":   result,
		"subscription": status,
	})
}

func (s *Server) handleLocalSubRotate(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodPost {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if s.store == nil {
		writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "subscription storage is not configured")
		return
	}
	status, err := s.store.Rotate()
	if err != nil {
		if errors.Is(err, substore.ErrNotPublished) {
			writeError(w, reqID, http.StatusConflict, "not_published", "no configuration has been published yet")
			return
		}
		s.logger.Error("local_sub_rotate_error",
			slog.String("request_id", reqID),
			slog.String("reason", mihomo.SanitizeOutput(err.Error(), "")),
		)
		writeError(w, reqID, http.StatusInternalServerError, "storage_error", "failed to rotate subscription token")
		return
	}
	s.logger.Info("local_sub_rotated", slog.String("request_id", reqID))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleLocalSubRevoke(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if r.Method != http.MethodPost {
		writeError(w, reqID, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if s.store == nil {
		writeError(w, reqID, http.StatusServiceUnavailable, "unavailable", "subscription storage is not configured")
		return
	}
	status, err := s.store.Revoke()
	if err != nil {
		s.logger.Error("local_sub_revoke_error",
			slog.String("request_id", reqID),
			slog.String("reason", mihomo.SanitizeOutput(err.Error(), "")),
		)
		writeError(w, reqID, http.StatusInternalServerError, "storage_error", "failed to revoke subscription token")
		return
	}
	s.logger.Info("local_sub_revoked", slog.String("request_id", reqID))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, status)
}

// ---- Isolated Subscription-Only Listener Handlers --------------------------

func (s *Server) handleSubscriptionNotFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte("not found\n"))
	}
}

func (s *Server) handleSubscriptionDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if allowed, retryAfter := s.subLimiter.Allow(s.clientIP(r)); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}

	token := strings.TrimPrefix(r.URL.Path, "/sub/")
	if token == "" || strings.Contains(token, "/") || s.store == nil {
		s.handleSubscriptionNotFound(w, r)
		return
	}

	data, sumHex, err := s.store.ReadForToken(token)
	if err != nil {
		if errors.Is(err, substore.ErrUnauthorizedToken) {
			s.handleSubscriptionNotFound(w, r)
			return
		}
		s.logger.Error("local_sub_read_error",
			slog.String("request_id", w.Header().Get("X-Request-ID")),
		)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="config.yaml"`)
	w.Header().Set("Cache-Control", "no-store")
	if sumHex != "" {
		w.Header().Set("ETag", `"`+sumHex+`"`)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	reqID := w.Header().Get("X-Request-ID")
	if !s.auth.IsAuthenticated(r) {
		writeError(w, reqID, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	writeError(w, reqID, http.StatusNotFound, "not_found", "endpoint not available in NAS local mode")
}

func (s *Server) handleStaticSPA(w http.ResponseWriter, r *http.Request) {
	if !s.auth.IsAuthenticated(r) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !strings.HasPrefix(r.URL.Path, "/assets/") {
			next := auth.SafeNextPath(r.URL.Path)
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/login?next="+url.QueryEscape(next), http.StatusFound)
			return
		}
		writeError(w, w.Header().Get("X-Request-ID"), http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	cleanRel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if cleanRel == "" {
		s.serveIndexHTML(w, r)
		return
	}

	candidate := filepath.Join(s.staticDir, filepath.FromSlash(cleanRel))
	// Ensure resolved path stays strictly inside staticDir.
	absBase, errBase := filepath.Abs(s.staticDir)
	absCand, errCand := filepath.Abs(candidate)
	if errBase != nil || errCand != nil || (!strings.HasPrefix(absCand, absBase+string(filepath.Separator)) && absCand != absBase) {
		http.NotFound(w, r)
		return
	}

	info, err := os.Stat(absCand)
	if err == nil && !info.IsDir() {
		if strings.HasPrefix(cleanRel, "assets/") {
			w.Header().Set("Cache-Control", "public, immutable, max-age=31536000")
		} else if cleanRel == "index.html" {
			w.Header().Set("Cache-Control", "no-store")
		}
		http.ServeFile(w, r, absCand)
		return
	}

	// SPA fallback for client routes (/client-config-editor, /server-config-editor, etc.).
	// Unknown files under /assets/ must return 404 rather than index.html.
	if strings.HasPrefix(cleanRel, "assets/") {
		http.NotFound(w, r)
		return
	}
	s.serveIndexHTML(w, r)
}

func (s *Server) serveIndexHTML(w http.ResponseWriter, r *http.Request) {
	indexPath := filepath.Join(s.staticDir, "index.html")
	if _, err := os.Stat(indexPath); err != nil {
		http.Error(w, "frontend assets not found", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, indexPath)
}

func remotePeerAddr(r *http.Request) (netip.Addr, string, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	host = strings.TrimSpace(host)
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, host, false
	}
	return addr, host, true
}

func (s *Server) isTrustedPeer(r *http.Request) bool {
	if len(s.cfg.TrustedProxies) == 0 {
		return false
	}
	addr, _, ok := remotePeerAddr(r)
	if !ok {
		return false
	}
	return isTrusted(addr, s.cfg.TrustedProxies)
}

// isHTTPSRequest returns true when the request arrived over direct TLS or via a
// configured TrustedProxy forwarding X-Forwarded-Proto: https. Untrusted peers
// cannot spoof X-Forwarded-Proto.
func (s *Server) isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !s.isTrustedPeer(r) {
		return false
	}
	xfp := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if xfp == "" {
		return false
	}
	first, _, _ := strings.Cut(xfp, ",")
	return strings.EqualFold(strings.TrimSpace(first), "https")
}

func (s *Server) clientIP(r *http.Request) string {
	remoteAddr, host, ok := remotePeerAddr(r)
	if !ok {
		return host
	}
	if len(s.cfg.TrustedProxies) > 0 && isTrusted(remoteAddr, s.cfg.TrustedProxies) {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				cand := strings.TrimSpace(parts[i])
				addr, err := netip.ParseAddr(cand)
				if err != nil {
					break
				}
				if !isTrusted(addr, s.cfg.TrustedProxies) {
					return addr.String()
				}
			}
		}
	}
	return remoteAddr.String()
}

func isTrusted(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, reqID string, status int, code, message string) {
	writeJSON(w, status, errorBody{
		Error: errorDetail{
			Code:      code,
			Message:   message,
			RequestID: reqID,
		},
	})
}
