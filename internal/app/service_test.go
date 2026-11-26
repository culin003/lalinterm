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

func TestService_HostCreateWithJump(t *testing.T) {
	t.Parallel()

	configDir := filepath.Join(t.TempDir(), "config")
	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	t.Cleanup(service.VaultLock)

	jump, err := service.HostCreate(HostInput{
		Name: "jump", Addr: "10.0.0.1", Port: 22, User: "root", Password: "secret",
	})
	if err != nil {
		t.Fatalf("HostCreate(jump) error = %v", err)
	}
	target, err := service.HostCreate(HostInput{
		Name: "target", Addr: "10.0.0.2", Port: 22, User: "root", Password: "secret",
		JumpIDs: []string{" ", jump.ID, jump.ID},
	})
	if err != nil {
		t.Fatalf("HostCreate(target) error = %v", err)
	}
	if len(target.JumpIDs) != 1 || target.JumpIDs[0] != jump.ID {
		t.Fatalf("JumpIDs = %v, want [%s]", target.JumpIDs, jump.ID)
	}

	if _, err := service.HostCreate(HostInput{
		Name: "bad", Addr: "10.0.0.3", User: "root", Password: "secret",
		JumpIDs: []string{"missing-id"},
	}); err == nil {
		t.Fatal("HostCreate(missing jump) error = nil")
	}

	inline, err := service.HostCreate(HostInput{
		Name: "inline-target", Addr: "10.0.0.4", User: "root", Password: "secret",
		Jumps: []JumpInput{{
			Name: "inline-jump", Addr: "10.0.0.5", Port: 2222, User: "jumpuser", Password: "jumpsecret",
		}},
	})
	if err != nil {
		t.Fatalf("HostCreate(inline jump) error = %v", err)
	}
	if len(inline.JumpIDs) != 1 {
		t.Fatalf("inline JumpIDs = %v, want one hop", inline.JumpIDs)
	}
	saved, err := service.HostList()
	if err != nil {
		t.Fatalf("HostList() error = %v", err)
	}
	found := false
	for _, item := range saved {
		if item.ID == inline.JumpIDs[0] {
			found = item.Name == "inline-jump" && item.Addr == "10.0.0.5" &&
				item.Port == 2222 && item.User == "jumpuser"
		}
	}
	if !found {
		t.Fatalf("inline jump host was not saved correctly: %+v", saved)
	}
}

func TestService_HostUpdate(t *testing.T) {
	t.Parallel()

	configDir := filepath.Join(t.TempDir(), "config")
	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	t.Cleanup(service.VaultLock)

	created, err := service.HostCreate(HostInput{
		Name: "orig", Addr: "10.0.0.1", Port: 22, User: "u", Password: "p",
	})
	if err != nil {
		t.Fatalf("HostCreate() error = %v", err)
	}

	// Blank credential fields keep the stored credential.
	edited, err := service.HostUpdate(HostUpdateInput{
		ID: created.ID, Name: "renamed", Addr: "10.0.0.2", Port: 2222, User: "u2",
	})
	if err != nil {
		t.Fatalf("HostUpdate() error = %v", err)
	}
	if edited.Name != "renamed" || edited.Addr != "10.0.0.2" || edited.Port != 2222 || edited.User != "u2" {
		t.Fatalf("HostUpdate() = %+v", edited)
	}
	if edited.AuthID != created.AuthID {
		t.Fatalf("blank credential replaced AuthID: %s -> %s", created.AuthID, edited.AuthID)
	}

	// Providing a password replaces the credential.
	replaced, err := service.HostUpdate(HostUpdateInput{
		ID: created.ID, Name: "renamed", Addr: "10.0.0.2", User: "u2", Password: "new",
	})
	if err != nil {
		t.Fatalf("HostUpdate(password) error = %v", err)
	}
	if replaced.AuthID == created.AuthID {
		t.Fatal("HostUpdate(password) did not replace the credential")
	}

	// A host must not jump through itself.
	if _, err := service.HostUpdate(HostUpdateInput{
		ID: created.ID, Name: "renamed", Addr: "10.0.0.2", User: "u2",
		JumpIDs: []string{created.ID},
	}); err == nil {
		t.Fatal("HostUpdate(self jump) error = nil")
	}
}

func TestService_SettingsThemeDetails(t *testing.T) {
	t.Parallel()

	service := NewService("v1")
	themes := service.SettingsThemeDetails()
	if len(themes) != len(service.SettingsThemes()) {
		t.Fatalf("SettingsThemeDetails() returned %d themes, want %d", len(themes), len(service.SettingsThemes()))
	}
	for i, theme := range themes {
		if len(theme.Tokens) == 0 || theme.ANSI[15] == "" {
			t.Fatalf("theme %d (%s) is incomplete: %+v", i, theme.Name, theme)
		}
	}
	// 返回值是副本，前端修改不应污染内置主题。
	themes[0].Tokens["bg"] = "#000000"
	if service.SettingsThemeDetails()[0].Tokens["bg"] == "#000000" {
		t.Fatal("SettingsThemeDetails() leaked a mutable built-in theme")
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
