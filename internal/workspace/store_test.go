package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config", "workspace.json")
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	return store, path
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil { //nolint:gosec // Test-controlled temporary path.
		t.Fatalf("WriteFile() error = %v", err)
	}
}

func TestNewStore_InvalidPath(t *testing.T) {
	t.Parallel()

	if _, err := NewStore(" "); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("NewStore() error = %v", err)
	}
}

func TestStore_LoadMissingAndSave(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	if store.Path() != path {
		t.Fatalf("Path() = %q", store.Path())
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load(missing) error = %v", err)
	}
	if len(got.Tabs) != 0 || got.Version != CurrentVersion {
		t.Fatalf("Load(missing) = %+v", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load(missing) created the file: %v", err)
	}

	w := New()
	tab, err := w.AddTab("main", "host-1")
	if err != nil {
		t.Fatalf("AddTab() error = %v", err)
	}
	if _, err := w.SplitPane(tab.ID, tab.Layout.Pane.ID, DirectionHorizontal); err != nil {
		t.Fatalf("SplitPane() error = %v", err)
	}

	if err := store.Save(w); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %o, want 600", mode)
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.Version != w.Version || len(loaded.Tabs) != 1 || loaded.ActiveTabID != tab.ID {
		t.Fatalf("Load() = %+v", loaded)
	}
	if err := loaded.Validate(); err != nil {
		t.Fatalf("loaded.Validate() error = %v", err)
	}
}

func TestStore_TenTabsFourPanes(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	w := New()
	for i := 0; i < 10; i++ {
		tab, err := w.AddTab(fmt.Sprintf("tab-%d", i), fmt.Sprintf("host-%d", i))
		if err != nil {
			t.Fatalf("AddTab() error = %v", err)
		}
		for j := 0; j < 3; j++ {
			ids, err := w.PaneIDs(tab.ID)
			if err != nil {
				t.Fatalf("PaneIDs() error = %v", err)
			}
			if _, err := w.SplitPane(tab.ID, ids[len(ids)-1], DirectionHorizontal); err != nil {
				t.Fatalf("SplitPane() error = %v", err)
			}
		}
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if err := store.Save(w); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if err := loaded.Validate(); err != nil {
		t.Fatalf("loaded.Validate() error = %v", err)
	}
	if len(loaded.Tabs) != 10 {
		t.Fatalf("tabs = %d, want 10", len(loaded.Tabs))
	}
	for _, tab := range loaded.Tabs {
		ids, err := loaded.PaneIDs(tab.ID)
		if err != nil || len(ids) != 4 {
			t.Fatalf("tab %s panes = %v, %v", tab.ID, ids, err)
		}
	}
}

func TestStore_SaveValidation(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	if err := store.Save(New()); err != nil {
		t.Fatalf("Save(empty) error = %v", err)
	}
	before, err := os.ReadFile(path) //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}

	invalid := New()
	invalid.Version = 99
	if err := store.Save(invalid); !errors.Is(err, ErrInvalidWorkspace) {
		t.Fatalf("Save(invalid) error = %v", err)
	}
	after, err := os.ReadFile(path) //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("Save(invalid) modified the file")
	}
}

func TestStore_RecoversCorruptFile(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	broken := []byte("{bad json")
	writeTestFile(t, path, broken)

	got, err := store.Load()
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load() error = %v, want %v", err, ErrCorrupt)
	}
	if len(got.Tabs) != 0 {
		t.Fatalf("Load() = %+v, want empty workspace", got)
	}

	backup, err := os.ReadFile(path + ".bak") //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("ReadFile(backup) error = %v", err)
	}
	if !bytes.Equal(backup, broken) {
		t.Fatalf("backup = %q", backup)
	}
}

func TestStore_RecoversInvalidDocument(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	writeTestFile(t, path, []byte(`{"version":99,"tabs":[]}`))

	if _, err := store.Load(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load() error = %v, want %v", err, ErrCorrupt)
	}
}

func TestStore_RejectsTrailingData(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	writeTestFile(t, path, []byte(`{"version":1,"tabs":[]} {"version":1}`))

	if _, err := store.Load(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load() error = %v, want %v", err, ErrCorrupt)
	}
}

func TestStore_OversizedFile(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	writeTestFile(t, path, bytes.Repeat([]byte{'x'}, maxFileSize+1))

	if _, err := store.Load(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load() error = %v, want %v", err, ErrCorrupt)
	}
}

func TestStore_DirectoryAsFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "workspace.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	if _, err := store.Load(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load() error = %v, want %v", err, ErrCorrupt)
	}
}

func TestStore_WriteFailure(t *testing.T) {
	t.Parallel()

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil { //nolint:gosec // Test-controlled temporary path.
		t.Fatalf("WriteFile() error = %v", err)
	}
	store, err := NewStore(filepath.Join(blocker, "workspace.json"))
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	if err := store.Save(New()); err == nil {
		t.Fatal("Save() error = nil")
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("Load() error = nil")
	}
}

func TestStore_BackupFailure(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "workspace.json")
	writeTestFile(t, settingsPath, []byte("broken"))

	// Make the backup destination a directory so Rename fails.
	if err := os.Mkdir(settingsPath+".bak", 0o700); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	store, err := NewStore(settingsPath)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("Load() error = nil when backup fails")
	}
}
