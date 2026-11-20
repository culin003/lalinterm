package terminal

import (
	"errors"
	"fmt"
	"sync"
)

const (
	// DefaultScrollbackLines bounds the number of remembered lines.
	DefaultScrollbackLines = 10_000
	// DefaultScrollbackBytes bounds total scrollback memory.
	DefaultScrollbackBytes = 4 << 20
	maxRingLineBytes       = 64 << 10
)

var (
	// ErrInvalidRing means ring limits were invalid.
	ErrInvalidRing = errors.New("terminal: invalid ring options")
)

// Ring is a bounded circular buffer of terminal lines.
type Ring struct {
	maxLines  int
	maxBytes  int
	lineLimit int

	mu    sync.Mutex
	lines []string
	start int
	count int
	total int
}

// NewRing creates a ring with hard line and byte limits.
func NewRing(maxLines, maxBytes int) (*Ring, error) {
	if maxLines <= 0 || maxBytes <= 0 {
		return nil, fmt.Errorf("%w: lines and bytes must be positive", ErrInvalidRing)
	}
	if maxLines > 1_000_000 || maxBytes > 256<<20 {
		return nil, fmt.Errorf("%w: limits are too large", ErrInvalidRing)
	}

	return &Ring{
		maxLines:  maxLines,
		maxBytes:  maxBytes,
		lineLimit: min(maxRingLineBytes, maxBytes),
		lines:     make([]string, maxLines),
	}, nil
}

// Push appends a line, evicting the oldest lines until within limits.
func (r *Ring) Push(line string) {
	if len(line) > r.lineLimit {
		if r.lineLimit > 3 {
			line = line[:r.lineLimit-3] + "..."
		} else {
			line = line[:r.lineLimit]
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for r.count > 0 && (r.count >= r.maxLines || r.total+len(line) > r.maxBytes) {
		oldest := r.lines[r.start]
		r.total -= len(oldest)
		r.lines[r.start] = ""
		r.start = (r.start + 1) % len(r.lines)
		r.count--
	}
	if len(line) > r.maxBytes {
		line = line[:r.maxBytes]
	}
	if r.count == 0 {
		r.start = 0
	}
	index := (r.start + r.count) % len(r.lines)
	r.lines[index] = line
	r.count++
	r.total += len(line)
}

// Lines returns a copy of all lines from oldest to newest.
func (r *Ring) Lines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastLocked(r.count)
}

// Last returns up to n newest lines, oldest first.
func (r *Ring) Last(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastLocked(n)
}

func (r *Ring) lastLocked(n int) []string {
	if n <= 0 || r.count == 0 {
		return nil
	}
	if n > r.count {
		n = r.count
	}

	out := make([]string, n)
	start := (r.start + r.count - n) % len(r.lines)
	for i := 0; i < n; i++ {
		out[i] = r.lines[(start+i)%len(r.lines)]
	}

	return out
}

// Len returns the number of stored lines.
func (r *Ring) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

// Bytes returns the number of stored bytes.
func (r *Ring) Bytes() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.total
}
