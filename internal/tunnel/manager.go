// Package tunnel manages local, remote, and dynamic (SOCKS5) SSH forwards.
// Listeners and connections are owned by a Manager and always cleaned up on
// success, failure, cancellation, and SSH reconnect paths.
package tunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cooper/lalinterm/internal/safego"
)

const (
	defaultMaxConnections = 256
	copyBufferSize        = 64 << 10
	maxSOCKSRequest       = 512
	maxReconnectAttempts  = 10
	initialBackoff        = 100 * time.Millisecond
	maxBackoff            = 5 * time.Second
)

var (
	// ErrInvalidConfig means a tunnel configuration failed validation.
	ErrInvalidConfig = errors.New("tunnel: invalid config")
	// ErrPortConflict means the bind address is already in use.
	ErrPortConflict = errors.New("tunnel: port conflict")
	// ErrExposure means binding to a non-loopback address lacks confirmation.
	ErrExposure = errors.New("tunnel: external bind requires confirmation")
	// ErrAlreadyRunning means the tunnel ID is already active.
	ErrAlreadyRunning = errors.New("tunnel: already running")
	// ErrNotFound means the tunnel ID is unknown.
	ErrNotFound = errors.New("tunnel: not found")
	// ErrManagerClosed means the manager was closed and cannot start tunnels.
	ErrManagerClosed = errors.New("tunnel: manager closed")
	// ErrSOCKS means a SOCKS5 request was rejected.
	ErrSOCKS = errors.New("tunnel: unsupported SOCKS5 request")
)

// Type selects the forwarding mode.
type Type string

const (
	// TypeLocal forwards a local listener to a remote target.
	TypeLocal Type = "local"
	// TypeRemote forwards a remote listener to a local target.
	TypeRemote Type = "remote"
	// TypeDynamic exposes a local SOCKS5 proxy.
	TypeDynamic Type = "dynamic"
)

// Config describes one tunnel.
type Config struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	HostID        string `json:"host_id"`
	Type          Type   `json:"type"`
	BindAddr      string `json:"bind_addr"`
	TargetAddr    string `json:"target_addr,omitempty"`
	AutoStart     bool   `json:"auto_start,omitempty"`
	AllowExternal bool   `json:"allow_external,omitempty"`
	RemoteDNS     bool   `json:"remote_dns,omitempty"`
}

func (c Config) validate() error {
	if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("%w: id and name are required", ErrInvalidConfig)
	}
	if len(c.ID) > 128 || len(c.Name) > 128 {
		return fmt.Errorf("%w: id or name is too long", ErrInvalidConfig)
	}
	if c.Type != TypeLocal && c.Type != TypeRemote && c.Type != TypeDynamic {
		return fmt.Errorf("%w: unknown type %q", ErrInvalidConfig, c.Type)
	}
	if strings.TrimSpace(c.BindAddr) == "" {
		return fmt.Errorf("%w: bind address is required", ErrInvalidConfig)
	}
	if c.Type == TypeLocal && strings.TrimSpace(c.TargetAddr) == "" {
		return fmt.Errorf("%w: local forward needs a target", ErrInvalidConfig)
	}
	if c.Type == TypeRemote && strings.TrimSpace(c.TargetAddr) == "" {
		return fmt.Errorf("%w: remote forward needs a target", ErrInvalidConfig)
	}
	if !isLoopbackBind(c.BindAddr) && !c.AllowExternal {
		return fmt.Errorf("%w: %s", ErrExposure, c.BindAddr)
	}
	if len(c.BindAddr) > 512 || len(c.TargetAddr) > 512 {
		return fmt.Errorf("%w: address is too long", ErrInvalidConfig)
	}

	return nil
}

func isLoopbackBind(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "" {
		return false
	}
	ip := net.ParseIP(host)
	if ip != nil {
		return ip.IsLoopback()
	}
	return strings.EqualFold(host, "localhost")
}

// SSHClient is the subset of *ssh.Client used by tunnels.
type SSHClient interface {
	Dial(network, addr string) (net.Conn, error)
	Listen(network, addr string) (net.Listener, error)
	Wait() error
	Close() error
}

// ClientProvider opens a fresh SSH client for a tunnel.
type ClientProvider func(ctx context.Context, cfg Config) (SSHClient, error)

// Status reports tunnel state.
type Status string

const (
	// StatusStarting means the tunnel is acquiring a client or listener.
	StatusStarting Status = "starting"
	// StatusRunning means the listener is active.
	StatusRunning Status = "running"
	// StatusDegraded means a reconnect attempt is in progress.
	StatusDegraded Status = "degraded"
	// StatusStopped means the tunnel was closed.
	StatusStopped Status = "stopped"
	// StatusFailed means reconnection gave up.
	StatusFailed Status = "failed"
)

// Event is published on tunnel state changes.
type Event struct {
	ID     string `json:"id"`
	Status Status `json:"status"`
	Err    string `json:"err,omitempty"`
}

// Publisher receives tunnel events. It must not block.
type Publisher func(Event)

// ManagerOptions configures a Manager.
type ManagerOptions struct {
	Provider       ClientProvider
	MaxConnections int
	Publisher      Publisher
}

// Stats is a point-in-time tunnel snapshot.
type Stats struct {
	ID       string `json:"id"`
	HostID   string `json:"host_id,omitempty"`
	Type     Type   `json:"type"`
	Status   Status `json:"status"`
	BindAddr string `json:"bind_addr"`
	// BoundAddr is the real listener address. It differs from BindAddr when a
	// port of 0 was requested (the OS then chooses a free port).
	BoundAddr   string `json:"bound_addr,omitempty"`
	Connections int    `json:"connections"`
	BytesIn     int64  `json:"bytes_in"`
	BytesOut    int64  `json:"bytes_out"`
	LastError   string `json:"last_error,omitempty"`
}

type tunnelRuntime struct {
	cfg      Config
	cancel   context.CancelFunc
	maxConns int

	mu        sync.Mutex
	client    SSHClient
	listener  net.Listener
	boundAddr string
	conns     map[net.Conn]struct{}
	status    Status
	lastErr   string

	bytesIn  atomic.Int64
	bytesOut atomic.Int64

	wg sync.WaitGroup
}

// Manager owns all tunnel runtimes.
type Manager struct {
	provider  ClientProvider
	maxConns  int
	publisher Publisher

	mu      sync.Mutex
	closed  bool
	runTime map[string]*tunnelRuntime
}

// NewManager creates a tunnel manager.
func NewManager(opts ManagerOptions) (*Manager, error) {
	if opts.Provider == nil {
		return nil, errors.New("tunnel: nil provider")
	}
	if opts.MaxConnections == 0 {
		opts.MaxConnections = defaultMaxConnections
	}
	if opts.MaxConnections < 1 || opts.MaxConnections > 4096 {
		return nil, fmt.Errorf("tunnel: max connections must be between 1 and 4096")
	}

	return &Manager{
		provider:  opts.Provider,
		maxConns:  opts.MaxConnections,
		publisher: opts.Publisher,
		runTime:   make(map[string]*tunnelRuntime),
	}, nil
}

// Start launches a tunnel and returns once it is running or fails to bind.
func (m *Manager) Start(ctx context.Context, cfg Config) error {
	if err := cfg.validate(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrManagerClosed
	}
	if _, exists := m.runTime[cfg.ID]; exists {
		m.mu.Unlock()
		return ErrAlreadyRunning
	}
	runCtx, cancel := context.WithCancel(ctx)
	runtime := &tunnelRuntime{
		cfg:      cfg,
		cancel:   cancel,
		maxConns: m.maxConns,
		conns:    make(map[net.Conn]struct{}),
		status:   StatusStarting,
	}
	m.runTime[cfg.ID] = runtime
	// Add must happen inside the critical section so that any Stop/Close that
	// observes this runtime in the map is guaranteed to Wait for a counter
	// that is already non-zero.
	runtime.wg.Add(1)
	m.mu.Unlock()

	m.publish(Event{ID: cfg.ID, Status: StatusStarting})
	ready := make(chan error, 1)
	safego.Go("tunnel.run", func() {
		defer runtime.wg.Done()
		_ = runtime.run(runCtx, m, ready)
	})

	select {
	case err := <-ready:
		if err != nil {
			m.removeRuntime(cfg.ID)
			cancel()
			return err
		}
		return nil
	case <-ctx.Done():
		// Never block forever on ready: cancel the runtime and let run unwind.
		m.removeRuntime(cfg.ID)
		cancel()
		return ctx.Err()
	}
}

// Stop closes one tunnel and waits for its goroutines.
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	runtime := m.runTime[id]
	if runtime == nil {
		m.mu.Unlock()
		return ErrNotFound
	}
	delete(m.runTime, id)
	runtime.cancel()
	m.mu.Unlock()

	runtime.stopConnections()
	runtime.closeListener()
	runtime.wg.Wait()

	m.publish(Event{ID: id, Status: StatusStopped})
	return nil
}

// Stats returns a snapshot sorted by ID.
func (m *Manager) Stats() []Stats {
	m.mu.Lock()
	runtimes := make([]*tunnelRuntime, 0, len(m.runTime))
	for _, runtime := range m.runTime {
		runtimes = append(runtimes, runtime)
	}
	m.mu.Unlock()

	out := make([]Stats, 0, len(runtimes))
	for _, runtime := range runtimes {
		out = append(out, runtime.snapshot())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Close stops all tunnels.
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	runtimes := make([]*tunnelRuntime, 0, len(m.runTime))
	for _, runtime := range m.runTime {
		runtime.cancel()
		runtimes = append(runtimes, runtime)
	}
	m.runTime = make(map[string]*tunnelRuntime)
	m.mu.Unlock()

	for _, runtime := range runtimes {
		runtime.stopConnections()
		runtime.closeListener()
		runtime.wg.Wait()
		m.publish(Event{ID: runtime.cfg.ID, Status: StatusStopped})
	}

	return nil
}

func (m *Manager) removeRuntime(id string) {
	m.mu.Lock()
	delete(m.runTime, id)
	m.mu.Unlock()
}

func (m *Manager) publish(event Event) {
	if m.publisher != nil {
		m.publisher(event)
	}
}

func (r *tunnelRuntime) run(ctx context.Context, m *Manager, ready chan<- error) (err error) {
	backoff := initialBackoff
	first := true
	signaled := false
	signal := func(err error) {
		if !signaled {
			signaled = true
			ready <- err
		}
	}
	// Every exit path must release Start, including a panic: otherwise the
	// caller blocks forever on <-ready.
	defer func() {
		if recovered := recover(); recovered != nil {
			signal(fmt.Errorf("tunnel: panic: %v", recovered))
			panic(recovered) // re-raise so safego logs it with a stack trace
		}
		signal(err)
	}()
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			r.setStatus(StatusStopped, "")
			return ctx.Err()
		}

		client, err := m.provider(ctx, r.cfg)
		if err != nil {
			r.setStatus(StatusFailed, err.Error())
			m.publish(Event{ID: r.cfg.ID, Status: StatusFailed, Err: err.Error()})
			if first {
				signal(err)
				return err
			}
			if attempt >= maxReconnectAttempts {
				return err
			}
			if err := sleepContext(ctx, backoff); err != nil {
				return err
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}

		listener, err := r.openListener(client)
		if err != nil {
			_ = client.Close()
			r.setStatus(StatusFailed, err.Error())
			m.publish(Event{ID: r.cfg.ID, Status: StatusFailed, Err: err.Error()})
			if first {
				signal(err)
				return err
			}
			if attempt >= maxReconnectAttempts {
				return err
			}
			if err := sleepContext(ctx, backoff); err != nil {
				return err
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}

		r.setClient(client, listener)
		backoff = initialBackoff
		signal(nil)
		if !first {
			m.publish(Event{ID: r.cfg.ID, Status: StatusRunning})
		}
		first = false
		r.setStatus(StatusRunning, "")

		serveErr := r.serve(ctx, listener)
		r.setClient(nil, nil)
		_ = client.Close()
		_ = listener.Close()

		if ctx.Err() != nil {
			r.setStatus(StatusStopped, "")
			return nil //nolint:nilerr // A serve error during shutdown is expected.
		}
		r.setStatus(StatusDegraded, serveErr.Error())
		m.publish(Event{ID: r.cfg.ID, Status: StatusDegraded, Err: serveErr.Error()})
		if attempt >= maxReconnectAttempts {
			r.setStatus(StatusFailed, serveErr.Error())
			m.publish(Event{ID: r.cfg.ID, Status: StatusFailed, Err: serveErr.Error()})
			return serveErr
		}
		if err := sleepContext(ctx, backoff); err != nil {
			return err
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (r *tunnelRuntime) openListener(client SSHClient) (net.Listener, error) {
	switch r.cfg.Type {
	case TypeLocal, TypeDynamic:
		listener, err := net.Listen("tcp", r.cfg.BindAddr)
		if err != nil {
			return nil, classifyListenError(err, r.cfg.BindAddr)
		}
		return listener, nil
	case TypeRemote:
		listener, err := client.Listen("tcp", r.cfg.BindAddr)
		if err != nil {
			return nil, classifyListenError(err, r.cfg.BindAddr)
		}
		return listener, nil
	default:
		return nil, ErrInvalidConfig
	}
}

func classifyListenError(err error, addr string) error {
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "address already in use") ||
		strings.Contains(message, "port is already") ||
		strings.Contains(message, "eaddrinuse") {
		suggestion := suggestPort(addr)
		return fmt.Errorf("%w: %s (try %s): %w", ErrPortConflict, addr, suggestion, err)
	}
	return err
}

func suggestPort(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return addr
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().String()
}

func (r *tunnelRuntime) serve(ctx context.Context, listener net.Listener) error {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			_ = conn.Close()
			return ctx.Err()
		}

		r.mu.Lock()
		if len(r.conns) >= r.maxConns {
			r.mu.Unlock()
			_ = conn.Close()
			continue
		}
		r.conns[conn] = struct{}{}
		client := r.client
		r.mu.Unlock()

		r.wg.Add(1)
		safego.Go("tunnel.handleConn", func() {
			defer r.wg.Done()
			defer func() {
				r.mu.Lock()
				delete(r.conns, conn)
				r.mu.Unlock()
				_ = conn.Close()
			}()
			if err := r.handleConn(ctx, client, conn); err != nil && ctx.Err() == nil {
				r.setLastError(err.Error())
			}
		})
	}
}

func (r *tunnelRuntime) handleConn(ctx context.Context, client SSHClient, conn net.Conn) error {
	if r.cfg.Type == TypeDynamic {
		return handleSOCKS5(ctx, client, conn, r.cfg.RemoteDNS, r)
	}

	target := r.cfg.TargetAddr
	if r.cfg.Type == TypeRemote {
		// Remote forwards dial the local target directly.
		var dialer net.Dialer
		local, err := dialer.DialContext(ctx, "tcp", target)
		if err != nil {
			return err
		}
		defer func() { _ = local.Close() }()
		return pipe(conn, local, r, ctx)
	}

	remote, err := client.Dial("tcp", target)
	if err != nil {
		return err
	}
	defer func() { _ = remote.Close() }()
	return pipe(conn, remote, r, ctx)
}

func pipe(a, b net.Conn, r *tunnelRuntime, ctx context.Context) error {
	done := make(chan struct{})
	var once sync.Once
	closeDone := func() { once.Do(func() { close(done) }) }

	copyChunk := func(dst, src net.Conn, counter *atomic.Int64) {
		buffer := make([]byte, copyBufferSize)
		for {
			if ctx.Err() != nil {
				closeDone()
				return
			}
			n, err := src.Read(buffer)
			if n > 0 {
				counter.Add(int64(n))
				if _, writeErr := dst.Write(buffer[:n]); writeErr != nil {
					closeDone()
					return
				}
			}
			if err != nil {
				closeDone()
				return
			}
		}
	}

	go copyChunk(b, a, &r.bytesIn)
	go copyChunk(a, b, &r.bytesOut)

	<-done
	_ = a.Close()
	_ = b.Close()
	<-done
	return nil
}

func handleSOCKS5(ctx context.Context, client SSHClient, conn net.Conn, remoteDNS bool, r *tunnelRuntime) error {
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil {
		return err
	}
	if header[0] != 5 {
		return fmt.Errorf("%w: unsupported version", ErrSOCKS)
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return err
	}
	selected := byte(0xff)
	for _, method := range methods {
		if method == 0 {
			selected = 0
			break
		}
	}
	if selected == 0xff {
		_, _ = conn.Write([]byte{5, 0xff})
		return fmt.Errorf("%w: no acceptable auth method", ErrSOCKS)
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return err
	}

	requestHeader := make([]byte, 4)
	if _, err := io.ReadFull(io.LimitReader(conn, maxSOCKSRequest), requestHeader); err != nil {
		return err
	}
	if requestHeader[0] != 5 || requestHeader[1] != 1 {
		return writeSOCKSError(conn, fmt.Errorf("%w: only CONNECT is supported", ErrSOCKS))
	}

	target, err := readSOCKSAddress(conn, requestHeader[3])
	if err != nil {
		return writeSOCKSError(conn, err)
	}

	if !remoteDNS {
		if host, port, splitErr := net.SplitHostPort(target); splitErr == nil {
			addresses, resolveErr := net.DefaultResolver.LookupHost(ctx, host)
			if resolveErr != nil || len(addresses) == 0 {
				return writeSOCKSError(conn, fmt.Errorf("%w: local DNS failed", ErrSOCKS))
			}
			target = net.JoinHostPort(addresses[0], port)
		}
	}

	remote, err := client.Dial("tcp", target)
	if err != nil {
		return writeSOCKSError(conn, err)
	}
	defer func() { _ = remote.Close() }()

	if _, err := conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return err
	}

	return pipe(conn, remote, r, ctx)
}

func readSOCKSAddress(conn net.Conn, addressType byte) (string, error) {
	switch addressType {
	case 1:
		buf := make([]byte, 4+2)
		if _, err := io.ReadFull(conn, buf); err != nil {
			return "", err
		}
		return net.JoinHostPort(net.IP(buf[:4]).String(), addressPort(buf[4:])), nil
	case 3:
		length := make([]byte, 1)
		if _, err := io.ReadFull(conn, length); err != nil {
			return "", err
		}
		if length[0] == 0 || int(length[0]) > 255 {
			return "", fmt.Errorf("%w: invalid domain length", ErrSOCKS)
		}
		buf := make([]byte, int(length[0])+2)
		if _, err := io.ReadFull(conn, buf); err != nil {
			return "", err
		}
		return net.JoinHostPort(string(buf[:len(buf)-2]), addressPort(buf[len(buf)-2:])), nil
	case 4:
		buf := make([]byte, 16+2)
		if _, err := io.ReadFull(conn, buf); err != nil {
			return "", err
		}
		return net.JoinHostPort(net.IP(buf[:16]).String(), addressPort(buf[16:])), nil
	default:
		return "", fmt.Errorf("%w: unknown address type %d", ErrSOCKS, addressType)
	}
}

func addressPort(data []byte) string {
	return fmt.Sprint(binary.BigEndian.Uint16(data))
}

func writeSOCKSError(conn net.Conn, cause error) error {
	_, _ = conn.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
	return cause
}

func (r *tunnelRuntime) setClient(client SSHClient, listener net.Listener) {
	r.mu.Lock()
	r.client = client
	r.listener = listener
	if listener != nil {
		r.boundAddr = listener.Addr().String()
	}
	r.mu.Unlock()
}

func (r *tunnelRuntime) closeListener() {
	r.mu.Lock()
	listener := r.listener
	r.listener = nil
	r.mu.Unlock()
	if listener != nil {
		_ = listener.Close()
	}
}

func (r *tunnelRuntime) stopConnections() {
	r.mu.Lock()
	conns := make([]net.Conn, 0, len(r.conns))
	for conn := range r.conns {
		conns = append(conns, conn)
	}
	r.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func (r *tunnelRuntime) setStatus(status Status, lastErr string) {
	r.mu.Lock()
	r.status = status
	if lastErr != "" {
		r.lastErr = lastErr
	}
	r.mu.Unlock()
}

func (r *tunnelRuntime) setLastError(message string) {
	r.mu.Lock()
	r.lastErr = message
	r.mu.Unlock()
}

func (r *tunnelRuntime) snapshot() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()

	bindAddr := r.boundAddr
	if bindAddr == "" {
		bindAddr = r.cfg.BindAddr
	}
	return Stats{
		ID:          r.cfg.ID,
		HostID:      r.cfg.HostID,
		Type:        r.cfg.Type,
		Status:      r.status,
		BindAddr:    r.cfg.BindAddr,
		BoundAddr:   bindAddr,
		Connections: len(r.conns),
		BytesIn:     r.bytesIn.Load(),
		BytesOut:    r.bytesOut.Load(),
		LastError:   r.lastErr,
	}
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SuggestPort is exported for UI hints about a free replacement port.
func SuggestPort(bindAddr string) string {
	return suggestPort(bindAddr)
}
