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
)

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// Server serves both the built Mihomo Studio SPA and the same-origin NAS API.
type Server struct {
	cfg             *config.Config
	logger          *slog.Logger
	auth            *auth.Manager
	runner          mihomo.Runner
	loginLimiter    *ratelimit.Limiter
	validateLimiter *ratelimit.Limiter
	staticDir       string
}

func New(cfg *config.Config, runner mihomo.Runner, logger *slog.Logger) http.Handler {
	s := &Server{
		cfg:    cfg,
		logger: logger,
		auth: auth.NewManager(
			cfg.AuthUsername,
			cfg.AuthPassword,
			cfg.SessionSecret,
			cfg.SessionTTL,
			cfg.CookieSecure,
		),
		runner:          runner,
		loginLimiter:    ratelimit.New(cfg.LoginRatePerMin, time.Minute),
		validateLimiter: ratelimit.New(cfg.ValidateRatePerMin, time.Minute),
		staticDir:       cfg.StaticDir,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/login", s.handleLoginPage)
	mux.HandleFunc("/api/v1/local-auth/status", s.handleAuthStatus)
	mux.HandleFunc("/api/v1/local-auth/login", s.handleAuthLogin)
	mux.HandleFunc("/api/v1/local-auth/logout", s.handleAuthLogout)
	mux.HandleFunc("/api/v1/mihomo/validate", s.requireAPIAuth(s.handleMihomoValidate))
	mux.HandleFunc("/api/v1/mihomo/version", s.requireAPIAuth(s.handleMihomoVersion))
	mux.HandleFunc("/api/v1/geosite", s.requireAPIAuth(s.handleGeosite))
	mux.HandleFunc("/api/", s.handleAPINotFound)
	mux.HandleFunc("/", s.handleStaticSPA)

	return s.withMiddleware(mux)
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

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := newRequestID()
		w.Header().Set("X-Request-ID", reqID)
		setSecurityHeaders(w)

		sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("panic recovered", slog.String("request_id", reqID))
				writeError(sr, reqID, http.StatusInternalServerError, "internal_error", "internal server error")
			}
			// Never log query strings, request bodies, cookies, or credentials.
			s.logger.Info("http_request",
				slog.String("request_id", reqID),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", sr.status),
				slog.Int("bytes", sr.bytes),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
				slog.String("ip", s.clientIP(r)),
			)
		}()

		next.ServeHTTP(sr, r)
	})
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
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
	if !auth.IsSameOrigin(r) {
		writeError(w, reqID, http.StatusForbidden, "forbidden", "cross-origin request rejected")
		return
	}
	if allowed, retryAfter := s.loginLimiter.Allow(s.clientIP(r)); !allowed {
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

	cookie, err := s.auth.IssueCookie(r)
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
	if !auth.IsSameOrigin(r) {
		writeError(w, reqID, http.StatusForbidden, "forbidden", "cross-origin request rejected")
		return
	}
	http.SetCookie(w, s.auth.ClearCookie(r))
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
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !auth.IsSameOrigin(r) {
			writeError(w, reqID, http.StatusForbidden, "forbidden", "cross-origin request rejected")
			return
		}
		next(w, r)
	}
}

type validateRequest struct {
	Config *string `json:"config"`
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

	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.ValidateMaxBytes)
	var req validateRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, reqID, http.StatusRequestEntityTooLarge, "bad_request", "config payload exceeds size limit")
			return
		}
		writeError(w, reqID, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeError(w, reqID, http.StatusBadRequest, "bad_request", "unexpected trailing JSON data")
		return
	}
	if req.Config == nil || strings.TrimSpace(*req.Config) == "" {
		writeError(w, reqID, http.StatusBadRequest, "bad_request", "config must not be empty")
		return
	}

	result, err := s.runner.Validate(r.Context(), []byte(*req.Config))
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

func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remoteAddr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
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
