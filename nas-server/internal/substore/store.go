package substore

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	stateFilename = "state.json"
	genPrefix     = "gen-"
	genSuffix     = ".yaml"
	tmpPrefix     = ".nas-sub-"

	// MaxHistoryEntries caps the number of retained immutable published generations.
	MaxHistoryEntries = 10
	// MaxConfigNameRunes bounds optional user-defined display names stored as metadata only.
	MaxConfigNameRunes = 80
	// HardMaxReadBytes bounds bounded reads of retained generation files even if callers pass <= 0.
	HardMaxReadBytes int64 = 8 << 20
)

var (
	// ErrNotPublished is returned when loading or rotating before any config has been published.
	ErrNotPublished = errors.New("no configuration has been published yet")
	// ErrRevisionNotFound is returned when a requested revision is not in retained history.
	ErrRevisionNotFound = errors.New("published revision not found")
	// ErrUnauthorizedToken is returned when a download token is missing, invalid, revoked, or rotated out.
	ErrUnauthorizedToken = errors.New("invalid or inactive subscription token")
	// ErrCorruptState is returned when committed metadata or a referenced generation file fails integrity checks.
	ErrCorruptState = errors.New("published subscription failed integrity check")
)

type historyEntryDisk struct {
	Revision       int    `json:"revision"`
	Name           string `json:"name,omitempty"`
	GenerationFile string `json:"generationFile"`
	PublishedAt    string `json:"publishedAt"`
	SizeBytes      int    `json:"sizeBytes"`
	SHA256         string `json:"sha256"`
}

type stateDisk struct {
	Version        int                `json:"version"`
	Token          string             `json:"token"`
	Active         bool               `json:"active"`
	Name           string             `json:"name,omitempty"`
	GenerationFile string             `json:"generationFile,omitempty"`
	PublishedAt    string             `json:"publishedAt,omitempty"`
	UpdatedAt      string             `json:"updatedAt,omitempty"`
	Revision       int                `json:"revision"`
	SizeBytes      int                `json:"sizeBytes"`
	SHA256         string             `json:"sha256,omitempty"`
	History        []historyEntryDisk `json:"history,omitempty"`
}

// Status is the authenticated admin view of the published subscription.
// Token/URL fields are only populated when Active is true and must never be logged.
type Status struct {
	Published         bool   `json:"published"`
	Active            bool   `json:"active"`
	Name              string `json:"name,omitempty"`
	URL               string `json:"url,omitempty"`
	Path              string `json:"path,omitempty"`
	BaseURLConfigured bool   `json:"baseUrlConfigured"`
	PublishedAt       string `json:"publishedAt,omitempty"`
	UpdatedAt         string `json:"updatedAt,omitempty"`
	Revision          int    `json:"revision"`
	SizeBytes         int    `json:"sizeBytes"`
	SHA256            string `json:"sha256,omitempty"`
}

// HistorySummary is the admin-only metadata list item for a retained published revision.
// Never includes subscription tokens, YAML content, or filesystem paths.
type HistorySummary struct {
	Revision    int    `json:"revision"`
	Name        string `json:"name,omitempty"`
	PublishedAt string `json:"publishedAt"`
	SizeBytes   int    `json:"sizeBytes"`
	SHA256      string `json:"sha256"`
	Current     bool   `json:"current"`
}

// PublishedContent is returned to authenticated admin callers explicitly loading
// either the active or a retained historical YAML revision into an editor draft.
// Never includes the download token.
type PublishedContent struct {
	Config      string `json:"config"`
	Name        string `json:"name,omitempty"`
	Revision    int    `json:"revision"`
	PublishedAt string `json:"publishedAt,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
	SizeBytes   int    `json:"sizeBytes"`
	SHA256      string `json:"sha256"`
	Current     bool   `json:"current"`
}

// fsOps allows unit tests to inject write, rename, and fsync failures cleanly.
type fsOps struct {
	writeAtomic func(dir, targetPath string, data []byte) error
	syncDir     func(dir string) error
}

func defaultFSOps() fsOps {
	return fsOps{
		writeAtomic: atomicWriteFile,
		syncDir:     syncDirectory,
	}
}

// SanitizeConfigName normalizes an optional metadata-only configuration display name.
// Strips control characters (including CR/LF), collapses inner whitespace runs, trims
// edges, and bounds length to MaxConfigNameRunes. Never affects YAML bytes.
func SanitizeConfigName(raw string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range raw {
		if unicode.IsControl(r) {
			if !prevSpace && b.Len() > 0 {
				b.WriteRune(' ')
				prevSpace = true
			}
			continue
		}
		if unicode.IsSpace(r) {
			if !prevSpace && b.Len() > 0 {
				b.WriteRune(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	cleaned := strings.TrimSpace(b.String())
	runes := []rune(cleaned)
	if len(runes) > MaxConfigNameRunes {
		cleaned = strings.TrimSpace(string(runes[:MaxConfigNameRunes]))
	}
	return cleaned
}

// Store provides crash-safe, file-backed persistence using immutable YAML
// generation files (`gen-<rev>-<hash>.yaml`) committed via a single atomic
// pointer file (`state.json`) with file + directory fsync, SHA-256 integrity
// verification on load and read, and bounded retention of up to 10 revisions.
type Store struct {
	mu      sync.RWMutex
	dir     string
	baseURL string
	state   stateDisk
	hasFile bool
	now     func() time.Time
	fs      fsOps
}

// Open initializes the store against dir, migrates v1 state (without history)
// cleanly by recording the single active generation without fabricating past
// versions, cleans up orphaned temp/unreferenced files, and verifies SHA-256 &
// size integrity of the active and retained generation files.
func Open(dir, baseURL string) (*Store, error) {
	return openWithOps(dir, baseURL, defaultFSOps())
}

func openWithOps(dir, baseURL string, ops fsOps) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("NAS_DATA_DIR must not be empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("ensure data dir %q: %w", dir, err)
	}

	s := &Store{
		dir:     dir,
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		now:     time.Now,
		fs:      ops,
	}

	if err := s.loadAndVerifyLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) loadAndVerifyLocked() error {
	statePath := filepath.Join(s.dir, stateFilename)
	raw, err := os.ReadFile(statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Clean up any temp or uncommitted generation files from an interrupted first publish.
			s.cleanupOrphansLocked(nil)
			return nil
		}
		return fmt.Errorf("read subscription state: %w", err)
	}

	var st stateDisk
	if err := json.Unmarshal(raw, &st); err != nil {
		return fmt.Errorf("%w: parse state.json: %v", ErrCorruptState, err)
	}

	st.Name = SanitizeConfigName(st.Name)
	keepFiles := make(map[string]struct{})

	if st.GenerationFile != "" {
		if _, err := s.readAndVerifyFileLocked(st.GenerationFile, st.SizeBytes, st.SHA256, HardMaxReadBytes); err != nil {
			return err
		}
		keepFiles[st.GenerationFile] = struct{}{}
		s.hasFile = true

		// Backwards-compatible v1 migration: seed the single active generation as
		// the sole history entry without fabricating lost historical revisions.
		if len(st.History) == 0 && st.Revision > 0 {
			pubAt := st.UpdatedAt
			if pubAt == "" {
				pubAt = st.PublishedAt
			}
			st.History = []historyEntryDisk{
				{
					Revision:       st.Revision,
					Name:           st.Name,
					GenerationFile: st.GenerationFile,
					PublishedAt:    pubAt,
					SizeBytes:      st.SizeBytes,
					SHA256:         st.SHA256,
				},
			}
		}
	}

	if len(st.History) > MaxHistoryEntries {
		return fmt.Errorf("%w: history exceeds maximum retention (%d)", ErrCorruptState, MaxHistoryEntries)
	}

	seenRev := make(map[int]struct{}, len(st.History))
	for i := range st.History {
		entry := &st.History[i]
		entry.Name = SanitizeConfigName(entry.Name)
		if entry.Revision <= 0 {
			return fmt.Errorf("%w: invalid history revision %d", ErrCorruptState, entry.Revision)
		}
		if _, dup := seenRev[entry.Revision]; dup {
			return fmt.Errorf("%w: duplicate history revision %d", ErrCorruptState, entry.Revision)
		}
		seenRev[entry.Revision] = struct{}{}

		if _, err := s.readAndVerifyFileLocked(entry.GenerationFile, entry.SizeBytes, entry.SHA256, HardMaxReadBytes); err != nil {
			return err
		}
		keepFiles[entry.GenerationFile] = struct{}{}
	}

	s.state = st
	// Remove leftover temp files and any uncommitted/pruned generation files from a previous crash.
	s.cleanupOrphansLocked(keepFiles)
	return nil
}

func validateGenerationFilename(name string) error {
	if name == "" || filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid generation filename %q", name)
	}
	if !strings.HasPrefix(name, genPrefix) || !strings.HasSuffix(name, genSuffix) {
		return fmt.Errorf("unexpected generation filename %q", name)
	}
	return nil
}

func verifyIntegrity(data []byte, wantSize int, wantSHA256 string) error {
	if wantSize <= 0 || len(data) != wantSize {
		return fmt.Errorf("size mismatch: got %d, want %d", len(data), wantSize)
	}
	sum := sha256.Sum256(data)
	gotHex := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotHex, wantSHA256) {
		return fmt.Errorf("sha256 mismatch")
	}
	return nil
}

func (s *Store) readAndVerifyFileLocked(genFile string, wantSize int, wantSHA256 string, maxBytes int64) ([]byte, error) {
	if err := validateGenerationFilename(genFile); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptState, err)
	}
	if maxBytes <= 0 || maxBytes > HardMaxReadBytes {
		maxBytes = HardMaxReadBytes
	}
	if int64(wantSize) > maxBytes {
		return nil, fmt.Errorf("%w: generation size %d exceeds read bound %d", ErrCorruptState, wantSize, maxBytes)
	}

	genPath := filepath.Join(s.dir, genFile)
	f, err := os.Open(genPath)
	if err != nil {
		return nil, fmt.Errorf("%w: open generation %q: %v", ErrCorruptState, genFile, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("%w: stat generation %q: %v", ErrCorruptState, genFile, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: generation %q is not a regular file", ErrCorruptState, genFile)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: generation %q size %d exceeds read bound %d", ErrCorruptState, genFile, info.Size(), maxBytes)
	}

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read generation %q: %w", genFile, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: generation %q exceeded read bound %d", ErrCorruptState, genFile, maxBytes)
	}
	if err := verifyIntegrity(data, wantSize, wantSHA256); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptState, err)
	}
	return data, nil
}

// Status returns the current publication state for the authenticated admin API.
func (s *Store) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statusLocked()
}

// HasPublished reports whether a valid published YAML generation is committed.
func (s *Store) HasPublished() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hasFile
}

// ListHistory returns up to MaxHistoryEntries retained published revisions,
// ordered newest first. Contains metadata only (no tokens, YAML, or file paths).
func (s *Store) ListHistory() []HistorySummary {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.state.History) == 0 {
		return []HistorySummary{}
	}
	items := make([]HistorySummary, 0, len(s.state.History))
	for _, entry := range s.state.History {
		items = append(items, HistorySummary{
			Revision:    entry.Revision,
			Name:        entry.Name,
			PublishedAt: entry.PublishedAt,
			SizeBytes:   entry.SizeBytes,
			SHA256:      entry.SHA256,
			Current:     s.hasFile && entry.Revision == s.state.Revision && entry.GenerationFile == s.state.GenerationFile,
		})
	}
	return items
}

// Publish writes an immutable generation file (`gen-<rev>-<hash>.yaml`) and
// then atomically commits `state.json` (retaining up to 10 newest revisions)
// via a single rename + directory fsync.
//
// `name` is optional metadata stored in `state.json` only and never modifies
// `yamlBytes`, the subscription token, or download routing.
//
// If writing the generation file OR committing `state.json` fails, the previous
// `state.json` and all previous generation files remain completely untouched.
func (s *Store) Publish(yamlBytes []byte, name string) (Status, error) {
	if len(yamlBytes) == 0 {
		return Status{}, fmt.Errorf("cannot publish empty YAML")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	nowStr := s.now().UTC().Format(time.RFC3339)
	sum := sha256.Sum256(yamlBytes)
	sumHex := hex.EncodeToString(sum[:])
	cleanName := SanitizeConfigName(name)

	next := cloneStateDisk(s.state)
	next.Version = 2
	if !next.Active || next.Token == "" {
		tok, err := generateToken()
		if err != nil {
			return Status{}, fmt.Errorf("generate subscription token: %w", err)
		}
		next.Token = tok
		next.Active = true
	}
	if next.PublishedAt == "" {
		next.PublishedAt = nowStr
	}
	next.UpdatedAt = nowStr
	next.Revision++
	next.Name = cleanName
	next.SizeBytes = len(yamlBytes)
	next.SHA256 = sumHex
	next.GenerationFile = fmt.Sprintf("%s%d-%s%s", genPrefix, next.Revision, sumHex[:16], genSuffix)

	newEntry := historyEntryDisk{
		Revision:       next.Revision,
		Name:           cleanName,
		GenerationFile: next.GenerationFile,
		PublishedAt:    nowStr,
		SizeBytes:      len(yamlBytes),
		SHA256:         sumHex,
	}
	history := make([]historyEntryDisk, 0, minInt(len(next.History)+1, MaxHistoryEntries))
	history = append(history, newEntry)
	for _, existing := range next.History {
		if len(history) >= MaxHistoryEntries {
			break
		}
		if existing.Revision == newEntry.Revision {
			continue
		}
		history = append(history, existing)
	}
	next.History = history

	// Step 1: Write immutable generation file (temp -> fsync -> rename -> dir fsync).
	// Existing committed generation, retained history, and state.json remain untouched.
	genPath := filepath.Join(s.dir, next.GenerationFile)
	if err := s.fs.writeAtomic(s.dir, genPath, yamlBytes); err != nil {
		return Status{}, fmt.Errorf("write immutable generation: %w", err)
	}
	if err := s.fs.syncDir(s.dir); err != nil {
		_ = os.Remove(genPath)
		return Status{}, fmt.Errorf("sync data dir after generation write: %w", err)
	}

	// Step 2: Single atomic commit of state.json pointing to the new generation + updated history.
	stateBytes, err := marshalState(next)
	if err != nil {
		_ = os.Remove(genPath)
		return Status{}, err
	}
	statePath := filepath.Join(s.dir, stateFilename)
	if err := s.fs.writeAtomic(s.dir, statePath, stateBytes); err != nil {
		// Commit failed: remove only the uncommitted new generation; old state + history stay intact.
		_ = os.Remove(genPath)
		return Status{}, fmt.Errorf("commit subscription state: %w", err)
	}
	if err := s.fs.syncDir(s.dir); err != nil {
		// state.json rename already occurred on disk; keep in-memory state aligned with on-disk truth.
		s.state = next
		s.hasFile = true
		return Status{}, fmt.Errorf("sync data dir after state commit: %w", err)
	}

	s.state = next
	s.hasFile = true

	// Step 3: Post-commit pruning ONLY of generations no longer referenced by active pointer or history.
	s.cleanupOrphansLocked(s.referencedFilesLocked())

	return s.statusLocked(), nil
}

// Rotate mints a brand-new 256-bit unguessable token via a single atomic state.json commit.
// Preserves active generation and retained publication history.
func (s *Store) Rotate() (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFile {
		return Status{}, ErrNotPublished
	}
	tok, err := generateToken()
	if err != nil {
		return Status{}, fmt.Errorf("generate subscription token: %w", err)
	}
	next := cloneStateDisk(s.state)
	next.Version = 2
	next.Token = tok
	next.Active = true
	next.UpdatedAt = s.now().UTC().Format(time.RFC3339)

	if err := s.commitStateLocked(next); err != nil {
		return Status{}, err
	}
	return s.statusLocked(), nil
}

// Revoke clears the current token and deactivates downloads via a single atomic state.json commit.
// Preserves active generation and retained publication history.
func (s *Store) Revoke() (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFile {
		return s.statusLocked(), nil
	}
	next := cloneStateDisk(s.state)
	next.Version = 2
	next.Token = ""
	next.Active = false
	next.UpdatedAt = s.now().UTC().Format(time.RFC3339)

	if err := s.commitStateLocked(next); err != nil {
		return Status{}, err
	}
	return s.statusLocked(), nil
}

// ReadPublished returns the exact committed active YAML and metadata for authenticated
// admin callers (never includes download token).
func (s *Store) ReadPublished() (PublishedContent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if !s.hasFile || s.state.GenerationFile == "" {
		return PublishedContent{}, ErrNotPublished
	}
	data, err := s.readAndVerifyFileLocked(s.state.GenerationFile, s.state.SizeBytes, s.state.SHA256, HardMaxReadBytes)
	if err != nil {
		return PublishedContent{}, err
	}
	return PublishedContent{
		Config:      string(data),
		Name:        s.state.Name,
		Revision:    s.state.Revision,
		PublishedAt: s.state.PublishedAt,
		UpdatedAt:   s.state.UpdatedAt,
		SizeBytes:   s.state.SizeBytes,
		SHA256:      s.state.SHA256,
		Current:     true,
	}, nil
}

// ReadRevision returns the exact integrity-checked YAML and metadata for a specific
// retained revision (admin-only). Never modifies active state, pointer, or token.
func (s *Store) ReadRevision(revision int, maxBytes int64) (PublishedContent, error) {
	if revision <= 0 {
		return PublishedContent{}, ErrRevisionNotFound
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, entry := range s.state.History {
		if entry.Revision != revision {
			continue
		}
		data, err := s.readAndVerifyFileLocked(entry.GenerationFile, entry.SizeBytes, entry.SHA256, maxBytes)
		if err != nil {
			return PublishedContent{}, err
		}
		return PublishedContent{
			Config:      string(data),
			Name:        entry.Name,
			Revision:    entry.Revision,
			PublishedAt: entry.PublishedAt,
			UpdatedAt:   entry.PublishedAt,
			SizeBytes:   entry.SizeBytes,
			SHA256:      entry.SHA256,
			Current:     s.hasFile && entry.Revision == s.state.Revision && entry.GenerationFile == s.state.GenerationFile,
		}, nil
	}
	return PublishedContent{}, ErrRevisionNotFound
}

// ReadForToken verifies the supplied token in constant time and returns the
// integrity-checked exact verbatim bytes of the active committed YAML generation.
func (s *Store) ReadForToken(candidate string) ([]byte, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if !s.hasFile || !s.state.Active || s.state.Token == "" || candidate == "" {
		return nil, "", ErrUnauthorizedToken
	}

	wantHash := sha256.Sum256([]byte(s.state.Token))
	gotHash := sha256.Sum256([]byte(candidate))
	if subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) != 1 {
		return nil, "", ErrUnauthorizedToken
	}

	data, err := s.readAndVerifyFileLocked(s.state.GenerationFile, s.state.SizeBytes, s.state.SHA256, HardMaxReadBytes)
	if err != nil {
		return nil, "", err
	}
	return data, s.state.SHA256, nil
}

func (s *Store) commitStateLocked(next stateDisk) error {
	stateBytes, err := marshalState(next)
	if err != nil {
		return err
	}
	statePath := filepath.Join(s.dir, stateFilename)
	if err := s.fs.writeAtomic(s.dir, statePath, stateBytes); err != nil {
		return fmt.Errorf("commit subscription state: %w", err)
	}
	if err := s.fs.syncDir(s.dir); err != nil {
		s.state = next
		return fmt.Errorf("sync data dir after state commit: %w", err)
	}
	s.state = next
	return nil
}

func (s *Store) referencedFilesLocked() map[string]struct{} {
	keep := make(map[string]struct{}, len(s.state.History)+1)
	if s.state.GenerationFile != "" {
		keep[s.state.GenerationFile] = struct{}{}
	}
	for _, entry := range s.state.History {
		if entry.GenerationFile != "" {
			keep[entry.GenerationFile] = struct{}{}
		}
	}
	return keep
}

func (s *Store) cleanupOrphansLocked(keepFiles map[string]struct{}) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, tmpPrefix) {
			_ = os.Remove(filepath.Join(s.dir, name))
			continue
		}
		if strings.HasPrefix(name, genPrefix) && strings.HasSuffix(name, genSuffix) {
			if _, ok := keepFiles[name]; !ok {
				_ = os.Remove(filepath.Join(s.dir, name))
			}
		}
	}
}

func (s *Store) statusLocked() Status {
	st := Status{
		Published:         s.hasFile,
		Active:            s.hasFile && s.state.Active && s.state.Token != "",
		Name:              s.state.Name,
		BaseURLConfigured: s.baseURL != "",
		PublishedAt:       s.state.PublishedAt,
		UpdatedAt:         s.state.UpdatedAt,
		Revision:          s.state.Revision,
		SizeBytes:         s.state.SizeBytes,
		SHA256:            s.state.SHA256,
	}
	if st.Active {
		st.Path = "/sub/" + s.state.Token
		if s.baseURL != "" {
			st.URL = s.baseURL + st.Path
		} else {
			st.URL = st.Path
		}
	}
	return st
}

func cloneStateDisk(st stateDisk) stateDisk {
	cp := st
	if len(st.History) > 0 {
		cp.History = make([]historyEntryDisk, len(st.History))
		copy(cp.History, st.History)
	}
	return cp
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func marshalState(st stateDisk) ([]byte, error) {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal subscription state: %w", err)
	}
	return append(b, '\n'), nil
}

func generateToken() (string, error) {
	buf := make([]byte, 32) // 256 bits of entropy
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func atomicWriteFile(dir, targetPath string, data []byte) error {
	f, err := os.CreateTemp(dir, tmpPrefix+"*.tmp")
	if err != nil {
		return err
	}
	tmpPath := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func syncDirectory(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
