package sftp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"sync"
	"time"
)

type memNode struct {
	dir   bool
	data  []byte
	mode  os.FileMode
	mtime time.Time
	link  string
}

type memInfo struct {
	name string
	node *memNode
}

func (i memInfo) Name() string       { return i.name }
func (i memInfo) Size() int64        { return int64(len(i.node.data)) }
func (i memInfo) Mode() os.FileMode  { return i.node.mode }
func (i memInfo) ModTime() time.Time { return i.node.mtime }
func (i memInfo) IsDir() bool        { return i.node.dir }
func (i memInfo) Sys() any           { return nil }

type memFS struct {
	mu    sync.Mutex
	nodes map[string]*memNode
}

func newMemFS() *memFS {
	return &memFS{nodes: map[string]*memNode{
		"/": {dir: true, mode: 0o700, mtime: time.Now()},
	}}
}

func normalizeMemPath(name string) string {
	if !path.IsAbs(name) {
		name = path.Join("/", name)
	}
	return path.Clean(name)
}

func (m *memFS) Join(elem ...string) string { return path.Join(elem...) }

func (m *memFS) set(name string, node *memNode) {
	m.mu.Lock()
	m.nodes[normalizeMemPath(name)] = node
	m.mu.Unlock()
}

func (m *memFS) get(name string) (*memNode, error) {
	node, ok := m.nodes[normalizeMemPath(name)]
	if !ok {
		return nil, os.ErrNotExist
	}
	return node, nil
}

func (m *memFS) ReadDir(_ context.Context, dir string, limit int) ([]Entry, error) {
	if err := checkLimit(limit); err != nil {
		return nil, err
	}
	dir = normalizeMemPath(dir)
	m.mu.Lock()
	defer m.mu.Unlock()

	if node, ok := m.nodes[dir]; !ok || !node.dir {
		return nil, os.ErrNotExist
	}

	names := make([]string, 0)
	for name := range m.nodes {
		if name == dir || path.Dir(name) != dir {
			continue
		}
		names = append(names, path.Base(name))
	}
	sort.Strings(names)
	if len(names) > limit {
		names = names[:limit]
	}

	entries := make([]Entry, 0, len(names))
	for _, name := range names {
		full := path.Join(dir, name)
		entry := entryFromInfo(full, memInfo{name: name, node: m.nodes[full]})
		if m.nodes[full].link != "" {
			entry.LinkTo = m.nodes[full].link
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (m *memFS) Stat(ctx context.Context, name string) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	node, err := m.get(name)
	if err != nil {
		return Entry{}, err
	}
	clean := normalizeMemPath(name)
	entry := entryFromInfo(clean, memInfo{name: path.Base(clean), node: node})
	if node.link != "" {
		entry.LinkTo = node.link
	}
	return entry, nil
}

func (m *memFS) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	node, err := m.get(name)
	if err != nil {
		return nil, err
	}
	if node.dir {
		return nil, errors.New("is a directory")
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), node.data...))), nil
}

func (m *memFS) Create(ctx context.Context, name string, mode os.FileMode) (io.WriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &memWriter{fs: m, name: name, mode: mode}, nil
}

type memWriter struct {
	fs   *memFS
	name string
	mode os.FileMode
	buf  bytes.Buffer
}

func (w *memWriter) Write(p []byte) (int, error) { return w.buf.Write(p) }
func (w *memWriter) Close() error {
	if w.fs == nil {
		return nil
	}
	w.fs.set(w.name, &memNode{
		data:  append([]byte(nil), w.buf.Bytes()...),
		mode:  w.mode,
		mtime: time.Now(),
	})
	w.fs = nil
	return nil
}

func (m *memFS) MkdirAll(ctx context.Context, name string, mode os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	clean := normalizeMemPath(name)
	m.mu.Lock()
	defer m.mu.Unlock()
	for cursor := clean; cursor != "/" && cursor != "."; cursor = path.Dir(cursor) {
		if _, ok := m.nodes[cursor]; !ok {
			m.nodes[cursor] = &memNode{dir: true, mode: mode, mtime: time.Now()}
		}
	}
	return nil
}

func (m *memFS) Rename(ctx context.Context, oldName, newName string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	oldPath, newPath := normalizeMemPath(oldName), normalizeMemPath(newName)
	m.mu.Lock()
	defer m.mu.Unlock()

	node, ok := m.nodes[oldPath]
	if !ok {
		return os.ErrNotExist
	}
	m.nodes[newPath] = node
	for name, child := range m.nodes {
		if name != oldPath && path.Dir(name) == oldPath {
			m.nodes[path.Join(newPath, path.Base(name))] = child
			delete(m.nodes, name)
		}
	}
	delete(m.nodes, oldPath)
	return nil
}

func (m *memFS) Remove(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	clean := normalizeMemPath(name)
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.nodes[clean]; !ok {
		return os.ErrNotExist
	}
	delete(m.nodes, clean)
	return nil
}

func (m *memFS) Chmod(ctx context.Context, name string, mode os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	node, err := m.get(name)
	if err != nil {
		return err
	}
	node.mode = mode
	return nil
}

func (m *memFS) Chtimes(ctx context.Context, name string, _, mtime time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	node, err := m.get(name)
	if err != nil {
		return err
	}
	node.mtime = mtime
	return nil
}

func (m *memFS) Symlink(ctx context.Context, target, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.set(name, &memNode{link: target, mode: os.ModeSymlink | 0o777, mtime: time.Now()})
	return nil
}

func (m *memFS) ReadLink(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	node, err := m.get(name)
	if err != nil {
		return "", err
	}
	if node.link == "" {
		return "", errors.New("not a symlink")
	}
	return node.link, nil
}
