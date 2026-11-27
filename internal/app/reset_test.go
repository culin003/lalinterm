package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServiceVaultReset(t *testing.T) {
	configDir := filepath.Join(t.TempDir(), "config")
	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})
	if err := service.VaultCreate("old-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	if _, err := service.HostCreate(HostInput{
		Name: "old-host", Addr: "127.0.0.1", User: "user", Password: "secret",
	}); err != nil {
		t.Fatalf("HostCreate() error = %v", err)
	}

	backup, err := service.VaultReset("new-password")
	if err != nil {
		t.Fatalf("VaultReset() error = %v", err)
	}
	if backup == "" {
		t.Fatal("VaultReset() returned an empty backup name")
	}

	// 旧数据全部进入备份目录，包括重置前的审计记录。
	for _, name := range []string{"vault.bin", "audit.jsonl"} {
		if _, err := os.Stat(filepath.Join(configDir, backup, name)); err != nil {
			t.Fatalf("backup missing %s: %v", name, err)
		}
	}
	oldAudit, err := os.ReadFile(filepath.Join(configDir, backup, "audit.jsonl")) //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("read backup audit: %v", err)
	}
	if !strings.Contains(string(oldAudit), `"vault_reset"`) || !strings.Contains(string(oldAudit), "requested") {
		t.Fatalf("backup audit missing reset request event: %s", oldAudit)
	}

	// 新审计日志记录完成事件并指向备份目录。
	newAudit, err := os.ReadFile(filepath.Join(configDir, "audit.jsonl")) //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("read new audit: %v", err)
	}
	if !strings.Contains(string(newAudit), "completed backup="+backup) {
		t.Fatalf("new audit missing completed event: %s", newAudit)
	}

	// 全新仓库里没有任何旧主机。
	hosts, err := service.HostList()
	if err != nil {
		t.Fatalf("HostList() error = %v", err)
	}
	if len(hosts) != 0 {
		t.Fatalf("HostList() = %d hosts, want 0", len(hosts))
	}

	// 旧密码失效，新密码可用。
	service.VaultLock()
	if err := service.VaultUnlock("old-password"); err == nil {
		t.Fatal("VaultUnlock(old-password) succeeded after reset")
	}
	if err := service.VaultUnlock("new-password"); err != nil {
		t.Fatalf("VaultUnlock(new-password) error = %v", err)
	}
}

func TestServiceVaultResetRejectsInvalidPassword(t *testing.T) {
	configDir := filepath.Join(t.TempDir(), "config")
	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: configDir})
	if err := service.VaultCreate("old-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}

	if _, err := service.VaultReset(""); err == nil {
		t.Fatal("VaultReset(\"\") succeeded, want error")
	}
	if _, err := service.VaultReset(strings.Repeat("x", 1025)); err == nil {
		t.Fatal("VaultReset(too long) succeeded, want error")
	}

	// 无效输入不得移动任何文件。
	if _, err := os.Stat(filepath.Join(configDir, "vault.bin")); err != nil {
		t.Fatalf("vault.bin missing after rejected reset: %v", err)
	}
	service.VaultLock()
	if err := service.VaultUnlock("old-password"); err != nil {
		t.Fatalf("VaultUnlock(old-password) error = %v", err)
	}
}

func TestBackupConfigDirSkipsDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "vault.bin"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(dir, "backup-20200101-000000")
	if err := os.Mkdir(previous, 0o700); err != nil {
		t.Fatal(err)
	}

	// 与已有备份目录同名时必须自动追加序号，而不是复用或覆盖它。
	backup, err := backupConfigDir(dir, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("backupConfigDir() error = %v", err)
	}
	if backup != "backup-20200101-000000-2" {
		t.Fatalf("backupConfigDir() = %q, want backup-20200101-000000-2", backup)
	}
	if _, err := os.Stat(filepath.Join(dir, backup, "vault.bin")); err != nil {
		t.Fatalf("vault.bin not moved into backup: %v", err)
	}
	if _, err := os.Stat(previous); err != nil {
		t.Fatalf("previous backup directory was moved: %v", err)
	}
}
