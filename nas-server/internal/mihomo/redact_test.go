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

func TestSanitizeOutputRedactsExpandedSecretKeys(t *testing.T) {
	raw := `preshared-key: WG_PSK_SECRET_01, auth_str: HY1_AUTH_SECRET_02, obfs_password: HY2_OBFS_SECRET_03, short-id: REALITY_SID_04, PrivateKey=GO_STRUCT_PRIVKEY_05, url=https://airport.example.test/getsub/OPAQUE_TOKEN_9999`
	got := SanitizeOutput(raw, "")
	for _, secret := range []string{
		"WG_PSK_SECRET_01",
		"HY1_AUTH_SECRET_02",
		"HY2_OBFS_SECRET_03",
		"REALITY_SID_04",
		"GO_STRUCT_PRIVKEY_05",
		"OPAQUE_TOKEN_9999",
	} {
		if strings.Contains(got, secret) {
			t.Errorf("sanitized output leaked %q:\n%s", secret, got)
		}
	}
}
