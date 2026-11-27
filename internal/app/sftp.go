package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/connection"
	remotesftp "github.com/cooper/lalinterm/internal/sftp"
)

const maxRemotePathLen = 4096

// underlyingSSHClient unwraps a pooled client. Jump/tunnel connections are
// wrapped so closing them releases every hop; direct clients are already
// *ssh.Client. Both shapes must work for SFTP.
func underlyingSSHClient(client connection.Client) (*ssh.Client, error) {
	switch value := client.(type) {
	case *ssh.Client:
		if value != nil {
			return value, nil
		}
	case interface{ SSHClient() *ssh.Client }:
		if raw := value.SSHClient(); raw != nil {
			return raw, nil
		}
	}
	return nil, errors.New("app: SFTP requires a direct SSH client")
}

// remoteSession holds one borrowed SSH connection plus its SFTP subsystem.
type remoteSession struct {
	fs      *remotesftp.RemoteFS
	release func()
}

func (r *remoteSession) Close() {
	_ = r.fs.Close()
	r.release()
}

// remoteSession acquires a connection for hostID and opens its SFTP subsystem.
// The caller must Close it exactly once.
func (s *Service) remoteSession(hostID string) (*remoteSession, error) {
	s.rt.mu.RLock()
	hosts, manager := s.rt.hosts, s.rt.conns
	s.rt.mu.RUnlock()
	if hosts == nil || manager == nil {
		return nil, errors.New("app: vault is locked")
	}

	record, err := hosts.Get(context.Background(), hostID)
	if err != nil {
		return nil, err
	}
	target := connection.Target{
		HostID:  hostID,
		Addr:    net.JoinHostPort(record.Addr, fmt.Sprint(record.Port)),
		User:    record.User,
		JumpIDs: append([]string(nil), record.JumpIDs...),
	}

	ctx := context.Background()
	lease, err := manager.Acquire(ctx, target)
	if err != nil {
		return nil, err
	}
	sshClient, err := underlyingSSHClient(lease.Client())
	if err != nil {
		lease.Release()
		return nil, err
	}
	client, err := remotesftp.NewRemoteClient(sshClient)
	if err != nil {
		lease.Release()
		return nil, err
	}
	return &remoteSession{fs: remotesftp.NewRemoteFS(client), release: lease.Release}, nil
}

func validateRemotePath(value, label string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("app: %s is required", label)
	}
	if len(value) > maxRemotePathLen {
		return fmt.Errorf("app: %s is too long", label)
	}
	if strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("app: %s contains control characters", label)
	}
	cleaned := path.Clean(value)
	if cleaned == "/" || cleaned == "." {
		return fmt.Errorf("app: cannot operate on the root directory")
	}
	return nil
}

// localHome is the directory local file operations are anchored to. It falls
// back to the filesystem root when the environment provides no home.
func localHome() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return string(filepath.Separator)
	}
	return home
}

// localFS returns a filesystem rooted at the user's home directory, so the
// local pane can browse and edit only the user's own files.
func localFS() (*remotesftp.LocalFS, error) {
	return remotesftp.NewLocalFS(localHome())
}

// emitSftpProgress publishes one transfer update to the frontend.
func (s *Service) emitSftpProgress(transferID string, p remotesftp.Progress) {
	s.rt.emit("sftp:progress", SftpProgress{
		ID:    transferID,
		Bytes: p.Bytes,
		Total: p.Total,
		Speed: p.Speed,
		Done:  p.Done,
	})
}

// SftpList lists a remote directory on a saved host. An empty path uses the
// remote working directory.
func (s *Service) SftpList(hostID, path string) ([]remotesftp.Entry, error) {
	session, err := s.remoteSession(hostID)
	if err != nil {
		return nil, err
	}
	defer session.Close()

	ctx := context.Background()
	if path == "" {
		path, err = session.fs.Getwd()
		if err != nil {
			return nil, err
		}
	}
	return remotesftp.List(ctx, session.fs, path, remotesftp.ListOptions{
		Limit: remotesftp.DefaultListLimit,
	})
}

// SftpLocalList lists a local directory for the left pane of a file manager tab.
// An empty path means the current user's home directory. Entry paths are
// absolute inside the home root, matching what the frontend navigates with.
func (s *Service) SftpLocalList(path string) ([]remotesftp.Entry, error) {
	ctx := context.Background()
	home := localHome()
	if strings.TrimSpace(path) == "" {
		path = home
	}
	fs, err := localFS()
	if err != nil {
		return nil, err
	}
	entries, err := remotesftp.List(ctx, fs, path, remotesftp.ListOptions{Limit: remotesftp.DefaultListLimit})
	if err != nil {
		return nil, err
	}
	// 条目路径相对 home 根目录；补成绝对路径，前端用 parentOf() 回上一级时才是完整路径。
	for i := range entries {
		entries[i].Path = filepath.Join(home, entries[i].Path)
	}
	return entries, nil
}

// SftpProgress reports one download progress update to the frontend.
type SftpProgress struct {
	ID    string `json:"id"`
	Bytes int64  `json:"bytes"`
	Total int64  `json:"total"`
	Speed int64  `json:"speed"`
	Done  bool   `json:"done"`
}

// SftpDownload copies a remote file or directory into a local directory.
// Directories are transferred recursively; conflicts never silently overwrite.
// downloadID correlates progress events emitted on "sftp:progress".
func (s *Service) SftpDownload(downloadID, hostID, remotePath, localDir string) (string, error) {
	if err := validateRemotePath(remotePath, "remote path"); err != nil {
		return "", err
	}
	// 空目录回退到用户主目录，与 SftpLocalList 的默认行为一致。
	if strings.TrimSpace(localDir) == "" {
		localDir = localHome()
	}

	session, err := s.remoteSession(hostID)
	if err != nil {
		return "", err
	}
	defer session.Close()

	ctx := context.Background()
	entry, err := session.fs.Stat(ctx, remotePath)
	if err != nil {
		return "", err
	}
	local, err := remotesftp.NewLocalFS(localDir)
	if err != nil {
		return "", err
	}
	name := path.Base(path.Clean(remotePath))
	if name == "." || name == "/" || name == "" {
		return "", errors.New("app: invalid remote file name")
	}
	if err := remotesftp.Transfer(ctx, session.fs, remotePath, local, name,
		remotesftp.TransferOptions{
			Recursive:   entry.IsDir,
			Conflict:    remotesftp.ConflictRename,
			Concurrency: transferConcurrency(s.behaviorSettings().SFTPConcurrency),
			Progress: func(p remotesftp.Progress) {
				s.emitSftpProgress(downloadID, p)
			},
		}); err != nil {
		return "", err
	}
	return filepath.Join(localDir, name), nil
}

// SftpMkdir creates a remote directory (including parents).
func (s *Service) SftpMkdir(hostID, dir string) error {
	if err := validateRemotePath(dir, "path"); err != nil {
		return err
	}
	session, err := s.remoteSession(hostID)
	if err != nil {
		return err
	}
	defer session.Close()
	return session.fs.MkdirAll(context.Background(), dir, 0o755)
}

// SftpRename renames a remote file or directory.
func (s *Service) SftpRename(hostID, oldPath, newPath string) error {
	if err := validateRemotePath(oldPath, "source path"); err != nil {
		return err
	}
	if err := validateRemotePath(newPath, "target path"); err != nil {
		return err
	}
	session, err := s.remoteSession(hostID)
	if err != nil {
		return err
	}
	defer session.Close()
	return session.fs.Rename(context.Background(), oldPath, newPath)
}

// SftpRemove deletes a remote file or directory tree.
func (s *Service) SftpRemove(hostID, target string) error {
	if err := validateRemotePath(target, "path"); err != nil {
		return err
	}
	session, err := s.remoteSession(hostID)
	if err != nil {
		return err
	}
	defer session.Close()
	return remotesftp.RemoveAll(context.Background(), session.fs, target)
}

// SftpUpload copies a local file or directory into a remote directory.
// Directories are transferred recursively; transferID correlates progress events.
func (s *Service) SftpUpload(transferID, hostID, localPath, remoteDir string) (string, error) {
	if err := validateRemotePath(localPath, "local path"); err != nil {
		return "", err
	}
	session, err := s.remoteSession(hostID)
	if err != nil {
		return "", err
	}
	defer session.Close()

	ctx := context.Background()
	if strings.TrimSpace(remoteDir) == "" {
		remoteDir, err = session.fs.Getwd()
		if err != nil {
			return "", err
		}
	}
	if err := validateRemotePath(remoteDir, "remote directory"); err != nil {
		return "", err
	}

	local, err := localFS()
	if err != nil {
		return "", err
	}
	entry, err := local.Stat(ctx, localPath)
	if err != nil {
		return "", err
	}
	name := filepath.Base(filepath.Clean(localPath))
	if name == "." || name == string(filepath.Separator) || name == "" {
		return "", errors.New("app: invalid local file name")
	}
	dest := path.Join(remoteDir, name)
	if err := validateRemotePath(dest, "target path"); err != nil {
		return "", err
	}
	if err := remotesftp.Transfer(ctx, local, localPath, session.fs, dest,
		remotesftp.TransferOptions{
			Recursive:   entry.IsDir,
			Conflict:    remotesftp.ConflictRename,
			Concurrency: transferConcurrency(s.behaviorSettings().SFTPConcurrency),
			Progress: func(p remotesftp.Progress) {
				s.emitSftpProgress(transferID, p)
			},
		}); err != nil {
		return "", err
	}
	return dest, nil
}

// SftpLocalMkdir creates a local directory (including parents).
func (s *Service) SftpLocalMkdir(dir string) error {
	if err := validateRemotePath(dir, "path"); err != nil {
		return err
	}
	fs, err := localFS()
	if err != nil {
		return err
	}
	return fs.MkdirAll(context.Background(), dir, 0o755)
}

// SftpLocalRename renames a local file or directory.
func (s *Service) SftpLocalRename(oldPath, newPath string) error {
	if err := validateRemotePath(oldPath, "source path"); err != nil {
		return err
	}
	if err := validateRemotePath(newPath, "target path"); err != nil {
		return err
	}
	fs, err := localFS()
	if err != nil {
		return err
	}
	return fs.Rename(context.Background(), oldPath, newPath)
}

// SftpLocalRemove deletes a local file or directory tree.
func (s *Service) SftpLocalRemove(target string) error {
	if err := validateRemotePath(target, "path"); err != nil {
		return err
	}
	fs, err := localFS()
	if err != nil {
		return err
	}
	return remotesftp.RemoveAll(context.Background(), fs, target)
}
