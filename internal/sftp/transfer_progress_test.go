package sftp

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"
)

// slowOpenFS wraps a memory filesystem so reads take a little time, making
// progress throttling observable without relying on wall-clock luck.
type slowOpenFS struct {
	*memFS
	delay time.Duration
}

func (s *slowOpenFS) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	reader, err := s.memFS.Open(ctx, name)
	if err != nil {
		return nil, err
	}
	return &slowReader{reader: reader, delay: s.delay}, nil
}

type slowReader struct {
	reader io.ReadCloser
	delay  time.Duration
}

func (r *slowReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	time.Sleep(r.delay)
	return n, err
}

func (r *slowReader) Close() error { return r.reader.Close() }

func TestTransferEmitsProgressDuringCopy(t *testing.T) {
	source := &slowOpenFS{
		memFS: newMemFS(),
		delay: 20 * time.Millisecond,
	}
	source.set("/large.bin", &memNode{
		data:  bytes.Repeat([]byte("x"), 1<<20),
		mode:  0o600,
		mtime: time.Now(),
	})
	destination := newMemFS()

	var events []Progress
	err := Transfer(context.Background(), source, "/large.bin", destination, "large.bin", TransferOptions{
		Progress: func(p Progress) { events = append(events, p) },
	})
	if err != nil {
		t.Fatalf("Transfer() error = %v", err)
	}
	if len(events) < 3 {
		t.Fatalf("expected progress during copy, got %d events", len(events))
	}
	last := events[len(events)-1]
	if last.Bytes != last.Total {
		t.Fatalf("final progress bytes = %d, total = %d", last.Bytes, last.Total)
	}
	info, err := destination.Stat(context.Background(), "large.bin")
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Size != 1<<20 {
		t.Fatalf("copied size = %d, want %d", info.Size, 1<<20)
	}
}
