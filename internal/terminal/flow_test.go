package terminal

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type flowHarness struct {
	mu     sync.Mutex
	chunks []Chunk
	pauses []bool
}

func newFlowHarness() *flowHarness {
	return &flowHarness{}
}

func (h *flowHarness) publisher(chunk Chunk) {
	h.mu.Lock()
	h.chunks = append(h.chunks, chunk)
	h.mu.Unlock()
}

func (h *flowHarness) onPause(paused bool) {
	h.mu.Lock()
	h.pauses = append(h.pauses, paused)
	h.mu.Unlock()
}

func (h *flowHarness) snapshot() ([]Chunk, []bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Chunk(nil), h.chunks...), append([]bool(nil), h.pauses...)
}

// TestFlow_PauseCallbacksStayOrdered guards against a pause transition and
// its OnPause callback being split by a concurrent Ack: the observer would
// then be told "resumed" before "paused" and stay paused forever, which
// blocks the session reader and deadlocks Close.
func TestFlow_PauseCallbacksStayOrdered(t *testing.T) {
	t.Parallel()

	h := newFlowHarness()
	flow, err := NewFlow(FlowOptions{
		ChunkSize:  8,
		Interval:   time.Hour, // explicit flushes keep the interleaving tight
		MaxPending: 32,
		Publisher:  h.publisher,
		OnPause:    h.onPause,
	})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })

	const iterations = 300
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for n := 0; n < iterations; n++ {
				if _, err := flow.Write([]byte("abcdefgh")); err != nil {
					return
				}
				_ = flow.Flush()
			}
		}()
		go func() {
			defer wg.Done()
			for n := 0; n < iterations; n++ {
				chunks, _ := h.snapshot()
				if len(chunks) == 0 {
					continue
				}
				_ = flow.Ack(chunks[len(chunks)-1].Seq)
			}
		}()
	}
	wg.Wait()

	_, pauses := h.snapshot()
	if len(pauses) == 0 {
		t.Fatal("no pause callbacks observed")
	}
	for i := 1; i < len(pauses); i++ {
		if pauses[i] == pauses[i-1] {
			t.Fatalf("pause callbacks arrived out of order: %v", pauses)
		}
	}
	if want := flow.Paused(); pauses[len(pauses)-1] != want {
		t.Fatalf("last callback = %v but flow.Paused() = %v (callbacks: %v)",
			pauses[len(pauses)-1], want, pauses)
	}
}

func TestFlow_BatchesAndSequence(t *testing.T) {
	t.Parallel()

	h := newFlowHarness()
	flow, err := NewFlow(FlowOptions{
		ChunkSize: 8,
		Interval:  10 * time.Millisecond,
		Publisher: h.publisher,
	})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })

	if _, err := flow.Write([]byte("abcdefg")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	chunks, _ := h.snapshot()
	if len(chunks) != 1 || chunks[0].Seq != 0 || string(chunks[0].Data) != "abcdefg" {
		t.Fatalf("chunks = %+v", chunks)
	}

	for _, data := range []string{"hijklmno", "p"} {
		if _, err := flow.Write([]byte(data)); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}
	time.Sleep(30 * time.Millisecond)
	chunks, _ = h.snapshot()
	if len(chunks) != 3 {
		t.Fatalf("chunks = %+v, want 3", chunks)
	}
	if chunks[1].Seq != 1 || chunks[2].Seq != 2 {
		t.Fatalf("sequence = %d, %d", chunks[1].Seq, chunks[2].Seq)
	}
	if string(chunks[1].Data) != "hijklmno" || string(chunks[2].Data) != "p" {
		t.Fatalf("data = %q, %q", chunks[1].Data, chunks[2].Data)
	}
}

func TestFlow_ZeroIntervalRequiresFlush(t *testing.T) {
	t.Parallel()

	h := newFlowHarness()
	flow, err := NewFlow(FlowOptions{ChunkSize: 16, Interval: -1, Publisher: h.publisher})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })

	if _, err := flow.Write([]byte("hi")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if chunks, _ := h.snapshot(); len(chunks) != 0 {
		t.Fatalf("published without flush: %+v", chunks)
	}
	if err := flow.Flush(); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	chunks, _ := h.snapshot()
	if len(chunks) != 1 || string(chunks[0].Data) != "hi" {
		t.Fatalf("chunks = %+v", chunks)
	}
}

func TestFlow_Backpressure(t *testing.T) {
	t.Parallel()

	h := newFlowHarness()
	flow, err := NewFlow(FlowOptions{
		ChunkSize:  8,
		Interval:   5 * time.Millisecond,
		MaxPending: 16,
		Publisher:  h.publisher,
		OnPause:    h.onPause,
	})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })

	for _, data := range []string{"12345678", "abcdefgh"} {
		if _, err := flow.Write([]byte(data)); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}
	if !flow.Paused() {
		t.Fatal("Paused() = false at 16 pending bytes")
	}
	pendingBytes, pendingChunks := flow.Pending()
	if pendingBytes != 16 || pendingChunks != 2 {
		t.Fatalf("Pending() = %d, %d", pendingBytes, pendingChunks)
	}

	if err := flow.Ack(0); err != nil {
		t.Fatalf("Ack() error = %v", err)
	}
	if flow.Paused() {
		t.Fatal("Paused() = true below the low watermark")
	}
	if err := flow.Ack(1); err != nil {
		t.Fatalf("Ack() error = %v", err)
	}
	if bytesCount, _ := flow.Pending(); bytesCount != 0 {
		t.Fatalf("Pending() = %d after ack all", bytesCount)
	}

	_, pauses := h.snapshot()
	if len(pauses) != 2 || !pauses[0] || pauses[1] {
		t.Fatalf("pause callbacks = %v", pauses)
	}
}

func TestFlow_AckValidation(t *testing.T) {
	t.Parallel()

	flow, err := NewFlow(FlowOptions{ChunkSize: 8, MaxPending: 16})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })

	if err := flow.Ack(0); !errors.Is(err, ErrAckOutOfRange) {
		t.Fatalf("Ack(0) error = %v, want %v", err, ErrAckOutOfRange)
	}
	if _, err := flow.Write([]byte("12345678")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if err := flow.Ack(0); err != nil {
		t.Fatalf("Ack(0) error = %v", err)
	}
	if err := flow.Ack(0); err != nil {
		t.Fatalf("Ack(old) error = %v", err)
	}
	if err := flow.Ack(5); !errors.Is(err, ErrAckOutOfRange) {
		t.Fatalf("Ack(5) error = %v, want %v", err, ErrAckOutOfRange)
	}
}

func TestFlow_Drain(t *testing.T) {
	t.Parallel()

	h := newFlowHarness()
	flow, err := NewFlow(FlowOptions{ChunkSize: 16, Interval: 5 * time.Millisecond, Publisher: h.publisher})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })

	if _, err := flow.Write([]byte("pending")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- flow.Drain(ctx) }()

	select {
	case err := <-done:
		t.Fatalf("Drain() returned before ack: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	if err := flow.Ack(0); err != nil {
		t.Fatalf("Ack() error = %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Drain() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Drain() did not return after ack")
	}

	flow2, err := NewFlow(FlowOptions{ChunkSize: 16, Interval: 5 * time.Millisecond})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	defer func() { _ = flow2.Close() }()
	if _, err := flow2.Write([]byte("x")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	expired, cancelExpired := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancelExpired()
	if err := flow2.Drain(expired); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain(timeout) error = %v, want deadline", err)
	}
}

func TestFlow_LimitsAndLifecycle(t *testing.T) {
	t.Parallel()

	if _, err := NewFlow(FlowOptions{ChunkSize: -1}); !errors.Is(err, ErrInvalidFlow) {
		t.Fatalf("NewFlow(negative chunk) error = %v", err)
	}
	if _, err := NewFlow(FlowOptions{ChunkSize: 16, MaxPending: 8}); !errors.Is(err, ErrInvalidFlow) {
		t.Fatalf("NewFlow(max < chunk) error = %v", err)
	}
	if _, err := NewFlow(FlowOptions{MaxPending: 512 << 20}); !errors.Is(err, ErrInvalidFlow) {
		t.Fatalf("NewFlow(huge max) error = %v", err)
	}

	flow, err := NewFlow(FlowOptions{ChunkSize: 8, MaxPending: 16})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	if _, err := flow.Write(make([]byte, 9)); !errors.Is(err, ErrChunkTooLarge) {
		t.Fatalf("Write(large) error = %v, want %v", err, ErrChunkTooLarge)
	}
	if err := flow.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := flow.Close(); err != nil {
		t.Fatalf("Close(again) error = %v", err)
	}
	if _, err := flow.Write([]byte("x")); !errors.Is(err, ErrFlowClosed) {
		t.Fatalf("Write(closed) error = %v, want %v", err, ErrFlowClosed)
	}
	if err := flow.Ack(0); !errors.Is(err, ErrFlowClosed) {
		t.Fatalf("Ack(closed) error = %v, want %v", err, ErrFlowClosed)
	}
}

func TestFlow_LargeOutput(t *testing.T) {
	t.Parallel()

	chunks := make(chan Chunk, 512)
	var acked sync.WaitGroup
	acked.Add(1)

	var received atomic.Int64
	var maxPending atomic.Int64
	flow, err := NewFlow(FlowOptions{
		ChunkSize:  ChunkSize,
		Interval:   2 * time.Millisecond,
		MaxPending: 1 << 20,
		Publisher: func(chunk Chunk) {
			chunks <- chunk
		},
	})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })

	go func() {
		defer acked.Done()
		for chunk := range chunks {
			received.Add(int64(len(chunk.Data)))
			if pending, _ := flow.Pending(); int64(pending) > maxPending.Load() {
				maxPending.Store(int64(pending))
			}
			if err := flow.Ack(chunk.Seq); err != nil {
				t.Errorf("Ack() error = %v", err)
				return
			}
		}
	}()

	const total = 10 << 20
	block := bytes.Repeat([]byte("x"), 32<<10)
	for written := 0; written < total; {
		for flow.Paused() {
			time.Sleep(time.Millisecond)
		}
		n := min(len(block), total-written)
		count, err := flow.Write(block[:n])
		if err != nil {
			t.Fatalf("Write() error = %v", err)
		}
		written += count
	}
	if err := flow.Flush(); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for received.Load() < total && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	close(chunks)
	acked.Wait()

	if got := received.Load(); got != total {
		t.Fatalf("received %d bytes, want %d", got, total)
	}
	if got := maxPending.Load(); got > int64(1<<20+ChunkSize) {
		t.Fatalf("max pending = %d, want <= %d", got, 1<<20+ChunkSize)
	}
}

func TestFlow_ConcurrentWrites(t *testing.T) {
	t.Parallel()

	h := newFlowHarness()
	flow, err := NewFlow(FlowOptions{ChunkSize: 64, Interval: 5 * time.Millisecond, Publisher: h.publisher})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })

	const workers = 8
	const writes = 16
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < writes; j++ {
				if _, err := flow.Write([]byte("ab")); err != nil {
					t.Errorf("Write() error = %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if err := flow.Flush(); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}

	chunks, _ := h.snapshot()
	total := 0
	for i, chunk := range chunks {
		if chunk.Seq != uint64(i) {
			t.Fatalf("sequence gap at %d: %d", i, chunk.Seq)
		}
		total += len(chunk.Data)
	}
	if total != workers*writes*2 {
		t.Fatalf("total bytes = %d, want %d", total, workers*writes*2)
	}
}

func TestFlow_WriteFullChunks(t *testing.T) {
	t.Parallel()

	h := newFlowHarness()
	flow, err := NewFlow(FlowOptions{ChunkSize: 4, Interval: time.Hour, Publisher: h.publisher})
	if err != nil {
		t.Fatalf("NewFlow() error = %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })

	for _, data := range []string{"abcd", "efgh"} {
		if _, err := flow.Write([]byte(data)); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}
	chunks, _ := h.snapshot()
	if len(chunks) != 2 {
		t.Fatalf("chunks = %+v, want 2", chunks)
	}
	if !bytes.Equal(chunks[0].Data, []byte("abcd")) || !bytes.Equal(chunks[1].Data, []byte("efgh")) {
		t.Fatalf("data = %q, %q", chunks[0].Data, chunks[1].Data)
	}
}
