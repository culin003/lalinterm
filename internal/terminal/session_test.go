package terminal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type fakeStream struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	ch     chan struct{}
	closed bool
}

func newFakeStream() *fakeStream {
	return &fakeStream{ch: make(chan struct{}, 1)}
}

func (s *fakeStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	n, _ := s.buf.Write(p)
	select {
	case s.ch <- struct{}{}:
	default:
	}
	return n, nil
}

func (s *fakeStream) Read(p []byte) (int, error) {
	for {
		s.mu.Lock()
		if s.buf.Len() > 0 {
			n, _ := s.buf.Read(p)
			s.mu.Unlock()
			return n, nil
		}
		if s.closed {
			s.mu.Unlock()
			return 0, io.EOF
		}
		ch := s.ch
		s.mu.Unlock()
		<-ch
	}
}

func (s *fakeStream) Close() error {
	s.mu.Lock()
	s.closed = true
	select {
	case s.ch <- struct{}{}:
	default:
	}
	s.mu.Unlock()
	return nil
}

type fakeSSHSession struct {
	mu      sync.Mutex
	term    string
	rows    int
	cols    int
	modes   ssh.TerminalModes
	shell   bool
	writes  [][]byte
	resizes [][2]int

	ptyErr    error
	shellErr  error
	stdoutErr error
	stderrErr error
	writeErr  error
	resizeErr error
	waitErr   error

	stdout   *fakeStream
	stderr   *fakeStream
	waitDone chan struct{}
	once     sync.Once
}

func newFakeSSHSession() *fakeSSHSession {
	return &fakeSSHSession{
		stdout:   newFakeStream(),
		stderr:   newFakeStream(),
		waitDone: make(chan struct{}),
	}
}

func (f *fakeSSHSession) RequestPty(term string, h, w int, modes ssh.TerminalModes) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.term, f.rows, f.cols, f.modes = term, h, w, modes
	return f.ptyErr
}

func (f *fakeSSHSession) Shell() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.shellErr != nil {
		return f.shellErr
	}
	f.shell = true
	return nil
}

func (f *fakeSSHSession) StdoutPipe() (io.Reader, error) {
	if f.stdoutErr != nil {
		return nil, f.stdoutErr
	}
	return f.stdout, nil
}

func (f *fakeSSHSession) StderrPipe() (io.Reader, error) {
	if f.stderrErr != nil {
		return nil, f.stderrErr
	}
	return f.stderr, nil
}

func (f *fakeSSHSession) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	f.writes = append(f.writes, append([]byte(nil), p...))
	return len(p), nil
}

type fakeStdin struct {
	owner *fakeSSHSession
}

func (w *fakeStdin) Write(p []byte) (int, error) { return w.owner.Write(p) }
func (*fakeStdin) Close() error                  { return nil }

func (f *fakeSSHSession) StdinPipe() (io.WriteCloser, error) {
	return &fakeStdin{owner: f}, nil
}

func (f *fakeSSHSession) WindowChange(h, w int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resizeErr != nil {
		return f.resizeErr
	}
	f.resizes = append(f.resizes, [2]int{h, w})
	return nil
}

func (f *fakeSSHSession) Wait() error {
	<-f.waitDone
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waitErr
}

func (f *fakeSSHSession) Close() error {
	f.once.Do(func() {
		_ = f.stdout.Close()
		_ = f.stderr.Close()
		close(f.waitDone)
	})
	return nil
}

func (f *fakeSSHSession) snapshot() (string, int, int, bool, [][]byte, [][2]int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	writes := make([][]byte, len(f.writes))
	copy(writes, f.writes)
	resizes := append([][2]int(nil), f.resizes...)
	return f.term, f.rows, f.cols, f.shell, writes, resizes
}

func (f *fakeSSHSession) send(data string) {
	_, _ = f.stdout.Write([]byte(data))
}

type sessionEvents struct {
	mu     sync.Mutex
	events []Event
	ch     chan Event
}

func newSessionEvents() *sessionEvents {
	return &sessionEvents{ch: make(chan Event, 256)}
}

func (e *sessionEvents) publish(event Event) {
	e.mu.Lock()
	e.events = append(e.events, event)
	e.mu.Unlock()
	e.ch <- event
}

func (e *sessionEvents) wait(t *testing.T, kind EventType) Event {
	t.Helper()

	deadline := time.After(3 * time.Second)
	for {
		select {
		case event := <-e.ch:
			if event.Type == kind {
				return event
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q", kind)
		}
	}
}

func (e *sessionEvents) all() []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Event(nil), e.events...)
}

func newTestSession(t *testing.T, fake *fakeSSHSession, mutate func(*SessionOptions)) (*Session, *sessionEvents) {
	t.Helper()

	events := newSessionEvents()
	opts := SessionOptions{
		Session:         fake,
		Publisher:       events.publish,
		ResizeDebounce:  5 * time.Millisecond,
		DrainTimeout:    40 * time.Millisecond,
		ScrollbackLines: 100,
		ScrollbackBytes: 1 << 20,
		FlowOptions: FlowOptions{
			ChunkSize: 64,
			Interval:  5 * time.Millisecond,
		},
	}
	if mutate != nil {
		mutate(&opts)
	}

	session, err := NewSession(opts)
	if err != nil {
		t.Fatalf("NewSession() error = %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	return session, events
}

func TestSession_StartAndOutput(t *testing.T) {
	t.Parallel()

	fake := newFakeSSHSession()
	session, events := newTestSession(t, fake, nil)

	if err := session.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	term, rows, cols, shell, _, _ := fake.snapshot()
	if term != DefaultTerm || rows != DefaultRows || cols != DefaultCols || !shell {
		t.Fatalf("PTY = %q %dx%d shell=%v", term, rows, cols, shell)
	}

	fake.send("\x1b]0;My Title\x07hello\r\n")
	title := events.wait(t, EventTitle)
	if title.Text != "My Title" {
		t.Fatalf("title = %q", title.Text)
	}
	output := events.wait(t, EventOutput)
	if output.Chunk == nil || !strings.Contains(string(output.Chunk.Data), "hello") {
		t.Fatalf("output = %+v", output.Chunk)
	}
	if err := session.Ack(output.Chunk.Seq); err != nil {
		t.Fatalf("Ack() error = %v", err)
	}
	if lines := session.Scrollback(); len(lines) != 1 || lines[0] != "hello" {
		t.Fatalf("Scrollback() = %v", lines)
	}

	_ = fake.stdout.Close()
	_ = fake.stderr.Close()
	events.wait(t, EventDisconnected)

	if err := session.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := session.Close(); err != nil {
		t.Fatalf("Close(again) error = %v", err)
	}
}

func TestSession_Backpressure(t *testing.T) {
	t.Parallel()

	fake := newFakeSSHSession()
	session, events := newTestSession(t, fake, func(opts *SessionOptions) {
		opts.FlowOptions.ChunkSize = 8
		opts.FlowOptions.MaxPending = 16
		opts.DrainTimeout = 20 * time.Millisecond
	})

	if err := session.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	for _, data := range []string{"12345678", "abcdefgh"} {
		if _, err := session.Flow().Write([]byte(data)); err != nil {
			t.Fatalf("Flow.Write() error = %v", err)
		}
	}
	if !session.Flow().Paused() {
		t.Fatal("Paused() = false")
	}
	before := len(events.all())
	fake.send("more data")
	time.Sleep(30 * time.Millisecond)
	if after := len(events.all()); after != before {
		t.Fatalf("reader continued while paused: %d -> %d", before, after)
	}

	chunks := outputChunks(events.all())
	if len(chunks) < 2 {
		t.Fatalf("chunks = %d", len(chunks))
	}
	if err := session.Ack(chunks[0].Seq); err != nil {
		t.Fatalf("Ack() error = %v", err)
	}
	output := waitOutputSeq(t, events, chunks[0].Seq+2)
	if output.Chunk == nil || string(output.Chunk.Data) != "more dat" {
		t.Fatalf("output after resume = %+v", output.Chunk)
	}
	for _, chunk := range outputChunks(events.all()) {
		_ = session.Ack(chunk.Seq)
	}

	_ = fake.stdout.Close()
	_ = fake.stderr.Close()
	events.wait(t, EventDisconnected)
}

func waitOutputSeq(t *testing.T, events *sessionEvents, want uint64) Event {
	t.Helper()

	deadline := time.After(3 * time.Second)
	var seen []uint64
	for {
		select {
		case event := <-events.ch:
			if event.Type == EventOutput && event.Chunk != nil {
				seen = append(seen, event.Chunk.Seq)
				if event.Chunk.Seq == want {
					return event
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for output seq %d, saw %v", want, seen)
		}
	}
}

func outputChunks(events []Event) []Chunk {
	var chunks []Chunk
	for _, event := range events {
		if event.Type == EventOutput && event.Chunk != nil {
			chunks = append(chunks, *event.Chunk)
		}
	}
	return chunks
}

func TestSession_ResizeDebounce(t *testing.T) {
	t.Parallel()

	fake := newFakeSSHSession()
	session, events := newTestSession(t, fake, func(opts *SessionOptions) {
		opts.ResizeDebounce = 10 * time.Millisecond
	})

	if err := session.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	session.Resize(0, 0)
	session.Resize(DefaultRows, DefaultCols)
	session.Resize(100, 40)
	session.Resize(110, 50)
	time.Sleep(40 * time.Millisecond)

	_, _, _, _, _, resizes := fake.snapshot()
	if len(resizes) != 1 || resizes[0] != [2]int{110, 50} {
		t.Fatalf("resizes = %v", resizes)
	}

	fake.mu.Lock()
	fake.resizeErr = errors.New("resize failed")
	fake.mu.Unlock()
	session.Resize(120, 60)
	if event := events.wait(t, EventError); event.Err != "resize failed" {
		t.Fatalf("error event = %+v", event)
	}
}

func TestSession_InputAndAck(t *testing.T) {
	t.Parallel()

	fake := newFakeSSHSession()
	session, _ := newTestSession(t, fake, nil)
	if err := session.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	if _, err := session.Write(make([]byte, maxWriteBytes+1)); !errors.Is(err, ErrInputTooLarge) {
		t.Fatalf("Write(large) error = %v, want %v", err, ErrInputTooLarge)
	}
	if _, err := session.Write([]byte("abc")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if err := session.Ack(99); !errors.Is(err, ErrAckOutOfRange) {
		t.Fatalf("Ack(99) error = %v, want %v", err, ErrAckOutOfRange)
	}
	_, _, _, _, writes, _ := fake.snapshot()
	if len(writes) != 1 || string(writes[0]) != "abc" {
		t.Fatalf("writes = %v", writes)
	}
}

func TestSession_OSCEvents(t *testing.T) {
	t.Parallel()

	fake := newFakeSSHSession()
	session, events := newTestSession(t, fake, nil)

	if err := session.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	fake.send("\x1b]7;file:///srv/app\x07")
	if event := events.wait(t, EventDir); event.Text != "/srv/app" {
		t.Fatalf("dir = %+v", event)
	}
	fake.send("\x1b]8;;https://example.com\x07")
	if event := events.wait(t, EventLink); event.Text != "https://example.com" {
		t.Fatalf("link = %+v", event)
	}
	fake.send("\x1b]52;c;c2VjcmV0\x07")
	time.Sleep(30 * time.Millisecond)
	for _, event := range events.all() {
		if event.Type == EventClipboard {
			t.Fatal("clipboard event emitted while disabled")
		}
	}

	session.SetAllowClipboard(true)
	fake.send("\x1b]52;c;c2VjcmV0\x07")
	if event := events.wait(t, EventClipboard); event.Text != "c2VjcmV0" {
		t.Fatalf("clipboard = %+v", event)
	}

	_ = fake.stdout.Close()
	_ = fake.stderr.Close()
	events.wait(t, EventDisconnected)
}

func TestSession_ContextCancellation(t *testing.T) {
	t.Parallel()

	fake := newFakeSSHSession()
	session, events := newTestSession(t, fake, nil)
	ctx, cancel := context.WithCancel(context.Background())

	if err := session.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	cancel()
	events.wait(t, EventDisconnected)
}

func TestSession_Validation(t *testing.T) {
	t.Parallel()

	if _, err := NewSession(SessionOptions{}); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("NewSession(nil) error = %v", err)
	}
	fake := newFakeSSHSession()
	if _, err := NewSession(SessionOptions{Session: fake, ResizeDebounce: -time.Second}); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("NewSession(negative debounce) error = %v", err)
	}
	if _, err := NewSession(SessionOptions{Session: fake, DrainTimeout: -time.Second}); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("NewSession(negative drain) error = %v", err)
	}
	if _, err := NewSession(SessionOptions{Session: fake, ScrollbackLines: 0, ScrollbackBytes: -1}); err == nil {
		t.Fatal("NewSession(invalid ring) error = nil")
	}
	if _, err := NewSession(SessionOptions{Session: fake, FlowOptions: FlowOptions{ChunkSize: -1}}); err == nil {
		t.Fatal("NewSession(invalid flow) error = nil")
	}
}

func TestSession_StartErrors(t *testing.T) {
	t.Parallel()

	t.Run("pty", func(t *testing.T) {
		t.Parallel()

		fake := newFakeSSHSession()
		fake.ptyErr = errors.New("pty denied")
		session, _ := newTestSession(t, fake, nil)
		if err := session.Start(context.Background()); err == nil {
			t.Fatal("Start() error = nil")
		}
	})

	t.Run("shell", func(t *testing.T) {
		t.Parallel()

		fake := newFakeSSHSession()
		fake.shellErr = errors.New("shell denied")
		session, _ := newTestSession(t, fake, nil)
		if err := session.Start(context.Background()); err == nil {
			t.Fatal("Start() error = nil")
		}
	})

	t.Run("stdout", func(t *testing.T) {
		t.Parallel()

		fake := newFakeSSHSession()
		fake.stdoutErr = errors.New("pipe failed")
		session, _ := newTestSession(t, fake, nil)
		if err := session.Start(context.Background()); err == nil {
			t.Fatal("Start() error = nil")
		}
	})

	t.Run("stderr", func(t *testing.T) {
		t.Parallel()

		fake := newFakeSSHSession()
		fake.stderrErr = errors.New("pipe failed")
		session, _ := newTestSession(t, fake, nil)
		if err := session.Start(context.Background()); err == nil {
			t.Fatal("Start() error = nil")
		}
	})

	t.Run("closed", func(t *testing.T) {
		t.Parallel()

		fake := newFakeSSHSession()
		session, _ := newTestSession(t, fake, nil)
		if err := session.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
		if err := session.Start(context.Background()); !errors.Is(err, ErrSessionClosed) {
			t.Fatalf("Start(closed) error = %v", err)
		}
		if _, err := session.Write([]byte("x")); !errors.Is(err, ErrSessionClosed) {
			t.Fatalf("Write(closed) error = %v", err)
		}
	})
}

func TestSession_WriteError(t *testing.T) {
	t.Parallel()

	fake := newFakeSSHSession()
	fake.writeErr = errors.New("write failed")
	session, _ := newTestSession(t, fake, nil)
	if err := session.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	if _, err := session.Write([]byte("x")); err == nil {
		t.Fatal("Write() error = nil")
	}
}
