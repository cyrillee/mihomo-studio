package substore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	if got := st.ListHistory(); len(got) != 0 {
		t.Fatalf("expected empty initial history, got %+v", got)
	}

	if _, err := st.Rotate(); !errors.Is(err, ErrNotPublished) {
		t.Fatalf("Rotate before publish = %v, want ErrNotPublished", err)
	}
	if _, err := st.ReadPublished(); !errors.Is(err, ErrNotPublished) {
		t.Fatalf("ReadPublished before publish = %v, want ErrNotPublished", err)
	}

	yamlV1 := "mode: rule\n# exact comment & dialer-proxy preserved\nproxies: []\n"
	s1, err := st.Publish([]byte(yamlV1), "  Home   Primary\nConfig  ")
	if err != nil {
		t.Fatalf("Publish v1: %v", err)
	}
	if !s1.Published || !s1.Active || !s1.BaseURLConfigured {
		t.Fatalf("unexpected status after publish v1: %+v", s1)
	}
	if s1.Name != "Home Primary Config" {
		t.Fatalf("expected sanitized metadata name, got %q", s1.Name)
	}
	tok1 := strings.TrimPrefix(s1.Path, "/sub/")
	if len(tok1) < 40 {
		t.Fatalf("token too short (%d chars)", len(tok1))
	}

	// Admin ReadPublished returns exact YAML (never containing metadata name) without requiring token
	pub1, err := st.ReadPublished()
	if err != nil || pub1.Config != yamlV1 || pub1.Revision != 1 || pub1.Name != "Home Primary Config" || !pub1.Current {
		t.Fatalf("ReadPublished v1 failed: %+v err=%v", pub1, err)
	}

	// Second publish updates YAML while keeping the EXACT same token & URL and retaining rev 1 in history
	yamlV2 := "mode: global\nproxies: []\n"
	s2, err := st.Publish([]byte(yamlV2), "Office Profile")
	if err != nil {
		t.Fatalf("Publish v2: %v", err)
	}
	if s2.URL != s1.URL || s2.Path != s1.Path || s2.Revision != 2 || s2.Name != "Office Profile" {
		t.Fatalf("expected stable URL and rev 2: v1=%+v v2=%+v", s1, s2)
	}

	// Simulate container restart
	reopened, err := Open(dir, baseURL)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.Status().URL != s1.URL || reopened.Status().Revision != 2 || reopened.Status().Name != "Office Profile" {
		t.Fatalf("state did not survive restart: %+v", reopened.Status())
	}
	gotBytes, _, err := reopened.ReadForToken(tok1)
	if err != nil || string(gotBytes) != yamlV2 {
		t.Fatalf("ReadForToken after restart mismatch: err=%v got=%q", err, string(gotBytes))
	}

	// Reading historical revision 1 returns exact v1 YAML & name without touching active pointer or token
	hist1, err := reopened.ReadRevision(1, HardMaxReadBytes)
	if err != nil || hist1.Config != yamlV1 || hist1.Name != "Home Primary Config" || hist1.Current {
		t.Fatalf("ReadRevision(1) failed: %+v err=%v", hist1, err)
	}
	if gotAfterHist, _, err := reopened.ReadForToken(tok1); err != nil || string(gotAfterHist) != yamlV2 {
		t.Fatalf("reading history altered active subscription: err=%v got=%q", err, string(gotAfterHist))
	}

	// Rotate & Revoke preserve retained history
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
	if len(reopened.ListHistory()) != 2 {
		t.Fatalf("expected history retained after rotate, got %d", len(reopened.ListHistory()))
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
	// Admin can still read the last published YAML and history even when public download link is revoked
	if pubAfterRev, err := reopened.ReadPublished(); err != nil || pubAfterRev.Config != yamlV2 {
		t.Fatalf("admin ReadPublished after revoke failed: err=%v", err)
	}
	if len(reopened.ListHistory()) != 2 {
		t.Fatalf("expected history retained after revoke, got %d", len(reopened.ListHistory()))
	}
}

func TestHistoryRetentionElevenPublishesAndPruning(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, "https://sub.example.test:8443")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	var firstToken string
	for i := 1; i <= 11; i++ {
		cfg := fmt.Sprintf("mode: rule\n# revision-%d\nproxies: []\n", i)
		name := fmt.Sprintf("配置版本 %d", i)
		status, err := st.Publish([]byte(cfg), name)
		if err != nil {
			t.Fatalf("Publish %d: %v", i, err)
		}
		if i == 1 {
			firstToken = strings.TrimPrefix(status.Path, "/sub/")
		} else if gotTok := strings.TrimPrefix(status.Path, "/sub/"); gotTok != firstToken {
			t.Fatalf("token changed on publish %d", i)
		}
	}

	// Newest-first, capped at 10 entries: revisions 11..2
	hist := st.ListHistory()
	if len(hist) != MaxHistoryEntries {
		t.Fatalf("expected %d history entries, got %d", MaxHistoryEntries, len(hist))
	}
	for idx, item := range hist {
		wantRev := 11 - idx
		wantName := fmt.Sprintf("配置版本 %d", wantRev)
		wantCurrent := wantRev == 11
		if item.Revision != wantRev || item.Name != wantName || item.Current != wantCurrent {
			t.Fatalf("hist[%d] = %+v, want rev=%d name=%q current=%v", idx, item, wantRev, wantName, wantCurrent)
		}
	}

	// Revision 1 must be pruned from history AND deleted from disk after durable commit
	if _, err := st.ReadRevision(1, HardMaxReadBytes); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("ReadRevision(1) = %v, want ErrRevisionNotFound", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	genFiles := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "gen-1-") {
			t.Fatalf("expected pruned rev 1 file %q to be deleted from disk", e.Name())
		}
		if strings.HasPrefix(e.Name(), genPrefix) && strings.HasSuffix(e.Name(), genSuffix) {
			genFiles++
		}
	}
	if genFiles != MaxHistoryEntries {
		t.Fatalf("expected exactly %d generation files on disk, got %d", MaxHistoryEntries, genFiles)
	}

	// Bounded read check rejects oversized read limit cleanly
	if _, err := st.ReadRevision(2, 4); !errors.Is(err, ErrCorruptState) {
		t.Fatalf("ReadRevision exceeding maxBytes = %v, want ErrCorruptState", err)
	}

	// All 10 retained revisions survive restart with exact bytes & names
	reopened, err := Open(dir, "https://sub.example.test:8443")
	if err != nil {
		t.Fatalf("Open after 11 publishes: %v", err)
	}
	if len(reopened.ListHistory()) != MaxHistoryEntries {
		t.Fatalf("reopened history len = %d, want %d", len(reopened.ListHistory()), MaxHistoryEntries)
	}
	for rev := 2; rev <= 11; rev++ {
		got, err := reopened.ReadRevision(rev, HardMaxReadBytes)
		if err != nil {
			t.Fatalf("reopened ReadRevision(%d): %v", rev, err)
		}
		wantCfg := fmt.Sprintf("mode: rule\n# revision-%d\nproxies: []\n", rev)
		if got.Config != wantCfg || got.Name != fmt.Sprintf("配置版本 %d", rev) {
			t.Fatalf("reopened rev %d mismatch: %+v", rev, got)
		}
	}
}

func TestBackwardsCompatibleV1MigrationDoesNotFabricateHistory(t *testing.T) {
	dir := t.TempDir()
	yamlV4 := "mode: rule\n# existing active v4 before upgrade\nproxies: []\n"
	sum := sha256.Sum256([]byte(yamlV4))
	sumHex := hex.EncodeToString(sum[:])
	genFile := fmt.Sprintf("gen-4-%s.yaml", sumHex[:16])

	if err := os.WriteFile(filepath.Join(dir, genFile), []byte(yamlV4), 0o600); err != nil {
		t.Fatal(err)
	}
	v1State := map[string]any{
		"version":        1,
		"token":          "existing-stable-token-0123456789abcdef0123456789",
		"active":         true,
		"generationFile": genFile,
		"publishedAt":    "2026-12-20T00:00:00Z",
		"updatedAt":      "2026-12-23T12:00:00Z",
		"revision":       4,
		"sizeBytes":      len(yamlV4),
		"sha256":         sumHex,
	}
	raw, _ := json.MarshalIndent(v1State, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, stateFilename), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := Open(dir, "https://sub.example.test:8443")
	if err != nil {
		t.Fatalf("Open v1 state: %v", err)
	}
	hist := st.ListHistory()
	if len(hist) != 1 {
		t.Fatalf("expected exactly 1 migrated history entry (no fabricated revisions), got %d: %+v", len(hist), hist)
	}
	if hist[0].Revision != 4 || !hist[0].Current || hist[0].PublishedAt != "2026-12-23T12:00:00Z" {
		t.Fatalf("unexpected migrated entry: %+v", hist[0])
	}
	// Revisions 1..3 must NOT be fabricated
	for _, missing := range []int{1, 2, 3} {
		if _, err := st.ReadRevision(missing, HardMaxReadBytes); !errors.Is(err, ErrRevisionNotFound) {
			t.Fatalf("ReadRevision(%d) = %v, want ErrRevisionNotFound", missing, err)
		}
	}
	// Existing token still works
	if got, _, err := st.ReadForToken("existing-stable-token-0123456789abcdef0123456789"); err != nil || string(got) != yamlV4 {
		t.Fatalf("ReadForToken after v1 migration failed: err=%v", err)
	}

	// Subsequent publish preserves token and keeps migrated rev 4 alongside new rev 5
	yamlV5 := "mode: rule\n# new rev 5\nproxies: []\n"
	s5, err := st.Publish([]byte(yamlV5), "Post-Upgrade Named Config")
	if err != nil {
		t.Fatalf("Publish v5 after migration: %v", err)
	}
	if s5.Revision != 5 || s5.Path != "/sub/existing-stable-token-0123456789abcdef0123456789" {
		t.Fatalf("token or revision unexpected after v5 publish: %+v", s5)
	}
	hist2 := st.ListHistory()
	if len(hist2) != 2 || hist2[0].Revision != 5 || !hist2[0].Current || hist2[1].Revision != 4 || hist2[1].Current {
		t.Fatalf("unexpected history after v5 publish: %+v", hist2)
	}
	if rev4, err := st.ReadRevision(4, HardMaxReadBytes); err != nil || rev4.Config != yamlV4 {
		t.Fatalf("migrated rev 4 unreadable after v5 publish: err=%v", err)
	}
}

func TestInjectedFailureOnCommitPointerPreservesPreviousGeneration(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, "https://sub.example.test:8443")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	yamlV1 := "mode: rule\n# v1 committed\n"
	s1, err := st.Publish([]byte(yamlV1), "Committed V1")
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
	if _, err := st.Publish([]byte(yamlV2), "Failed V2"); !errors.Is(err, commitErr) {
		t.Fatalf("expected injected commit error, got %v", err)
	}

	// Previous generation & metadata MUST remain 100% consistent in-memory AND on disk after reopen!
	if st.Status().Revision != 1 || st.Status().SHA256 != s1.SHA256 || len(st.ListHistory()) != 1 {
		t.Fatalf("in-memory state corrupted after failed commit: %+v hist=%+v", st.Status(), st.ListHistory())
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
	s1, err := st.Publish([]byte(yamlV1), "V1")
	if err != nil {
		t.Fatal(err)
	}
	tok1 := strings.TrimPrefix(s1.Path, "/sub/")

	genErr := errors.New("injected disk full on generation write")
	st.fs.writeAtomic = func(d, target string, data []byte) error {
		return genErr
	}
	if _, err := st.Publish([]byte("mode: global\n"), "V2"); !errors.Is(err, genErr) {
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
	s1, err := st.Publish([]byte(yamlV1), "Good V1")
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
