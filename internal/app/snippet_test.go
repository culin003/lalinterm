package app

import (
	"path/filepath"
	"testing"

	"github.com/cooper/lalinterm/internal/policy"
	"github.com/cooper/lalinterm/internal/snippet"
)

func TestService_SnippetCRUD(t *testing.T) {
	t.Parallel()

	configDir := filepath.Join(t.TempDir(), "config")
	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})

	// Snippet management is plaintext and works while the vault is locked.
	created, err := service.SnippetCreate(snippet.Snippet{
		Name: "Disk usage",
		Body: "df -h ${path:-/}",
		Variables: []snippet.Var{
			{Name: "path", Default: "/", Required: true},
		},
	})
	if err != nil {
		t.Fatalf("SnippetCreate() error = %v", err)
	}
	if created.ID == "" {
		t.Fatal("SnippetCreate() did not assign an ID")
	}

	list, err := service.SnippetList()
	if err != nil {
		t.Fatalf("SnippetList() error = %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("SnippetList() = %+v", list)
	}

	created.Name = "Disk usage v2"
	updated, err := service.SnippetUpdate(created)
	if err != nil {
		t.Fatalf("SnippetUpdate() error = %v", err)
	}
	if updated.Name != "Disk usage v2" {
		t.Fatalf("SnippetUpdate() = %+v", updated)
	}

	if err := service.SnippetRecordUse(created.ID); err != nil {
		t.Fatalf("SnippetRecordUse() error = %v", err)
	}

	// Persistence: a fresh service over the same config dir sees the change.
	reloaded := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})
	list, err = reloaded.SnippetList()
	if err != nil {
		t.Fatalf("SnippetList() after reload error = %v", err)
	}
	if len(list) != 1 || list[0].Name != "Disk usage v2" || list[0].UseCount != 1 {
		t.Fatalf("reloaded list = %+v", list)
	}

	if err := service.SnippetDelete(created.ID); err != nil {
		t.Fatalf("SnippetDelete() error = %v", err)
	}
	list, err = service.SnippetList()
	if err != nil {
		t.Fatalf("SnippetList() after delete error = %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("SnippetList() after delete = %+v", list)
	}
}

func TestService_SnippetReorder(t *testing.T) {
	t.Parallel()

	configDir := filepath.Join(t.TempDir(), "config")
	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})

	a, _ := service.SnippetCreate(snippet.Snippet{Name: "a", Body: "true"})
	b, _ := service.SnippetCreate(snippet.Snippet{Name: "b", Body: "true"})

	if err := service.SnippetReorder([]string{b.ID, a.ID}); err != nil {
		t.Fatalf("SnippetReorder() error = %v", err)
	}
	list, err := service.SnippetList()
	if err != nil {
		t.Fatalf("SnippetList() error = %v", err)
	}
	if list[0].Name != "b" || list[1].Name != "a" {
		t.Fatalf("order = %q, %q want b, a", list[0].Name, list[1].Name)
	}
}

func TestService_SnippetCheckCommand(t *testing.T) {
	t.Parallel()

	configDir := filepath.Join(t.TempDir(), "config")
	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})

	// The policy engine is only bound once the vault is unlocked.
	if _, err := service.SnippetCheckCommand("ls"); err == nil {
		t.Fatal("SnippetCheckCommand() while locked error = nil")
	}

	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	t.Cleanup(service.VaultLock)

	cases := []struct {
		body string
		want policy.Decision
	}{
		{"ls -la", policy.DecisionAllow},
		{"systemctl status nginx", policy.DecisionAllow},
		{"rm -rf /", policy.DecisionConfirm},
		{"git reset --hard HEAD~1", policy.DecisionConfirm},
		{"", policy.DecisionDeny},
	}
	for _, tc := range cases {
		got, err := service.SnippetCheckCommand(tc.body)
		if err != nil {
			t.Fatalf("SnippetCheckCommand(%q) error = %v", tc.body, err)
		}
		if got != string(tc.want) {
			t.Fatalf("SnippetCheckCommand(%q) = %q, want %q", tc.body, got, tc.want)
		}
	}
}

func TestService_SnippetExportImportFile(t *testing.T) {
	t.Parallel()

	source := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: filepath.Join(t.TempDir(), "config")})
	created, err := source.SnippetCreate(snippet.Snippet{Name: "df", Body: "df -h"})
	if err != nil {
		t.Fatalf("SnippetCreate() error = %v", err)
	}

	exportPath := filepath.Join(t.TempDir(), "snippets.json")
	if err := source.SnippetExportToFile(exportPath); err != nil {
		t.Fatalf("SnippetExportToFile() error = %v", err)
	}

	target := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: filepath.Join(t.TempDir(), "config")})
	result, err := target.SnippetImportFromFile(exportPath)
	if err != nil {
		t.Fatalf("SnippetImportFromFile() error = %v", err)
	}
	if result.Added != 1 || result.Replaced != 0 {
		t.Fatalf("SnippetImportFromFile() result = %+v, want added 1 replaced 0", result)
	}

	list, err := target.SnippetList()
	if err != nil {
		t.Fatalf("SnippetList() error = %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID || list[0].Body != "df -h" {
		t.Fatalf("imported list = %+v", list)
	}
}

func TestService_SnippetExportImportErrors(t *testing.T) {
	t.Parallel()

	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: filepath.Join(t.TempDir(), "config")})

	if err := service.SnippetExportToFile("  "); err == nil {
		t.Fatal("SnippetExportToFile(empty) error = nil")
	}
	if _, err := service.SnippetImportFromFile("  "); err == nil {
		t.Fatal("SnippetImportFromFile(empty) error = nil")
	}
	if _, err := service.SnippetImportFromFile(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("SnippetImportFromFile(missing file) error = nil")
	}

	unavailable := NewService("v1")
	if err := unavailable.SnippetExportToFile(filepath.Join(t.TempDir(), "x.json")); err == nil {
		t.Fatal("SnippetExportToFile() without config dir error = nil")
	}
	if _, err := unavailable.SnippetImportFromFile(filepath.Join(t.TempDir(), "x.json")); err == nil {
		t.Fatal("SnippetImportFromFile() without config dir error = nil")
	}
}

func TestService_SnippetUnavailableWithoutConfigDir(t *testing.T) {
	t.Parallel()

	service := NewService("v1")
	if _, err := service.SnippetList(); err == nil {
		t.Fatal("SnippetList() error = nil, want configured error")
	}
	if _, err := service.SnippetCreate(snippet.Snippet{Name: "x", Body: "true"}); err == nil {
		t.Fatal("SnippetCreate() error = nil, want configured error")
	}
}
