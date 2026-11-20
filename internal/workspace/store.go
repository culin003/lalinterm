package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const maxFileSize = 1 << 20

var (
	// ErrInvalidPath means no file path was provided.
	ErrInvalidPath = errors.New("workspace: invalid path")
	// ErrCorrupt means workspace.json was invalid and was backed up.
	ErrCorrupt = errors.New("workspace: corrupt file")
)

// Store persists workspace.json atomically.
type Store struct {
	path string
	mu   sync.Mutex
}

// NewStore creates a store for path.
func NewStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, ErrInvalidPath
	}
	return &Store{path: path}, nil
}

// Path returns the document path.
func (s *Store) Path() string {
	return s.path
}

// Load reads the workspace, returning an empty one when no file exists.
func (s *Store) Load() (Workspace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	info, err := os.Stat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return Workspace{}, fmt.Errorf("workspace: stat: %w", err)
	}
	if info.IsDir() || info.Size() > maxFileSize {
		return s.recover(fmt.Errorf("%w: invalid file", ErrCorrupt))
	}

	data, err := os.ReadFile(s.path) //nolint:gosec // Path is app-controlled.
	if err != nil {
		return Workspace{}, fmt.Errorf("workspace: read: %w", err)
	}
	if len(data) > maxFileSize {
		return s.recover(fmt.Errorf("%w: file too large", ErrCorrupt))
	}

	var value Workspace
	if err := decodeDocument(data, &value); err != nil {
		return s.recover(err)
	}
	if err := value.Validate(); err != nil {
		return s.recover(err)
	}

	return value, nil
}

func encodeDocument(value Workspace) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("workspace: marshal: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeDocument(data []byte, value *Workspace) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	if decoder.More() {
		return fmt.Errorf("%w: trailing data", ErrCorrupt)
	}
	return nil
}

func (s *Store) recover(cause error) (Workspace, error) {
	if err := os.Rename(s.path, s.path+".bak"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Workspace{}, fmt.Errorf("workspace: backup: %w", err)
	}
	if !errors.Is(cause, ErrCorrupt) {
		cause = fmt.Errorf("%w: %w", ErrCorrupt, cause)
	}
	return New(), cause
}

// Save validates and atomically writes the workspace.
func (s *Store) Save(value Workspace) error {
	if err := value.Validate(); err != nil {
		return err
	}
	data, err := encodeDocument(value)
	if err != nil {
		return err
	}
	if len(data) > maxFileSize {
		return fmt.Errorf("workspace: document too large")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("workspace: mkdir: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".workspace-*") //nolint:gosec // Directory is app-controlled.
	if err != nil {
		return fmt.Errorf("workspace: create temp: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("workspace: chmod: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("workspace: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("workspace: sync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("workspace: close temp: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("workspace: rename: %w", err)
	}

	dirFile, err := os.Open(dir) //nolint:gosec // Directory is app-controlled.
	if err != nil {
		return fmt.Errorf("workspace: open directory: %w", err)
	}
	defer func() { _ = dirFile.Close() }()
	if err := dirFile.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return fmt.Errorf("workspace: sync directory: %w", err)
	}

	return nil
}
