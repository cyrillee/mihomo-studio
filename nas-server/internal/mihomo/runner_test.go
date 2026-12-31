package mihomo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidateHardeningAndCleanup(t *testing.T) {
	dir := t.TempDir()
	geodataDir := filepath.Join(dir, "geodata")
	if err := os.MkdirAll(geodataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"country.mmdb", "geoip.dat", "geosite.dat", "ASN.mmdb"} {
		if err := os.WriteFile(filepath.Join(geodataDir, name), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Put a fake server password in the parent process environment and prove the child never sees it.
	t.Setenv("NAS_AUTH_PASSWORD", "SUPER_SECRET_PARENT_PW")

	argvFile := filepath.Join(dir, "argv")
	envFile := filepath.Join(dir, "env")
	geoCheckFile := filepath.Join(dir, "geocheck")
	workDirFile := filepath.Join(dir, "workdir")
	stub := filepath.Join(dir, "mihomo")
	script := `#!/bin/sh
printf '%s\n' "$@" > "` + argvFile + `"
env > "` + envFile + `"
pwd > "` + workDirFile + `"
ls -1 "$3" > "` + geoCheckFile + `"
printf 'configuration file %s test is successful\n' "$5"
`
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	r := NewExecRunner(stub, geodataDir, 10*time.Second, 2)
	res, err := r.Validate(context.Background(), []byte("mode: rule\n"))
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if !res.Valid || res.ExitCode != 0 {
		t.Fatalf("expected valid result, got %+v", res)
	}

	// Verify exact argument array: -t -d <dir> -f <dir>/config.yaml
	argvRaw, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(argvRaw)), "\n")
	if len(args) != 5 || args[0] != "-t" || args[1] != "-d" || args[3] != "-f" || !strings.HasSuffix(args[4], "config.yaml") {
		t.Fatalf("unexpected argv: %q", args)
	}

	// Verify temp directory was cleaned up after Validate returned.
	workDirBytes, err := os.ReadFile(workDirFile)
	if err != nil {
		t.Fatal(err)
	}
	workDir := strings.TrimSpace(string(workDirBytes))
	if _, err := os.Stat(workDir); !os.IsNotExist(err) {
		t.Fatalf("expected temp dir %q to be deleted, stat err=%v", workDir, err)
	}

	// Verify geodata files were staged inside -d <dir>.
	geoRaw, err := os.ReadFile(geoCheckFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"country.mmdb", "geoip.dat", "geosite.dat", "ASN.mmdb", "config.yaml"} {
		if !strings.Contains(string(geoRaw), want) {
			t.Errorf("staged workdir missing %q; contents:\n%s", want, string(geoRaw))
		}
	}

	// Verify parent secret env var was NOT inherited by child process.
	envRaw, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(envRaw), "SUPER_SECRET_PARENT_PW") || strings.Contains(string(envRaw), "NAS_AUTH_PASSWORD") {
		t.Fatalf("child process leaked parent secret env:\n%s", string(envRaw))
	}

	// Verify stdout sanitized temp path.
	if strings.Contains(res.Stdout, workDir) {
		t.Fatalf("stdout leaked temp dir path: %s", res.Stdout)
	}
}

func TestValidateParsesStdoutLogrusDiagnosticsAndRedactsSecrets(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "mihomo")
	// Real mihomo v1.19 writes logrus errors to stdout!
	script := `#!/bin/sh
printf 'time="2026-12-24T00:00:00Z" level=error msg="Parse config error: yaml: line 14: bad provider https://sub.example.test/api?token=LEAK_ME_NOT"\n'
printf 'configuration file %s test failed\n' "$5"
exit 1
`
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	r := NewExecRunner(stub, "", 10*time.Second, 2)
	res, err := r.Validate(context.Background(), []byte("bad: ["))
	if err != nil {
		t.Fatalf("expected validation outcome without operational error, got %v", err)
	}
	if res.Valid || res.ExitCode != 1 {
		t.Fatalf("expected valid=false exitCode=1, got %+v", res)
	}
	if len(res.Diagnostics) != 1 {
		t.Fatalf("expected 1 diagnostic, got %+v", res.Diagnostics)
	}
	d := res.Diagnostics[0]
	if d.Line != 14 || d.Severity != "error" {
		t.Fatalf("unexpected diagnostic metadata: %+v", d)
	}
	if strings.Contains(d.Message, "LEAK_ME_NOT") || strings.Contains(res.Stdout, "LEAK_ME_NOT") {
		t.Fatalf("subscription token leaked into diagnostic/stdout: %+v / %s", d, res.Stdout)
	}
}

func TestValidateConcurrencyLimitAndTimeout(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "mihomo")
	script := `#!/bin/sh
sleep 1
exit 0
`
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	r := NewExecRunner(stub, "", 5*time.Second, 1)
	r.acquireTimeout = 50 * time.Millisecond

	var wg sync.WaitGroup
	wg.Add(1)
	started := make(chan struct{})
	go func() {
		defer wg.Done()
		close(started)
		_, _ = r.Validate(context.Background(), []byte("mode: rule\n"))
	}()
	<-started
	time.Sleep(100 * time.Millisecond)

	_, err := r.Validate(context.Background(), []byte("mode: rule\n"))
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("expected ErrBusy when concurrency limit is saturated, got %v", err)
	}
	wg.Wait()

	// Timeout enforcement
	rShort := NewExecRunner(stub, "", 150*time.Millisecond, 1)
	_, err = rShort.Validate(context.Background(), []byte("mode: rule\n"))
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
}

func TestValidateBoundsOutputDuringCaptureAndMinimalEnv(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, "child.env")
	t.Setenv("NAS_AUTH_PASSWORD", "DO_NOT_INHERIT_PW")
	t.Setenv("NAS_SESSION_SECRET", "DO_NOT_INHERIT_SECRET")
	t.Setenv("NAS_DATA_DIR", "/data-should-not-leak")

	stub := filepath.Join(dir, "mihomo")
	// Emit >256 KiB to both stdout and stderr; limitedBuffer must cap capture without stalling child.
	script := `#!/bin/sh
env > "` + envFile + `"
dd if=/dev/zero bs=1024 count=256 2>/dev/null | tr '\0' 'A'
dd if=/dev/zero bs=1024 count=256 2>/dev/null | tr '\0' 'B' >&2
exit 0
`
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	r := NewExecRunner(stub, "", 5*time.Second, 1)
	res, err := r.Validate(context.Background(), []byte("mode: rule\n"))
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if !strings.HasSuffix(res.Stdout, "… [truncated]") || len(res.Stdout) > maxOutputBytes+64 {
		t.Fatalf("stdout was not bounded during capture: len=%d", len(res.Stdout))
	}
	if !strings.HasSuffix(res.Stderr, "… [truncated]") || len(res.Stderr) > maxOutputBytes+64 {
		t.Fatalf("stderr was not bounded during capture: len=%d", len(res.Stderr))
	}

	envBytes, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(envBytes)), "\n") {
		k, _, _ := strings.Cut(line, "=")
		switch k {
		case "HOME", "TMPDIR", "PATH", "PWD", "SHLVL", "_":
			// allowed (PWD/SHLVL/_ may be added by /bin/sh stub itself)
		default:
			t.Errorf("unexpected env var inherited by child: %q", line)
		}
	}
}

func TestPreflightYAMLAndIncompleteGeodataGuard(t *testing.T) {
	// Normal Mihomo config with anchors, merges, wildcards, and regex filters must pass preflight.
	normal := []byte(`
p: &p { type: http, interval: 3600 }
proxy-providers:
  a:
    <<: *p
    url: https://example.test/sub
proxy-groups:
  - name: Auto
    type: url-test
    filter: "(?i)HK|SG|.*"
rules:
  - DOMAIN-WILDCARD,*.example.com,DIRECT
  - GEOSITE,cn,DIRECT
  - GEOIP,CN,DIRECT,no-resolve
  - MATCH,Auto
`)
	if err := preflightYAML(normal); err != nil {
		t.Fatalf("normal Mihomo YAML rejected by preflight: %v", err)
	}

	// NUL bytes must be rejected before invoking mihomo.
	if err := preflightYAML([]byte("mode: rule\x00\n")); !errors.Is(err, ErrUnsafeYAML) {
		t.Fatalf("expected ErrUnsafeYAML for NUL byte, got %v", err)
	}

	// Pathological YAML alias bomb must be rejected before invoking mihomo.
	var bomb strings.Builder
	bomb.WriteString("a: &a [x, x]\n")
	bomb.WriteString("b:\n")
	for i := 0; i < 2100; i++ {
		bomb.WriteString("  - *a\n")
	}
	if err := preflightYAML([]byte(bomb.String())); !errors.Is(err, ErrUnsafeYAML) {
		t.Fatalf("expected ErrUnsafeYAML for alias bomb, got %v", err)
	}

	// Incomplete geodata directory must fail closed so mihomo -t cannot fall back to geox-url downloads.
	dir := t.TempDir()
	incompleteGeo := filepath.Join(dir, "geo")
	if err := os.MkdirAll(incompleteGeo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(incompleteGeo, "country.mmdb"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(dir, "mihomo")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := NewExecRunner(stub, incompleteGeo, 5*time.Second, 1)
	if _, err := r.Validate(context.Background(), []byte("mode: rule\n")); err == nil || !strings.Contains(err.Error(), "incomplete geodata") {
		t.Fatalf("expected incomplete geodata error, got %v", err)
	}

	// Zero-byte geodata file must also be rejected as incomplete.
	emptyGeo := filepath.Join(dir, "geo-empty")
	if err := os.MkdirAll(emptyGeo, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"country.mmdb", "geoip.dat", "geosite.dat"} {
		if err := os.WriteFile(filepath.Join(emptyGeo, name), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(emptyGeo, "ASN.mmdb"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	rEmpty := NewExecRunner(stub, emptyGeo, 5*time.Second, 1)
	if _, err := rEmpty.Validate(context.Background(), []byte("mode: rule\n")); err == nil || !strings.Contains(err.Error(), "incomplete geodata") {
		t.Fatalf("expected incomplete geodata error for empty ASN.mmdb, got %v", err)
	}

	// Capitalized Linux filenames from a read-only user mount (matching mihomo v1.19.35 EqualFold lookup) must stage cleanly.
	capGeo := filepath.Join(dir, "geo-cap")
	if err := os.MkdirAll(capGeo, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Country.mmdb", "GeoIP.dat", "GeoSite.dat", "ASN.mmdb"} {
		if err := os.WriteFile(filepath.Join(capGeo, name), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rCap := NewExecRunner(stub, capGeo, 5*time.Second, 1)
	if res, err := rCap.Validate(context.Background(), []byte("mode: rule\n")); err != nil || !res.Valid {
		t.Fatalf("expected capitalized canonical geodata mount to validate, res=%+v err=%v", res, err)
	}
}
