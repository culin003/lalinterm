package sftp

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"testing"
	"time"
)

func writeMem(t *testing.T, fs *memFS, name, data string, mode os.FileMode) {
	t.Helper()

	if err := fs.MkdirAll(context.Background(), path.Dir(name), 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	writer, err := fs.Create(context.Background(), name, mode)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := writer.Write([]byte(data)); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

func readMem(t *testing.T, fs *memFS, name string) string {
	t.Helper()

	reader, err := fs.Open(context.Background(), name)
	if err != nil {
		t.Fatalf("Open(%s) error = %v", name, err)
	}
	defer func() { _ = reader.Close() }()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	return string(data)
}

func TestList_FilterSortAndLimits(t *testing.T) {
	t.Parallel()

	fs := newMemFS()
	for name, data := range map[string]string{
		"zeta.txt":  "1",
		"alpha.log": "2",
		"beta.txt":  "3",
		".hidden":   "4",
	} {
		writeMem(t, fs, "/"+name, data, 0o600)
	}

	ctx := context.Background()
	entries, err := List(ctx, fs, "/", ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name
	}
	if strings.Join(names, ",") != "alpha.log,beta.txt,zeta.txt" {
		t.Fatalf("names = %v", names)
	}

	entries, err = List(ctx, fs, "/", ListOptions{Limit: 10, Filter: "TXT", Descending: true})
	if err != nil {
		t.Fatalf("List(filter) error = %v", err)
	}
	names = names[:0]
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	if strings.Join(names, ",") != "zeta.txt,beta.txt" {
		t.Fatalf("filtered names = %v", names)
	}

	entries, err = List(ctx, fs, "/", ListOptions{Limit: 2, IncludeHidden: true})
	if err != nil {
		t.Fatalf("List(limit) error = %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("limited entries = %d", len(entries))
	}

	if _, err := List(ctx, fs, "/", ListOptions{Limit: MaxListLimit + 1}); !errors.Is(err, ErrLimit) {
		t.Fatalf("List(large limit) error = %v", err)
	}
}

func TestList_SortBySizeAndTime(t *testing.T) {
	t.Parallel()

	fs := newMemFS()
	writeMem(t, fs, "/small", "a", 0o600)
	writeMem(t, fs, "/large", strings.Repeat("x", 100), 0o600)

	entries, err := List(context.Background(), fs, "/", ListOptions{Limit: 10, SortBy: "size", Descending: true})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(entries) != 2 || entries[0].Name != "large" {
		t.Fatalf("entries = %+v", entries)
	}

	entries, err = List(context.Background(), fs, "/", ListOptions{Limit: 10, SortBy: "mod_time"})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestTransfer_File(t *testing.T) {
	t.Parallel()

	source := newMemFS()
	mark := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	writer, err := source.Create(context.Background(), "/src.txt", 0o640)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_, _ = writer.Write([]byte("hello sftp"))
	_ = writer.Close()
	_ = source.Chmod(context.Background(), "/src.txt", 0o640)
	_ = source.Chtimes(context.Background(), "/src.txt", mark, mark)

	destination := newMemFS()
	updates := 0
	err = Transfer(context.Background(), source, "/src.txt", destination, "/dst.txt", TransferOptions{
		PreserveMode:  true,
		PreserveTimes: true,
		Progress:      func(Progress) { updates++ },
	})
	if err != nil {
		t.Fatalf("Transfer() error = %v", err)
	}
	if got := readMem(t, destination, "/dst.txt"); got != "hello sftp" {
		t.Fatalf("content = %q", got)
	}
	if _, err := destination.Stat(context.Background(), "/dst.txt"); err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if updates == 0 {
		t.Fatal("no progress events")
	}
}

func TestTransfer_Recursive(t *testing.T) {
	t.Parallel()

	source := newMemFS()
	writeMem(t, source, "/tree/a.txt", "a", 0o600)
	writeMem(t, source, "/tree/sub/b.txt", "b", 0o600)
	if err := source.Symlink(context.Background(), "/tree/a.txt", "/tree/link"); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}

	destination := newMemFS()
	err := Transfer(context.Background(), source, "/tree", destination, "/out", TransferOptions{Recursive: true})
	if err != nil {
		t.Fatalf("Transfer() error = %v", err)
	}
	if got := readMem(t, destination, "/out/a.txt"); got != "a" {
		t.Fatalf("a.txt = %q", got)
	}
	if got := readMem(t, destination, "/out/sub/b.txt"); got != "b" {
		t.Fatalf("b.txt = %q", got)
	}
	if _, err := destination.Stat(context.Background(), "/out/link"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("symlink was copied: %v", err)
	}

	shallow := newMemFS()
	if err := Transfer(context.Background(), source, "/tree", shallow, "/shallow", TransferOptions{}); err != nil {
		t.Fatalf("Transfer(non-recursive) error = %v", err)
	}
	if _, err := shallow.Stat(context.Background(), "/shallow/a.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("non-recursive transfer copied files")
	}
}

func TestTransfer_Conflicts(t *testing.T) {
	t.Parallel()

	source := newMemFS()
	writeMem(t, source, "/src.txt", "new", 0o600)

	t.Run("skip", func(t *testing.T) {
		t.Parallel()

		dst := newMemFS()
		writeMem(t, dst, "/dst.txt", "old", 0o600)
		err := Transfer(context.Background(), source, "/src.txt", dst, "/dst.txt", TransferOptions{Conflict: ConflictSkip})
		if err != nil {
			t.Fatalf("Transfer() error = %v", err)
		}
		if got := readMem(t, dst, "/dst.txt"); got != "old" {
			t.Fatalf("content = %q", got)
		}
	})

	t.Run("overwrite", func(t *testing.T) {
		t.Parallel()

		dst := newMemFS()
		writeMem(t, dst, "/dst.txt", "old", 0o600)
		if err := Transfer(context.Background(), source, "/src.txt", dst, "/dst.txt", TransferOptions{Conflict: ConflictOverwrite}); err != nil {
			t.Fatalf("Transfer() error = %v", err)
		}
		if got := readMem(t, dst, "/dst.txt"); got != "new" {
			t.Fatalf("content = %q", got)
		}
	})

	t.Run("rename", func(t *testing.T) {
		t.Parallel()

		dst := newMemFS()
		writeMem(t, dst, "/dst.txt", "old", 0o600)
		if err := Transfer(context.Background(), source, "/src.txt", dst, "/dst.txt", TransferOptions{Conflict: ConflictRename}); err != nil {
			t.Fatalf("Transfer() error = %v", err)
		}
		if got := readMem(t, dst, "/dst.txt.conflict-1"); got != "new" {
			t.Fatalf("renamed content = %q", got)
		}
	})

	t.Run("ask", func(t *testing.T) {
		t.Parallel()

		dst := newMemFS()
		writeMem(t, dst, "/dst.txt", "old", 0o600)
		resolved := TransferOptions{Resolver: func(string, Entry) (ConflictPolicy, error) { return ConflictSkip, nil }}
		if err := Transfer(context.Background(), source, "/src.txt", dst, "/dst.txt", resolved); err != nil {
			t.Fatalf("Transfer() error = %v", err)
		}
		if got := readMem(t, dst, "/dst.txt"); got != "old" {
			t.Fatalf("content = %q", got)
		}

		if err := Transfer(context.Background(), source, "/src.txt", dst, "/dst.txt", TransferOptions{}); err == nil {
			t.Fatal("Transfer() error = nil without a resolver")
		}
	})
}

func TestTransfer_ValidationAndCancellation(t *testing.T) {
	t.Parallel()

	source := newMemFS()
	writeMem(t, source, "/src.txt", strings.Repeat("x", 2048), 0o600)
	dst := newMemFS()

	if err := Transfer(context.Background(), source, "/src.txt", dst, "/dst", TransferOptions{Concurrency: 99}); err == nil {
		t.Fatal("Transfer(large concurrency) error = nil")
	}
	if err := Transfer(context.Background(), source, "/src.txt", dst, "/dst", TransferOptions{Conflict: "unknown"}); err == nil {
		t.Fatal("Transfer(unknown policy) error = nil")
	}
	if err := Transfer(context.Background(), source, "/src.txt", dst, "/dst", TransferOptions{MaxFileSize: 10}); !errors.Is(err, ErrLimit) {
		t.Fatalf("Transfer(limit) error = %v", err)
	}
	if err := Transfer(context.Background(), source, "/missing", dst, "/dst", TransferOptions{}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Transfer(missing) error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Transfer(ctx, source, "/src.txt", dst, "/dst", TransferOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Transfer(cancelled) error = %v", err)
	}
}

func TestTransfer_SymlinkAsRoot(t *testing.T) {
	t.Parallel()

	fs := newMemFS()
	writeMem(t, fs, "/target.txt", "x", 0o600)
	if err := fs.Symlink(context.Background(), "/target.txt", "/link"); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}

	err := Transfer(context.Background(), fs, "/link", newMemFS(), "/copy", TransferOptions{})
	if !errors.Is(err, ErrSymlink) {
		t.Fatalf("Transfer(symlink) error = %v, want %v", err, ErrSymlink)
	}
}
