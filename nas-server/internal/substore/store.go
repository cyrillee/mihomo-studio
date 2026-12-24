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
	publishedFilename = "published.yaml"
	metaFilename      = "meta.json"
)

var (
	// ErrNotPublished is returned when rotating before any config has been published.
	ErrNotPublished = errors.New("no configuration has been published yet")
	// ErrUnauthorizedToken is returned when a download token is missing, invalid, revoked, or rotated out.
	ErrUnauthorizedToken = errors.New("invalid or inactive subscription token")
)

type metaDisk struct {
	Token       string `json:"token"`
	Active      bool   `json:"active"`
	PublishedAt string `json:"publishedAt,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
	Revision    int    `json:"revision"`
	SizeBytes   int    `json:"sizeBytes"`
	SHA256      string `json:"sha256,omitempty"`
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

// Store provides minimal, file-backed, atomic persistence for a single published
// Mihomo YAML subscription and its unguessable download token.
type Store struct {
	mu      sync.RWMutex
	dir     string
	baseURL string
	meta    metaDisk
	hasFile bool
	now     func() time.Time
}

// Open initializes the store against dir, loading any previously published
// metadata so the subscription URL and content survive container restarts.
func Open(dir, baseURL string) (*Store, error) {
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
	}

	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) loadLocked() error {
	metaPath := filepath.Join(s.dir, metaFilename)
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read subscription metadata: %w", err)
	}

	var m metaDisk
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("parse subscription metadata: %w", err)
	}
	if info, err := os.Stat(filepath.Join(s.dir, publishedFilename)); err == nil && !info.IsDir() {
		s.hasFile = true
	} else {
		// Metadata exists without the YAML file: treat as not published until re-published.
		s.hasFile = false
		m.Active = false
	}
	s.meta = m
	return nil
}

// Status returns the current publication state for the authenticated admin API.
func (s *Store) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statusLocked()
}

// HasPublished reports whether a valid published YAML currently exists on disk.
func (s *Store) HasPublished() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hasFile
}

// Publish atomically persists exact YAML bytes and updates metadata.
// If an active token already exists, it is preserved so OpenClash/Stash URLs stay stable.
// If no active token exists (first publish or after revocation), a fresh 256-bit token is minted.
func (s *Store) Publish(yamlBytes []byte) (Status, error) {
	if len(yamlBytes) == 0 {
		return Status{}, fmt.Errorf("cannot publish empty YAML")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	nowStr := s.now().UTC().Format(time.RFC3339)
	sum := sha256.Sum256(yamlBytes)
	sumHex := hex.EncodeToString(sum[:])

	next := s.meta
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

	metaBytes, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return Status{}, fmt.Errorf("marshal metadata: %w", err)
	}
	metaBytes = append(metaBytes, '\n')

	pubPath := filepath.Join(s.dir, publishedFilename)
	metaPath := filepath.Join(s.dir, metaFilename)

	// Capture existing YAML (if any) so a metadata write failure rolls back cleanly.
	var prevYAML []byte
	hadPrev := s.hasFile
	if hadPrev {
		prevYAML, _ = os.ReadFile(pubPath)
	}

	if err := atomicWriteFile(s.dir, pubPath, yamlBytes); err != nil {
		return Status{}, fmt.Errorf("persist published yaml: %w", err)
	}
	if err := atomicWriteFile(s.dir, metaPath, metaBytes); err != nil {
		if hadPrev && len(prevYAML) > 0 {
			_ = atomicWriteFile(s.dir, pubPath, prevYAML)
		} else if !hadPrev {
			_ = os.Remove(pubPath)
		}
		return Status{}, fmt.Errorf("persist subscription metadata: %w", err)
	}

	s.meta = next
	s.hasFile = true
	return s.statusLocked(), nil
}

// Rotate mints a brand-new 256-bit unguessable token, immediately invalidating the previous token.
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
	next := s.meta
	next.Token = tok
	next.Active = true
	next.UpdatedAt = s.now().UTC().Format(time.RFC3339)

	if err := s.writeMetaLocked(next); err != nil {
		return Status{}, err
	}
	s.meta = next
	return s.statusLocked(), nil
}

// Revoke clears the current token and deactivates the subscription URL immediately.
// The published YAML remains safely on disk so rotating or re-publishing issues a fresh token.
func (s *Store) Revoke() (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFile {
		return s.statusLocked(), nil
	}
	next := s.meta
	next.Token = ""
	next.Active = false
	next.UpdatedAt = s.now().UTC().Format(time.RFC3339)

	if err := s.writeMetaLocked(next); err != nil {
		return Status{}, err
	}
	s.meta = next
	return s.statusLocked(), nil
}

// ReadForToken verifies the supplied token in constant time and returns the
// exact verbatim bytes of the published YAML plus its SHA-256 hex digest.
func (s *Store) ReadForToken(candidate string) ([]byte, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if !s.hasFile || !s.meta.Active || s.meta.Token == "" || candidate == "" {
		return nil, "", ErrUnauthorizedToken
	}

	wantHash := sha256.Sum256([]byte(s.meta.Token))
	gotHash := sha256.Sum256([]byte(candidate))
	if subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) != 1 {
		return nil, "", ErrUnauthorizedToken
	}

	data, err := os.ReadFile(filepath.Join(s.dir, publishedFilename))
	if err != nil {
		return nil, "", fmt.Errorf("read published yaml: %w", err)
	}
	return data, s.meta.SHA256, nil
}

func (s *Store) writeMetaLocked(next metaDisk) error {
	metaBytes, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal metadata: %w", err)
	}
	metaBytes = append(metaBytes, '\n')
	if err := atomicWriteFile(s.dir, filepath.Join(s.dir, metaFilename), metaBytes); err != nil {
		return fmt.Errorf("persist subscription metadata: %w", err)
	}
	return nil
}

func (s *Store) statusLocked() Status {
	st := Status{
		Published:         s.hasFile,
		Active:            s.hasFile && s.meta.Active && s.meta.Token != "",
		BaseURLConfigured: s.baseURL != "",
		PublishedAt:       s.meta.PublishedAt,
		UpdatedAt:         s.meta.UpdatedAt,
		Revision:          s.meta.Revision,
		SizeBytes:         s.meta.SizeBytes,
		SHA256:            s.meta.SHA256,
	}
	if st.Active {
		st.Path = "/sub/" + s.meta.Token
		if s.baseURL != "" {
			st.URL = s.baseURL + st.Path
		} else {
			st.URL = st.Path
		}
	}
	return st
}

func generateToken() (string, error) {
	buf := make([]byte, 32) // 256 bits of entropy
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func atomicWriteFile(dir, targetPath string, data []byte) error {
	f, err := os.CreateTemp(dir, ".nas-sub-*.tmp")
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
