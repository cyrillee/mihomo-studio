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
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	stateFilename = "state.json"
	genPrefix     = "gen-"
	genSuffix     = ".yaml"
	tmpPrefix     = ".nas-sub-"
)

var (
	// ErrNotPublished is returned when loading or rotating before any config has been published.
	ErrNotPublished = errors.New("no configuration has been published yet")
	// ErrUnauthorizedToken is returned when a download token is missing, invalid, revoked, or rotated out.
	ErrUnauthorizedToken = errors.New("invalid or inactive subscription token")
	// ErrCorruptState is returned when committed metadata or the referenced generation file fails integrity checks.
	ErrCorruptState = errors.New("published subscription failed integrity check")
)

type stateDisk struct {
	Version        int    `json:"version"`
	Token          string `json:"token"`
	Active         bool   `json:"active"`
	GenerationFile string `json:"generationFile,omitempty"`
	PublishedAt    string `json:"publishedAt,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
	Revision       int    `json:"revision"`
	SizeBytes      int    `json:"sizeBytes"`
	SHA256         string `json:"sha256,omitempty"`
}

// Status is the authenticated admin view of the published subscription.
// Token/URL fields are only populated when Active is true and must never be logged.
type Status struct {
	Published         bool   `json:"published"`
	Active            bool   `json:"active"`
	URL               string `json:"url,omitempty"`
	Path              string `json:"path,omitempty"`
	BaseURLConfigured bool   `json:"baseUrlConfigured"`
	PublishedAt       string `json:"publishedAt,omitempty"`
	UpdatedAt         string `json:"updatedAt,omitempty"`
	Revision          int    `json:"revision"`
	SizeBytes         int    `json:"sizeBytes"`
	SHA256            string `json:"sha256,omitempty"`
}

// PublishedContent is returned to authenticated admin callers explicitly loading
// the current published YAML into the visual editor (never includes download token).
type PublishedContent struct {
	Config      string `json:"config"`
	Revision    int    `json:"revision"`
	PublishedAt string `json:"publishedAt,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
	SizeBytes   int    `json:"sizeBytes"`
	SHA256      string `json:"sha256"`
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

// Store provides crash-safe, file-backed persistence using immutable YAML
// generation files (`gen-<rev>-<hash>.yaml`) committed via a single atomic
// pointer file (`state.json`) with file + directory fsync and SHA-256
// integrity verification on load and read.
type Store struct {
	mu      sync.RWMutex
	dir     string
	baseURL string
	state   stateDisk
	hasFile bool
	now     func() time.Time
	fs      fsOps
}

// Open initializes the store against dir, cleans up any orphaned temp or
// uncommitted generation files left by a prior crash, and verifies the
// SHA-256 & size integrity of the committed generation file.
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
			s.cleanupOrphansLocked("")
			return nil
		}
		return fmt.Errorf("read subscription state: %w", err)
	}

	var st stateDisk
	if err := json.Unmarshal(raw, &st); err != nil {
		return fmt.Errorf("%w: parse state.json: %v", ErrCorruptState, err)
	}

	if st.GenerationFile != "" {
		if err := validateGenerationFilename(st.GenerationFile); err != nil {
			return fmt.Errorf("%w: %v", ErrCorruptState, err)
		}
		genPath := filepath.Join(s.dir, st.GenerationFile)
		data, err := os.ReadFile(genPath)
		if err != nil {
			return fmt.Errorf("%w: missing generation %q: %v", ErrCorruptState, st.GenerationFile, err)
		}
		if err := verifyIntegrity(data, st.SizeBytes, st.SHA256); err != nil {
			return fmt.Errorf("%w: %v", ErrCorruptState, err)
		}
		s.hasFile = true
	}

	s.state = st
	// Remove leftover temp files and any uncommitted generation files from a previous crash.
	s.cleanupOrphansLocked(st.GenerationFile)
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
	if len(data) != wantSize {
		return fmt.Errorf("size mismatch: got %d, want %d", len(data), wantSize)
	}
	sum := sha256.Sum256(data)
	gotHex := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotHex, wantSHA256) {
		return fmt.Errorf("sha256 mismatch")
	}
	return nil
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

// Publish writes an immutable generation file (`gen-<rev>-<hash>.yaml`) and
// then atomically commits `state.json` via a single rename + directory fsync.
//
// If writing the generation file OR committing `state.json` fails, the previous
// `state.json` and previous generation file are NEVER touched or overwritten.
func (s *Store) Publish(yamlBytes []byte) (Status, error) {
	if len(yamlBytes) == 0 {
		return Status{}, fmt.Errorf("cannot publish empty YAML")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	nowStr := s.now().UTC().Format(time.RFC3339)
	sum := sha256.Sum256(yamlBytes)
	sumHex := hex.EncodeToString(sum[:])

	next := s.state
	next.Version = 1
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
	next.SizeBytes = len(yamlBytes)
	next.SHA256 = sumHex
	next.GenerationFile = fmt.Sprintf("%s%d-%s%s", genPrefix, next.Revision, sumHex[:16], genSuffix)

	// Step 1: Write immutable generation file (temp -> fsync -> rename -> dir fsync).
	// Existing committed generation and state.json remain completely untouched.
	genPath := filepath.Join(s.dir, next.GenerationFile)
	if err := s.fs.writeAtomic(s.dir, genPath, yamlBytes); err != nil {
		return Status{}, fmt.Errorf("write immutable generation: %w", err)
	}
	if err := s.fs.syncDir(s.dir); err != nil {
		_ = os.Remove(genPath)
		return Status{}, fmt.Errorf("sync data dir after generation write: %w", err)
	}

	// Step 2: Single atomic commit of state.json pointing to the new generation.
	stateBytes, err := marshalState(next)
	if err != nil {
		_ = os.Remove(genPath)
		return Status{}, err
	}
	statePath := filepath.Join(s.dir, stateFilename)
	if err := s.fs.writeAtomic(s.dir, statePath, stateBytes); err != nil {
		// Commit failed: clean up the unreferenced new generation; old generation + state.json are intact.
		_ = os.Remove(genPath)
		return Status{}, fmt.Errorf("commit subscription state: %w", err)
	}
	if err := s.fs.syncDir(s.dir); err != nil {
		// Note: state.json rename already occurred on disk; update in-memory state to match on-disk truth
		// rather than lying about what is live, while still surfacing the durability error.
		s.state = next
		s.hasFile = true
		return Status{}, fmt.Errorf("sync data dir after state commit: %w", err)
	}

	prevGen := s.state.GenerationFile
	s.state = next
	s.hasFile = true

	// Step 3: Post-commit garbage collection of superseded generation files.
	if prevGen != "" && prevGen != next.GenerationFile {
		_ = os.Remove(filepath.Join(s.dir, prevGen))
	}
	s.cleanupOrphansLocked(next.GenerationFile)

	return s.statusLocked(), nil
}

// Rotate mints a brand-new 256-bit unguessable token via a single atomic state.json commit.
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
	next := s.state
	next.Version = 1
	next.Token = tok
	next.Active = true
	next.UpdatedAt = s.now().UTC().Format(time.RFC3339)

	if err := s.commitStateLocked(next); err != nil {
		return Status{}, err
	}
	return s.statusLocked(), nil
}

// Revoke clears the current token and deactivates downloads via a single atomic state.json commit.
func (s *Store) Revoke() (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFile {
		return s.statusLocked(), nil
	}
	next := s.state
	next.Version = 1
	next.Token = ""
	next.Active = false
	next.UpdatedAt = s.now().UTC().Format(time.RFC3339)

	if err := s.commitStateLocked(next); err != nil {
		return Status{}, err
	}
	return s.statusLocked(), nil
}

// ReadPublished returns the exact committed YAML and metadata for authenticated
// admin callers (used to load the current published config into a second browser).
func (s *Store) ReadPublished() (PublishedContent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if !s.hasFile || s.state.GenerationFile == "" {
		return PublishedContent{}, ErrNotPublished
	}
	data, err := s.readVerifiedLocked()
	if err != nil {
		return PublishedContent{}, err
	}
	return PublishedContent{
		Config:      string(data),
		Revision:    s.state.Revision,
		PublishedAt: s.state.PublishedAt,
		UpdatedAt:   s.state.UpdatedAt,
		SizeBytes:   s.state.SizeBytes,
		SHA256:      s.state.SHA256,
	}, nil
}

// ReadForToken verifies the supplied token in constant time and returns the
// integrity-checked exact verbatim bytes of the committed YAML generation.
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

	data, err := s.readVerifiedLocked()
	if err != nil {
		return nil, "", err
	}
	return data, s.state.SHA256, nil
}

func (s *Store) readVerifiedLocked() ([]byte, error) {
	if err := validateGenerationFilename(s.state.GenerationFile); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptState, err)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, s.state.GenerationFile))
	if err != nil {
		return nil, fmt.Errorf("read committed generation: %w", err)
	}
	if err := verifyIntegrity(data, s.state.SizeBytes, s.state.SHA256); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptState, err)
	}
	return data, nil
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

func (s *Store) cleanupOrphansLocked(keepGen string) {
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
		if strings.HasPrefix(name, genPrefix) && strings.HasSuffix(name, genSuffix) && name != keepGen {
			_ = os.Remove(filepath.Join(s.dir, name))
		}
	}
}

func (s *Store) statusLocked() Status {
	st := Status{
		Published:         s.hasFile,
		Active:            s.hasFile && s.state.Active && s.state.Token != "",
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
	defer func() { _ = d.Close() }()
	return d.Sync()
}
