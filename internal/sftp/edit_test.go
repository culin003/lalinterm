package sftp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestEditor(t *testing.T, fs FileSystem, maxSize int64) (*Editor, string) {
	t.Helper()

	cacheDir := filepath.Join(t.TempDir(), "edit")
	editor, err := NewEditor(EditorOptions{FS: fs, CacheDir: cacheDir, MaxSize: maxSize})
	if err != nil {
		t.Fatalf("NewEditor() error = %v", err)
	}
	return editor, cacheDir
}

func TestEditor_OpenCheckAndUpload(t *testing.T) {
	t.Parallel()

	remote := newMemFS()
	stamp := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	writeMem(t, remote, "/etc/app.conf", "version=1\n", 0o640)
	_ = remote.Chmod(context.Background(), "/etc/app.conf", 0o640)
	_ = remote.Chtimes(context.Background(), "/etc/app.conf", stamp, stamp)

	editor, _ := newTestEditor(t, remote, MaxEditSize)
	entry, err := editor.Open(context.Background(), "/etc/app.conf", "host-1", false)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if entry.Size != int64(len("version=1\n")) || entry.Hash == "" {
		t.Fatalf("entry = %+v", entry)
	}
	data, err := os.ReadFile(entry.LocalPath) //nolint:gosec // Test-owned cache path.
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(data) != "version=1\n" {
		t.Fatalf("cached content = %q", data)
	}

	unchanged, err := editor.Check(context.Background(), entry)
	if err != nil || !unchanged {
		t.Fatalf("Check() = %v, %v", unchanged, err)
	}

	// Simulate another writer changing the remote file after download.
	writeMem(t, remote, "/etc/app.conf", "version=2\n", 0o640)
	_ = remote.Chtimes(context.Background(), "/etc/app.conf", stamp.Add(time.Hour), stamp.Add(time.Hour))
	unchanged, err = editor.Check(context.Background(), entry)
	if err != nil || unchanged {
		t.Fatalf("Check(changed) = %v, %v", unchanged, err)
	}

	if err := editor.Upload(context.Background(), entry, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("Upload(conflict) error = %v, want %v", err, ErrConflict)
	}
	if err := editor.Upload(context.Background(), entry, true); err != nil {
		t.Fatalf("Upload(overwrite) error = %v", err)
	}
	if got := readMem(t, remote, "/etc/app.conf"); got != "version=1\n" {
		t.Fatalf("remote content = %q", got)
	}
	if err := editor.Upload(context.Background(), entry, false); !errors.Is(err, ErrNotEditing) {
		t.Fatalf("Upload(after release) error = %v", err)
	}
}

func TestEditor_LocksAndRelease(t *testing.T) {
	t.Parallel()

	remote := newMemFS()
	writeMem(t, remote, "/lock.txt", "data", 0o600)
	editor, _ := newTestEditor(t, remote, MaxEditSize)

	entry, err := editor.Open(context.Background(), "/lock.txt", "host", false)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if _, err := editor.Open(context.Background(), "/lock.txt", "host", false); !errors.Is(err, ErrEditLocked) {
		t.Fatalf("Open(again) error = %v, want %v", err, ErrEditLocked)
	}

	editor.Release("/lock.txt")
	if _, err := editor.Open(context.Background(), "/lock.txt", "host", false); err != nil {
		t.Fatalf("Open(after release) error = %v", err)
	}
	_ = entry
}

func TestEditor_BinaryAndSizeLimits(t *testing.T) {
	t.Parallel()

	remote := newMemFS()
	writeMem(t, remote, "/bin.dat", string([]byte{0, 1, 2}), 0o600)
	editor, _ := newTestEditor(t, remote, MaxEditSize)

	if _, err := editor.Open(context.Background(), "/bin.dat", "host", false); !errors.Is(err, ErrBinary) {
		t.Fatalf("Open(binary) error = %v, want %v", err, ErrBinary)
	}
	if _, err := editor.Open(context.Background(), "/bin.dat", "host", true); err != nil {
		t.Fatalf("Open(binary allowed) error = %v", err)
	}

	small, _ := newTestEditor(t, remote, 2)
	if _, err := small.Open(context.Background(), "/bin.dat", "host", true); !errors.Is(err, ErrLimit) {
		t.Fatalf("Open(oversized) error = %v, want %v", err, ErrLimit)
	}

	writeMem(t, remote, "/dir/child", "x", 0o600)
	if _, err := editor.Open(context.Background(), "/dir", "host", false); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Open(directory) error = %v", err)
	}
}

func TestEditor_Cleanup(t *testing.T) {
	t.Parallel()

	remote := newMemFS()
	writeMem(t, remote, "/old.txt", "old", 0o600)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	editor, cacheDir := newTestEditor(t, remote, MaxEditSize)
	editor.now = func() time.Time { return now }

	entry, err := editor.Open(context.Background(), "/old.txt", "host", false)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	old := now.Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(entry.LocalPath, old, old); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	if err := editor.Cleanup(7 * 24 * time.Hour); err != nil {
		t.Fatalf("Cleanup() error = %v", err)
	}
	if _, err := os.Stat(entry.LocalPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old cache file still exists: %v", err)
	}
	if _, err := os.Stat(cacheDir); err != nil {
		t.Fatalf("cache dir disappeared: %v", err)
	}
}

func TestNewEditor_Validation(t *testing.T) {
	t.Parallel()

	if _, err := NewEditor(EditorOptions{}); err == nil {
		t.Fatal("NewEditor() error = nil")
	}
	if _, err := NewEditor(EditorOptions{FS: newMemFS(), CacheDir: "  "}); err == nil {
		t.Fatal("NewEditor(empty cache) error = nil")
	}
}

func TestLocalFS_BoundedOperations(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	fs, err := NewLocalFS(root)
	if err != nil {
		t.Fatalf("NewLocalFS() error = %v", err)
	}
	ctx := context.Background()

	if err := fs.MkdirAll(ctx, "dir/sub", 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	writer, err := fs.Create(ctx, "dir/sub/file.txt", 0o640)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_, _ = writer.Write([]byte("local"))
	_ = writer.Close()

	entry, err := fs.Stat(ctx, "dir/sub/file.txt")
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if entry.Size != 5 || entry.IsDir {
		t.Fatalf("entry = %+v", entry)
	}

	entries, err := fs.ReadDir(ctx, "dir/sub", 16)
	if err != nil || len(entries) != 1 {
		t.Fatalf("ReadDir() = %v, %v", entries, err)
	}

	if err := fs.Rename(ctx, "dir/sub/file.txt", "dir/sub/renamed.txt"); err != nil {
		t.Fatalf("Rename() error = %v", err)
	}
	if _, err := fs.Stat(ctx, "dir/sub/file.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old path still exists: %v", err)
	}
	if err := fs.Chmod(ctx, "dir/sub/renamed.txt", 0o600); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	stamp := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := fs.Chtimes(ctx, "dir/sub/renamed.txt", stamp, stamp); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	if err := fs.Symlink(ctx, "renamed.txt", "dir/sub/link"); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	target, err := fs.ReadLink(ctx, "dir/sub/link")
	if err != nil || target != "renamed.txt" {
		t.Fatalf("ReadLink() = %q, %v", target, err)
	}
	if err := fs.Remove(ctx, "dir/sub/link"); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}

	if _, err := fs.Create(ctx, "../escape", 0o600); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Create(escape) error = %v, want %v", err, ErrInvalidPath)
	}
	if _, err := fs.Open(ctx, "/etc/passwd"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Open(outside root) error = %v", err)
	}
	if _, err := fs.ReadDir(ctx, "dir/sub", MaxListLimit+1); !errors.Is(err, ErrLimit) {
		t.Fatalf("ReadDir(large limit) error = %v", err)
	}
	if _, err := fs.Stat(ctx, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stat(missing) error = %v", err)
	}
}

func TestLooksBinary(t *testing.T) {
	t.Parallel()

	if !looksBinary([]byte{65, 0, 66}) {
		t.Fatal("looksBinary() = false for NUL byte")
	}
	if looksBinary([]byte(strings.Repeat("a", 512))) {
		t.Fatal("looksBinary() = true for text")
	}
}
