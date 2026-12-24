package mihomo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Result matches Mihomo Studio's validation response contract.
type Result struct {
	Valid       bool         `json:"valid"`
	ExitCode    int          `json:"exitCode"`
	Stdout      string       `json:"stdout"`
	Stderr      string       `json:"stderr"`
	DurationMs  int64        `json:"durationMs"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// Diagnostic represents one structured finding parsed from mihomo output.
type Diagnostic struct {
	Line     int    `json:"line,omitempty"`
	Section  string `json:"section,omitempty"`
	Message  string `json:"message"`
	Severity string `json:"severity"` // "error" | "warning"
}

var (
	// ErrBinaryMissing indicates the configured mihomo binary cannot be found.
	ErrBinaryMissing = errors.New("mihomo binary not found")
	// ErrBusy indicates all concurrent validation slots are currently in use.
	ErrBusy = errors.New("validation concurrency limit reached")
)

// Runner executes real mihomo binary checks.
type Runner interface {
	Validate(ctx context.Context, config []byte) (Result, error)
	Version(ctx context.Context) (string, error)
}

// ExecRunner invokes `mihomo -t -d <isolatedDir> -f <isolatedDir>/config.yaml`
// directly via exec.CommandContext (never through a shell), with bounded
// concurrency, timeout, stripped environment, pre-baked geodata symlinks,
// guaranteed temp directory cleanup, and secret redaction.
type ExecRunner struct {
	binaryPath     string
	geodataDir     string
	timeout        time.Duration
	sem            chan struct{}
	acquireTimeout time.Duration
	now            func() time.Time
}

func NewExecRunner(binaryPath, geodataDir string, timeout time.Duration, maxConcurrency int) *ExecRunner {
	if maxConcurrency < 1 {
		maxConcurrency = 1
	}
	return &ExecRunner{
		binaryPath:     binaryPath,
		geodataDir:     geodataDir,
		timeout:        timeout,
		sem:            make(chan struct{}, maxConcurrency),
		acquireTimeout: 500 * time.Millisecond,
		now:            time.Now,
	}
}

const maxOutputBytes = 64 << 10 // 64 KiB per stream, enforced during capture

// limitedBuffer caps captured subprocess output while streaming so a noisy or
// pathological run cannot exhaust memory before exiting. Excess bytes are
// discarded while returning len(p), nil so the child never stalls on a pipe.
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if l.buf.Len() < l.limit {
		remain := l.limit - l.buf.Len()
		if len(p) > remain {
			_, _ = l.buf.Write(p[:remain])
			l.truncated = true
		} else {
			_, _ = l.buf.Write(p)
		}
	} else if len(p) > 0 {
		l.truncated = true
	}
	return origLen, nil
}

func (l *limitedBuffer) String() string {
	if !l.truncated {
		return l.buf.String()
	}
	return l.buf.String() + "\n… [truncated]"
}

func resolveBinary(configured string) (string, error) {
	if strings.TrimSpace(configured) == "" {
		return "", ErrBinaryMissing
	}
	if !strings.ContainsAny(configured, `/\`) {
		if found, err := exec.LookPath(configured); err == nil {
			return found, nil
		}
		return "", ErrBinaryMissing
	}
	info, err := os.Stat(configured)
	if err != nil || info.IsDir() {
		return "", ErrBinaryMissing
	}
	return configured, nil
}

func (r *ExecRunner) acquire(ctx context.Context) error {
	if r.acquireTimeout <= 0 {
		select {
		case r.sem <- struct{}{}:
			return nil
		default:
			return ErrBusy
		}
	}
	timer := time.NewTimer(r.acquireTimeout)
	defer timer.Stop()
	select {
	case r.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ErrBusy
	}
}

func (r *ExecRunner) release() {
	<-r.sem
}

// stageGeodata symlinks pre-baked geodata files (country.mmdb, geoip.dat,
// geosite.dat, ASN.mmdb, etc.) into the isolated per-run working directory so
// `mihomo -t` never tries to download them over the network.
func stageGeodata(geodataDir, workDir string) {
	if strings.TrimSpace(geodataDir) == "" {
		return
	}
	entries, err := os.ReadDir(geodataDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		// Never overwrite config.yaml even if someone placed one in geodataDir.
		if strings.EqualFold(name, "config.yaml") {
			continue
		}
		src := filepath.Join(geodataDir, name)
		dst := filepath.Join(workDir, name)
		_ = os.Symlink(src, dst)
	}
}

// minimalEnv returns a stripped environment so server secrets (NAS_AUTH_PASSWORD,
// NAS_SESSION_SECRET, NAS_DATA_DIR, etc.) are never exposed to the mihomo subprocess.
func minimalEnv(workDir string) []string {
	return []string{
		"HOME=" + workDir,
		"TMPDIR=" + workDir,
		"PATH=/usr/local/bin:/usr/bin:/bin",
	}
}

func runCommand(ctx context.Context, workDir, binaryPath string, args ...string) (stdout, stderr string, exitCode int, err error) {
	cmd := exec.CommandContext(ctx, binaryPath, args...)
	cmd.Dir = workDir
	cmd.Env = minimalEnv(workDir)

	outBuf := newLimitedBuffer(maxOutputBytes)
	errBuf := newLimitedBuffer(maxOutputBytes)
	cmd.Stdout = outBuf
	cmd.Stderr = errBuf

	err = cmd.Run()
	stdout = outBuf.String()
	stderr = errBuf.String()

	if err != nil {
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		} else {
			exitCode = -1
		}
		if exitCode < 0 {
			exitCode = -1
		}
	}
	return stdout, stderr, exitCode, err
}

// Validate writes the YAML to an isolated 0700 temp directory with read-only
// geodata symlinks, runs `mihomo -t -d <dir> -f <dir>/config.yaml`, cleans up
// the directory unconditionally, and returns sanitized diagnostics.
func (r *ExecRunner) Validate(ctx context.Context, config []byte) (Result, error) {
	start := r.now()

	binary, err := resolveBinary(r.binaryPath)
	if err != nil {
		return Result{}, err
	}

	if err := r.acquire(ctx); err != nil {
		return Result{}, err
	}
	defer r.release()

	dir, err := os.MkdirTemp("", "mihomo-validate-")
	if err != nil {
		return Result{}, fmt.Errorf("create temp dir: %w", err)
	}
	_ = os.Chmod(dir, 0o700)
	defer func() { _ = os.RemoveAll(dir) }()

	stageGeodata(r.geodataDir, dir)

	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, config, 0o600); err != nil {
		return Result{}, fmt.Errorf("write temp config: %w", err)
	}

	runCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	stdout, stderr, exitCode, err := runCommand(runCtx, dir, binary, "-t", "-d", dir, "-f", path)
	duration := r.now().Sub(start)

	cleanStdout := SanitizeOutput(stdout, dir)
	cleanStderr := SanitizeOutput(stderr, dir)

	// Mihomo v1.19 logs via logrus to os.Stdout by default, while some fatal
	// errors or older builds write to os.Stderr. Parse both streams.
	diagnostics := parseDiagnostics(cleanStdout + "\n" + cleanStderr)

	valid := err == nil && exitCode == 0
	if !valid && len(diagnostics) == 0 {
		// Provide a readable fallback diagnostic if mihomo exited non-zero without a logfmt error line.
		if msg := fallbackErrorMessage(cleanStderr, cleanStdout); msg != "" {
			diagnostics = append(diagnostics, Diagnostic{
				Severity: "error",
				Message:  msg,
			})
		}
	}

	result := Result{
		Valid:       valid,
		ExitCode:    exitCode,
		Stdout:      cleanStdout,
		Stderr:      cleanStderr,
		DurationMs:  duration.Milliseconds(),
		Diagnostics: diagnostics,
	}

	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) || ctx.Err() != nil {
			return result, fmt.Errorf("mihomo -t timed out after %s", r.timeout)
		}
		if exitCode == 0 {
			return result, fmt.Errorf("run mihomo: %w", err)
		}
		// Non-zero exit from mihomo -t IS a valid validation outcome (invalid config).
	}

	return result, nil
}

// Version returns the first line of `mihomo -v`.
func (r *ExecRunner) Version(ctx context.Context) (string, error) {
	binary, err := resolveBinary(r.binaryPath)
	if err != nil {
		return "", err
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	dir, err := os.MkdirTemp("", "mihomo-version-")
	if err != nil {
		return "", fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	stdout, _, _, err := runCommand(runCtx, dir, binary, "-v")
	if err != nil {
		return "", fmt.Errorf("run mihomo -v: %w", err)
	}
	line, _, _ := strings.Cut(stdout, "\n")
	return strings.TrimSpace(line), nil
}

var (
	// Matches logrus text format: level=error msg="...\"..." or level=warning msg=...
	levelQuotedRe   = regexp.MustCompile(`level=(\w+)\s+msg="((?:[^"\\]|\\.)*)"`)
	levelUnquotedRe = regexp.MustCompile(`level=(\w+)\s+msg=([^\s]+)`)
	fataRe          = regexp.MustCompile(`^(?:FATA|ERRO|WARN)\[[^\]]*\]\s*(.*)$`)
	lineRe          = regexp.MustCompile(`line (\d+)`)
)

func parseDiagnostics(output string) []Diagnostic {
	if strings.TrimSpace(output) == "" {
		return []Diagnostic{}
	}
	out := []Diagnostic{}
	seen := make(map[string]struct{})

	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		var d Diagnostic
		if m := levelQuotedRe.FindStringSubmatch(line); m != nil {
			sev := mapSeverity(m[1])
			if sev == "" {
				continue
			}
			d.Severity = sev
			if unq, err := strconv.Unquote(`"` + m[2] + `"`); err == nil {
				d.Message = unq
			} else {
				d.Message = m[2]
			}
		} else if m := levelUnquotedRe.FindStringSubmatch(line); m != nil {
			sev := mapSeverity(m[1])
			if sev == "" {
				continue
			}
			d.Severity = sev
			d.Message = m[2]
		} else if m := fataRe.FindStringSubmatch(line); m != nil {
			if strings.HasPrefix(line, "WARN") {
				d.Severity = "warning"
			} else {
				d.Severity = "error"
			}
			d.Message = strings.TrimSpace(m[1])
		} else {
			continue
		}

		if d.Message == "" {
			continue
		}
		if lm := lineRe.FindStringSubmatch(d.Message); lm != nil {
			if n, err := strconv.Atoi(lm[1]); err == nil {
				d.Line = n
			}
		}

		dedupKey := d.Severity + "|" + d.Message
		if _, dup := seen[dedupKey]; dup {
			continue
		}
		seen[dedupKey] = struct{}{}
		out = append(out, d)
	}
	return out
}

func mapSeverity(level string) string {
	switch strings.ToLower(level) {
	case "error", "fatal", "panic":
		return "error"
	case "warn", "warning":
		return "warning"
	default:
		return ""
	}
}

func fallbackErrorMessage(stderr, stdout string) string {
	for _, stream := range []string{stderr, stdout} {
		for _, rawLine := range strings.Split(stream, "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "configuration file ") && strings.HasSuffix(line, " test failed") {
				continue
			}
			return line
		}
	}
	return ""
}
