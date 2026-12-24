package mihomo

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	// scheme://user:pass@host -> scheme://***@host
	urlUserInfoRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s:@"'` + "`" + `]+:[^/\s@"'` + "`" + `]+)(@)`)

	// Sensitive URL query parameters (subscription tokens, API keys, passwords, etc.)
	urlQuerySecretRe = regexp.MustCompile(`(?i)([?&](?:token|key|secret|auth|password|pass|passwd|pwd|uuid|apikey|api_key|access_token|sig|signature|sub|link)=)([^&\s"'` + "`" + `<>]+)`)

	// Opaque token path segments in common subscription URLs
	urlTokenPathRe = regexp.MustCompile(`(?i)(/(?:sub|share|link|subscribe)/)([^/?#\s"'` + "`" + `<>]{6,})`)

	// YAML or log key-value pairs carrying secrets (including escaped quotes inside logrus msg="...")
	kvSecretRe = regexp.MustCompile(`(?i)\b(password|secret|token|uuid|psk|private-key|auth-str|authorization|age-secret-key)\b(\s*[:=]\s*)(?:\\"(?:[^"\\]|\\[^"])*\\"|"[^"\r\n]*"|'[^'\r\n]*'|[^\s,;\}\]"']+)`)

	// Bearer / Basic credentials
	authHeaderRe = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{6,}`)
)

// SanitizeOutput removes temp directory paths and redacts subscription tokens,
// URL credentials, and secret values from mihomo subprocess output before it
// reaches API responses or logs.
func SanitizeOutput(raw string, tempDir string) string {
	s := raw
	if tempDir != "" {
		cleanDir := filepath.Clean(tempDir)
		cfgPath := filepath.Join(cleanDir, "config.yaml")
		s = strings.ReplaceAll(s, cfgPath, "config.yaml")
		s = strings.ReplaceAll(s, cleanDir+string(filepath.Separator), "")
		s = strings.ReplaceAll(s, cleanDir, "<workdir>")
	}
	s = urlUserInfoRe.ReplaceAllString(s, `${1}***${3}`)
	s = urlQuerySecretRe.ReplaceAllString(s, `${1}REDACTED`)
	s = urlTokenPathRe.ReplaceAllString(s, `${1}REDACTED`)
	s = authHeaderRe.ReplaceAllString(s, `${1} REDACTED`)
	s = kvSecretRe.ReplaceAllString(s, `${1}${2}REDACTED`)
	return s
}
