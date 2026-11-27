// Package fsutil holds small filesystem helpers shared by the app's
// persistence layers.
package fsutil

import (
	"errors"
	"os"
	"runtime"
)

// SyncDir flushes a directory's metadata after an atomic rename so the new
// entry survives a crash. Windows cannot flush directory handles: opening a
// directory yields a GENERIC_READ handle and FlushFileBuffers requires
// GENERIC_WRITE, so the call always fails with ERROR_ACCESS_DENIED. It is a
// no-op there; the file itself is already synced and renamed.
func SyncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}

	d, err := os.Open(dir) //nolint:gosec // The directory is app-controlled.
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()

	if err := d.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return err
	}

	return nil
}
