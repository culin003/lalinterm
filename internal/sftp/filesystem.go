// Package sftp implements bounded remote browsing, chunked transfers, and
// conflict-checked remote editing on top of an SSH connection.
package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	pkgsftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	// DefaultListLimit bounds one directory listing.
	DefaultListLimit = 10_000
	// MaxListLimit is the hard cap for a single listing.
	MaxListLimit = 100_000
	// CopyBufferSize is the chunk size used for transfers.
	CopyBufferSize = 64 << 10
	// MaxEditSize is the default file size allowed for remote editing.
	MaxEditSize = 10 << 20
)

var (
	// ErrLimit means a listing or file exceeded its configured limit.
	ErrLimit = errors.New("sftp: limit exceeded")
	// ErrNotFound means a path does not exist.
	ErrNotFound = errors.New("sftp: not found")
	// ErrConflict means the destination or remote file changed.
	ErrConflict = errors.New("sftp: conflict")
	// ErrSymlink means a symlink was skipped by policy.
	ErrSymlink = errors.New("sftp: symlink skipped")
	// ErrInvalidPath means a path was rejected.
	ErrInvalidPath = errors.New("sftp: invalid path")
)

// Entry is a directory entry in either filesystem.
type Entry struct {
	Path    string      `json:"path"`
	Name    string      `json:"name"`
	Mode    os.FileMode `json:"mode"`
	Size    int64       `json:"size"`
	ModTime time.Time   `json:"mod_time"`
	UID     uint32      `json:"uid,omitempty"`
	GID     uint32      `json:"gid,omitempty"`
	IsDir   bool        `json:"is_dir"`
	IsLink  bool        `json:"is_link"`
	LinkTo  string      `json:"link_to,omitempty"`
}

// FileSystem is the subset of file operations used by browsing and transfers.
type FileSystem interface {
	ReadDir(ctx context.Context, dir string, limit int) ([]Entry, error)
	Stat(ctx context.Context, name string) (Entry, error)
	Open(ctx context.Context, name string) (io.ReadCloser, error)
	Create(ctx context.Context, name string, mode os.FileMode) (io.WriteCloser, error)
	MkdirAll(ctx context.Context, name string, mode os.FileMode) error
	Rename(ctx context.Context, oldName, newName string) error
	Remove(ctx context.Context, name string) error
	Chmod(ctx context.Context, name string, mode os.FileMode) error
	Chtimes(ctx context.Context, name string, atime, mtime time.Time) error
	Symlink(ctx context.Context, target, name string) error
	ReadLink(ctx context.Context, name string) (string, error)
	Join(elem ...string) string
}

// NewRemoteClient opens the SFTP subsystem on an SSH client.
func NewRemoteClient(conn *ssh.Client) (*pkgsftp.Client, error) {
	client, err := pkgsftp.NewClient(conn)
	if err != nil {
		return nil, fmt.Errorf("sftp: open subsystem: %w", err)
	}
	return client, nil
}

// RemoteFS adapts *pkgsftp.Client to FileSystem.
type RemoteFS struct {
	client *pkgsftp.Client
}

// NewRemoteFS wraps an SFTP client.
func NewRemoteFS(client *pkgsftp.Client) *RemoteFS {
	return &RemoteFS{client: client}
}

func (r *RemoteFS) ReadDir(ctx context.Context, dir string, limit int) ([]Entry, error) {
	if err := checkLimit(limit); err != nil {
		return nil, err
	}
	infos, err := r.client.ReadDirContext(ctx, dir)
	if err != nil {
		return nil, err
	}
	if len(infos) > limit {
		infos = infos[:limit]
	}

	entries := make([]Entry, 0, len(infos))
	for _, info := range infos {
		entry := entryFromInfo(r.Join(dir, info.Name()), info)
		if info.Mode()&os.ModeSymlink != 0 {
			entry.LinkTo, _ = r.client.ReadLink(r.Join(dir, info.Name()))
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (r *RemoteFS) Stat(ctx context.Context, name string) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	info, err := r.client.Lstat(name)
	if err != nil {
		return Entry{}, err
	}
	return entryFromInfo(name, info), nil
}

func (r *RemoteFS) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r.client.Open(name)
}

func (r *RemoteFS) Create(ctx context.Context, name string, mode os.FileMode) (io.WriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := r.client.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return nil, err
	}
	if err := r.client.Chmod(name, mode); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func (r *RemoteFS) MkdirAll(ctx context.Context, name string, _ os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.client.MkdirAll(name)
}

func (r *RemoteFS) Rename(ctx context.Context, oldName, newName string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.client.Rename(oldName, newName)
}

func (r *RemoteFS) Remove(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// 目录必须用 RemoveDirectory，SFTP 的 REMOVE 只对文件生效。
	if info, err := r.client.Lstat(name); err == nil && info.IsDir() {
		return r.client.RemoveDirectory(name)
	}
	return r.client.Remove(name)
}

// Getwd returns the remote working directory.
func (r *RemoteFS) Getwd() (string, error) {
	return r.client.Getwd()
}

// Close releases the SFTP subsystem.
func (r *RemoteFS) Close() error {
	return r.client.Close()
}

func (r *RemoteFS) Chmod(ctx context.Context, name string, mode os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.client.Chmod(name, mode)
}

func (r *RemoteFS) Chtimes(ctx context.Context, name string, atime, mtime time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.client.Chtimes(name, atime, mtime)
}

func (r *RemoteFS) Symlink(ctx context.Context, target, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.client.Symlink(target, name)
}

func (r *RemoteFS) ReadLink(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return r.client.ReadLink(name)
}

func (r *RemoteFS) Join(elem ...string) string {
	return path.Join(elem...)
}

// LocalFS adapts the local filesystem to FileSystem, confined to root.
type LocalFS struct {
	root string
}

// NewLocalFS creates a local filesystem rooted at root.
func NewLocalFS(root string) (*LocalFS, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return &LocalFS{root: abs}, nil
}

func (l *LocalFS) resolve(name string) (string, error) {
	if !filepath.IsAbs(name) {
		name = filepath.Join(l.root, name)
	}
	clean := filepath.Clean(name)
	rel, err := filepath.Rel(l.root, clean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %s escapes root %s", ErrInvalidPath, name, l.root)
	}
	return clean, nil
}

func (l *LocalFS) ReadDir(ctx context.Context, dir string, limit int) ([]Entry, error) {
	if err := checkLimit(limit); err != nil {
		return nil, err
	}
	resolved, err := l.resolve(dir)
	if err != nil {
		return nil, err
	}
	descriptors, err := os.ReadDir(resolved)
	if err != nil {
		return nil, err
	}
	if len(descriptors) > limit {
		descriptors = descriptors[:limit]
	}

	entries := make([]Entry, 0, len(descriptors))
	for _, descriptor := range descriptors {
		info, err := descriptor.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(resolved, descriptor.Name())
		entry := entryFromInfo(l.relative(full), info)
		if entry.IsLink {
			entry.LinkTo, _ = os.Readlink(full)
		}
		entries = append(entries, entry)
	}
	return entries, ctx.Err()
}

func (l *LocalFS) relative(full string) string {
	rel, err := filepath.Rel(l.root, full)
	if err != nil {
		return full
	}
	return rel
}

func (l *LocalFS) Stat(ctx context.Context, name string) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	resolved, err := l.resolve(name)
	if err != nil {
		return Entry{}, err
	}
	info, err := os.Lstat(resolved)
	if err != nil {
		return Entry{}, err
	}
	return entryFromInfo(l.relative(resolved), info), nil
}

func (l *LocalFS) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved, err := l.resolve(name)
	if err != nil {
		return nil, err
	}
	return os.Open(resolved) //nolint:gosec // Path is confined to the configured root.
}

func (l *LocalFS) Create(ctx context.Context, name string, mode os.FileMode) (io.WriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved, err := l.resolve(name)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(resolved), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(resolved, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode.Perm()) //nolint:gosec // Confined path; caller controls mode.
}

func (l *LocalFS) MkdirAll(ctx context.Context, name string, mode os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resolved, err := l.resolve(name)
	if err != nil {
		return err
	}
	return os.MkdirAll(resolved, mode.Perm())
}

func (l *LocalFS) Rename(ctx context.Context, oldName, newName string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	oldPath, err := l.resolve(oldName)
	if err != nil {
		return err
	}
	newPath, err := l.resolve(newName)
	if err != nil {
		return err
	}
	return os.Rename(oldPath, newPath)
}

func (l *LocalFS) Remove(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resolved, err := l.resolve(name)
	if err != nil {
		return err
	}
	return os.Remove(resolved)
}

func (l *LocalFS) Chmod(ctx context.Context, name string, mode os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resolved, err := l.resolve(name)
	if err != nil {
		return err
	}
	return os.Chmod(resolved, mode.Perm())
}

func (l *LocalFS) Chtimes(ctx context.Context, name string, atime, mtime time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resolved, err := l.resolve(name)
	if err != nil {
		return err
	}
	return os.Chtimes(resolved, atime, mtime)
}

func (l *LocalFS) Symlink(ctx context.Context, target, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resolved, err := l.resolve(name)
	if err != nil {
		return err
	}
	return os.Symlink(target, resolved)
}

func (l *LocalFS) ReadLink(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	resolved, err := l.resolve(name)
	if err != nil {
		return "", err
	}
	return os.Readlink(resolved)
}

func (l *LocalFS) Join(elem ...string) string {
	return filepath.Join(elem...)
}

func entryFromInfo(name string, info os.FileInfo) Entry {
	entry := Entry{
		Path:    name,
		Name:    info.Name(),
		Mode:    info.Mode(),
		Size:    info.Size(),
		ModTime: info.ModTime(),
		IsDir:   info.IsDir(),
		IsLink:  info.Mode()&os.ModeSymlink != 0,
	}
	if stat, ok := info.Sys().(*pkgsftp.FileStat); ok {
		entry.UID = stat.UID
		entry.GID = stat.GID
	}
	return entry
}

func checkLimit(limit int) error {
	if limit < 1 || limit > MaxListLimit {
		return fmt.Errorf("%w: invalid listing limit %d", ErrLimit, limit)
	}
	return nil
}
