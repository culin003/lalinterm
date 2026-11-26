// Package terminal implements the terminal data plane: PTY sessions,
// bounded output flow control, scrollback, and OSC sanitization.
//
// Terminal output is never written to audit logs or persisted beyond the
// bounded scrollback ring; secrets typed by the user are not echoed here.
package terminal

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cooper/lalinterm/internal/safego"
)

const (
	// ChunkSize is the maximum size of one output event.
	ChunkSize = 64 << 10
	// CoalesceInterval is the default output batching window.
	CoalesceInterval = 16 * time.Millisecond
	// MaxPending is the default bound on unacknowledged output.
	MaxPending = 4 << 20
)

var (
	// ErrFlowClosed means the flow was stopped.
	ErrFlowClosed = errors.New("terminal: flow closed")
	// ErrInvalidFlow means flow options were invalid.
	ErrInvalidFlow = errors.New("terminal: invalid flow options")
	// ErrChunkTooLarge means a single Write exceeded ChunkSize.
	ErrChunkTooLarge = errors.New("terminal: output chunk too large")
	// ErrAckOutOfRange means an ack referred to a future sequence.
	ErrAckOutOfRange = errors.New("terminal: ack out of range")
)

// Chunk is one numbered output block sent to the UI. Data is base64-encoded
// by encoding/json, so arbitrary terminal bytes survive the bridge.
type Chunk struct {
	Seq  uint64 `json:"seq"`
	Data []byte `json:"data"`
}

// FlowOptions configures a Flow.
type FlowOptions struct {
	ChunkSize  int
	Interval   time.Duration
	MaxPending int
	// Publisher receives chunks in sequence order. It must not block or call
	// back into the Flow synchronously.
	Publisher func(Chunk)
	// OnPause is called when backpressure starts and stops. It must be quick,
	// non-blocking, and must not call back into the Flow.
	OnPause func(paused bool)
}

type pendingChunk struct {
	seq  uint64
	data []byte
}

// Flow batches terminal output, numbers chunks, and bounds unacknowledged
// data so a fast remote process cannot exhaust memory.
type Flow struct {
	chunkSize  int
	interval   time.Duration
	maxPending int
	publisher  func(Chunk)
	onPause    func(bool)

	// pauseMu serializes each pause transition together with its OnPause
	// callback so the callbacks can never arrive out of order. Lock order is
	// publishMu -> pauseMu -> mu; nothing acquires them in reverse.
	pauseMu   sync.Mutex
	publishMu sync.Mutex
	mu        sync.Mutex

	buf        []byte
	pending    []pendingChunk
	pendingLen int
	nextSeq    uint64
	ackedSeq   uint64
	paused     bool
	closed     bool

	wake      chan struct{}
	drainWake chan struct{}
	stop      chan struct{}
	done      chan struct{}
	once      sync.Once
}

// NewFlow creates a flow. A nil Publisher or OnPause callback is allowed.
func NewFlow(opts FlowOptions) (*Flow, error) {
	if opts.ChunkSize == 0 {
		opts.ChunkSize = ChunkSize
	}
	if opts.Interval == 0 {
		opts.Interval = CoalesceInterval
	}
	if opts.MaxPending == 0 {
		opts.MaxPending = MaxPending
	}
	if opts.ChunkSize < 1 || opts.ChunkSize > 1<<20 {
		return nil, fmt.Errorf("%w: chunk size must be between 1 and 1MiB", ErrInvalidFlow)
	}
	if opts.Interval < 0 {
		// A negative interval disables automatic flushing; Flush must be
		// called explicitly.
		opts.Interval = 0
	}
	if opts.MaxPending < opts.ChunkSize || opts.MaxPending > 256<<20 {
		return nil, fmt.Errorf("%w: invalid max pending", ErrInvalidFlow)
	}

	f := &Flow{
		chunkSize:  opts.ChunkSize,
		interval:   opts.Interval,
		maxPending: opts.MaxPending,
		publisher:  opts.Publisher,
		onPause:    opts.OnPause,
		buf:        make([]byte, 0, opts.ChunkSize),
		wake:       make(chan struct{}, 1),
		drainWake:  make(chan struct{}),
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}
	safego.Go("terminal.flow.loop", f.loop)

	return f, nil
}

func (f *Flow) loop() {
	defer close(f.done)

	if f.interval == 0 {
		// A zero interval means "flush only when full or explicitly asked".
		<-f.stop
		_ = f.Flush()
		return
	}

	timer := time.NewTimer(f.interval)
	timer.Stop()
	select {
	case <-timer.C:
	default:
	}
	var timerCh <-chan time.Time

	for {
		select {
		case <-f.wake:
			if timerCh == nil {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(f.interval)
				timerCh = timer.C
			}
		case <-timerCh:
			timerCh = nil
			if err := f.Flush(); err != nil {
				return
			}
		case <-f.stop:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			_ = f.Flush()
			return
		}
	}
}

// Write appends output to the coalescing buffer. A single Write must not
// exceed ChunkSize; callers read the SSH stream in bounded pieces.
func (f *Flow) Write(data []byte) (int, error) {
	if len(data) > f.chunkSize {
		return 0, ErrChunkTooLarge
	}

	written := 0
	for written < len(data) {
		f.mu.Lock()
		if f.closed {
			f.mu.Unlock()
			return written, ErrFlowClosed
		}
		space := f.chunkSize - len(f.buf)
		if space == 0 {
			f.mu.Unlock()
			if err := f.Flush(); err != nil {
				return written, err
			}
			continue
		}
		n := min(space, len(data)-written)
		f.buf = append(f.buf, data[written:written+n]...)
		written += n
		full := len(f.buf) >= f.chunkSize
		f.mu.Unlock()

		if full {
			if err := f.Flush(); err != nil {
				return written, err
			}
		} else {
			select {
			case f.wake <- struct{}{}:
			default:
			}
		}
	}

	return written, nil
}

// Flush publishes buffered output immediately, even if the coalescing window
// has not elapsed.
func (f *Flow) Flush() error {
	f.publishMu.Lock()
	defer f.publishMu.Unlock()

	// pauseMu makes "update the pause state + notify" one atomic step so a
	// concurrent Ack can never resume in between and reorder the callbacks.
	// It is released before publishing because the publisher may Ack
	// synchronously.
	f.pauseMu.Lock()
	f.mu.Lock()
	if len(f.buf) == 0 || f.closed {
		f.mu.Unlock()
		f.pauseMu.Unlock()
		return nil
	}
	data := f.buf
	f.buf = make([]byte, 0, f.chunkSize)

	seq := f.nextSeq
	f.nextSeq++
	f.pending = append(f.pending, pendingChunk{seq: seq, data: data})
	f.pendingLen += len(data)

	pause := !f.paused && f.pendingLen >= f.maxPending
	if pause {
		f.paused = true
	}
	f.mu.Unlock()

	// Signal backpressure before publishing so a synchronous Ack from the
	// publisher can lift it immediately without being overwritten.
	if pause && f.onPause != nil {
		f.onPause(true)
	}
	f.pauseMu.Unlock()

	if f.publisher != nil {
		f.publisher(Chunk{Seq: seq, Data: data})
	}

	return nil
}

// Ack confirms all chunks up to and including seq. Pending bytes are then
// released and backpressure is lifted below the low watermark.
func (f *Flow) Ack(seq uint64) error {
	f.pauseMu.Lock()
	defer f.pauseMu.Unlock()

	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return ErrFlowClosed
	}
	if seq < f.ackedSeq {
		f.mu.Unlock()
		return nil
	}
	if seq >= f.nextSeq {
		f.mu.Unlock()
		return fmt.Errorf("%w: %d", ErrAckOutOfRange, seq)
	}

	removed := 0
	for len(f.pending) > 0 && f.pending[0].seq <= seq {
		removed += len(f.pending[0].data)
		f.pending = f.pending[1:]
	}
	f.pendingLen -= removed
	f.ackedSeq = seq

	resume := f.paused && f.pendingLen <= f.maxPending*3/4
	if resume {
		f.paused = false
	}
	if removed > 0 && f.pendingLen == 0 {
		// Wake a Drain waiting for the backlog to empty.
		close(f.drainWake)
		f.drainWake = make(chan struct{})
	}
	f.mu.Unlock()

	if resume && f.onPause != nil {
		f.onPause(false)
	}

	return nil
}

// Paused reports whether output reading should be suspended.
func (f *Flow) Paused() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.paused
}

// Pending returns the number of unacknowledged bytes and chunks.
func (f *Flow) Pending() (bytes int, chunks int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pendingLen, len(f.pending)
}

// Drain flushes buffered output and waits for the UI to acknowledge it, or
// for ctx to end. Call this before publishing a disconnect event.
func (f *Flow) Drain(ctx context.Context) error {
	if err := f.Flush(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	for {
		f.mu.Lock()
		pending := f.pendingLen
		wake := f.drainWake
		f.mu.Unlock()
		if pending == 0 {
			return nil
		}

		// Event-driven: Ack closes drainWake once the backlog is empty.
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Close flushes remaining output, stops the coalescing goroutine, and drops
// state. It is safe to call more than once.
func (f *Flow) Close() error {
	f.once.Do(func() {
		f.pauseMu.Lock()
		f.mu.Lock()
		f.closed = true
		resume := f.paused
		f.paused = false
		f.pendingLen = 0
		// Wake any Drain waiting on the backlog we are about to drop.
		close(f.drainWake)
		f.drainWake = make(chan struct{})
		f.mu.Unlock()
		if resume && f.onPause != nil {
			f.onPause(false)
		}
		f.pauseMu.Unlock()

		close(f.stop)
		<-f.done

		f.mu.Lock()
		f.buf = nil
		f.pending = nil
		f.pendingLen = 0
		f.mu.Unlock()
	})

	return nil
}
