package mihomo

import (
	"strings"
	"testing"
)

func TestSanitizeOutputRedactsSecretsAndTempPaths(t *testing.T) {
	tempDir := "/tmp/mihomo-validate-987654"
	raw := `time="2026-12-24T00:00:00Z" level=error msg="Parse config error: /tmp/mihomo-validate-987654/config.yaml: provider url https://user:superpass@sub.example.test/sub/abc123SECRET999?token=MY_SUB_TOKEN&key=API_KEY_42 failed, password: \"NodePass123\", uuid: 12345678-1234-1234-1234-123456789abc, Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig"`

	got := SanitizeOutput(raw, tempDir)

	forbidden := []string{
		tempDir,
		"superpass",
		"abc123SECRET999",
		"MY_SUB_TOKEN",
		"API_KEY_42",
		"NodePass123",
		"12345678-1234-1234-1234-123456789abc",
		"eyJhbGciOiJIUzI1NiJ9",
	}
	for _, secret := range forbidden {
		if strings.Contains(got, secret) {
			t.Errorf("sanitized output leaked %q:\n%s", secret, got)
		}
	}
	if !strings.Contains(got, "config.yaml") {
		t.Errorf("expected config.yaml placeholder in sanitized output: %s", got)
	}
	if !strings.Contains(got, "REDACTED") {
		t.Errorf("expected REDACTED marker in sanitized output: %s", got)
	}
}
