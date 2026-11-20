package sftp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sync"
	"time"
)

const (
	defaultConcurrency = 3
	maxConcurrency     = 8
	maxTransferFiles   = 100_000
	maxTransferDepth   = 64
	progressInterval   = 100 * time.Millisecond
)

// ConflictPolicy decides what happens when a destination already exists.
type ConflictPolicy string

const (
	// ConflictAsk delegates the decision to Resolver.
	ConflictAsk ConflictPolicy = "ask"
	// ConflictOverwrite replaces the destination.
	ConflictOverwrite ConflictPolicy = "overwrite"
	// ConflictSkip leaves the destination untouched.
	ConflictSkip ConflictPolicy = "skip"
	// ConflictRename writes to a unique name.
	ConflictRename ConflictPolicy = "rename"
)

// Progress reports one transfer update.
type Progress struct {
	Bytes int64  `json:"bytes"`
	Total int64  `json:"total"`
	Path  string `json:"path"`
	Done  bool   `json:"done"`
}

// TransferOptions configures a transfer.
type TransferOptions struct {
	Recursive     bool
	FollowLinks   bool
	PreserveTimes bool
	PreserveMode  bool
	Conflict      ConflictPolicy
	Concurrency   int
	MaxFileSize   int64
	Resolver      func(dst string, src Entry) (ConflictPolicy, error)
	Progress      func(Progress)
}

type transferTask struct {
	source Entry
	dst    string
	depth  int
}

// Transfer copies source to destination between two filesystems.
func Transfer(ctx context.Context, source FileSystem, sourcePath string, destination FileSystem, destPath string, opts TransferOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Concurrency == 0 {
		opts.Concurrency = defaultConcurrency
	}
	if opts.Concurrency < 1 || opts.Concurrency > maxConcurrency {
		return fmt.Errorf("sftp: concurrency must be between 1 and %d", maxConcurrency)
	}
	if opts.Conflict == "" {
		opts.Conflict = ConflictAsk
	}
	switch opts.Conflict {
	case ConflictAsk, ConflictOverwrite, ConflictSkip, ConflictRename:
	default:
		return fmt.Errorf("sftp: unknown conflict policy %q", opts.Conflict)
	}
	if opts.MaxFileSize <= 0 {
		opts.MaxFileSize = 1 << 30
	}

	root, err := source.Stat(ctx, sourcePath)
	if err != nil {
		return fmt.Errorf("sftp: stat source: %w", err)
	}

	tasks := make([]transferTask, 0, 16)
	var collect func(Entry, string, int) error
	collect = func(entry Entry, dst string, depth int) error {
		if depth > maxTransferDepth || len(tasks) >= maxTransferFiles {
			return fmt.Errorf("%w: too many files or deep recursion", ErrLimit)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.IsLink && !opts.FollowLinks {
			return ErrSymlink
		}
		if entry.IsDir {
			if !opts.Recursive && depth > 0 {
				return nil
			}
			tasks = append(tasks, transferTask{source: entry, dst: dst, depth: depth})
			if !opts.Recursive {
				return nil
			}
			children, err := source.ReadDir(ctx, entry.Path, MaxListLimit)
			if err != nil {
				return err
			}
			for _, child := range children {
				if err := collect(child, destination.Join(dst, child.Name), depth+1); err != nil {
					if errors.Is(err, ErrSymlink) {
						continue
					}
					return err
				}
			}
			return nil
		}
		if entry.Size > opts.MaxFileSize {
			return fmt.Errorf("%w: %s is %d bytes", ErrLimit, entry.Path, entry.Size)
		}
		tasks = append(tasks, transferTask{source: entry, dst: dst, depth: depth})
		return nil
	}

	if err := collect(root, destPath, 0); err != nil {
		return err
	}

	var total int64
	for _, task := range tasks {
		if !task.source.IsDir {
			total += task.source.Size
		}
	}

	reporter := newProgressReporter(opts.Progress, total)
	defer reporter.finish()

	// Create directories sequentially so parents exist before workers start.
	for _, task := range tasks {
		if !task.source.IsDir {
			continue
		}
		if err := destination.MkdirAll(ctx, task.dst, task.source.Mode.Perm()|0o700); err != nil {
			return fmt.Errorf("sftp: mkdir %s: %w", task.dst, err)
		}
	}

	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan transferTask)
	errs := make(chan error, opts.Concurrency)
	var wg sync.WaitGroup
	for i := 0; i < opts.Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range jobs {
				if task.source.IsDir {
					continue
				}
				if err := copyFile(workCtx, source, destination, task, opts, reporter); err != nil {
					select {
					case errs <- fmt.Errorf("sftp: copy %s: %w", task.source.Path, err):
					default:
					}
					cancel()
					return
				}
			}
		}()
	}

	for _, task := range tasks {
		select {
		case jobs <- task:
		case <-workCtx.Done():
			close(jobs)
			wg.Wait()
			return workCtx.Err()
		}
	}
	close(jobs)
	wg.Wait()
	close(errs)

	for err := range errs {
		return err
	}

	return ctx.Err()
}

func copyFile(ctx context.Context, source, destination FileSystem, task transferTask, opts TransferOptions, reporter *progressReporter) error {
	final, policy, err := resolveConflict(ctx, destination, task.dst, task.source, opts)
	if err != nil {
		return err
	}
	if policy == ConflictSkip || final == "" {
		return nil
	}

	temp, err := tempName(final)
	if err != nil {
		return err
	}
	defer func() { _ = destination.Remove(ctx, temp) }()

	reader, err := source.Open(ctx, task.source.Path)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()

	writer, err := destination.Create(ctx, temp, task.source.Mode.Perm()|0o600)
	if err != nil {
		return err
	}

	buffer := make([]byte, CopyBufferSize)
	limited := &io.LimitedReader{R: &contextReader{ctx: ctx, reader: reader}, N: opts.MaxFileSize + 1}
	written, err := io.CopyBuffer(writer, limited, buffer)
	if err != nil {
		_ = writer.Close()
		return err
	}
	if written > opts.MaxFileSize {
		_ = writer.Close()
		return fmt.Errorf("%w: %s grew beyond %d bytes", ErrLimit, task.source.Path, opts.MaxFileSize)
	}
	if err := writer.Close(); err != nil {
		return err
	}

	if opts.PreserveMode {
		if err := destination.Chmod(ctx, temp, task.source.Mode.Perm()); err != nil {
			return err
		}
	}
	if opts.PreserveTimes {
		if err := destination.Chtimes(ctx, temp, task.source.ModTime, task.source.ModTime); err != nil {
			return err
		}
	}
	if err := destination.Rename(ctx, temp, final); err != nil {
		return err
	}

	reporter.add(written, final)
	return nil
}

func resolveConflict(ctx context.Context, destination FileSystem, target string, source Entry, opts TransferOptions) (string, ConflictPolicy, error) {
	policy := opts.Conflict

	_, err := destination.Stat(ctx, target)
	if err != nil && !isNotFound(err) {
		return "", policy, err
	}
	if isNotFound(err) {
		return target, policy, nil
	}

	if policy == ConflictAsk {
		if opts.Resolver == nil {
			return "", policy, errors.New("sftp: no conflict resolver")
		}
		resolved, err := opts.Resolver(target, source)
		if err != nil {
			return "", policy, err
		}
		policy = resolved
	}
	if policy == ConflictSkip {
		return "", policy, nil
	}

	switch policy {
	case ConflictOverwrite:
		return target, policy, nil
	case ConflictRename:
		for i := 1; i <= 100; i++ {
			candidate := target + ".conflict-" + fmt.Sprint(i)
			if _, err := destination.Stat(ctx, candidate); isNotFound(err) {
				return candidate, policy, nil
			}
		}
		return "", policy, fmt.Errorf("%w: no free rename for %s", ErrConflict, target)
	default:
		return "", policy, fmt.Errorf("sftp: unsupported resolved policy %q", policy)
	}
}

func isNotFound(err error) bool {
	return err != nil && (errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrNotFound))
}

func tempName(final string) (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	dir := path.Dir(final)
	return path.Join(dir, ".lalinterm-"+path.Base(final)+"-"+hex.EncodeToString(raw[:])+".tmp"), nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

type progressReporter struct {
	mu       sync.Mutex
	emit     func(Progress)
	total    int64
	done     int64
	lastSent int64
	lastTime time.Time
}

func newProgressReporter(emit func(Progress), total int64) *progressReporter {
	return &progressReporter{emit: emit, total: total, lastTime: time.Now()}
}

func (p *progressReporter) add(bytes int64, name string) {
	p.mu.Lock()
	p.done += bytes
	now := time.Now()
	shouldSend := p.emit != nil && (p.done-p.lastSent >= 1<<20 || now.Sub(p.lastTime) >= progressInterval)
	if shouldSend {
		p.lastSent = p.done
		p.lastTime = now
	}
	p.mu.Unlock()

	if shouldSend {
		p.emit(Progress{Bytes: p.done, Total: p.total, Path: name})
	}
}

func (p *progressReporter) finish() {
	if p.emit == nil {
		return
	}
	p.mu.Lock()
	done := p.done
	p.mu.Unlock()
	p.emit(Progress{Bytes: done, Total: p.total, Done: true})
}
