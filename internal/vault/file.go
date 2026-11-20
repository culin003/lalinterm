package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func writeFileAtomic(path string, data []byte, backup bool) error {
	dir := filepath.Dir(path)

	info, statErr := os.Stat(dir)
	createdDir := false
	switch {
	case statErr == nil:
		if !info.IsDir() {
			return fmt.Errorf("vault: create directory: %s is not a directory", dir)
		}
	case errors.Is(statErr, os.ErrNotExist):
		createdDir = true
	default:
		return fmt.Errorf("vault: create directory: %w", statErr)
	}

	if createdDir {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("vault: create directory: %w", err)
		}
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // Directories need the execute bit.
			return fmt.Errorf("vault: secure directory: %w", err)
		}
	}

	tmp, err := os.CreateTemp(dir, ".vault-*") //nolint:gosec // CreateTemp creates the file with 0600.
	if err != nil {
		return fmt.Errorf("vault: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("vault: secure temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("vault: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("vault: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("vault: close temp file: %w", err)
	}

	backedUp := false
	if backup {
		bak := path + ".bak"
		_, statErr := os.Stat(path)
		switch {
		case statErr == nil:
			if err := os.Remove(bak); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("vault: remove old backup: %w", err)
			}
			if err := os.Rename(path, bak); err != nil {
				return fmt.Errorf("vault: rotate backup: %w", err)
			}
			backedUp = true
		case errors.Is(statErr, os.ErrNotExist):
		default:
			return fmt.Errorf("vault: stat vault: %w", statErr)
		}
	}

	if err := os.Rename(tmpName, path); err != nil {
		if backedUp {
			_ = os.Rename(path+".bak", path)
		}
		return fmt.Errorf("vault: replace vault: %w", err)
	}
	cleanup = false

	// Directory fsync is not available on every platform; the file itself is
	// already synced, so a failure here is best-effort.
	if d, err := os.Open(dir); err == nil { //nolint:gosec // dir is the parent of the vault path.
		_ = d.Sync()
		_ = d.Close()
	}

	return nil
}
