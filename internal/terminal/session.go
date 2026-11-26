package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/safego"
)

const (
	// DefaultTerm is the TERM value requested for new PTYs.
	DefaultTerm = "xterm-256color"
	// DefaultRows and DefaultCols are used when the UI reports no size.
	DefaultRows = 24
	DefaultCols = 80

	readBufferSize   = 32 << 10
	maxWriteBytes    = 64 << 10
	defaultDrainWait = 2 * time.Second
)

var (
	// ErrInvalidSession means session options were invalid.
	ErrInvalidSession = errors.New("terminal: invalid session options")
	// ErrInputTooLarge means one Write exceeded maxWriteBytes.
	ErrInputTooLarge = errors.New("terminal: input too large")
	// ErrSessionClosed means the session is no longer running.
	ErrSessionClosed = errors.New("terminal: session closed")
)

// EventType classifies terminal events sent to the UI.
type EventType string

const (
	// EventOutput carries a numbered output chunk.
	EventOutput EventType = "terminal.output"
	// EventTitle carries a sanitized OSC 0/2 title.
	EventTitle EventType = "terminal.title"
	// EventDir carries a sanitized OSC 7 directory.
	EventDir EventType = "terminal.dir"
	// EventLink carries an OSC 8 link (empty Text closes the link).
	EventLink EventType = "terminal.link"
	// EventClipboard carries an OSC 52 request when enabled.
	EventClipboard EventType = "terminal.clipboard"
	// EventDisconnected is published after output has been drained.
	EventDisconnected EventType = "terminal.disconnected"
	// EventError carries a non-fatal error string.
	EventError EventType = "terminal.error"
)

// Event is one terminal event.
type Event struct {
	Type  EventType `json:"type"`
	Chunk *Chunk    `json:"chunk,omitempty"`
	Text  string    `json:"text,omitempty"`
	Err   string    `json:"err,omitempty"`
}

// Publisher receives terminal events. It must not block.
type Publisher func(Event)

// SSHSession is the subset of *ssh.Session used by Session.
type SSHSession interface {
	RequestPty(term string, h, w int, modes ssh.TerminalModes) error
	Shell() error
	StdoutPipe() (io.Reader, error)
	StderrPipe() (io.Reader, error)
	StdinPipe() (io.WriteCloser, error)
	WindowChange(h, w int) error
	Wait() error
	Close() error
}

// SessionOptions configures a Session.
type SessionOptions struct {
	Session SSHSession
	Term    string
	Rows    uint16
	Cols    uint16
	Modes   ssh.TerminalModes

	Publisher       Publisher
	AllowClipboard  bool
	ResizeDebounce  time.Duration
	DrainTimeout    time.Duration
	FlowOptions     FlowOptions
	ScrollbackLines int
	ScrollbackBytes int
}

type windowSize struct {
	rows uint16
	cols uint16
}

// Session owns one PTY session and its data-plane goroutines.
type Session struct {
	session SSHSession
	events  Publisher
	flow    *Flow
	ring    *Ring
	term    string
	modes   ssh.TerminalModes

	drainTimeout time.Duration
	debounce     time.Duration

	emitMu       sync.Mutex
	pauseMu      sync.Mutex
	paused       bool
	pauseChanged chan struct{}

	mu                  sync.Mutex
	lastSize            windowSize
	allowClipboardValue bool
	stdin               io.WriteCloser
	closed              bool
	started             bool

	wg          sync.WaitGroup
	readerWG    sync.WaitGroup
	closeOnce   sync.Once
	stop        chan struct{}
	resizeMu    sync.Mutex
	pendingSize windowSize
	resizeWake  chan struct{}
}

// NewSession creates a terminal session. It does not request a PTY yet.
func NewSession(opts SessionOptions) (*Session, error) {
	if opts.Session == nil {
		return nil, ErrInvalidSession
	}
	if opts.Term == "" {
		opts.Term = DefaultTerm
	}
	if opts.Rows == 0 {
		opts.Rows = DefaultRows
	}
	if opts.Cols == 0 {
		opts.Cols = DefaultCols
	}
	if opts.Modes == nil {
		opts.Modes = ssh.TerminalModes{
			ssh.ECHO:          1,
			ssh.TTY_OP_ISPEED: 38400,
			ssh.TTY_OP_OSPEED: 38400,
		}
	}
	if opts.ResizeDebounce == 0 {
		opts.ResizeDebounce = 100 * time.Millisecond
	}
	if opts.ResizeDebounce < 0 {
		return nil, fmt.Errorf("%w: negative resize debounce", ErrInvalidSession)
	}
	if opts.DrainTimeout == 0 {
		opts.DrainTimeout = defaultDrainWait
	}
	if opts.DrainTimeout < 0 {
		return nil, fmt.Errorf("%w: negative drain timeout", ErrInvalidSession)
	}
	if opts.ScrollbackLines == 0 {
		opts.ScrollbackLines = DefaultScrollbackLines
	}
	if opts.ScrollbackBytes == 0 {
		opts.ScrollbackBytes = DefaultScrollbackBytes
	}

	ring, err := NewRing(opts.ScrollbackLines, opts.ScrollbackBytes)
	if err != nil {
		return nil, err
	}

	s := &Session{
		session:             opts.Session,
		events:              opts.Publisher,
		ring:                ring,
		term:                opts.Term,
		modes:               opts.Modes,
		allowClipboardValue: opts.AllowClipboard,
		drainTimeout:        opts.DrainTimeout,
		debounce:            opts.ResizeDebounce,
		pauseChanged:        make(chan struct{}),
		lastSize:            windowSize{rows: opts.Rows, cols: opts.Cols},
		stop:                make(chan struct{}),
		resizeWake:          make(chan struct{}, 1),
	}

	flowOpts := opts.FlowOptions
	flowOpts.Publisher = func(chunk Chunk) {
		s.emit(Event{Type: EventOutput, Chunk: &chunk})
	}
	flowOpts.OnPause = s.setPaused
	s.flow, err = NewFlow(flowOpts)
	if err != nil {
		return nil, err
	}

	return s, nil
}

// Start requests a PTY, launches the shell, and begins reading output. It
// returns once the remote shell is running; output continues in background.
func (s *Session) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrSessionClosed
	}
	if s.started {
		s.mu.Unlock()
		return fmt.Errorf("%w: already started", ErrInvalidSession)
	}
	s.started = true
	size := s.lastSize
	s.mu.Unlock()

	if err := s.session.RequestPty(s.term, int(size.rows), int(size.cols), s.modes); err != nil {
		return err
	}

	// x/crypto/ssh requires the pipes to be created before Shell starts.
	stdout, err := s.session.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := s.session.StderrPipe()
	if err != nil {
		return err
	}
	stdin, err := s.session.StdinPipe()
	if err != nil {
		return err
	}
	if err := s.session.Shell(); err != nil {
		return err
	}

	s.mu.Lock()
	s.stdin = stdin
	s.mu.Unlock()

	s.wg.Add(1)
	safego.Go("terminal.resizeLoop", func() { s.resizeLoop() })

	s.readerWG.Add(2)
	safego.Go("terminal.readLoop.stdout", func() {
		s.readLoop(ctx, stdout, NewParser(ParserOptions{AllowClipboard: s.allowClipboard()}))
	})
	safego.Go("terminal.readLoop.stderr", func() {
		s.readLoop(ctx, stderr, NewParser(ParserOptions{AllowClipboard: s.allowClipboard()}))
	})

	s.wg.Add(1)
	safego.Go("terminal.supervise", func() { s.supervise(ctx) }) //nolint:gosec // The drain after cancellation intentionally uses a fresh bounded context.

	return nil
}

// allowClipboard is stored separately so callers need not retain options.
func (s *Session) allowClipboard() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.allowClipboardValue
}

// SetAllowClipboard toggles OSC 52 events. It is disabled by default.
func (s *Session) SetAllowClipboard(allow bool) {
	s.mu.Lock()
	s.allowClipboardValue = allow
	s.mu.Unlock()
}

// Write sends user input to the PTY. Input is limited to maxWriteBytes per
// call so the UI cannot push unbounded data in one event.
func (s *Session) Write(data []byte) (int, error) {
	s.mu.Lock()
	if len(data) > maxWriteBytes {
		s.mu.Unlock()
		return 0, ErrInputTooLarge
	}
	if s.closed || s.stdin == nil {
		s.mu.Unlock()
		return 0, ErrSessionClosed
	}
	stdin := s.stdin
	s.mu.Unlock()

	return stdin.Write(data)
}

// Ack confirms output chunks up to and including seq.
func (s *Session) Ack(seq uint64) error {
	return s.flow.Ack(seq)
}

// Resize requests a window change. Zero dimensions are ignored so hidden
// panes never send 0x0. Only the latest request within the debounce window
// is kept.
func (s *Session) Resize(rows, cols uint16) {
	if rows == 0 || cols == 0 {
		return
	}
	s.resizeMu.Lock()
	s.pendingSize = windowSize{rows: rows, cols: cols}
	s.resizeMu.Unlock()

	select {
	case s.resizeWake <- struct{}{}:
	default:
	}
}

// Scrollback returns a snapshot of remembered lines, oldest first.
func (s *Session) Scrollback() []string {
	return s.ring.Lines()
}

// Flow returns the output flow controller.
func (s *Session) Flow() *Flow {
	return s.flow
}

// Close stops all goroutines and closes the SSH session. It is idempotent.
func (s *Session) Close() error {
	s.shutdown()
	s.readerWG.Wait()
	s.wg.Wait()
	return nil
}

func (s *Session) shutdown() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		stdin := s.stdin
		s.mu.Unlock()

		if stdin != nil {
			_ = stdin.Close()
		}
		close(s.stop)
		_ = s.session.Close()
		_ = s.flow.Close()
		// Flow.Close never reports a resume, so clear the pause state here;
		// otherwise a session closed under backpressure stays paused forever.
		s.setPaused(false)
	})
}

func (s *Session) resizeLoop() {
	defer s.wg.Done()

	var timer *time.Timer
	var timerCh <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	var pending windowSize
	for {
		select {
		case <-s.resizeWake:
			s.resizeMu.Lock()
			pending = s.pendingSize
			s.resizeMu.Unlock()
			if timer == nil {
				timer = time.NewTimer(s.debounce)
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(s.debounce)
			}
			timerCh = timer.C
		case <-timerCh:
			timerCh = nil
			s.mu.Lock()
			changed := pending != s.lastSize
			if changed {
				s.lastSize = pending
			}
			s.mu.Unlock()
			if changed {
				if err := s.session.WindowChange(int(pending.rows), int(pending.cols)); err != nil {
					s.emit(Event{Type: EventError, Err: err.Error()})
				}
			}
		case <-s.stop:
			return
		}
	}
}

func (s *Session) readLoop(ctx context.Context, reader io.Reader, parser *Parser) {
	defer s.readerWG.Done()

	buffer := make([]byte, readBufferSize)
	var partial []byte
	for {
		if err := s.waitWhilePaused(ctx); err != nil {
			return
		}
		n, err := reader.Read(buffer)
		if n > 0 {
			parser.allowClipboard = s.allowClipboard()
			clean, events := parser.Parse(buffer[:n])
			for _, event := range events {
				s.emit(oscEvent(event))
			}
			partial = s.feedScrollback(partial, clean)
			s.writeFlow(clean)
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) writeFlow(data []byte) {
	for len(data) > 0 {
		n := min(len(data), s.flow.chunkSize)
		if _, err := s.flow.Write(data[:n]); err != nil {
			s.emit(Event{Type: EventError, Err: err.Error()})
			return
		}
		data = data[n:]
	}
}

func (s *Session) feedScrollback(partial, data []byte) []byte {
	line := append(partial, data...)
	for {
		index := -1
		for i, b := range line {
			if b == '\n' {
				index = i
				break
			}
		}
		if index < 0 {
			break
		}
		s.ring.Push(string(trimCR(line[:index])))
		line = line[index+1:]
	}
	if len(line) > maxRingLineBytes {
		s.ring.Push(string(line[:maxRingLineBytes]))
		line = nil
	}
	return append([]byte(nil), line...)
}

func trimCR(data []byte) []byte {
	if len(data) > 0 && data[len(data)-1] == '\r' {
		return data[:len(data)-1]
	}
	return data
}

func (s *Session) supervise(ctx context.Context) {
	defer s.wg.Done()

	readersDone := make(chan struct{})
	s.wg.Add(1)
	safego.Go("terminal.readersWait", func() {
		defer s.wg.Done()
		s.readerWG.Wait()
		close(readersDone)
	})

	waitDone := make(chan error, 1)
	s.wg.Add(1)
	safego.Go("terminal.sessionWait", func() {
		defer s.wg.Done()
		waitDone <- s.session.Wait()
	})

	select {
	case <-readersDone:
	case <-ctx.Done():
		_ = s.session.Close()
	case <-s.stop:
	}

	timer := time.NewTimer(s.drainTimeout)
	select {
	case err := <-waitDone:
		if err != nil && !errors.Is(err, io.EOF) {
			s.emit(Event{Type: EventError, Err: err.Error()})
		}
		if !timer.Stop() {
			<-timer.C
		}
	case <-timer.C:
		_ = s.session.Close()
	}

	// Always drain before announcing the disconnect to the UI.
	drainCtx, cancel := context.WithTimeout(context.Background(), s.drainTimeout)
	defer cancel()
	if err := s.flow.Drain(drainCtx); err != nil {
		s.emit(Event{Type: EventError, Err: err.Error()})
	}

	s.emit(Event{Type: EventDisconnected})
	s.shutdown()
}

func (s *Session) emit(event Event) {
	if s.events == nil {
		return
	}
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	s.events(event)
}

func (s *Session) setPaused(paused bool) {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	if s.paused == paused {
		return
	}
	s.paused = paused
	close(s.pauseChanged)
	s.pauseChanged = make(chan struct{})
}

func (s *Session) waitWhilePaused(ctx context.Context) error {
	for {
		s.pauseMu.Lock()
		if !s.paused {
			s.pauseMu.Unlock()
			return nil
		}
		changed := s.pauseChanged
		s.pauseMu.Unlock()

		select {
		case <-changed:
		case <-s.stop:
			// Shutdown must always be able to unblock a paused reader, even
			// when the caller passed a context that never ends.
			return ErrSessionClosed
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func oscEvent(event OSCEvent) Event {
	switch event.Kind {
	case OSCKindTitle:
		return Event{Type: EventTitle, Text: event.Text}
	case OSCKindDir:
		return Event{Type: EventDir, Text: event.Text}
	case OSCKindLink:
		return Event{Type: EventLink, Text: event.Text}
	case OSCKindClipboard:
		return Event{Type: EventClipboard, Text: event.Text}
	default:
		return Event{Type: EventError, Err: "unknown OSC event"}
	}
}
