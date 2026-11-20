package app

import (
	"path/filepath"
	"runtime"
	"testing"

	"go.uber.org/goleak"

	"github.com/cooper/lalinterm/internal/settings"
	"github.com/cooper/lalinterm/internal/workspace"
)

// TestMain fails the package if a test leaves goroutines behind.
func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestService_SettingsPersistence(t *testing.T) {
	t.Parallel()

	configDir := filepath.Join(t.TempDir(), "config")
	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})

	got, err := service.SettingsLoad()
	if err != nil {
		t.Fatalf("SettingsLoad() error = %v", err)
	}
	if got.UI.Theme != settings.Default().UI.Theme {
		t.Fatalf("SettingsLoad() = %+v", got)
	}

	want := settings.Default()
	want.UI.Theme = "nord"
	want.UI.ColorScheme = "dark"
	want.Terminal.FontSize = 16
	if err := service.SettingsSave(want); err != nil {
		t.Fatalf("SettingsSave() error = %v", err)
	}
	again, err := service.SettingsLoad()
	if err != nil {
		t.Fatalf("SettingsLoad() error = %v", err)
	}
	if again.UI.Theme != "nord" || again.Terminal.FontSize != 16 || again.UI.ColorScheme != "dark" {
		t.Fatalf("SettingsLoad() = %+v", again)
	}

	invalid := settings.Default()
	invalid.Terminal.FontSize = 0
	if err := service.SettingsSave(invalid); err == nil {
		t.Fatal("SettingsSave(invalid) error = nil")
	}
	if themes := service.SettingsThemes(); len(themes) == 0 {
		t.Fatal("SettingsThemes() is empty")
	}
}

func TestService_SettingsWithoutConfigDir(t *testing.T) {
	t.Parallel()

	service := NewService("v1")
	got, err := service.SettingsLoad()
	if err != nil || got.Version != settings.CurrentVersion {
		t.Fatalf("SettingsLoad() = %+v, %v", got, err)
	}
	if err := service.SettingsSave(got); err != nil {
		t.Fatalf("SettingsSave() error = %v", err)
	}
	if len(service.SettingsThemes()) == 0 {
		t.Fatal("SettingsThemes() is empty")
	}
}

func TestService_WorkspacePersistence(t *testing.T) {
	t.Parallel()

	configDir := filepath.Join(t.TempDir(), "config")
	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})

	loaded, err := service.WorkspaceLoad()
	if err != nil {
		t.Fatalf("WorkspaceLoad() error = %v", err)
	}
	if len(loaded.Tabs) != 0 {
		t.Fatalf("WorkspaceLoad() = %+v", loaded)
	}

	tab, err := loaded.AddTab("prod", "host-1")
	if err != nil {
		t.Fatalf("AddTab() error = %v", err)
	}
	if err := service.WorkspaceSave(loaded); err != nil {
		t.Fatalf("WorkspaceSave() error = %v", err)
	}

	restored, err := service.WorkspaceLoad()
	if err != nil {
		t.Fatalf("WorkspaceLoad() error = %v", err)
	}
	if len(restored.Tabs) != 1 || restored.Tabs[0].ID != tab.ID {
		t.Fatalf("restored = %+v", restored)
	}
	ids, err := restored.PaneIDs(tab.ID)
	if err != nil {
		t.Fatalf("PaneIDs() error = %v", err)
	}
	for _, id := range ids {
		node, ok := findPaneForTest(restored.Tabs[0].Layout, id)
		if !ok || !node.Disconnected {
			t.Fatalf("pane %s should be disconnected after restart", id)
		}
	}

	invalid := workspace.New()
	invalid.Version = 99
	if err := service.WorkspaceSave(invalid); err == nil {
		t.Fatal("WorkspaceSave(invalid) error = nil")
	}
}

func findPaneForTest(node workspace.LayoutNode, id string) (*workspace.Pane, bool) {
	if node.Pane != nil {
		return node.Pane, node.Pane.ID == id
	}
	for _, child := range node.Children {
		if pane, ok := findPaneForTest(child, id); ok {
			return pane, true
		}
	}
	return nil, false
}

func TestService_WorkspaceWithoutConfigDir(t *testing.T) {
	t.Parallel()

	service := NewService("v1")
	loaded, err := service.WorkspaceLoad()
	if err != nil || len(loaded.Tabs) != 0 {
		t.Fatalf("WorkspaceLoad() = %+v, %v", loaded, err)
	}
	if err := service.WorkspaceSave(loaded); err != nil {
		t.Fatalf("WorkspaceSave() error = %v", err)
	}
}

func TestService_Info_ReturnsBuildMetadata(t *testing.T) {
	t.Parallel()

	service := NewService("v1.2.3")

	got := service.Info()

	if got.Name != "lalinterm" {
		t.Fatalf("Info().Name = %q, want %q", got.Name, "lalinterm")
	}
	if got.Version != "v1.2.3" {
		t.Fatalf("Info().Version = %q, want %q", got.Version, "v1.2.3")
	}
	if got.Platform != runtime.GOOS {
		t.Fatalf("Info().Platform = %q, want %q", got.Platform, runtime.GOOS)
	}
}
