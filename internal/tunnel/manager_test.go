package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

type fakeClient struct {
	mu         sync.Mutex
	closed     bool
	closedCh   chan struct{}
	closeOnce  sync.Once
	listeners  []net.Listener
	failDial   error
	failListen error
}

func newFakeClient() *fakeClient {
	return &fakeClient{closedCh: make(chan struct{})}
}

func (f *fakeClient) Dial(network, addr string) (net.Conn, error) {
	if f.failDial != nil {
		return nil, f.failDial
	}
	return net.Dial(network, addr)
}

func (f *fakeClient) Listen(network, addr string) (net.Listener, error) {
	if f.failListen != nil {
		return nil, f.failListen
	}
	listener, err := net.Listen(network, addr)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.listeners = append(f.listeners, listener)
	f.mu.Unlock()
	return listener, nil
}

func (f *fakeClient) Wait() error {
	<-f.closedCh
	return nil
}

func (f *fakeClient) Close() error {
	f.closeOnce.Do(func() {
		f.mu.Lock()
		f.closed = true
		listeners := append([]net.Listener(nil), f.listeners...)
		f.mu.Unlock()
		for _, listener := range listeners {
			_ = listener.Close()
		}
		close(f.closedCh)
	})
	return nil
}

func freeAddr(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	return addr
}

func startEchoServer(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()

	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})

	return listener.Addr().String()
}

func readWithTimeout(t *testing.T, conn net.Conn, count int) string {
	t.Helper()

	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline() error = %v", err)
	}
	buf := make([]byte, count)
	n, err := io.ReadFull(conn, buf)
	if err != nil {
		t.Fatalf("ReadFull() error = %v", err)
	}
	return string(buf[:n])
}

func waitStatus(t *testing.T, manager *Manager, id string, want Status) {
	t.Helper()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, stat := range manager.Stats() {
			if stat.ID == id && stat.Status == want {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("tunnel %s never reached %s: %+v", id, want, manager.Stats())
}

func TestNewManagerAndConfigValidation(t *testing.T) {
	t.Parallel()

	if _, err := NewManager(ManagerOptions{}); err == nil {
		t.Fatal("NewManager(nil provider) error = nil")
	}
	provider := func(context.Context, Config) (SSHClient, error) { return newFakeClient(), nil }
	if _, err := NewManager(ManagerOptions{Provider: provider, MaxConnections: 9999}); err == nil {
		t.Fatal("NewManager(large max) error = nil")
	}
	manager, err := NewManager(ManagerOptions{Provider: provider, MaxConnections: 2})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	defer func() { _ = manager.Close() }()

	valid := Config{ID: "t", Name: "tunnel", Type: TypeLocal, BindAddr: "127.0.0.1:2022", TargetAddr: "127.0.0.1:22"}
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "empty id", mutate: func(c *Config) { c.ID = "" }},
		{name: "empty name", mutate: func(c *Config) { c.Name = "" }},
		{name: "bad type", mutate: func(c *Config) { c.Type = "other" }},
		{name: "empty bind", mutate: func(c *Config) { c.BindAddr = "" }},
		{name: "missing target", mutate: func(c *Config) { c.TargetAddr = "" }},
		{name: "external bind", mutate: func(c *Config) { c.BindAddr = "0.0.0.0:2022" }},
		{name: "long id", mutate: func(c *Config) { c.ID = strings.Repeat("x", 200) }},
		{name: "long bind", mutate: func(c *Config) { c.BindAddr = strings.Repeat("x", 600) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid
			tt.mutate(&cfg)
			if err := cfg.validate(); !errors.Is(err, ErrInvalidConfig) && !errors.Is(err, ErrExposure) {
				t.Fatalf("validate() error = %v", err)
			}
		})
	}
}

func TestManager_LocalForward(t *testing.T) {
	t.Parallel()

	target := startEchoServer(t)
	client := newFakeClient()
	provider := func(context.Context, Config) (SSHClient, error) { return client, nil }
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	bind := freeAddr(t)
	cfg := Config{ID: "local", Name: "local", Type: TypeLocal, BindAddr: bind, TargetAddr: target}
	if err := manager.Start(context.Background(), cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := manager.Start(context.Background(), cfg); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("Start(duplicate) error = %v", err)
	}

	conn, err := net.Dial("tcp", bind)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	_, _ = conn.Write([]byte("ping"))
	if got := readWithTimeout(t, conn, 4); got != "ping" {
		t.Fatalf("echo = %q", got)
	}
	_ = conn.Close()

	waitStatus(t, manager, "local", StatusRunning)
	stats := manager.Stats()
	if len(stats) != 1 || stats[0].Connections < 0 || stats[0].BytesIn == 0 {
		t.Fatalf("Stats() = %+v", stats)
	}
	if err := manager.Stop("local"); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if err := manager.Stop("local"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Stop(again) error = %v", err)
	}
	if _, err := net.Dial("tcp", bind); err == nil {
		t.Fatal("listener still open after Stop()")
	}
	_ = client.Close()
}

func TestManager_RemoteForward(t *testing.T) {
	t.Parallel()

	target := startEchoServer(t)
	client := newFakeClient()
	provider := func(context.Context, Config) (SSHClient, error) { return client, nil }
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	bind := freeAddr(t)
	cfg := Config{ID: "remote", Name: "remote", Type: TypeRemote, BindAddr: bind, TargetAddr: target}
	if err := manager.Start(context.Background(), cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	conn, err := net.Dial("tcp", bind)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	_, _ = conn.Write([]byte("pong"))
	if got := readWithTimeout(t, conn, 4); got != "pong" {
		t.Fatalf("echo = %q", got)
	}
	_ = conn.Close()
}

func TestManager_DynamicSOCKS5(t *testing.T) {
	t.Parallel()

	target := startEchoServer(t)
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		t.Fatalf("SplitHostPort() error = %v", err)
	}
	client := newFakeClient()
	provider := func(context.Context, Config) (SSHClient, error) { return client, nil }
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	bind := freeAddr(t)
	cfg := Config{ID: "socks", Name: "socks", Type: TypeDynamic, BindAddr: bind}
	if err := manager.Start(context.Background(), cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	conn, err := net.Dial("tcp", bind)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		t.Fatalf("Write(greeting) error = %v", err)
	}
	if reply := readWithTimeout(t, conn, 2); reply != "\x05\x00" {
		t.Fatalf("greeting reply = %q", reply)
	}

	ip := net.ParseIP(host).To4()
	if ip == nil {
		t.Fatalf("target is not IPv4: %s", host)
	}
	portNum := 0
	for _, digit := range port {
		portNum = portNum*10 + int(digit-'0')
	}
	request := []byte{5, 1, 0, 1, ip[0], ip[1], ip[2], ip[3], byte(portNum >> 8), byte(portNum)}
	if _, err := conn.Write(request); err != nil {
		t.Fatalf("Write(connect) error = %v", err)
	}
	if reply := readWithTimeout(t, conn, 10); reply != "\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00" {
		t.Fatalf("connect reply = %q", reply)
	}

	_, _ = conn.Write([]byte("socks"))
	if got := readWithTimeout(t, conn, 5); got != "socks" {
		t.Fatalf("echo = %q", got)
	}
}

func TestManager_SOCKSRejectsUDP(t *testing.T) {
	t.Parallel()

	client := newFakeClient()
	provider := func(context.Context, Config) (SSHClient, error) { return client, nil }
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	bind := freeAddr(t)
	if err := manager.Start(context.Background(), Config{ID: "udp", Name: "udp", Type: TypeDynamic, BindAddr: bind}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	conn, err := net.Dial("tcp", bind)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = conn.Write([]byte{5, 1, 0})
	_ = readWithTimeout(t, conn, 2)
	_, _ = conn.Write([]byte{5, 2, 0, 1, 127, 0, 0, 1, 0, 80})

	reply := readWithTimeout(t, conn, 10)
	if reply[1] != 7 {
		t.Fatalf("UDP ASSOCIATE reply = %q", reply)
	}
}

func TestManager_PortConflictAndExposure(t *testing.T) {
	t.Parallel()

	provider := func(context.Context, Config) (SSHClient, error) { return newFakeClient(), nil }
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	defer func() { _ = listener.Close() }()

	cfg := Config{ID: "conflict", Name: "conflict", Type: TypeLocal, BindAddr: listener.Addr().String(), TargetAddr: "127.0.0.1:22"}
	if err := manager.Start(context.Background(), cfg); !errors.Is(err, ErrPortConflict) {
		t.Fatalf("Start(conflict) error = %v, want %v", err, ErrPortConflict)
	}
	if suggestion := SuggestPort(listener.Addr().String()); suggestion == listener.Addr().String() {
		t.Fatalf("SuggestPort() = %q", suggestion)
	}

	external := cfg
	external.ID = "external"
	external.BindAddr = "0.0.0.0:0"
	if err := manager.Start(context.Background(), external); !errors.Is(err, ErrExposure) {
		t.Fatalf("Start(external) error = %v, want %v", err, ErrExposure)
	}
	external.AllowExternal = true
	if err := manager.Start(context.Background(), external); err != nil {
		t.Fatalf("Start(external allowed) error = %v", err)
	}
}

func TestManager_ProviderFailure(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("auth failed")
	provider := func(context.Context, Config) (SSHClient, error) { return nil, sentinel }
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	defer func() { _ = manager.Close() }()

	cfg := Config{ID: "fail", Name: "fail", Type: TypeLocal, BindAddr: freeAddr(t), TargetAddr: "127.0.0.1:22"}
	if err := manager.Start(context.Background(), cfg); !errors.Is(err, sentinel) {
		t.Fatalf("Start() error = %v, want %v", err, sentinel)
	}
	if stats := manager.Stats(); len(stats) != 0 {
		t.Fatalf("Stats() = %+v", stats)
	}
}

func TestManager_Close(t *testing.T) {
	t.Parallel()

	provider := func(context.Context, Config) (SSHClient, error) { return newFakeClient(), nil }
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	for i := 0; i < 3; i++ {
		cfg := Config{
			ID:         "t" + string(rune('a'+i)),
			Name:       "tunnel",
			Type:       TypeLocal,
			BindAddr:   freeAddr(t),
			TargetAddr: "127.0.0.1:22",
		}
		if err := manager.Start(context.Background(), cfg); err != nil {
			t.Fatalf("Start() error = %v", err)
		}
	}
	if err := manager.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := manager.Close(); err != nil {
		t.Fatalf("Close(again) error = %v", err)
	}
	if stats := manager.Stats(); len(stats) != 0 {
		t.Fatalf("Stats() after Close() = %+v", stats)
	}
}

// TestManager_StartCancelledContext ensures Start never blocks forever on the
// ready channel when the runtime unwinds before signalling it.
func TestManager_StartCancelledContext(t *testing.T) {
	t.Parallel()

	provider := func(ctx context.Context, _ Config) (SSHClient, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	cfg := Config{
		ID:         "cancelled",
		Name:       "cancelled",
		Type:       TypeLocal,
		BindAddr:   freeAddr(t),
		TargetAddr: "127.0.0.1:22",
	}

	done := make(chan error, 1)
	go func() { done <- manager.Start(ctx, cfg) }()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Start() error = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Start() hung on an already-cancelled context")
	}
}

// TestManager_StopDuringStart stops a tunnel while its provider is still
// dialling. Stop must not return before the runtime goroutine exists, and
// Start must still be released.
func TestManager_StopDuringStart(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	provider := func(ctx context.Context, _ Config) (SSHClient, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	cfg := Config{
		ID:         "stopped",
		Name:       "stopped",
		Type:       TypeLocal,
		BindAddr:   freeAddr(t),
		TargetAddr: "127.0.0.1:22",
	}

	started := make(chan error, 1)
	go func() { started <- manager.Start(context.Background(), cfg) }()

	<-entered

	stopped := make(chan error, 1)
	go func() { stopped <- manager.Stop(cfg.ID) }()

	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Stop() error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Stop() hung while Start was still in flight")
	}

	select {
	case err := <-started:
		if err == nil {
			t.Fatal("Start() error = nil, want an error after Stop()")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Start() hung after Stop()")
	}
}

// TestManager_StartSurvivesProviderPanic pins down the two guarantees Start
// relies on: a panic inside the runtime must not leave <-ready unanswered,
// and it must not take the process down.
func TestManager_StartSurvivesProviderPanic(t *testing.T) {
	t.Parallel()

	provider := func(context.Context, Config) (SSHClient, error) {
		panic("provider exploded")
	}
	manager, err := NewManager(ManagerOptions{Provider: provider})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	cfg := Config{
		ID:         "panics",
		Name:       "panics",
		Type:       TypeLocal,
		BindAddr:   freeAddr(t),
		TargetAddr: "127.0.0.1:22",
	}

	done := make(chan error, 1)
	go func() { done <- manager.Start(context.Background(), cfg) }()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Start() error = nil, want the provider panic to surface")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Start() hung after the runtime panicked")
	}
}
