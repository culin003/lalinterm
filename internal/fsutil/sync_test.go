package fsutil_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cooper/lalinterm/internal/fsutil"
)

func TestSyncDirExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := fsutil.SyncDir(dir); err != nil {
		t.Fatalf("SyncDir: %v", err)
	}
}

func TestSyncDirMissing(t *testing.T) {
	err := fsutil.SyncDir(filepath.Join(t.TempDir(), "missing"))
	if runtime.GOOS == "windows" {
		if err != nil {
			t.Fatalf("SyncDir on windows should be a no-op, got %v", err)
		}
		return
	}
	if err == nil {
		t.Fatal("expected error for missing directory")
	}
}
