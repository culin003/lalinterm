package settings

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

const (
	// maxFileSize bounds settings.json reads so a corrupt file cannot
	// exhaust memory.
	maxFileSize = 1 << 20
	// maxKeybindings bounds the custom keybinding map.
	maxKeybindings = 256
	maxBindingKey  = 128
	maxBindingVal  = 256
)

var (
	// ErrCorrupt means settings.json could not be parsed and defaults were
	// restored from a backup.
	ErrCorrupt = errors.New("settings: corrupt settings file")
	// ErrInvalidPath means no settings file path was supplied.
	ErrInvalidPath = errors.New("settings: invalid path")
	// ErrInvalidBinding means a keybinding entry is too long or invalid.
	ErrInvalidBinding = errors.New("settings: invalid keybinding")
)

// LoadStatus describes how Load obtained its result.
type LoadStatus string

const (
	// StatusLoaded means a valid file was loaded.
	StatusLoaded LoadStatus = "loaded"
	// StatusDefaultCreated means no file existed; defaults were used.
	StatusDefaultCreated LoadStatus = "default"
	// StatusRecovered means a corrupt file was backed up and defaults used.
	StatusRecovered LoadStatus = "recovered"
	// StatusMigrated means an older schema was migrated.
	StatusMigrated LoadStatus = "migrated"
)

// Store reads and writes settings.json with bounded reads and atomic writes.
type Store struct {
	path string
	mu   sync.Mutex
}

// NewStore creates a store for path. The parent directory is created on the
// first Save.
func NewStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, ErrInvalidPath
	}
	return &Store{path: path}, nil
}

// Path returns the settings file path.
func (s *Store) Path() string {
	return s.path
}

// Load returns saved settings or defaults.
func (s *Store) Load() (Settings, error) {
	settings, _, err := s.LoadWithStatus()
	return settings, err
}

// LoadWithStatus also reports whether defaults were substituted.
func (s *Store) LoadWithStatus() (Settings, LoadStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	info, err := os.Stat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), StatusDefaultCreated, nil
	}
	if err != nil {
		return Settings{}, "", fmt.Errorf("settings: stat file: %w", err)
	}
	if info.IsDir() || info.Size() > maxFileSize {
		return s.recover(fmt.Errorf("%w: invalid settings file", ErrCorrupt))
	}

	data, err := os.ReadFile(s.path) //nolint:gosec // Settings path is app-controlled.
	if err != nil {
		return Settings{}, "", fmt.Errorf("settings: read file: %w", err)
	}
	if len(data) > maxFileSize {
		return s.recover(fmt.Errorf("%w: file exceeds %d bytes", ErrCorrupt, maxFileSize))
	}

	return s.decode(data)
}

func (s *Store) decode(data []byte) (Settings, LoadStatus, error) {
	var settings Settings
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&settings); err != nil {
		return s.recover(fmt.Errorf("%w: %w", ErrCorrupt, err))
	}
	if decoder.More() {
		return s.recover(fmt.Errorf("%w: trailing data", ErrCorrupt))
	}

	switch {
	case settings.Version == CurrentVersion:
		if err := settings.Validate(); err != nil {
			return s.recover(err)
		}
		return settings, StatusLoaded, nil
	case settings.Version < CurrentVersion:
		migrated, err := migrate(settings)
		if err != nil {
			return s.recover(err)
		}
		return migrated, StatusMigrated, nil
	default:
		return Settings{}, "", fmt.Errorf("%w: got %d, want %d", ErrUnsupportedVersion, settings.Version, CurrentVersion)
	}
}

func migrate(old Settings) (Settings, error) {
	if old.Version < 0 {
		return Settings{}, fmt.Errorf("%w: negative version %d", ErrUnsupportedVersion, old.Version)
	}

	current := Default()
	if old.UI.Theme != "" {
		current.UI.Theme = old.UI.Theme
	}
	if old.UI.Language != "" {
		current.UI.Language = old.UI.Language
	}
	if old.Terminal.FontFamily != "" {
		current.Terminal.FontFamily = old.Terminal.FontFamily
	}
	if old.Terminal.FontSize > 0 {
		current.Terminal.FontSize = old.Terminal.FontSize
	}
	if old.Terminal.Scrollback > 0 {
		current.Terminal.Scrollback = old.Terminal.Scrollback
	}
	if old.Behavior.AutoLockMinutes > 0 {
		current.Behavior.AutoLockMinutes = old.Behavior.AutoLockMinutes
	}
	if len(old.Keybindings) > 0 {
		current.Keybindings = old.Keybindings
	}
	if err := current.Validate(); err != nil {
		return Settings{}, err
	}

	return current, nil
}

// recover renames a corrupt or invalid file to a backup and returns defaults.
func (s *Store) recover(cause error) (Settings, LoadStatus, error) {
	if err := os.Rename(s.path, s.path+".bak"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Settings{}, "", fmt.Errorf("settings: back up corrupt file: %w", err)
	}
	if !errors.Is(cause, ErrCorrupt) {
		cause = fmt.Errorf("%w: %w", ErrCorrupt, cause)
	}
	return Default(), StatusRecovered, cause
}

// Save validates and atomically writes settings.
func (s *Store) Save(settings Settings) error {
	if err := settings.Validate(); err != nil {
		return err
	}

	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("settings: marshal: %w", err)
	}
	data = append(data, '\n')
	if len(data) > maxFileSize {
		return fmt.Errorf("settings: document exceeds %d bytes", maxFileSize)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(s.path, data)
}

// Reset writes the built-in defaults.
func (s *Store) Reset() error {
	return s.Save(Default())
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("settings: create directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".settings-*") //nolint:gosec // Directory is app-controlled.
	if err != nil {
		return fmt.Errorf("settings: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("settings: chmod: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("settings: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("settings: sync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("settings: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("settings: rename: %w", err)
	}

	dirFile, err := os.Open(dir) //nolint:gosec // Directory is app-controlled.
	if err != nil {
		return fmt.Errorf("settings: open directory: %w", err)
	}
	defer func() { _ = dirFile.Close() }()
	if err := dirFile.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return fmt.Errorf("settings: sync directory: %w", err)
	}

	return nil
}
