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
	"testing"
)

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config", "settings.json")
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

	if _, err := NewStore("  "); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("NewStore(empty) error = %v, want %v", err, ErrInvalidPath)
	}
}

func TestStore_FillsMissingDefaults(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	writeTestFile(t, path, []byte(`{"version":1,"ui":{"theme":"nord"}}`))

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	defaults := Default()
	if got.UI.Theme != "nord" || got.UI.ColorScheme != defaults.UI.ColorScheme ||
		got.Terminal.FontSize != defaults.Terminal.FontSize ||
		got.Behavior.SFTPConcurrency != defaults.Behavior.SFTPConcurrency ||
		got.Advanced.LogLevel != defaults.Advanced.LogLevel {
		t.Fatalf("defaults were not filled: %+v", got)
	}
	if got.AI.PreviewBeforeSend != defaults.AI.PreviewBeforeSend ||
		got.AI.ContextLines != defaults.AI.ContextLines ||
		got.AI.ApprovalMode != defaults.AI.ApprovalMode ||
		got.AI.AllowCommandExecution != defaults.AI.AllowCommandExecution {
		t.Fatalf("AI defaults were not filled: %+v", got.AI)
	}
}

func TestStore_LoadMissingAndSave(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	if store.Path() != path {
		t.Fatalf("Path() = %q, want %q", store.Path(), path)
	}

	got, status, err := store.LoadWithStatus()
	if err != nil || status != StatusDefaultCreated {
		t.Fatalf("LoadWithStatus() = %+v, %v, %v", got, status, err)
	}
	if !equalSettings(got, Default()) {
		t.Fatalf("Load() = %+v, want defaults", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load() created the file: %v", err)
	}

	want := Default()
	want.UI.Theme = "nord"
	want.Terminal.FontSize = 18
	want.Behavior.AutoLockMinutes = 0
	want.Keybindings = map[string]string{"Ctrl+Alt+T": "newTab"}

	if err := store.Save(want); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %o, want 600", mode)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if mode := dirInfo.Mode().Perm(); mode != 0o700 {
		t.Fatalf("directory mode = %o, want 700", mode)
	}

	loaded, status, err := store.LoadWithStatus()
	if err != nil || status != StatusLoaded {
		t.Fatalf("LoadWithStatus() status=%v err=%v", status, err)
	}
	if !equalSettings(loaded, want) {
		t.Fatalf("Load() = %+v, want %+v", loaded, want)
	}
}

func equalSettings(a, b Settings) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	if err != nil {
		return false
	}
	return bytes.Equal(left, right)
}

func TestStore_SaveValidation(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	if err := store.Save(Default()); err != nil {
		t.Fatalf("Save(default) error = %v", err)
	}
	before, err := os.ReadFile(path) //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}

	invalid := Default()
	invalid.Terminal.FontSize = 0
	if err := store.Save(invalid); !errors.Is(err, ErrInvalidFontSize) {
		t.Fatalf("Save(invalid) error = %v, want %v", err, ErrInvalidFontSize)
	}
	after, err := os.ReadFile(path) //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("Save(invalid) modified the file")
	}
}

func TestStore_Reset(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	changed := Default()
	changed.UI.Theme = "dracula"
	if err := store.Save(changed); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if err := store.Reset(); err != nil {
		t.Fatalf("Reset() error = %v", err)
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.UI.Theme != Default().UI.Theme {
		t.Fatalf("Theme = %q after Reset()", got.UI.Theme)
	}
}

func TestStore_RecoversCorruptFile(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	broken := []byte("{not json")
	writeTestFile(t, path, broken)

	got, status, err := store.LoadWithStatus()
	if !errors.Is(err, ErrCorrupt) || status != StatusRecovered {
		t.Fatalf("LoadWithStatus() status=%v err=%v", status, err)
	}
	if !equalSettings(got, Default()) {
		t.Fatalf("Load() = %+v, want defaults", got)
	}

	backup, err := os.ReadFile(path + ".bak") //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("ReadFile(backup) error = %v", err)
	}
	if !bytes.Equal(backup, broken) {
		t.Fatalf("backup = %q", backup)
	}
}

func TestStore_RecoversInvalidSettings(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	invalid := Default()
	invalid.Terminal.FontSize = 7
	data, err := json.Marshal(invalid)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	writeTestFile(t, path, data)

	_, status, err := store.LoadWithStatus()
	if !errors.Is(err, ErrCorrupt) || status != StatusRecovered {
		t.Fatalf("LoadWithStatus() status=%v err=%v", status, err)
	}
}

func TestStore_RejectsFutureVersion(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	future := Default()
	future.Version = CurrentVersion + 1
	data, err := json.Marshal(future)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	writeTestFile(t, path, data)

	if _, _, err := store.LoadWithStatus(); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("LoadWithStatus() error = %v, want %v", err, ErrUnsupportedVersion)
	}
	if _, err := os.Stat(path + ".bak"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("future version was backed up as corrupt")
	}
}

func TestStore_MigratesOldVersion(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	old := Default()
	old.Version = 0
	old.UI.Theme = "nord"
	old.Terminal.FontSize = 16
	old.Behavior.AutoLockMinutes = 30
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	writeTestFile(t, path, data)

	got, status, err := store.LoadWithStatus()
	if err != nil || status != StatusMigrated {
		t.Fatalf("LoadWithStatus() status=%v err=%v", status, err)
	}
	if got.Version != CurrentVersion || got.UI.Theme != "nord" || got.Terminal.FontSize != 16 ||
		got.Behavior.AutoLockMinutes != 30 {
		t.Fatalf("migrated settings = %+v", got)
	}
}

func TestStore_MigrationFailure(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	data := []byte(`{"version":-1}`)
	writeTestFile(t, path, data)

	_, status, err := store.LoadWithStatus()
	if !errors.Is(err, ErrCorrupt) || status != StatusRecovered {
		t.Fatalf("LoadWithStatus() status=%v err=%v", status, err)
	}
}

func TestStore_OversizedFile(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	writeTestFile(t, path, bytes.Repeat([]byte{'x'}, maxFileSize+1))

	_, status, err := store.LoadWithStatus()
	if !errors.Is(err, ErrCorrupt) || status != StatusRecovered {
		t.Fatalf("LoadWithStatus() status=%v err=%v", status, err)
	}
}

func TestStore_DirectoryAsFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	_, status, err := store.LoadWithStatus()
	if !errors.Is(err, ErrCorrupt) || status != StatusRecovered {
		t.Fatalf("LoadWithStatus() status=%v err=%v", status, err)
	}
}

func TestStore_BackupFailure(t *testing.T) {
	t.Parallel()

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil { //nolint:gosec // Test-controlled temporary path.
		t.Fatalf("WriteFile() error = %v", err)
	}
	store, err := NewStore(filepath.Join(blocker, "settings.json"))
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	if _, _, err := store.LoadWithStatus(); err == nil {
		t.Fatal("LoadWithStatus() error = nil for an unreadable path")
	}
	if err := store.Save(Default()); err == nil {
		t.Fatal("Save() error = nil for a blocked path")
	}
}

func TestStore_TrailingData(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	data := append([]byte(`{"version":1}`), []byte(" {}")...)
	writeTestFile(t, path, data)

	_, status, err := store.LoadWithStatus()
	if !errors.Is(err, ErrCorrupt) || status != StatusRecovered {
		t.Fatalf("LoadWithStatus() status=%v err=%v", status, err)
	}
}

func TestStore_ConcurrentSaves(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			settings := Default()
			settings.UI.Theme = strings.Repeat("t", i+1)
			if err := store.Save(settings); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Save() error = %v", err)
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("Load() returned invalid settings: %v", err)
	}
}

func TestSettings_ValidateKeybindings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		bindings map[string]string
	}{
		{name: "too many", bindings: make(map[string]string, maxKeybindings+1)},
		{name: "empty key", bindings: map[string]string{"": "action"}},
		{name: "long key", bindings: map[string]string{strings.Repeat("k", maxBindingKey+1): "action"}},
		{name: "long binding", bindings: map[string]string{"key": strings.Repeat("v", maxBindingVal+1)}},
		{name: "control character", bindings: map[string]string{"key\x00": "action"}},
	}
	for i := 0; i <= maxKeybindings; i++ {
		tests[0].bindings[fmt.Sprintf("key-%03d", i)] = "action"
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			settings := Default()
			settings.Keybindings = tt.bindings
			if err := settings.Validate(); !errors.Is(err, ErrInvalidBinding) {
				t.Fatalf("Validate() error = %v, want %v", err, ErrInvalidBinding)
			}
		})
	}
}

func TestMigrate_PreservesValidValues(t *testing.T) {
	t.Parallel()

	old := Settings{Version: 0}
	migrated, err := migrate(old)
	if err != nil {
		t.Fatalf("migrate() error = %v", err)
	}
	if migrated.Version != CurrentVersion || !equalSettings(migrated, Default()) {
		t.Fatalf("migrate() = %+v, want defaults", migrated)
	}
}
