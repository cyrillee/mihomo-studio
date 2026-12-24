package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultValidateMaxBytes caps a submitted YAML body at 2 MiB.
	DefaultValidateMaxBytes int64 = 2 << 20
	// HardMaxValidateBytes prevents an operator typo from opening a memory DoS.
	HardMaxValidateBytes int64 = 8 << 20

	// ServerWriteTimeout bounds every HTTP response; validation timeout must stay below it.
	ServerWriteTimeout = 60 * time.Second
)

// Config holds all runtime settings for the single-container NAS server.
// Credentials are strictly loaded from environment variables; no default password exists.
type Config struct {
	Port    string
	SubPort string

	AuthUsername  string
	AuthPassword  string
	SessionSecret []byte
	SessionTTL    time.Duration
	CookieSecure  string // "auto" | "true" | "false"

	StaticDir  string
	DataDir    string
	SubBaseURL string

	MihomoBinaryPath      string
	MihomoGeodataDir      string
	MihomoValidateTimeout time.Duration

	ValidateMaxBytes       int64
	ValidateMaxConcurrency int
	ValidateRatePerMin     int
	LoginRatePerMin        int
	SubRatePerMin          int

	TrustedProxies []netip.Prefix
	LogLevel       slog.Level
}

// Load reads and validates configuration from environment variables.
func Load() (*Config, error) {
	password := os.Getenv("NAS_AUTH_PASSWORD")
	if strings.TrimSpace(password) == "" {
		return nil, fmt.Errorf("NAS_AUTH_PASSWORD is required and must not be empty (refusing to boot without a password)")
	}

	c := &Config{
		Port:             getEnv("PORT", "8080"),
		SubPort:          getEnv("SUB_PORT", "8081"),
		AuthUsername:     strings.TrimSpace(os.Getenv("NAS_AUTH_USERNAME")),
		AuthPassword:     password,
		CookieSecure:     strings.ToLower(getEnv("NAS_COOKIE_SECURE", "auto")),
		StaticDir:        getEnv("NAS_STATIC_DIR", "/srv/www"),
		DataDir:          getEnv("NAS_DATA_DIR", "/data"),
		SubBaseURL:       strings.TrimRight(strings.TrimSpace(os.Getenv("NAS_SUB_BASE_URL")), "/"),
		MihomoBinaryPath: getEnv("MIHOMO_BINARY_PATH", "/usr/local/bin/mihomo"),
		MihomoGeodataDir: getEnv("MIHOMO_GEODATA_DIR", "/usr/local/share/mihomo"),
	}

	if c.Port == c.SubPort {
		return nil, fmt.Errorf("PORT (%s) and SUB_PORT (%s) must be distinct to isolate admin and subscription listeners", c.Port, c.SubPort)
	}

	if c.CookieSecure != "auto" && c.CookieSecure != "true" && c.CookieSecure != "false" {
		return nil, fmt.Errorf("NAS_COOKIE_SECURE must be auto, true, or false, got %q", c.CookieSecure)
	}

	secretRaw := strings.TrimSpace(os.Getenv("NAS_SESSION_SECRET"))
	if secretRaw == "" {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate session secret: %w", err)
		}
		c.SessionSecret = buf
	} else {
		if len(secretRaw) < 16 {
			return nil, fmt.Errorf("NAS_SESSION_SECRET must be at least 16 bytes when set, got %d", len(secretRaw))
		}
		// Derive or decode; accepting raw string bytes keeps docker-compose env simple.
		if decoded, err := hex.DecodeString(secretRaw); err == nil && len(decoded) >= 32 {
			c.SessionSecret = decoded
		} else {
			c.SessionSecret = []byte(secretRaw)
		}
	}

	ttl, err := time.ParseDuration(getEnv("NAS_SESSION_TTL", "24h"))
	if err != nil || ttl <= 0 {
		return nil, fmt.Errorf("NAS_SESSION_TTL must be a positive duration (e.g. 24h)")
	}
	c.SessionTTL = ttl

	validateTimeout, err := time.ParseDuration(getEnv("MIHOMO_VALIDATE_TIMEOUT", "10s"))
	if err != nil || validateTimeout <= 0 {
		return nil, fmt.Errorf("MIHOMO_VALIDATE_TIMEOUT must be a positive duration (e.g. 10s)")
	}
	if validateTimeout >= ServerWriteTimeout-5*time.Second {
		return nil, fmt.Errorf("MIHOMO_VALIDATE_TIMEOUT (%s) must be under %s", validateTimeout, ServerWriteTimeout-5*time.Second)
	}
	c.MihomoValidateTimeout = validateTimeout

	maxBytes, err := strconv.ParseInt(getEnv("NAS_VALIDATE_MAX_BYTES", strconv.FormatInt(DefaultValidateMaxBytes, 10)), 10, 64)
	if err != nil || maxBytes <= 0 || maxBytes > HardMaxValidateBytes {
		return nil, fmt.Errorf("NAS_VALIDATE_MAX_BYTES must be between 1 and %d", HardMaxValidateBytes)
	}
	c.ValidateMaxBytes = maxBytes

	maxConc, err := strconv.Atoi(getEnv("NAS_VALIDATE_MAX_CONCURRENCY", "2"))
	if err != nil || maxConc < 1 || maxConc > 8 {
		return nil, fmt.Errorf("NAS_VALIDATE_MAX_CONCURRENCY must be between 1 and 8")
	}
	c.ValidateMaxConcurrency = maxConc

	validateRate, err := strconv.Atoi(getEnv("NAS_VALIDATE_RATE_LIMIT", "20"))
	if err != nil || validateRate < 1 {
		return nil, fmt.Errorf("NAS_VALIDATE_RATE_LIMIT must be >= 1")
	}
	c.ValidateRatePerMin = validateRate

	loginRate, err := strconv.Atoi(getEnv("NAS_LOGIN_RATE_LIMIT", "10"))
	if err != nil || loginRate < 1 {
		return nil, fmt.Errorf("NAS_LOGIN_RATE_LIMIT must be >= 1")
	}
	c.LoginRatePerMin = loginRate

	subRate, err := strconv.Atoi(getEnv("SUB_RATE_LIMIT", "60"))
	if err != nil || subRate < 1 {
		return nil, fmt.Errorf("SUB_RATE_LIMIT must be >= 1")
	}
	c.SubRatePerMin = subRate

	proxies, err := parseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		return nil, fmt.Errorf("TRUSTED_PROXIES: %w", err)
	}
	c.TrustedProxies = proxies

	level, ok := parseLogLevel(getEnv("LOG_LEVEL", "info"))
	if !ok {
		return nil, fmt.Errorf("LOG_LEVEL must be debug, info, warn, or error")
	}
	c.LogLevel = level

	return c, nil
}

func parseTrustedProxies(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if strings.Contains(p, "/") {
			pfx, err := netip.ParsePrefix(p)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR %q: %w", p, err)
			}
			out = append(out, pfx)
		} else {
			addr, err := netip.ParseAddr(p)
			if err != nil {
				return nil, fmt.Errorf("invalid IP %q: %w", p, err)
			}
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	return out, nil
}

func parseLogLevel(raw string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn", "warning":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
