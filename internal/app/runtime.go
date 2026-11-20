package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/auth"
	"github.com/cooper/lalinterm/internal/connection"
	"github.com/cooper/lalinterm/internal/host"
	"github.com/cooper/lalinterm/internal/hostkey"
	"github.com/cooper/lalinterm/internal/terminal"
	"github.com/cooper/lalinterm/internal/vault"
)

// HostInput is the data required to save a new SSH host.
type HostInput struct {
	Name     string `json:"name"`
	Addr     string `json:"addr"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	KeyPath  string `json:"key_path,omitempty"`
}

// TerminalEvent is emitted to the frontend for one pane.
type TerminalEvent struct {
	PaneID string             `json:"pane_id"`
	Type   terminal.EventType `json:"type"`
	Chunk  *terminal.Chunk    `json:"chunk,omitempty"`
	Text   string             `json:"text,omitempty"`
	Err    string             `json:"err,omitempty"`
}

// VaultState describes the current vault lifecycle state.
type VaultState struct {
	Initialized bool `json:"initialized"`
	Unlocked    bool `json:"unlocked"`
}

type sessionEntry struct {
	session *terminal.Session
	channel *connection.Channel
}

// runtime holds the live, unlocked application components. It is created
// lazily after the vault is unlocked and destroyed on lock.
type appRuntime struct {
	configDir string
	emit      func(name string, data any)

	mu       sync.RWMutex
	vault    *vault.Vault
	hosts    *host.Store
	creds    *auth.Store
	broker   *auth.Broker
	keys     *hostkey.Store
	verifier *hostkey.Verifier
	conns    *connection.Manager
	sessions map[string]*sessionEntry
}

func newRuntime(configDir string, emit func(string, any)) *appRuntime {
	if emit == nil {
		emit = func(name string, data any) {
			if app := application.Get(); app != nil && app.Event != nil {
				app.Event.Emit(name, data)
			}
		}
	}
	return &appRuntime{configDir: configDir, emit: emit, sessions: make(map[string]*sessionEntry)}
}

func (r *appRuntime) configured() error {
	if r.configDir == "" {
		return errors.New("app: config directory is not configured")
	}
	return nil
}

func (r *appRuntime) vaultHandle() (*vault.Vault, error) {
	if err := r.configured(); err != nil {
		return nil, err
	}
	return vault.New(vault.Options{Path: filepath.Join(r.configDir, "vault.bin")})
}

func (r *appRuntime) initialize(password string) error {
	v, err := r.vaultHandle()
	if err != nil {
		return err
	}
	if err := v.Create(context.Background(), password); err != nil {
		return err
	}
	return r.bind(v)
}

func (r *appRuntime) unlock(password string) error {
	v, err := r.vaultHandle()
	if err != nil {
		return err
	}
	if err := v.Unlock(context.Background(), password); err != nil {
		return err
	}
	return r.bind(v)
}

func (r *appRuntime) bind(v *vault.Vault) error {
	hosts, err := host.New(v)
	if err != nil {
		return err
	}
	creds, err := auth.NewStore(v)
	if err != nil {
		return err
	}
	broker, err := auth.NewBroker(auth.BrokerOptions{
		Publisher: func(event auth.Event) { r.emit("auth:prompt", event) },
	})
	if err != nil {
		return err
	}
	keys, err := hostkey.Open(filepath.Join(r.configDir, "known_hosts"))
	if err != nil {
		return err
	}
	verifier, err := hostkey.NewVerifier(hostkey.VerifierOptions{Store: keys, Broker: broker})
	if err != nil {
		return err
	}

	r.mu.Lock()
	r.closeSessionsLocked()
	r.vault, r.hosts, r.creds = v, hosts, creds
	r.broker, r.keys, r.verifier = broker, keys, verifier
	r.conns = nil
	r.mu.Unlock()

	manager, err := connection.NewManager(connection.ManagerOptions{
		Dial:      r.dialSSH,
		Publisher: func(event connection.Event) { r.emit("connection:event", event) },
	})
	if err != nil {
		return err
	}

	r.mu.Lock()
	r.conns = manager
	r.mu.Unlock()

	return nil
}

func (r *appRuntime) dialSSH(ctx context.Context, target connection.Target) (connection.Client, error) {
	r.mu.RLock()
	hosts, creds, verifier := r.hosts, r.creds, r.verifier
	r.mu.RUnlock()
	if hosts == nil || creds == nil || verifier == nil {
		return nil, errors.New("app: vault is locked")
	}

	record, err := hosts.Get(ctx, target.HostID)
	if err != nil {
		return nil, fmt.Errorf("app: load host %s: %w", target.HostID, err)
	}
	cred, err := creds.Get(ctx, record.AuthID)
	if err != nil {
		return nil, fmt.Errorf("app: load credential %s: %w", record.AuthID, err)
	}

	methods, closer, err := auth.Methods(ctx, cred, auth.MethodOptions{
		Broker: r.broker,
		Host:   target.Addr,
	})
	if err != nil {
		return nil, err
	}
	if closer != nil {
		defer func() { _ = closer.Close() }()
	}

	cfg := &ssh.ClientConfig{
		User:            target.User,
		Auth:            methods,
		HostKeyCallback: verifier.Callback,
		Timeout:         15 * time.Second,
	}

	var dialer net.Dialer
	netConn, err := dialer.DialContext(ctx, "tcp", target.Addr)
	if err != nil {
		return nil, err
	}
	clientConn, chans, reqs, err := ssh.NewClientConn(netConn, target.Addr, cfg)
	if err != nil {
		_ = netConn.Close()
		return nil, err
	}

	return ssh.NewClient(clientConn, chans, reqs), nil
}

func (r *appRuntime) closeSessionsLocked() {
	for id, entry := range r.sessions {
		_ = entry.session.Close()
		_ = entry.channel.Close()
		delete(r.sessions, id)
	}
}

func (r *appRuntime) close() {
	r.mu.Lock()
	r.closeSessionsLocked()
	if r.conns != nil {
		_ = r.conns.Close()
	}
	if r.broker != nil {
		r.broker.Close()
	}
	if r.vault != nil {
		r.vault.Lock()
	}
	r.vault, r.hosts, r.creds, r.broker = nil, nil, nil, nil
	r.keys, r.verifier, r.conns = nil, nil, nil
	r.mu.Unlock()
}

func newCredentialID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
