package connection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"
	"golang.org/x/crypto/ssh"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

type nopReadWriter struct{}

func (nopReadWriter) Read([]byte) (int, error)    { return 0, io.EOF }
func (nopReadWriter) Write(p []byte) (int, error) { return len(p), nil }

type fakeChannel struct {
	mu     sync.Mutex
	closed bool
}

func (c *fakeChannel) Read([]byte) (int, error)    { return 0, io.EOF }
func (c *fakeChannel) Write(p []byte) (int, error) { return len(p), nil }
func (c *fakeChannel) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return nil
}
func (c *fakeChannel) CloseWrite() error { return nil }
func (c *fakeChannel) SendRequest(string, bool, []byte) (bool, error) {
	return true, nil
}
func (c *fakeChannel) Stderr() io.ReadWriter { return nopReadWriter{} }

type fakeClient struct {
	mu           sync.Mutex
	openCalls    int
	sendCalls    int
	openErrs     []error
	keepAliveOK  bool
	keepAliveErr error
	waitErr      error
	closed       bool
	channels     []*fakeChannel
	done         chan struct{}
	closeOnce    sync.Once
}

func newFakeClient() *fakeClient {
	return &fakeClient{keepAliveOK: true, done: make(chan struct{})}
}

func (c *fakeClient) OpenChannel(string, []byte) (ssh.Channel, <-chan *ssh.Request, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.openCalls++
	if len(c.openErrs) > 0 {
		err := c.openErrs[0]
		c.openErrs = c.openErrs[1:]
		if err != nil {
			return nil, nil, err
		}
	}

	channel := &fakeChannel{}
	c.channels = append(c.channels, channel)
	return channel, make(chan *ssh.Request), nil
}

func (c *fakeClient) SendRequest(string, bool, []byte) (bool, []byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.sendCalls++
	if c.keepAliveErr != nil {
		return false, nil, c.keepAliveErr
	}
	return c.keepAliveOK, nil, nil
}

func (c *fakeClient) Wait() error {
	<-c.done
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.waitErr
}

func (c *fakeClient) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		close(c.done)
	})
	return nil
}

func (c *fakeClient) failWait(err error) {
	c.mu.Lock()
	c.waitErr = err
	c.mu.Unlock()
	_ = c.Close()
}

func (c *fakeClient) openCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.openCalls
}

func (c *fakeClient) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

type fakePool struct {
	mu       sync.Mutex
	calls    int
	clients  []*fakeClient
	failures map[int]error
	block    chan struct{}
}

func (p *fakePool) dial(ctx context.Context, _ Target) (Client, error) {
	p.mu.Lock()
	index := p.calls
	p.calls++
	block := p.block
	p.mu.Unlock()

	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.failures[index]; err != nil {
		return nil, err
	}
	if index >= len(p.clients) {
		p.clients = append(p.clients, newFakeClient())
	}
	return p.clients[index], nil
}

func (p *fakePool) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *fakePool) client(index int) *fakeClient {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.clients[index]
}

type eventRecorder struct {
	mu     sync.Mutex
	events []Event
	ch     chan Event
}

func newEventRecorder() *eventRecorder {
	return &eventRecorder{ch: make(chan Event, 256)}
}

func (r *eventRecorder) publish(event Event) {
	r.mu.Lock()
	r.events = append(r.events, event)
	r.mu.Unlock()
	r.ch <- event
}

func (r *eventRecorder) waitStatus(t *testing.T, status Status) Event {
	t.Helper()

	deadline := time.After(3 * time.Second)
	for {
		select {
		case event := <-r.ch:
			if event.Status == status {
				return event
			}
		case <-deadline:
			t.Fatalf("timed out waiting for status %q", status)
		}
	}
}

func (r *eventRecorder) all() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Event(nil), r.events...)
}

func testTarget() Target {
	return Target{HostID: "host-1", Addr: "example.com:22", User: "deploy", JumpIDs: []string{"jump-1"}}
}

func newTestManager(t *testing.T, pool *fakePool, mutate func(*ManagerOptions)) (*Manager, *eventRecorder) {
	t.Helper()

	recorder := newEventRecorder()
	opts := ManagerOptions{
		Dial:             pool.dial,
		MaxConnections:   4,
		DialTimeout:      2 * time.Second,
		DisableKeepAlive: true,
		Publisher:        recorder.publish,
	}
	if mutate != nil {
		mutate(&opts)
	}

	manager, err := NewManager(opts)
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	return manager, recorder
}

func TestNewManager_Validation(t *testing.T) {
	t.Parallel()

	dial := func(context.Context, Target) (Client, error) { return newFakeClient(), nil }

	if _, err := NewManager(ManagerOptions{}); !errors.Is(err, ErrNoDialer) {
		t.Fatalf("NewManager(nil dial) error = %v, want %v", err, ErrNoDialer)
	}
	if _, err := NewManager(ManagerOptions{Dial: dial, MaxConnections: -1}); err == nil {
		t.Fatal("NewManager(negative max) error = nil")
	}
	if _, err := NewManager(ManagerOptions{Dial: dial, MaxConnections: maxMaxConnections + 1}); err == nil {
		t.Fatal("NewManager(large max) error = nil")
	}
	if _, err := NewManager(ManagerOptions{Dial: dial, MaxGroups: maxMaxGroups + 1}); err == nil {
		t.Fatal("NewManager(large group max) error = nil")
	}
	if _, err := NewManager(ManagerOptions{Dial: dial, KeepAliveFailures: 101}); err == nil {
		t.Fatal("NewManager(large keepalive failures) error = nil")
	}

	manager, err := NewManager(ManagerOptions{Dial: dial})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	if manager.maxConns != defaultMaxConnections || manager.dialTimeout != defaultDialTimeout || manager.keepAlive != defaultKeepAlive {
		t.Fatalf("defaults = %+v", manager)
	}
	_ = manager.Close()
}

func TestTarget_KeyAndValidation(t *testing.T) {
	t.Parallel()

	a := Target{HostID: "a", Addr: "h:22", User: "u", JumpIDs: []string{"j1", "j2"}}
	b := Target{HostID: "a", Addr: "h:22", User: "u", JumpIDs: []string{"j2", "j1"}}
	if a.Key() == b.Key() {
		t.Fatal("Key() ignored jump order")
	}
	a2 := a
	if a.Key() != a2.Key() {
		t.Fatal("Key() is not deterministic")
	}

	tests := []struct {
		name   string
		target Target
	}{
		{name: "empty address", target: Target{}},
		{name: "control in address", target: Target{Addr: "h\x00:22"}},
		{name: "control in user", target: Target{Addr: "h:22", User: "u\x01"}},
		{name: "too many jumps", target: Target{Addr: "h:22", JumpIDs: make([]string, maxJumps+1)}},
		{name: "empty jump", target: Target{Addr: "h:22", JumpIDs: []string{" "}}},
		{name: "long address", target: Target{Addr: string(bytes.Repeat([]byte{'a'}, maxTargetLen+1))}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.target.validate(); !errors.Is(err, ErrInvalidTarget) {
				t.Fatalf("validate() error = %v, want %v", err, ErrInvalidTarget)
			}
		})
	}
}

func TestOpenChannel_Reuse(t *testing.T) {
	t.Parallel()

	pool := &fakePool{}
	manager, recorder := newTestManager(t, pool, nil)
	target := testTarget()

	first, err := manager.OpenChannel(context.Background(), target, "session", nil)
	if err != nil {
		t.Fatalf("OpenChannel() error = %v", err)
	}
	second, err := manager.OpenChannel(context.Background(), target, "session", nil)
	if err != nil {
		t.Fatalf("OpenChannel() error = %v", err)
	}
	if pool.callCount() != 1 {
		t.Fatalf("dial count = %d, want 1", pool.callCount())
	}
	stats := manager.Stats()
	if len(stats) != 1 || stats[0].Connections != 1 || stats[0].Active != 2 {
		t.Fatalf("Stats() = %+v", stats)
	}

	recorder.waitStatus(t, StatusConnected)
	if err := first.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if active := manager.Stats()[0].Active; active != 0 {
		t.Fatalf("Active = %d, want 0", active)
	}
	if first.Requests() == nil {
		t.Fatal("Requests() = nil")
	}
}

func TestOpenChannel_ExpandOnFailure(t *testing.T) {
	t.Parallel()

	pool := &fakePool{clients: []*fakeClient{newFakeClient(), newFakeClient()}}
	pool.clients[0].openErrs = []error{errors.New("max sessions")}

	manager, _ := newTestManager(t, pool, nil)
	target := testTarget()

	channel, err := manager.OpenChannel(context.Background(), target, "session", nil)
	if err != nil {
		t.Fatalf("OpenChannel() error = %v", err)
	}
	if pool.callCount() != 2 {
		t.Fatalf("dial count = %d, want 2", pool.callCount())
	}
	if stats := manager.Stats()[0]; stats.Connections != 2 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v", stats)
	}

	// The next channel prefers the client without open failures.
	second, err := manager.OpenChannel(context.Background(), target, "session", nil)
	if err != nil {
		t.Fatalf("OpenChannel() error = %v", err)
	}
	if pool.callCount() != 2 {
		t.Fatalf("dial count = %d, want 2", pool.callCount())
	}
	if got := pool.client(0).openCount(); got != 1 {
		t.Fatalf("first client open calls = %d, want 1", got)
	}
	if got := pool.client(1).openCount(); got != 2 {
		t.Fatalf("second client open calls = %d, want 2", got)
	}

	_ = channel.Close()
	_ = second.Close()
}

func TestOpenChannel_ExpandLimited(t *testing.T) {
	t.Parallel()

	pool := &fakePool{clients: []*fakeClient{newFakeClient()}}
	pool.clients[0].openErrs = []error{errors.New("max sessions")}

	manager, _ := newTestManager(t, pool, func(opts *ManagerOptions) { opts.MaxConnections = 1 })
	_, err := manager.OpenChannel(context.Background(), testTarget(), "session", nil)
	if !errors.Is(err, ErrOpenChannel) || !errors.Is(err, ErrTooManyConnections) {
		t.Fatalf("OpenChannel() error = %v", err)
	}
}

func TestOpenChannel_Validation(t *testing.T) {
	t.Parallel()

	pool := &fakePool{}
	manager, _ := newTestManager(t, pool, nil)

	if _, err := manager.OpenChannel(context.Background(), testTarget(), "", nil); !errors.Is(err, ErrOpenChannel) {
		t.Fatalf("OpenChannel(empty) error = %v", err)
	}
	if _, err := manager.OpenChannel(context.Background(), Target{}, "session", nil); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("OpenChannel(invalid target) error = %v", err)
	}
	if _, err := manager.Acquire(nil, Target{}); err == nil { //nolint:staticcheck // Deliberately exercise nil-context handling.
		t.Fatal("Acquire(invalid) error = nil")
	}
}

func TestAcquire_SingleFlight(t *testing.T) {
	t.Parallel()

	pool := &fakePool{block: make(chan struct{})}
	manager, _ := newTestManager(t, pool, nil)

	const workers = 6
	leases := make(chan *Lease, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lease, err := manager.Acquire(context.Background(), testTarget())
			if err != nil {
				errs <- err
				return
			}
			leases <- lease
		}()
	}

	time.Sleep(20 * time.Millisecond)
	if calls := pool.callCount(); calls != 1 {
		t.Fatalf("dial count while blocked = %d, want 1", calls)
	}
	close(pool.block)
	wg.Wait()
	close(leases)
	close(errs)

	for err := range errs {
		t.Fatalf("Acquire() error = %v", err)
	}
	count := 0
	for lease := range leases {
		count++
		if lease.Client() != pool.client(0) {
			t.Fatal("Acquire() returned a different client")
		}
		lease.Release()
	}
	if count != workers {
		t.Fatalf("leases = %d, want %d", count, workers)
	}
	if active := manager.Stats()[0].Active; active != 0 {
		t.Fatalf("Active = %d, want 0", active)
	}
}

func TestAcquire_DialFailureAndContext(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("dial failed")
	pool := &fakePool{failures: map[int]error{0: sentinel}}
	manager, recorder := newTestManager(t, pool, nil)

	if _, err := manager.Acquire(context.Background(), testTarget()); !errors.Is(err, sentinel) {
		t.Fatalf("Acquire() error = %v, want %v", err, sentinel)
	}
	recorder.waitStatus(t, StatusConnecting)
	if len(manager.Stats()) != 0 {
		t.Fatalf("Stats() = %+v after a failed dial", manager.Stats())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := manager.Acquire(ctx, testTarget()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Acquire(cancelled) error = %v, want context.Canceled", err)
	}
}

func TestAcquire_DialTimeout(t *testing.T) {
	t.Parallel()

	pool := &fakePool{block: make(chan struct{})}
	manager, _ := newTestManager(t, pool, func(opts *ManagerOptions) {
		opts.DialTimeout = 20 * time.Millisecond
	})

	if _, err := manager.Acquire(context.Background(), testTarget()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire() error = %v, want context.DeadlineExceeded", err)
	}
}

func TestKeepAlive_RetiresConnection(t *testing.T) {
	t.Parallel()

	pool := &fakePool{}
	manager, recorder := newTestManager(t, pool, func(opts *ManagerOptions) {
		opts.DisableKeepAlive = false
		opts.KeepAlive = 5 * time.Millisecond
		opts.KeepAliveFailures = 2
	})
	pool.clients = []*fakeClient{newFakeClient()}
	pool.clients[0].keepAliveErr = errors.New("keepalive failed")

	first, err := manager.Acquire(context.Background(), testTarget())
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	first.Release()

	event := recorder.waitStatus(t, StatusDisconnected)
	if event.Err == nil {
		t.Fatal("disconnect event has no error")
	}
	if stats := manager.Stats(); len(stats) != 1 || stats[0].Connections != 0 {
		t.Fatalf("Stats() = %+v", stats)
	}

	second, err := manager.Acquire(context.Background(), testTarget())
	if err != nil {
		t.Fatalf("Acquire() after retire error = %v", err)
	}
	second.Release()
	if pool.callCount() != 2 {
		t.Fatalf("dial count = %d, want 2", pool.callCount())
	}
}

func TestKeepAlive_RejectedDoesNotRetire(t *testing.T) {
	t.Parallel()

	pool := &fakePool{}
	manager, recorder := newTestManager(t, pool, func(opts *ManagerOptions) {
		opts.DisableKeepAlive = false
		opts.KeepAlive = 5 * time.Millisecond
		opts.KeepAliveFailures = 1
	})
	pool.clients = []*fakeClient{newFakeClient()}
	// 服务器不支持 keepalive 扩展，明确返回拒绝但连接健康。
	pool.clients[0].keepAliveOK = false

	lease, err := manager.Acquire(context.Background(), testTarget())
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	lease.Release()

	// 拒绝不应被当作失败：连接应仍然存活，不发生重拨或断开事件。
	if stats := manager.Stats(); len(stats) != 1 || stats[0].Connections != 1 {
		t.Fatalf("Stats() = %+v, want one live connection", stats)
	}
	if pool.callCount() != 1 {
		t.Fatalf("dial count = %d, want 1", pool.callCount())
	}
	for _, event := range recorder.all() {
		if event.Status == StatusDisconnected {
			t.Fatalf("unexpected disconnect event: %+v", event)
		}
	}
}

func TestConnectionLoss_DegradedThenDisconnected(t *testing.T) {
	t.Parallel()

	pool := &fakePool{clients: []*fakeClient{newFakeClient(), newFakeClient()}}
	pool.clients[0].openErrs = []error{errors.New("max sessions")}

	manager, recorder := newTestManager(t, pool, nil)
	channel, err := manager.OpenChannel(context.Background(), testTarget(), "session", nil)
	if err != nil {
		t.Fatalf("OpenChannel() error = %v", err)
	}
	_ = channel.Close()

	sentinel := errors.New("connection lost")
	pool.client(0).failWait(sentinel)

	event := recorder.waitStatus(t, StatusDegraded)
	if !errors.Is(event.Err, sentinel) {
		t.Fatalf("degraded error = %v", event.Err)
	}
	if stats := manager.Stats(); len(stats) != 1 || stats[0].Connections != 1 {
		t.Fatalf("Stats() = %+v", stats)
	}

	pool.client(1).failWait(sentinel)
	recorder.waitStatus(t, StatusDisconnected)
	if stats := manager.Stats(); len(stats) != 1 || stats[0].Connections != 0 {
		t.Fatalf("Stats() = %+v", stats)
	}
}

func TestReconnect(t *testing.T) {
	t.Parallel()

	pool := &fakePool{clients: []*fakeClient{newFakeClient(), newFakeClient()}}
	manager, recorder := newTestManager(t, pool, nil)

	lease, err := manager.Acquire(context.Background(), testTarget())
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	lease.Release()

	if err := manager.Reconnect(context.Background(), testTarget()); err != nil {
		t.Fatalf("Reconnect() error = %v", err)
	}
	if pool.callCount() != 2 {
		t.Fatalf("dial count = %d, want 2", pool.callCount())
	}
	if !pool.client(0).isClosed() {
		t.Fatal("Reconnect() did not close the old client")
	}
	if pool.client(1).isClosed() {
		t.Fatal("Reconnect() closed the new client")
	}
	if stats := manager.Stats(); len(stats) != 1 || stats[0].Connections != 1 {
		t.Fatalf("Stats() = %+v", stats)
	}
	recorder.waitStatus(t, StatusDisconnected)
}

func TestReconnect_Failure(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("dial failed")
	pool := &fakePool{
		clients:  []*fakeClient{newFakeClient(), newFakeClient()},
		failures: map[int]error{1: sentinel},
	}
	manager, _ := newTestManager(t, pool, nil)

	lease, err := manager.Acquire(context.Background(), testTarget())
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	lease.Release()

	if err := manager.Reconnect(context.Background(), testTarget()); !errors.Is(err, sentinel) {
		t.Fatalf("Reconnect() error = %v, want %v", err, sentinel)
	}
	if stats := manager.Stats(); len(stats) != 0 {
		t.Fatalf("Stats() = %+v", stats)
	}
	if err := manager.Reconnect(context.Background(), Target{}); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("Reconnect(invalid) error = %v", err)
	}
}

func TestManager_Close(t *testing.T) {
	t.Parallel()

	pool := &fakePool{}
	manager, recorder := newTestManager(t, pool, nil)

	targets := []Target{
		{HostID: "a", Addr: "a:22"},
		{HostID: "b", Addr: "b:22"},
	}
	for _, target := range targets {
		lease, err := manager.Acquire(context.Background(), target)
		if err != nil {
			t.Fatalf("Acquire() error = %v", err)
		}
		lease.Release()
	}

	if err := manager.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	for i := 0; i < 2; i++ {
		if !pool.client(i).isClosed() {
			t.Fatalf("client %d was not closed", i)
		}
	}
	if stats := manager.Stats(); len(stats) != 0 {
		t.Fatalf("Stats() after Close() = %+v", stats)
	}
	if _, err := manager.Acquire(context.Background(), testTarget()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Acquire(closed) error = %v, want %v", err, ErrClosed)
	}
	if err := manager.Close(); err != nil {
		t.Fatalf("Close(again) error = %v", err)
	}

	events := recorder.all()
	disconnected := 0
	for _, event := range events {
		if event.Status == StatusDisconnected && event.Target.Addr != "" {
			disconnected++
		}
	}
	if disconnected != 2 {
		t.Fatalf("disconnect events = %d, want 2", disconnected)
	}
}

func TestLease_ReleaseIdempotent(t *testing.T) {
	t.Parallel()

	pool := &fakePool{}
	manager, _ := newTestManager(t, pool, nil)

	lease, err := manager.Acquire(context.Background(), testTarget())
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	lease.Release()
	lease.Release()
	if active := manager.Stats()[0].Active; active != 0 {
		t.Fatalf("Active = %d, want 0", active)
	}
}

func TestManager_GroupLimit(t *testing.T) {
	t.Parallel()

	pool := &fakePool{}
	manager, _ := newTestManager(t, pool, func(opts *ManagerOptions) { opts.MaxGroups = 1 })

	first, err := manager.Acquire(context.Background(), Target{HostID: "a", Addr: "a:22"})
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	first.Release()

	if _, err := manager.Acquire(context.Background(), Target{HostID: "b", Addr: "b:22"}); !errors.Is(err, ErrTooManyGroups) {
		t.Fatalf("Acquire() error = %v, want %v", err, ErrTooManyGroups)
	}
}

func TestStats_Sorted(t *testing.T) {
	t.Parallel()

	pool := &fakePool{}
	manager, _ := newTestManager(t, pool, nil)

	for _, host := range []string{"z:22", "a:22", "m:22"} {
		lease, err := manager.Acquire(context.Background(), Target{Addr: host})
		if err != nil {
			t.Fatalf("Acquire() error = %v", err)
		}
		lease.Release()
	}

	stats := manager.Stats()
	keys := make([]string, len(stats))
	for i, stat := range stats {
		keys[i] = stat.Key
	}
	if keys[0] >= keys[1] || keys[1] >= keys[2] {
		t.Fatalf("Stats() not sorted: %v", keys)
	}
}

func TestChannel_CloseNilLease(t *testing.T) {
	t.Parallel()

	channel := newChannel(&fakeChannel{}, nil, nil)
	if err := channel.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

// TestAcquire_ReclaimsIdleGroupsAtCapacity keeps an idle group visible in
// Stats() after a disconnect while guaranteeing idle groups can never
// exhaust MaxGroups and break subsequent Acquire calls.
func TestAcquire_ReclaimsIdleGroupsAtCapacity(t *testing.T) {
	t.Parallel()

	pool := &fakePool{}
	manager, recorder := newTestManager(t, pool, func(opts *ManagerOptions) {
		opts.MaxGroups = 1
	})

	first, err := manager.Acquire(context.Background(), testTarget())
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	first.Release()

	pool.client(0).failWait(errors.New("connection lost"))
	recorder.waitStatus(t, StatusDisconnected)

	if stats := manager.Stats(); len(stats) != 1 || stats[0].Connections != 0 {
		t.Fatalf("Stats() = %+v, want the idle group to stay visible", stats)
	}

	other := testTarget()
	other.Addr = "example.com:23"
	second, err := manager.Acquire(context.Background(), other)
	if err != nil {
		t.Fatalf("Acquire() with a single idle group error = %v, want the slot reclaimed", err)
	}
	second.Release()
}
