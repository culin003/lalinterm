// Package connection manages reusable SSH connection groups.
//
// A group is keyed by target host, user, and jump chain. Channels are spread
// over the least-loaded underlying client; when the server refuses a new
// channel (for example MaxSessions), the manager expands the group with one
// additional client and retries.
package connection

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/safego"
)

const (
	defaultMaxConnections = 8
	maxMaxConnections     = 64
	defaultMaxGroups      = 256
	maxMaxGroups          = 4096
	defaultDialTimeout    = 15 * time.Second
	defaultKeepAlive      = 30 * time.Second
	defaultKeepAliveFails = 3
	maxTargetLen          = 512
	maxJumps              = 16
)

var (
	// ErrClosed means the manager is shutting down.
	ErrClosed = errors.New("connection: manager closed")
	// ErrInvalidTarget means the target is incomplete.
	ErrInvalidTarget = errors.New("connection: invalid target")
	// ErrTooManyConnections means the group expansion limit was reached.
	ErrTooManyConnections = errors.New("connection: group connection limit reached")
	// ErrTooManyGroups means the manager-wide group limit was reached.
	ErrTooManyGroups = errors.New("connection: group limit reached")
	// ErrOpenChannel means the SSH channel could not be opened.
	ErrOpenChannel = errors.New("connection: open channel")
	// ErrNoDialer means no dial function was configured.
	ErrNoDialer = errors.New("connection: nil dialer")
	// ErrNilManager means a lease was used without a manager.
	ErrNilManager = errors.New("connection: nil manager")
)

// Target identifies a connection group.
type Target struct {
	// HostID is the saved host ID, used to keep otherwise identical targets
	// with different settings in separate groups.
	HostID string
	// Addr is the "host:port" endpoint.
	Addr string
	// User is the SSH login name, if known.
	User string
	// JumpIDs is the ordered jump host chain.
	JumpIDs []string
}

// Key returns the stable group key.
func (t Target) Key() string {
	return strings.Join([]string{
		t.HostID,
		t.User,
		t.Addr,
		strings.Join(t.JumpIDs, ">"),
	}, "|")
}

func (t Target) validate() error {
	for field, value := range map[string]string{
		"host id": t.HostID,
		"address": t.Addr,
		"user":    t.User,
	} {
		if len(value) > maxTargetLen {
			return fmt.Errorf("%w: %s is longer than %d bytes", ErrInvalidTarget, field, maxTargetLen)
		}
		if strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return fmt.Errorf("%w: %s contains control characters", ErrInvalidTarget, field)
		}
	}
	if strings.TrimSpace(t.Addr) == "" {
		return fmt.Errorf("%w: address is required", ErrInvalidTarget)
	}
	if len(t.JumpIDs) > maxJumps {
		return fmt.Errorf("%w: too many jump hosts", ErrInvalidTarget)
	}
	for _, id := range t.JumpIDs {
		if strings.TrimSpace(id) == "" || len(id) > maxTargetLen {
			return fmt.Errorf("%w: invalid jump host", ErrInvalidTarget)
		}
	}

	return nil
}

// Client is the subset of *ssh.Client used by the manager.
type Client interface {
	OpenChannel(name string, data []byte) (ssh.Channel, <-chan *ssh.Request, error)
	SendRequest(name string, wantReply bool, payload []byte) (bool, []byte, error)
	Wait() error
	Close() error
}

// DialFunc opens one SSH client for target. It must honor ctx.
type DialFunc func(ctx context.Context, target Target) (Client, error)

// Status reports group lifecycle changes.
type Status string

const (
	// StatusConnecting means a new client is being dialed.
	StatusConnecting Status = "connecting"
	// StatusConnected means a client is ready.
	StatusConnected Status = "connected"
	// StatusDegraded means a client failed but the group still has others.
	StatusDegraded Status = "degraded"
	// StatusDisconnected means the group has no usable clients.
	StatusDisconnected Status = "disconnected"
)

// Event is published on group changes. Err is set for failures.
type Event struct {
	Key    string `json:"key"`
	Target Target `json:"target"`
	Status Status `json:"status"`
	Err    error  `json:"-"`
}

// Publisher receives connection events. It must not block.
type Publisher func(Event)

// ManagerOptions configures a Manager.
type ManagerOptions struct {
	// Dial opens new SSH clients. Required.
	Dial DialFunc
	// MaxConnections bounds clients per group. Defaults to 8.
	MaxConnections int
	// MaxGroups bounds groups kept by one manager. Defaults to 256.
	MaxGroups int
	// DialTimeout bounds a single dial. Defaults to 15s; negative disables.
	DialTimeout time.Duration
	// KeepAlive is the keepalive interval. Defaults to 30s.
	KeepAlive time.Duration
	// DisableKeepAlive turns off keepalive probes.
	DisableKeepAlive bool
	// KeepAliveFailures is the consecutive failure count that retires a
	// client. Defaults to 3.
	KeepAliveFailures int
	// Publisher receives lifecycle events. It may be nil.
	Publisher Publisher
}

// Manager owns all connection groups.
type Manager struct {
	dial              DialFunc
	maxConns          int
	maxGroups         int
	dialTimeout       time.Duration
	keepAlive         time.Duration
	keepAliveFailures int
	publisher         Publisher

	wg sync.WaitGroup

	mu     sync.Mutex
	groups map[string]*group
	closed bool
}

type group struct {
	key     string
	target  Target
	conns   []*Conn
	dialing chan struct{}
	// dialers counts in-flight dials that will append to this group. A group
	// is only removable when dialers is zero, so a slow dial can never end up
	// owning a connection that is no longer reachable from m.groups.
	dialers int
}

// Conn is one underlying SSH client tracked by a group.
type Conn struct {
	client  Client
	group   *group
	manager *Manager
	active  int
	// openFailures biases channel placement away from clients that recently
	// refused a channel, such as one that hit MaxSessions.
	openFailures int

	retired  bool
	stop     chan struct{}
	stopOnce sync.Once
}

// Lease is one acquired reference to a Conn. Release must be called exactly
// once; it is safe to call more than once.
type Lease struct {
	once sync.Once
	conn *Conn
}

// NewManager creates a connection manager.
func NewManager(opts ManagerOptions) (*Manager, error) {
	if opts.Dial == nil {
		return nil, ErrNoDialer
	}
	if opts.MaxConnections == 0 {
		opts.MaxConnections = defaultMaxConnections
	}
	if opts.MaxConnections < 1 || opts.MaxConnections > maxMaxConnections {
		return nil, fmt.Errorf("connection: max connections must be between 1 and %d", maxMaxConnections)
	}
	if opts.MaxGroups == 0 {
		opts.MaxGroups = defaultMaxGroups
	}
	if opts.MaxGroups < 1 || opts.MaxGroups > maxMaxGroups {
		return nil, fmt.Errorf("connection: max groups must be between 1 and %d", maxMaxGroups)
	}
	if opts.DialTimeout == 0 {
		opts.DialTimeout = defaultDialTimeout
	}
	if opts.KeepAlive == 0 {
		opts.KeepAlive = defaultKeepAlive
	}
	if opts.KeepAliveFailures == 0 {
		opts.KeepAliveFailures = defaultKeepAliveFails
	}
	if opts.KeepAliveFailures < 1 || opts.KeepAliveFailures > 100 {
		return nil, errors.New("connection: keepalive failures must be between 1 and 100")
	}

	m := &Manager{
		dial:              opts.Dial,
		maxConns:          opts.MaxConnections,
		maxGroups:         opts.MaxGroups,
		dialTimeout:       opts.DialTimeout,
		keepAlive:         opts.KeepAlive,
		keepAliveFailures: opts.KeepAliveFailures,
		publisher:         opts.Publisher,
		groups:            make(map[string]*group),
	}
	if opts.DisableKeepAlive {
		m.keepAlive = 0
	}

	return m, nil
}

// Acquire returns a lease on the least-loaded client for target. It dials a
// new client when the group is empty. The caller must Release the lease.
func (m *Manager) Acquire(ctx context.Context, target Target) (*Lease, error) {
	return m.acquire(ctx, target, false)
}

func (m *Manager) acquire(ctx context.Context, target Target, forceNew bool) (*Lease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := target.validate(); err != nil {
		return nil, err
	}

	key := target.Key()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, ErrClosed
		}
		g := m.groups[key]
		if g == nil {
			if len(m.groups) >= m.maxGroups {
				// Idle groups stay visible in Stats() after a disconnect, but
				// they must not be able to exhaust the map: reclaim one before
				// failing.
				if !m.evictIdleGroupLocked() {
					m.mu.Unlock()
					return nil, fmt.Errorf("%w: %s", ErrTooManyGroups, key)
				}
			}
			g = &group{key: key, target: target}
			m.groups[key] = g
		}

		if !forceNew {
			if conn := leastLoaded(g.conns); conn != nil {
				conn.active++
				m.mu.Unlock()
				return newLease(conn), nil
			}
			if g.dialing != nil {
				wait := g.dialing
				m.mu.Unlock()
				select {
				case <-wait:
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		}

		if len(g.conns) >= m.maxConns {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w: %s", ErrTooManyConnections, key)
		}

		var wait chan struct{}
		if !forceNew {
			wait = make(chan struct{})
			g.dialing = wait
		}
		// Count this dial so retire/acquire never drop the group while a
		// connection is still on its way into it, and snapshot the target so
		// the dial and the event below do not read g.target unlocked.
		g.dialers++
		target := g.target
		m.mu.Unlock()

		m.publish(Event{Key: key, Target: target, Status: StatusConnecting})
		conn, err := m.dialWithTimeout(ctx, target)

		m.mu.Lock()
		g.dialers--
		if wait != nil {
			close(wait)
			g.dialing = nil
		}
		if err != nil {
			if m.groupEmptyLocked(key, g) {
				delete(m.groups, key)
			}
			m.mu.Unlock()
			return nil, err
		}
		if m.closed {
			m.mu.Unlock()
			_ = conn.client.Close()
			return nil, ErrClosed
		}
		if len(g.conns) >= m.maxConns {
			m.mu.Unlock()
			_ = conn.client.Close()
			return nil, fmt.Errorf("%w: %s", ErrTooManyConnections, key)
		}

		conn.group = g
		conn.manager = m
		g.conns = append(g.conns, conn)
		conn.active++
		m.startConn(conn)
		m.mu.Unlock()

		m.publish(Event{Key: key, Target: target, Status: StatusConnected})
		return newLease(conn), nil
	}
}

// groupEmptyLocked reports whether g is an unreferenced, idle group that can
// be dropped from m.groups. g must be the current map entry for key and the
// caller must hold m.mu.
func (m *Manager) groupEmptyLocked(key string, g *group) bool {
	return len(g.conns) == 0 &&
		g.dialing == nil &&
		g.dialers == 0 &&
		m.groups[key] == g
}

// evictIdleGroupLocked frees one map slot by dropping an unreferenced group.
// It returns false when every group is still in use. The caller must hold
// m.mu.
func (m *Manager) evictIdleGroupLocked() bool {
	for key, g := range m.groups {
		if m.groupEmptyLocked(key, g) {
			delete(m.groups, key)
			return true
		}
	}
	return false
}

func (m *Manager) dialWithTimeout(ctx context.Context, target Target) (*Conn, error) {
	if m.dialTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, m.dialTimeout)
		defer cancel()
	}

	client, err := m.dial(ctx, target)
	if err != nil {
		return nil, fmt.Errorf("connection: dial %s: %w", target.Addr, err)
	}
	if client == nil {
		return nil, errors.New("connection: dialer returned a nil client")
	}

	return &Conn{client: client, stop: make(chan struct{})}, nil
}

func (m *Manager) startConn(conn *Conn) {
	if m.keepAlive > 0 {
		m.wg.Add(1)
		safego.Go("connection.keepAliveLoop", func() { m.keepAliveLoop(conn) })
	}
	m.wg.Add(1)
	safego.Go("connection.waitLoop", func() { m.waitLoop(conn) })
}

func (m *Manager) waitLoop(conn *Conn) {
	defer m.wg.Done()

	err := conn.client.Wait()
	m.retire(conn, err)
}

func (m *Manager) keepAliveLoop(conn *Conn) {
	defer m.wg.Done()

	ticker := time.NewTicker(m.keepAlive)
	defer ticker.Stop()

	failures := 0
	for {
		select {
		case <-conn.stop:
			return
		case <-ticker.C:
			// 很多 SSH 服务器不支持 keepalive@openssh.com 扩展，会明确返回
			// ok=false 但连接本身健康。只有真正的网络错误（err != nil）才算失败，
			// 否则会误判并把活跃连接 retire 掉，导致终端"过一会自动断开"。
			_, _, err := conn.client.SendRequest("keepalive@openssh.com", true, nil)
			if err == nil {
				failures = 0
				continue
			}
			failures++
			if failures >= m.keepAliveFailures {
				m.retire(conn, fmt.Errorf("connection: keepalive: %w", err))
				return
			}
		}
	}
}

// retire removes conn from its group and closes the underlying client.
func (m *Manager) retire(conn *Conn, cause error) {
	m.mu.Lock()
	if conn.retired {
		m.mu.Unlock()
		return
	}
	conn.retired = true

	g := conn.group
	remaining := 0
	var key string
	var target Target
	if g != nil {
		key, target = g.key, g.target
		index := -1
		for i, candidate := range g.conns {
			if candidate == conn {
				index = i
				break
			}
		}
		if index >= 0 {
			g.conns = append(g.conns[:index], g.conns[index+1:]...)
		}
		remaining = len(g.conns)
	}
	m.mu.Unlock()

	conn.stopOnce.Do(func() { close(conn.stop) })
	_ = conn.client.Close()

	if g == nil {
		return
	}
	if remaining > 0 {
		m.publish(Event{Key: key, Target: target, Status: StatusDegraded, Err: cause})
		return
	}
	m.publish(Event{Key: key, Target: target, Status: StatusDisconnected, Err: cause})
}

// OpenChannel opens a channel on target, expanding the group once when the
// first client refuses it. Close the returned channel to release the lease.
func (m *Manager) OpenChannel(ctx context.Context, target Target, name string, extra []byte) (*Channel, error) {
	if err := target.validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("%w: channel name is required", ErrOpenChannel)
	}

	lease, err := m.acquire(ctx, target, false)
	if err != nil {
		return nil, err
	}
	channel, requests, err := lease.conn.client.OpenChannel(name, extra)
	if err == nil {
		m.markOpenSuccess(lease.conn)
		return newChannel(channel, requests, lease), nil
	}
	m.markOpenFailure(lease.conn)
	lease.Release()

	expanded, expandErr := m.acquire(ctx, target, true)
	if expandErr != nil {
		return nil, errors.Join(
			fmt.Errorf("%w: %w", ErrOpenChannel, err),
			fmt.Errorf("connection: expand group: %w", expandErr),
		)
	}
	channel, requests, err = expanded.conn.client.OpenChannel(name, extra)
	if err != nil {
		m.markOpenFailure(expanded.conn)
		expanded.Release()
		return nil, fmt.Errorf("%w: %w", ErrOpenChannel, err)
	}
	m.markOpenSuccess(expanded.conn)

	return newChannel(channel, requests, expanded), nil
}

// Reconnect closes every client in the target's group and dials a fresh one.
// Existing channels are terminated; upper layers should mark their panes
// disconnected and re-open channels.
func (m *Manager) Reconnect(ctx context.Context, target Target) error {
	if err := target.validate(); err != nil {
		return err
	}

	key := target.Key()
	m.mu.Lock()
	g := m.groups[key]
	var stale []*Conn
	if g != nil {
		stale = append(stale, g.conns...)
		g.conns = nil
		for _, conn := range stale {
			conn.retired = true
		}
		g.target = target
	}
	m.mu.Unlock()

	for _, conn := range stale {
		conn.stopOnce.Do(func() { close(conn.stop) })
		_ = conn.client.Close()
	}
	if g != nil {
		m.publish(Event{Key: key, Target: target, Status: StatusDisconnected})
	}

	lease, err := m.acquire(ctx, target, true)
	if err != nil {
		return err
	}
	lease.Release()

	return nil
}

// Stats returns a snapshot sorted by group key.
func (m *Manager) Stats() []GroupStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]GroupStats, 0, len(m.groups))
	for key, g := range m.groups {
		active := 0
		for _, conn := range g.conns {
			active += conn.active
		}
		out = append(out, GroupStats{
			Key:         key,
			Connections: len(g.conns),
			Active:      active,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })

	return out
}

// GroupStats is a point-in-time group snapshot for diagnostics.
type GroupStats struct {
	Key         string `json:"key"`
	Connections int    `json:"connections"`
	Active      int    `json:"active"`
}

// Close closes every client and waits for background monitors. It is safe to
// call more than once.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true

	var (
		conns   []*Conn
		closing []groupRef
	)
	for key, g := range m.groups {
		closing = append(closing, groupRef{key: key, target: g.target})
		for _, conn := range g.conns {
			conn.retired = true
			conns = append(conns, conn)
		}
		g.conns = nil
	}
	m.groups = make(map[string]*group)
	m.mu.Unlock()

	for _, conn := range conns {
		conn.stopOnce.Do(func() { close(conn.stop) })
	}
	for _, conn := range conns {
		_ = conn.client.Close()
	}
	for _, ref := range closing {
		m.publish(Event{Key: ref.key, Target: ref.target, Status: StatusDisconnected})
	}

	m.wg.Wait()
	return nil
}

type groupRef struct {
	key    string
	target Target
}

func (m *Manager) release(conn *Conn) {
	m.mu.Lock()
	if conn.active > 0 {
		conn.active--
	}
	m.mu.Unlock()
}

func (m *Manager) markOpenFailure(conn *Conn) {
	m.mu.Lock()
	conn.openFailures++
	m.mu.Unlock()
}

func (m *Manager) markOpenSuccess(conn *Conn) {
	m.mu.Lock()
	conn.openFailures = 0
	m.mu.Unlock()
}

func leastLoaded(conns []*Conn) *Conn {
	var best *Conn
	for _, conn := range conns {
		if conn.retired {
			continue
		}
		if best == nil ||
			conn.openFailures < best.openFailures ||
			(conn.openFailures == best.openFailures && conn.active < best.active) {
			best = conn
		}
	}
	return best
}

func (m *Manager) publish(event Event) {
	if m.publisher == nil {
		return
	}
	m.publisher(event)
}

func newLease(conn *Conn) *Lease {
	return &Lease{conn: conn}
}

// Client returns the underlying SSH client.
func (l *Lease) Client() Client {
	return l.conn.client
}

// Release returns the lease. It is safe to call multiple times.
func (l *Lease) Release() {
	l.once.Do(func() {
		if l.conn != nil && l.conn.manager != nil {
			l.conn.manager.release(l.conn)
		}
	})
}

// Channel is an SSH channel whose Close releases the connection lease.
type Channel struct {
	ssh.Channel
	requests <-chan *ssh.Request
	lease    *Lease
	once     sync.Once
}

func newChannel(channel ssh.Channel, requests <-chan *ssh.Request, lease *Lease) *Channel {
	return &Channel{Channel: channel, requests: requests, lease: lease}
}

// Requests exposes server-initiated channel requests.
func (c *Channel) Requests() <-chan *ssh.Request {
	return c.requests
}

// Close closes the channel and releases the lease.
func (c *Channel) Close() error {
	err := c.Channel.Close()
	c.once.Do(func() {
		if c.lease != nil {
			c.lease.Release()
		}
	})
	return err
}
