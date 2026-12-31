package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const CookieName = "mihomo_nas_session"

// Manager handles same-origin local password authentication and signed session cookies.
type Manager struct {
	mu           sync.RWMutex
	gen          string
	usernameHash [32]byte
	hasUsername  bool
	passwordHash [32]byte
	secret       []byte
	ttl          time.Duration
	cookieSecure string // "auto" | "true" | "false"
	now          func() time.Time
}

type sessionPayload struct {
	Sub string `json:"sub"`
	Exp int64  `json:"exp"`
	Gen string `json:"gen"`
}

func randomGeneration() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("auth: failed to generate random session generation: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func NewManager(username, password string, secret []byte, ttl time.Duration, cookieSecure string) *Manager {
	m := &Manager{
		gen:          randomGeneration(),
		hasUsername:  username != "",
		passwordHash: sha256.Sum256([]byte(password)),
		secret:       append([]byte(nil), secret...),
		ttl:          ttl,
		cookieSecure: cookieSecure,
		now:          time.Now,
	}
	if m.hasUsername {
		m.usernameHash = sha256.Sum256([]byte(username))
	}
	return m
}

// UsernameRequired reports whether login requires a username in addition to password.
func (m *Manager) UsernameRequired() bool {
	return m.hasUsername
}

// VerifyCredentials checks username (when configured) and password in constant time.
func (m *Manager) VerifyCredentials(username, password string) bool {
	passHash := sha256.Sum256([]byte(password))
	passMatch := subtle.ConstantTimeCompare(passHash[:], m.passwordHash[:]) == 1

	if !m.hasUsername {
		return passMatch
	}
	userHash := sha256.Sum256([]byte(strings.TrimSpace(username)))
	userMatch := subtle.ConstantTimeCompare(userHash[:], m.usernameHash[:]) == 1
	return userMatch && passMatch
}

// RevokeAllSessions rotates the in-memory random session generation so any
// previously issued session cookies are rejected immediately server-side.
// Because every NewManager initializes a fresh 128-bit random generation,
// revoked cookies can never resurrect after a process restart even when
// NAS_SESSION_SECRET is fixed.
func (m *Manager) RevokeAllSessions() {
	next := randomGeneration()
	m.mu.Lock()
	m.gen = next
	m.mu.Unlock()
}

func (m *Manager) currentGen() string {
	m.mu.RLock()
	g := m.gen
	m.mu.RUnlock()
	return g
}

// IssueCookie creates a signed HttpOnly SameSite=Lax session cookie.
// isHTTPS should only be true for direct TLS or a trusted reverse proxy reporting HTTPS.
func (m *Manager) IssueCookie(isHTTPS bool) (*http.Cookie, error) {
	exp := m.now().Add(m.ttl)
	payloadBytes, err := json.Marshal(sessionPayload{
		Sub: "nas-local",
		Exp: exp.Unix(),
		Gen: m.currentGen(),
	})
	if err != nil {
		return nil, err
	}
	encodedPayload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	sig := m.sign(encodedPayload)
	token := encodedPayload + "." + base64.RawURLEncoding.EncodeToString(sig)

	return &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(m.ttl.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   m.shouldSetSecure(isHTTPS),
	}, nil
}

// ClearCookie returns an expired cookie that clears the browser session.
func (m *Manager) ClearCookie(isHTTPS bool) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   m.shouldSetSecure(isHTTPS),
	}
}

// IsAuthenticated validates the request's session cookie, including the active random session generation.
func (m *Manager) IsAuthenticated(r *http.Request) bool {
	cookie, err := r.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		return false
	}
	encodedPayload, encodedSig, ok := strings.Cut(cookie.Value, ".")
	if !ok || encodedPayload == "" || encodedSig == "" {
		return false
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(encodedSig)
	if err != nil {
		return false
	}
	expectedSig := m.sign(encodedPayload)
	if !hmac.Equal(gotSig, expectedSig) {
		return false
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return false
	}
	var payload sessionPayload
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		return false
	}
	if payload.Sub != "nas-local" {
		return false
	}
	curGen := m.currentGen()
	if payload.Gen == "" || len(payload.Gen) != len(curGen) || subtle.ConstantTimeCompare([]byte(payload.Gen), []byte(curGen)) != 1 {
		return false
	}
	return m.now().Unix() < payload.Exp
}

// IsSameOrigin enforces fail-closed CSRF protection on state-changing requests.
// It checks Sec-Fetch-Site (when sent by browsers), requires Origin or Referer
// to match r.Host, and enforces HTTPS scheme when the request is verified HTTPS.
func IsSameOrigin(r *http.Request, isHTTPS bool) bool {
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" {
		if !strings.EqualFold(sfs, "same-origin") {
			return false
		}
	}

	checkURL := func(raw string) bool {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return false
		}
		if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
			return false
		}
		if isHTTPS && !strings.EqualFold(u.Scheme, "https") {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	}

	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		return checkURL(origin)
	}
	if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" {
		return checkURL(referer)
	}
	return false
}

// SafeNextPath prevents open redirects by only allowing clean relative local paths
// free of control characters (including tabs/newlines), backslashes, or host components.
func SafeNextPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return "/"
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	if u.Path == "/login" {
		return "/"
	}
	return raw
}

func (m *Manager) sign(data string) []byte {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func (m *Manager) shouldSetSecure(isHTTPS bool) bool {
	switch m.cookieSecure {
	case "true":
		return true
	case "false":
		return false
	default:
		return isHTTPS
	}
}

var loginPageTmpl = template.Must(template.New("login").Parse(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Mihomo Studio · 本地访问验证</title>
  <style>
    :root {
      color-scheme: light dark;
      --bg: #f4f6f9;
      --card: #ffffff;
      --text: #111827;
      --muted: #6b7280;
      --border: #d1d5db;
      --accent: #2563eb;
      --accent-hover: #1d4ed8;
      --err-bg: #fef2f2;
      --err-text: #dc2626;
      --err-border: #fecaca;
    }
    @media (prefers-color-scheme: dark) {
      :root {
        --bg: #0f172a;
        --card: #1e293b;
        --text: #f8fafc;
        --muted: #94a3b8;
        --border: #334155;
        --accent: #3b82f6;
        --accent-hover: #2563eb;
        --err-bg: rgba(220, 38, 38, 0.14);
        --err-text: #f87171;
        --err-border: rgba(248, 113, 113, 0.35);
      }
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      min-height: 100vh;
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 1.5rem;
      background: var(--bg);
      color: var(--text);
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "PingFang SC", "Microsoft YaHei", sans-serif;
    }
    .card {
      width: 100%;
      max-width: 400px;
      background: var(--card);
      border: 1px solid var(--border);
      border-radius: 14px;
      padding: 2rem;
      box-shadow: 0 12px 32px rgba(0, 0, 0, 0.12);
    }
    h1 {
      margin: 0 0 0.35rem;
      font-size: 1.35rem;
      font-weight: 700;
    }
    .sub {
      margin: 0 0 1.5rem;
      font-size: 0.875rem;
      color: var(--muted);
      line-height: 1.5;
    }
    label {
      display: block;
      font-size: 0.85rem;
      font-weight: 600;
      margin-bottom: 0.4rem;
    }
    input[type="text"], input[type="password"] {
      width: 100%;
      padding: 0.65rem 0.8rem;
      margin-bottom: 1rem;
      border-radius: 8px;
      border: 1px solid var(--border);
      background: transparent;
      color: var(--text);
      font-size: 0.95rem;
      outline: none;
    }
    input:focus {
      border-color: var(--accent);
      box-shadow: 0 0 0 3px rgba(37, 99, 235, 0.2);
    }
    button {
      width: 100%;
      padding: 0.7rem 1rem;
      border: none;
      border-radius: 8px;
      background: var(--accent);
      color: #fff;
      font-size: 0.95rem;
      font-weight: 600;
      cursor: pointer;
    }
    button:hover { background: var(--accent-hover); }
    button:disabled { opacity: 0.6; cursor: not-allowed; }
    .error {
      display: none;
      margin-bottom: 1rem;
      padding: 0.65rem 0.8rem;
      border-radius: 8px;
      border: 1px solid var(--err-border);
      background: var(--err-bg);
      color: var(--err-text);
      font-size: 0.85rem;
    }
    .error.show { display: block; }
    .foot {
      margin-top: 1.25rem;
      font-size: 0.78rem;
      color: var(--muted);
      line-height: 1.5;
    }
  </style>
</head>
<body>
  <main class="card">
    <h1>Mihomo Studio</h1>
    <p class="sub">NAS 本地编辑与内核校验模式 · Local Access Gate</p>
    <div id="err" class="error" role="alert"></div>
    <form id="login-form" method="post" action="/api/v1/local-auth/login">
      <input type="hidden" id="next" name="next" value="{{.Next}}" />
      {{if .UsernameRequired}}
      <label for="username">用户名 / Username</label>
      <input id="username" name="username" type="text" autocomplete="username" required autofocus />
      {{end}}
      <label for="password">访问密码 / Password</label>
      <input id="password" name="password" type="password" autocomplete="current-password" required {{if not .UsernameRequired}}autofocus{{end}} />
      <button id="submit-btn" type="submit">登录 / Sign In</button>
    </form>
    <p class="foot">凭据通过容器环境变量配置，配置草稿仅保存在当前浏览器本地。本容器仅提供配置编辑与 <code>mihomo -t</code> 语法校验，不运行代理服务。</p>
  </main>
  <script nonce="{{.CSPNonce}}">
    (function () {
      var form = document.getElementById('login-form');
      var err = document.getElementById('err');
      var btn = document.getElementById('submit-btn');
      form.addEventListener('submit', function (e) {
        e.preventDefault();
        err.className = 'error';
        err.textContent = '';
        btn.disabled = true;
        var payload = {
          password: document.getElementById('password').value,
          next: document.getElementById('next').value
        };
        var userEl = document.getElementById('username');
        if (userEl) payload.username = userEl.value;
        fetch('/api/v1/local-auth/login', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'Accept': 'application/json' },
          body: JSON.stringify(payload),
          credentials: 'same-origin'
        }).then(function (res) {
          return res.json().then(function (data) { return { ok: res.ok, status: res.status, data: data }; });
        }).then(function (r) {
          if (r.ok) {
            window.location.replace((r.data && r.data.next) || '/');
            return;
          }
          var msg = (r.data && r.data.error && r.data.error.message) || '登录失败 / Sign-in failed';
          if (r.status === 429) msg = '尝试过于频繁，请稍后再试 / Too many attempts';
          else if (r.status === 401) msg = '凭据不正确 / Invalid credentials';
          err.textContent = msg;
          err.className = 'error show';
          document.getElementById('password').value = '';
          btn.disabled = false;
        }).catch(function () {
          err.textContent = '无法连接本地服务 / Network error';
          err.className = 'error show';
          btn.disabled = false;
        });
      });
    })();
  </script>
</body>
</html>
`))

func generateCSPNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return base64.RawStdEncoding.EncodeToString(b[:])
}

// RenderLoginPage writes the self-contained login HTML page with a per-request CSP nonce.
func (m *Manager) RenderLoginPage(w http.ResponseWriter, r *http.Request) {
	if m.IsAuthenticated(r) {
		http.Redirect(w, r, SafeNextPath(r.URL.Query().Get("next")), http.StatusFound)
		return
	}
	nonce := generateCSPNonce()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if nonce != "" {
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'nonce-"+nonce+"'; style-src 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
	}
	_ = loginPageTmpl.Execute(w, struct {
		UsernameRequired bool
		Next             string
		CSPNonce         string
	}{
		UsernameRequired: m.hasUsername,
		Next:             SafeNextPath(r.URL.Query().Get("next")),
		CSPNonce:         nonce,
	})
}
