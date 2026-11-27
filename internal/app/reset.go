package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cooper/lalinterm/internal/audit"
	"github.com/cooper/lalinterm/internal/vault"
)

// resetBackupPrefix names the directory that holds a reset's old data.
const resetBackupPrefix = "backup-"

// VaultReset discards the current vault and starts over with newPassword.
//
// The order is deliberate: the reset is written to the audit log first, every
// existing file in the config directory is then moved into a timestamped
// backup subdirectory, and only then is a brand new empty vault created. The
// old master password never unlocks anything again, but the old files are
// preserved for manual recovery. The returned value is the backup directory
// name relative to the config directory (empty when there was nothing to back
// up).
func (s *Service) VaultReset(newPassword string) (string, error) {
	if s.configDir == "" {
		return "", errors.New("app: config directory is not configured")
	}
	if strings.TrimSpace(newPassword) == "" {
		return "", errors.New("app: password is required")
	}
	if err := vault.ValidatePassword(newPassword); err != nil {
		return "", err
	}

	// 先记录重置日志，再做任何破坏性操作。该日志随后会随旧数据一起进入备份。
	if err := s.appendAuditEvent("vault_reset", "requested"); err != nil {
		return "", fmt.Errorf("app: record reset audit: %w", err)
	}

	// 关闭会话、MCP 与当前仓库，释放所有文件句柄后再迁移文件。
	s.rt.close()

	backupName, err := backupConfigDir(s.configDir, time.Now())
	if err != nil {
		return "", err
	}

	if err := s.rt.initialize(newPassword); err != nil {
		// 初始化失败时把旧文件放回原位，避免用户既丢了密码又看不到旧数据。
		if backupName != "" {
			if restoreErr := restoreBackup(s.configDir, backupName); restoreErr != nil {
				return backupName, fmt.Errorf(
					"app: initialize vault after reset: %w (restore backup: %w)", err, restoreErr)
			}
		}
		return "", fmt.Errorf("app: initialize vault after reset: %w", err)
	}

	if err := s.appendAuditEvent("vault_reset", "completed backup="+backupName); err != nil {
		return backupName, fmt.Errorf("app: record reset audit: %w", err)
	}
	return backupName, nil
}

// appendAuditEvent writes one user event to the active audit log.
func (s *Service) appendAuditEvent(action, result string) error {
	store, err := audit.NewStore(audit.Options{Path: filepath.Join(s.configDir, "audit.jsonl")})
	if err != nil {
		return err
	}
	return store.Append(audit.Event{Actor: audit.ActorUser, Action: action, Result: result})
}

// backupConfigDir moves every regular file in dir into a new timestamped
// backup subdirectory and returns its name. Directories (previous backups)
// are left untouched. It returns "" when there was nothing to move.
func backupConfigDir(dir string, now time.Time) (string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("app: read config dir: %w", err)
	}

	name := resetBackupPrefix + now.Format("20060102-150405")
	backupPath := filepath.Join(dir, name)
	for i := 2; ; i++ {
		_, statErr := os.Stat(backupPath)
		if errors.Is(statErr, os.ErrNotExist) {
			break
		}
		if statErr != nil {
			return "", fmt.Errorf("app: inspect backup dir: %w", statErr)
		}
		name = fmt.Sprintf("%s%s-%d", resetBackupPrefix, now.Format("20060102-150405"), i)
		backupPath = filepath.Join(dir, name)
	}

	if err := os.Mkdir(backupPath, 0o700); err != nil {
		return "", fmt.Errorf("app: create backup dir: %w", err)
	}

	moved := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		src := filepath.Join(dir, entry.Name())
		dst := filepath.Join(backupPath, entry.Name())
		if err := os.Rename(src, dst); err != nil {
			return name, fmt.Errorf("app: move %s into backup: %w", entry.Name(), err)
		}
		moved++
	}

	if moved == 0 {
		_ = os.Remove(backupPath)
		return "", nil
	}
	return name, nil
}

// restoreBackup moves a backup's files back into dir, discarding any new files
// that a failed re-initialization may have written in their place.
func restoreBackup(dir, name string) error {
	backupPath := filepath.Join(dir, name)
	entries, err := os.ReadDir(backupPath)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		dst := filepath.Join(dir, entry.Name())
		_ = os.Remove(dst)
		if err := os.Rename(filepath.Join(backupPath, entry.Name()), dst); err != nil {
			return err
		}
	}
	return os.Remove(backupPath)
}
