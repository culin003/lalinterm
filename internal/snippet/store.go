package snippet

import (
	"bytes"
	"crypto/rand"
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
	// schemaVersion is the snippets.json document version.
	schemaVersion = 1
	// maxFileSize bounds snippets.json reads so a corrupt file cannot exhaust
	// memory. The per-snippet and count limits keep the document well below it.
	maxFileSize = MaxDocumentSize
)

var (
	// ErrCorrupt means snippets.json could not be parsed; it was backed up and
	// an empty set returned.
	ErrCorrupt = errors.New("snippet: corrupt snippets file")
	// ErrInvalidPath means no snippets file path was supplied.
	ErrInvalidPath = errors.New("snippet: invalid path")
)

// document is the on-disk shape of snippets.json.
type document struct {
	Version  int       `json:"version"`
	Snippets []Snippet `json:"snippets"`
}

// Store reads and writes snippets.json as plain JSON with bounded reads and
// atomic writes. It is safe for concurrent use. Snippets are never encrypted:
// sensitive bodies are rejected by normalize, not silently persisted.
type Store struct {
	path string
	mu   sync.Mutex
	now  func() time.Time
}

// NewStore creates a store for path. The parent directory is created on the
// first write.
func NewStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, ErrInvalidPath
	}
	return &Store{path: path, now: time.Now}, nil
}

// Path returns the snippets file path.
func (s *Store) Path() string {
	return s.path
}

// List returns every snippet in display order.
func (s *Store) List() ([]Snippet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.readLocked()
	if err != nil {
		return nil, err
	}
	return append([]Snippet(nil), doc.Snippets...), nil
}

// Get returns a single snippet by ID.
func (s *Store) Get(id string) (Snippet, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Snippet{}, fmt.Errorf("%w: id is required", ErrInvalidSnippet)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.readLocked()
	if err != nil {
		return Snippet{}, err
	}
	index := findSnippet(doc.Snippets, id)
	if index < 0 {
		return Snippet{}, ErrNotFound
	}
	return doc.Snippets[index], nil
}

// Create validates and appends a snippet, assigning an ID and timestamps when
// they are missing.
func (s *Store) Create(input Snippet) (Snippet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.readLocked()
	if err != nil {
		return Snippet{}, err
	}
	if len(doc.Snippets) >= MaxSnippets {
		return Snippet{}, ErrTooManySnippets
	}

	input.ID = strings.TrimSpace(input.ID)
	if input.ID == "" {
		id, err := newID()
		if err != nil {
			return Snippet{}, err
		}
		input.ID = id
	}

	normalized, err := normalize(input)
	if err != nil {
		return Snippet{}, err
	}
	if findSnippet(doc.Snippets, normalized.ID) >= 0 {
		return Snippet{}, fmt.Errorf("%w: %q", ErrDuplicateID, normalized.ID)
	}

	now := s.now().Unix()
	normalized.CreatedAt = now
	normalized.UpdatedAt = now
	if normalized.Order == 0 {
		normalized.Order = len(doc.Snippets)
	}

	doc.Snippets = append(doc.Snippets, normalized)
	sortSnippets(doc.Snippets)
	if err := s.writeLocked(doc); err != nil {
		return Snippet{}, err
	}
	return normalized, nil
}

// Update replaces the snippet with the same ID. CreatedAt and UseCount are
// preserved; UpdatedAt is refreshed.
func (s *Store) Update(input Snippet) (Snippet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.readLocked()
	if err != nil {
		return Snippet{}, err
	}

	input.ID = strings.TrimSpace(input.ID)
	if input.ID == "" {
		return Snippet{}, fmt.Errorf("%w: id is required", ErrInvalidSnippet)
	}
	index := findSnippet(doc.Snippets, input.ID)
	if index < 0 {
		return Snippet{}, ErrNotFound
	}

	normalized, err := normalize(input)
	if err != nil {
		return Snippet{}, err
	}
	existing := doc.Snippets[index]
	normalized.CreatedAt = existing.CreatedAt
	normalized.UseCount = existing.UseCount
	normalized.UpdatedAt = s.now().Unix()

	doc.Snippets[index] = normalized
	sortSnippets(doc.Snippets)
	if err := s.writeLocked(doc); err != nil {
		return Snippet{}, err
	}
	return normalized, nil
}

// Delete removes the snippet with the given ID.
func (s *Store) Delete(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidSnippet)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.readLocked()
	if err != nil {
		return err
	}
	index := findSnippet(doc.Snippets, id)
	if index < 0 {
		return ErrNotFound
	}

	doc.Snippets = append(doc.Snippets[:index], doc.Snippets[index+1:]...)
	return s.writeLocked(doc)
}

// RecordUse increments a snippet's use count. It is best-effort from the
// caller's perspective: a failure here must not block insertion.
func (s *Store) RecordUse(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidSnippet)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.readLocked()
	if err != nil {
		return err
	}
	index := findSnippet(doc.Snippets, id)
	if index < 0 {
		return ErrNotFound
	}

	doc.Snippets[index].UseCount++
	return s.writeLocked(doc)
}

// Reorder assigns Order from the given ID sequence, keeping any snippet not
// listed after the reordered ones in their existing relative order.
func (s *Store) Reorder(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.readLocked()
	if err != nil {
		return err
	}

	position := make(map[string]int, len(ids))
	for i, id := range ids {
		position[strings.TrimSpace(id)] = i
	}

	next := len(ids)
	for i := range doc.Snippets {
		if order, ok := position[doc.Snippets[i].ID]; ok {
			doc.Snippets[i].Order = order
			continue
		}
		doc.Snippets[i].Order = next
		next++
	}

	sortSnippets(doc.Snippets)
	return s.writeLocked(doc)
}

// ImportResult reports how an imported document merged into the store.
type ImportResult struct {
	// Added counts snippets appended because their ID was new.
	Added int `json:"added"`
	// Replaced counts snippets whose ID already existed and were overwritten.
	Replaced int `json:"replaced"`
}

// Export returns the whole snippets document as indented JSON, ready to be
// written to a backup file. Snippets are plaintext and never contain
// credentials, so no encryption is applied.
func (s *Store) Export() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.readLocked()
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("snippet: marshal export: %w", err)
	}
	return append(data, '\n'), nil
}

// Import merges a snippets document produced by Export, or a compatible
// hand-authored file, into the store. Every snippet is validated before
// anything is written: an invalid entry leaves the store untouched. Snippets
// whose ID already exists are replaced; the rest are appended, and a snippet
// without an ID is assigned a fresh one.
func (s *Store) Import(data []byte) (ImportResult, error) {
	if len(data) > maxFileSize {
		return ImportResult{}, fmt.Errorf("%w: file exceeds %d bytes", ErrCorrupt, maxFileSize)
	}

	incoming := newDocument()
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(incoming); err != nil {
		return ImportResult{}, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	if decoder.More() {
		return ImportResult{}, fmt.Errorf("%w: trailing data", ErrCorrupt)
	}
	if incoming.Version != schemaVersion {
		return ImportResult{}, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedSchema, incoming.Version, schemaVersion)
	}
	if len(incoming.Snippets) > MaxSnippets {
		return ImportResult{}, ErrTooManySnippets
	}

	now := s.now().Unix()
	prepared := make([]Snippet, 0, len(incoming.Snippets))
	seen := make(map[string]bool, len(incoming.Snippets))
	for _, raw := range incoming.Snippets {
		normalized, err := normalize(raw)
		if err != nil {
			return ImportResult{}, err
		}
		normalized.ID = strings.TrimSpace(normalized.ID)
		if normalized.ID == "" {
			id, err := newID()
			if err != nil {
				return ImportResult{}, err
			}
			normalized.ID = id
		}
		if seen[normalized.ID] {
			return ImportResult{}, fmt.Errorf("%w: %q", ErrDuplicateID, normalized.ID)
		}
		seen[normalized.ID] = true
		if normalized.CreatedAt <= 0 {
			normalized.CreatedAt = now
		}
		if normalized.UpdatedAt <= 0 {
			normalized.UpdatedAt = normalized.CreatedAt
		}
		prepared = append(prepared, normalized)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := s.readLocked()
	if err != nil {
		return ImportResult{}, err
	}

	result := ImportResult{}
	for _, item := range prepared {
		if index := findSnippet(doc.Snippets, item.ID); index >= 0 {
			doc.Snippets[index] = item
			result.Replaced++
			continue
		}
		doc.Snippets = append(doc.Snippets, item)
		result.Added++
	}
	if len(doc.Snippets) > MaxSnippets {
		return ImportResult{}, ErrTooManySnippets
	}

	sortSnippets(doc.Snippets)
	if err := s.writeLocked(doc); err != nil {
		return ImportResult{}, err
	}
	return result, nil
}

// readLocked loads the document, backing up and returning ErrCorrupt when the
// file is unreadable or malformed.
func (s *Store) readLocked() (*document, error) {
	info, err := os.Stat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return newDocument(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("snippet: stat file: %w", err)
	}
	if info.IsDir() || info.Size() > maxFileSize {
		return s.recoverLocked(fmt.Errorf("%w: invalid snippets file", ErrCorrupt))
	}

	data, err := os.ReadFile(s.path) //nolint:gosec // Snippets path is app-controlled.
	if err != nil {
		return nil, fmt.Errorf("snippet: read file: %w", err)
	}
	if len(data) > maxFileSize {
		return s.recoverLocked(fmt.Errorf("%w: file exceeds %d bytes", ErrCorrupt, maxFileSize))
	}

	doc := newDocument()
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(doc); err != nil {
		return s.recoverLocked(fmt.Errorf("%w: %w", ErrCorrupt, err))
	}
	if decoder.More() {
		return s.recoverLocked(fmt.Errorf("%w: trailing data", ErrCorrupt))
	}
	if doc.Version != schemaVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedSchema, doc.Version, schemaVersion)
	}
	if err := doc.validate(); err != nil {
		return s.recoverLocked(err)
	}
	return doc, nil
}

// validate normalizes each snippet in place and rejects a document that cannot
// be repaired without user input.
func (d *document) validate() error {
	if len(d.Snippets) > MaxSnippets {
		return ErrTooManySnippets
	}
	if d.Snippets == nil {
		d.Snippets = []Snippet{}
	}

	seen := make(map[string]bool, len(d.Snippets))
	for i := range d.Snippets {
		normalized, err := normalize(d.Snippets[i])
		if err != nil {
			return err
		}
		if normalized.ID == "" {
			return fmt.Errorf("%w: snippet is missing an id", ErrInvalidSnippet)
		}
		if seen[normalized.ID] {
			return fmt.Errorf("%w: %q", ErrDuplicateID, normalized.ID)
		}
		seen[normalized.ID] = true
		d.Snippets[i] = normalized
	}
	sortSnippets(d.Snippets)
	return nil
}

// recoverLocked renames a corrupt file to a backup and returns an empty set.
func (s *Store) recoverLocked(cause error) (*document, error) {
	if err := os.Rename(s.path, s.path+".bak"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("snippet: back up corrupt file: %w", err)
	}
	if !errors.Is(cause, ErrCorrupt) {
		cause = fmt.Errorf("%w: %w", ErrCorrupt, cause)
	}
	return newDocument(), cause
}

// writeLocked atomically persists the document.
func (s *Store) writeLocked(doc *document) error {
	doc.Version = schemaVersion
	if doc.Snippets == nil {
		doc.Snippets = []Snippet{}
	}

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("snippet: marshal: %w", err)
	}
	data = append(data, '\n')
	if len(data) > maxFileSize {
		return fmt.Errorf("snippet: document exceeds %d bytes", maxFileSize)
	}
	return writeAtomic(s.path, data)
}

func newDocument() *document {
	return &document{Version: schemaVersion, Snippets: []Snippet{}}
}

func findSnippet(items []Snippet, id string) int {
	for i := range items {
		if items[i].ID == id {
			return i
		}
	}
	return -1
}

func newID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("snippet: generate id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// writeAtomic writes data to path via a temp file and rename in the same
// directory, mirroring the settings store so a crash never truncates the file.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("snippet: create directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".snippets-*") //nolint:gosec // Directory is app-controlled.
	if err != nil {
		return fmt.Errorf("snippet: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("snippet: chmod: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("snippet: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("snippet: sync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("snippet: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("snippet: rename: %w", err)
	}

	dirFile, err := os.Open(dir) //nolint:gosec // Directory is app-controlled.
	if err != nil {
		return fmt.Errorf("snippet: open directory: %w", err)
	}
	defer func() { _ = dirFile.Close() }()
	if err := dirFile.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return fmt.Errorf("snippet: sync directory: %w", err)
	}

	return nil
}
