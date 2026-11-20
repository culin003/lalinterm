package hostkey

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// writeFileAtomic writes data to a temporary file in the target directory,
// syncs it, and renames it over path. The file is always 0600.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := ensureDir(dir); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".known_hosts-*") //nolint:gosec // The directory is app-controlled.
	if err != nil {
		return fmt.Errorf("hostkey: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("hostkey: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("hostkey: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("hostkey: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("hostkey: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("hostkey: replace known_hosts: %w", err)
	}

	// Persist the rename itself; a crash before this only loses the newest
	// entries, never corrupts the old file.
	dirFile, err := os.Open(dir) //nolint:gosec // The directory is app-controlled.
	if err != nil {
		return fmt.Errorf("hostkey: open directory: %w", err)
	}
	defer func() { _ = dirFile.Close() }()
	if err := dirFile.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return fmt.Errorf("hostkey: sync directory: %w", err)
	}

	return nil
}

func ensureDir(dir string) error {
	info, err := os.Stat(dir)
	switch {
	case err == nil:
		if !info.IsDir() {
			return fmt.Errorf("hostkey: %s is not a directory", dir)
		}
		return nil
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("hostkey: stat directory: %w", err)
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("hostkey: create directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // Directories need the execute bit.
		return fmt.Errorf("hostkey: chmod directory: %w", err)
	}

	return nil
}
