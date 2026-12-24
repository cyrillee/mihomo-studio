package substore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishStabilityRestartRotateAndRevoke(t *testing.T) {
	dir := t.TempDir()
	baseURL := "https://sub.example.test:8443/"

	st, err := Open(dir, baseURL)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if st.Status().Published || st.Status().Active {
		t.Fatalf("expected unpublished initial state, got %+v", st.Status())
	}

	if _, err := st.Rotate(); !errors.Is(err, ErrNotPublished) {
		t.Fatalf("Rotate before publish = %v, want ErrNotPublished", err)
	}
	if _, err := st.ReadPublished(); !errors.Is(err, ErrNotPublished) {
		t.Fatalf("ReadPublished before publish = %v, want ErrNotPublished", err)
	}

	yamlV1 := "mode: rule\n# exact comment & dialer-proxy preserved\nproxies: []\n"
	s1, err := st.Publish([]byte(yamlV1))
	if err != nil {
		t.Fatalf("Publish v1: %v", err)
	}
	if !s1.Published || !s1.Active || !s1.BaseURLConfigured {
		t.Fatalf("unexpected status after publish v1: %+v", s1)
	}
	tok1 := strings.TrimPrefix(s1.Path, "/sub/")
	if len(tok1) < 40 {
		t.Fatalf("token too short (%d chars)", len(tok1))
	}

	// Admin ReadPublished returns exact YAML without requiring token
	pub1, err := st.ReadPublished()
	if err != nil || pub1.Config != yamlV1 || pub1.Revision != 1 {
		t.Fatalf("ReadPublished v1 failed: %+v err=%v", pub1, err)
	}

	// Second publish updates YAML while keeping the EXACT same token & URL and cleaning up old generation
	yamlV2 := "mode: global\nproxies: []\n"
	s2, err := st.Publish([]byte(yamlV2))
	if err != nil {
		t.Fatalf("Publish v2: %v", err)
	}
	if s2.URL != s1.URL || s2.Path != s1.Path || s2.Revision != 2 {
		t.Fatalf("expected stable URL and rev 2: v1=%+v v2=%+v", s1, s2)
	}

	// Simulate container restart
	reopened, err := Open(dir, baseURL)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.Status().URL != s1.URL || reopened.Status().Revision != 2 {
		t.Fatalf("state did not survive restart: %+v", reopened.Status())
	}
	gotBytes, _, err := reopened.ReadForToken(tok1)
	if err != nil || string(gotBytes) != yamlV2 {
		t.Fatalf("ReadForToken after restart mismatch: err=%v got=%q", err, string(gotBytes))
	}

	// Rotate & Revoke
	sRot, err := reopened.Rotate()
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	tok2 := strings.TrimPrefix(sRot.Path, "/sub/")
	if tok2 == tok1 || !sRot.Active {
		t.Fatalf("expected distinct active token after rotate")
	}
	if _, _, err := reopened.ReadForToken(tok1); !errors.Is(err, ErrUnauthorizedToken) {
		t.Fatalf("old token should be rejected after rotate, got %v", err)
	}
	if got, _, err := reopened.ReadForToken(tok2); err != nil || string(got) != yamlV2 {
		t.Fatalf("new token should serve exact YAML, err=%v", err)
	}

	sRev, err := reopened.Revoke()
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if sRev.Active || sRev.URL != "" {
		t.Fatalf("expected inactive status after revoke: %+v", sRev)
	}
	if _, _, err := reopened.ReadForToken(tok2); !errors.Is(err, ErrUnauthorizedToken) {
		t.Fatalf("revoked token should be rejected, got %v", err)
	}
	// Admin can still read the last published YAML even when public download link is revoked
	if pubAfterRev, err := reopened.ReadPublished(); err != nil || pubAfterRev.Config != yamlV2 {
		t.Fatalf("admin ReadPublished after revoke failed: err=%v", err)
	}
}

func TestInjectedFailureOnCommitPointerPreservesPreviousGeneration(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, "https://sub.example.test:8443")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	yamlV1 := "mode: rule\n# v1 committed\n"
	s1, err := st.Publish([]byte(yamlV1))
	if err != nil {
		t.Fatalf("Publish v1: %v", err)
	}
	tok1 := strings.TrimPrefix(s1.Path, "/sub/")

	// Inject failure specifically when committing state.json AFTER gen-2 is written.
	commitErr := errors.New("injected state.json commit failure")
	st.fs.writeAtomic = func(d, target string, data []byte) error {
		if filepath.Base(target) == stateFilename {
			return commitErr
		}
		return atomicWriteFile(d, target, data)
	}

	yamlV2 := "mode: global\n# v2 failed commit\n"
	if _, err := st.Publish([]byte(yamlV2)); !errors.Is(err, commitErr) {
		t.Fatalf("expected injected commit error, got %v", err)
	}

	// Previous generation & metadata MUST remain 100% consistent in-memory AND on disk after reopen!
	if st.Status().Revision != 1 || st.Status().SHA256 != s1.SHA256 {
		t.Fatalf("in-memory state corrupted after failed commit: %+v", st.Status())
	}
	got, _, err := st.ReadForToken(tok1)
	if err != nil || string(got) != yamlV1 {
		t.Fatalf("live download corrupted after failed commit: err=%v got=%q", err, string(got))
	}

	reopened, err := Open(dir, "https://sub.example.test:8443")
	if err != nil {
		t.Fatalf("reopen after failed commit: %v", err)
	}
	got2, _, err := reopened.ReadForToken(tok1)
	if err != nil || string(got2) != yamlV1 {
		t.Fatalf("on-disk generation mismatch after reopen: err=%v got=%q", err, string(got2))
	}

	// Orphaned gen-2 file must have been cleaned up.
	entries, _ := os.ReadDir(dir)
	genCount := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), genPrefix) {
			genCount++
		}
	}
	if genCount != 1 {
		t.Fatalf("expected exactly 1 committed generation file on disk, got %d", genCount)
	}
}

func TestInjectedFailureOnGenerationWritePreservesPrevious(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	yamlV1 := "mode: rule\n"
	s1, err := st.Publish([]byte(yamlV1))
	if err != nil {
		t.Fatal(err)
	}
	tok1 := strings.TrimPrefix(s1.Path, "/sub/")

	genErr := errors.New("injected disk full on generation write")
	st.fs.writeAtomic = func(d, target string, data []byte) error {
		return genErr
	}
	if _, err := st.Publish([]byte("mode: global\n")); !errors.Is(err, genErr) {
		t.Fatalf("expected injected gen error, got %v", err)
	}
	got, _, err := st.ReadForToken(tok1)
	if err != nil || string(got) != yamlV1 {
		t.Fatalf("previous generation lost after gen write failure: err=%v got=%q", err, string(got))
	}
}

func TestCrashRecoveryCleansOrphansAndDetectsCorruption(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	yamlV1 := "mode: rule\n# good v1\n"
	s1, err := st.Publish([]byte(yamlV1))
	if err != nil {
		t.Fatal(err)
	}
	tok1 := strings.TrimPrefix(s1.Path, "/sub/")

	// Simulate crash mid-publish leaving an uncommitted generation file AND a leftover temp file.
	orphanGen := filepath.Join(dir, "gen-99-deadbeef00000000.yaml")
	orphanTmp := filepath.Join(dir, ".nas-sub-crash.tmp")
	if err := os.WriteFile(orphanGen, []byte("mode: halfwritten\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphanTmp, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}

	recovered, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open crash recovery failed: %v", err)
	}
	got, _, err := recovered.ReadForToken(tok1)
	if err != nil || string(got) != yamlV1 {
		t.Fatalf("recovered store failed to serve v1: err=%v got=%q", err, string(got))
	}
	if _, err := os.Stat(orphanGen); !os.IsNotExist(err) {
		t.Fatalf("expected orphan generation to be removed on recovery")
	}
	if _, err := os.Stat(orphanTmp); !os.IsNotExist(err) {
		t.Fatalf("expected orphan temp file to be removed on recovery")
	}

	// Now corrupt the committed generation file on disk -> Open AND ReadForToken MUST detect SHA-256 mismatch!
	committedPath := filepath.Join(dir, recovered.state.GenerationFile)
	if err := os.WriteFile(committedPath, []byte("mode: tampered\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := recovered.ReadForToken(tok1); !errors.Is(err, ErrCorruptState) {
		t.Fatalf("ReadForToken on corrupted file = %v, want ErrCorruptState", err)
	}
	if _, err := Open(dir, ""); !errors.Is(err, ErrCorruptState) {
		t.Fatalf("Open on corrupted file = %v, want ErrCorruptState", err)
	}
}
