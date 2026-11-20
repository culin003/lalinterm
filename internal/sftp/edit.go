package sftp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	// ErrEditLocked means another tab is already editing the remote path.
	ErrEditLocked = errors.New("sftp: file is already being edited")
	// ErrBinary means the file looks binary and needs explicit confirmation.
	ErrBinary = errors.New("sftp: binary file")
	// ErrNotEditing means Upload was called without an active edit lock.
	ErrNotEditing = errors.New("sftp: no active edit for this path")
)

// CacheEntry records the remote state captured when editing began.
type CacheEntry struct {
	RemotePath string      `json:"remote_path"`
	LocalPath  string      `json:"local_path"`
	HostID     string      `json:"host_id"`
	Size       int64       `json:"size"`
	ModTime    time.Time   `json:"mod_time"`
	Hash       string      `json:"hash"`
	Mode       os.FileMode `json:"mode"`
}

// EditorOptions configures an Editor.
type EditorOptions struct {
	FS       FileSystem
	CacheDir string
	MaxSize  int64
	Now      func() time.Time
}

// Editor manages download/edit/upload cycles with conflict detection.
type Editor struct {
	fs       FileSystem
	cacheDir string
	maxSize  int64
	now      func() time.Time

	mu      sync.Mutex
	locked  map[string]struct{}
	entries map[string]CacheEntry
}

// NewEditor creates an editor rooted at cacheDir.
func NewEditor(opts EditorOptions) (*Editor, error) {
	if opts.FS == nil || strings.TrimSpace(opts.CacheDir) == "" {
		return nil, errors.New("sftp: editor needs a filesystem and cache directory")
	}
	if opts.MaxSize <= 0 {
		opts.MaxSize = MaxEditSize
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	return &Editor{
		fs:       opts.FS,
		cacheDir: opts.CacheDir,
		maxSize:  opts.MaxSize,
		now:      opts.Now,
		locked:   make(map[string]struct{}),
		entries:  make(map[string]CacheEntry),
	}, nil
}

// Open downloads a remote file into the cache and records its state.
func (e *Editor) Open(ctx context.Context, remotePath, hostID string, allowBinary bool) (CacheEntry, error) {
	e.mu.Lock()
	if _, exists := e.locked[remotePath]; exists {
		e.mu.Unlock()
		return CacheEntry{}, ErrEditLocked
	}
	e.locked[remotePath] = struct{}{}
	e.mu.Unlock()

	entry, err := e.openLocked(ctx, remotePath, hostID, allowBinary)
	if err != nil {
		e.Release(remotePath)
		return CacheEntry{}, err
	}
	return entry, nil
}

func (e *Editor) openLocked(ctx context.Context, remotePath, hostID string, allowBinary bool) (CacheEntry, error) {
	remote, err := e.fs.Stat(ctx, remotePath)
	if err != nil {
		return CacheEntry{}, err
	}
	if remote.IsDir || remote.IsLink {
		return CacheEntry{}, fmt.Errorf("%w: not a regular file", ErrInvalidPath)
	}
	if remote.Size > e.maxSize {
		return CacheEntry{}, fmt.Errorf("%w: %s is %d bytes", ErrLimit, remotePath, remote.Size)
	}

	base := filepath.Base(remotePath)
	if base == "." || base == string(filepath.Separator) || base == "" {
		return CacheEntry{}, fmt.Errorf("%w: missing basename", ErrInvalidPath)
	}
	sum := sha256.Sum256([]byte(hostID + "\x00" + remotePath))
	dir := filepath.Join(e.cacheDir, hostID, hex.EncodeToString(sum[:8]))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return CacheEntry{}, err
	}
	localPath := filepath.Join(dir, base)
	tmpPath := localPath + ".tmp"

	reader, err := e.fs.Open(ctx, remotePath)
	if err != nil {
		return CacheEntry{}, err
	}
	defer func() { _ = reader.Close() }()

	file, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // Cache file is private.
	if err != nil {
		return CacheEntry{}, err
	}
	hasher := sha256.New()
	limited := io.LimitReader(reader, e.maxSize+1)
	buffer := make([]byte, CopyBufferSize)
	if _, err := io.CopyBuffer(io.MultiWriter(file, hasher), limited, buffer); err != nil {
		_ = file.Close()
		_ = os.Remove(tmpPath)
		return CacheEntry{}, err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return CacheEntry{}, err
	}

	data, err := os.ReadFile(tmpPath) //nolint:gosec // Cache file is owned by the app.
	if err != nil {
		_ = os.Remove(tmpPath)
		return CacheEntry{}, err
	}
	if !allowBinary && looksBinary(data) {
		_ = os.Remove(tmpPath)
		return CacheEntry{}, ErrBinary
	}
	if err := os.Rename(tmpPath, localPath); err != nil {
		_ = os.Remove(tmpPath)
		return CacheEntry{}, err
	}

	entry := CacheEntry{
		RemotePath: remotePath,
		LocalPath:  localPath,
		HostID:     hostID,
		Size:       remote.Size,
		ModTime:    remote.ModTime,
		Hash:       hex.EncodeToString(hasher.Sum(nil)),
		Mode:       remote.Mode,
	}

	e.mu.Lock()
	e.entries[remotePath] = entry
	e.mu.Unlock()

	return entry, nil
}

// Check reports whether the remote file still matches the cached state.
func (e *Editor) Check(ctx context.Context, entry CacheEntry) (bool, error) {
	remote, err := e.fs.Stat(ctx, entry.RemotePath)
	if err != nil {
		return false, err
	}
	if remote.Size != entry.Size || !remote.ModTime.Equal(entry.ModTime) {
		return false, nil
	}
	hash, err := hashRemote(ctx, e.fs, entry.RemotePath, e.maxSize)
	if err != nil {
		return false, err
	}
	return hash == entry.Hash, nil
}

// Upload writes the cached file back, refusing to clobber a changed remote
// file unless overwrite is true. The edit lock is released on success.
func (e *Editor) Upload(ctx context.Context, entry CacheEntry, overwrite bool) error {
	e.mu.Lock()
	_, editing := e.locked[entry.RemotePath]
	e.mu.Unlock()
	if !editing {
		return ErrNotEditing
	}

	unchanged, err := e.Check(ctx, entry)
	if err != nil {
		return err
	}
	if !unchanged && !overwrite {
		return ErrConflict
	}

	local, err := os.Open(entry.LocalPath) //nolint:gosec // Path is from the editor cache.
	if err != nil {
		return err
	}
	defer func() { _ = local.Close() }()

	info, err := local.Stat()
	if err != nil {
		return err
	}
	if info.Size() > e.maxSize {
		return fmt.Errorf("%w: edited file grew beyond %d bytes", ErrLimit, e.maxSize)
	}

	temp, err := tempName(entry.RemotePath)
	if err != nil {
		return err
	}
	defer func() { _ = e.fs.Remove(ctx, temp) }()

	writer, err := e.fs.Create(ctx, temp, entry.Mode.Perm())
	if err != nil {
		return err
	}
	buffer := make([]byte, CopyBufferSize)
	if _, err := io.CopyBuffer(writer, io.LimitReader(local, e.maxSize+1), buffer); err != nil {
		_ = writer.Close()
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	if err := e.fs.Chmod(ctx, temp, entry.Mode.Perm()); err != nil {
		return err
	}
	if err := e.fs.Rename(ctx, temp, entry.RemotePath); err != nil {
		return err
	}

	e.mu.Lock()
	delete(e.locked, entry.RemotePath)
	delete(e.entries, entry.RemotePath)
	e.mu.Unlock()

	return nil
}

// Release drops an edit lock without uploading.
func (e *Editor) Release(remotePath string) {
	e.mu.Lock()
	delete(e.locked, remotePath)
	delete(e.entries, remotePath)
	e.mu.Unlock()
}

// Cleanup removes cache files older than maxAge.
func (e *Editor) Cleanup(maxAge time.Duration) error {
	if maxAge <= 0 {
		maxAge = 7 * 24 * time.Hour
	}
	cutoff := e.now().Add(-maxAge)
	return filepath.WalkDir(e.cacheDir, func(p string, info os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.IsDir() {
			return nil
		}
		stat, err := info.Info()
		if err != nil {
			return err
		}
		if stat.ModTime().Before(cutoff) {
			return os.Remove(p) //nolint:gosec // Path is produced by WalkDir inside the app-owned cache directory.
		}
		return nil
	})
}

func hashRemote(ctx context.Context, fs FileSystem, remotePath string, limit int64) (string, error) {
	reader, err := fs.Open(ctx, remotePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = reader.Close() }()

	hasher := sha256.New()
	buffer := make([]byte, CopyBufferSize)
	if _, err := io.CopyBuffer(hasher, io.LimitReader(reader, limit+1), buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func looksBinary(data []byte) bool {
	limit := min(len(data), 512)
	for _, b := range data[:limit] {
		if b == 0 {
			return true
		}
	}
	return false
}
