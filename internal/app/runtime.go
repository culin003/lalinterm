package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/agent"
	"github.com/cooper/lalinterm/internal/ai"
	"github.com/cooper/lalinterm/internal/audit"
	"github.com/cooper/lalinterm/internal/auth"
	"github.com/cooper/lalinterm/internal/connection"
	"github.com/cooper/lalinterm/internal/host"
	"github.com/cooper/lalinterm/internal/hostkey"
	"github.com/cooper/lalinterm/internal/policy"
	"github.com/cooper/lalinterm/internal/snippet"
	"github.com/cooper/lalinterm/internal/terminal"
	"github.com/cooper/lalinterm/internal/tunnel"
	"github.com/cooper/lalinterm/internal/vault"
)

// HostInput is the data required to save a new SSH host.
type HostInput struct {
	// HostID is set when testing an existing host: blank credential fields then
	// reuse that host's stored credential instead of failing.
	HostID     string `json:"host_id,omitempty"`
	Name       string `json:"name"`
	Addr       string `json:"addr"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	Password   string `json:"password"`
	KeyPath    string `json:"key_path,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
	// JumpIDs references already saved hosts used as an ordered jump chain.
	JumpIDs []string `json:"jump_ids,omitempty"`
	// Jumps defines new jump hosts inline. They are saved as regular hosts and
	// appended to JumpIDs in the order given.
	Jumps []JumpInput `json:"jumps,omitempty"`
}

// HostUpdateInput edits an existing host. Credential fields left blank keep the
// stored credential; providing any of them replaces it.
type HostUpdateInput struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Addr       string      `json:"addr"`
	Port       int         `json:"port"`
	User       string      `json:"user"`
	Password   string      `json:"password,omitempty"`
	KeyPath    string      `json:"key_path,omitempty"`
	PrivateKey string      `json:"private_key,omitempty"`
	Passphrase string      `json:"passphrase,omitempty"`
	JumpIDs    []string    `json:"jump_ids,omitempty"`
	Jumps      []JumpInput `json:"jumps,omitempty"`
}

// JumpInput describes one SSH jump host configured alongside a new host.
type JumpInput struct {
	Name       string `json:"name,omitempty"`
	Addr       string `json:"addr"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	Password   string `json:"password,omitempty"`
	KeyPath    string `json:"key_path,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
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
	hostID  string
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
	tunnels  *tunnel.Manager
	sessions map[string]*sessionEntry

	aiProfiles  *ai.ProfileStore
	aiHistory   *ai.HistoryStore
	aiRegistry  *agent.Registry
	mcpRegistry *agent.Registry
	mcpServer   *mcpServerState
	aiPolicy    *policy.Set
	aiTurns     map[string]context.CancelFunc
	aiApprovals map[string]chan ai.ApprovalDecision
	aiToolStore *ai.ToolResultStore
	auditStore  *audit.Store
	aiAllowExec bool
	enableMCP   bool
	// snippetStore is the plaintext snippet store shared with Service. It is not
	// tied to the vault lock state because snippets hold no secrets.
	snippetStore *snippet.Store
	// aiTranscripts holds one in-memory conversation per pane. It is never
	// persisted and is emptied on lock.
	aiTranscripts map[string]*ai.Transcript
}

func newRuntime(configDir string, emit func(string, any)) *appRuntime {
	if emit == nil {
		emit = func(name string, data any) {
			if app := application.Get(); app != nil && app.Event != nil {
				app.Event.Emit(name, data)
			}
		}
	}
	return &appRuntime{
		configDir:     configDir,
		emit:          emit,
		sessions:      make(map[string]*sessionEntry),
		aiTurns:       make(map[string]context.CancelFunc),
		aiApprovals:   make(map[string]chan ai.ApprovalDecision),
		aiTranscripts: make(map[string]*ai.Transcript),
	}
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

	profileStore, err := ai.NewProfileStore(v)
	if err != nil {
		return err
	}
	historyStore, err := ai.NewHistoryStore(v)
	if err != nil {
		return err
	}
	aiPolicy := policy.Default()
	aiToolStore := ai.NewToolResultStore()
	auditStore, err := audit.NewStore(audit.Options{
		Path: filepath.Join(r.configDir, "audit.jsonl"),
	})
	if err != nil {
		return err
	}
	aiRegistry := agent.NewRegistry(agent.RegistryOptions{
		Policy: aiPolicy,
		OnCall: func(tool, decision string) {
			_ = auditStore.Append(audit.Event{Actor: audit.ActorAI, Action: "tool_call", Result: decision, Host: tool})
		},
	})
	mcpRegistry := agent.NewRegistry(agent.RegistryOptions{
		Policy: aiPolicy,
		OnCall: func(tool, decision string) {
			_ = auditStore.Append(audit.Event{Actor: audit.ActorMCP, Action: "tool_call", Result: decision, Host: tool})
		},
	})

	r.mu.Lock()
	r.closeSessionsLocked()
	r.vault, r.hosts, r.creds = v, hosts, creds
	r.broker, r.keys, r.verifier = broker, keys, verifier
	r.conns = nil
	r.aiProfiles, r.aiHistory, r.aiRegistry, r.mcpRegistry, r.aiPolicy = profileStore, historyStore, aiRegistry, mcpRegistry, aiPolicy
	r.auditStore = auditStore
	r.aiToolStore = aiToolStore
	r.mu.Unlock()

	if err := r.registerAITools(aiRegistry); err != nil {
		return err
	}
	if err := r.registerAITools(mcpRegistry); err != nil {
		return err
	}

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

	// SOCKS5 proxies reuse the same SSH dialer, so jump chains and host key
	// verification behave exactly like terminal connections.
	proxyManager, err := tunnel.NewManager(tunnel.ManagerOptions{
		Provider: r.proxyClient,
		Publisher: func(event tunnel.Event) {
			r.emit("proxy:event", event)
		},
	})
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.tunnels = proxyManager
	r.mu.Unlock()

	if r.enableMCP {
		if err := r.startMCP(mcpRegistry); err != nil {
			return err
		}
	}
	return nil
}

func (r *appRuntime) proxyClient(ctx context.Context, cfg tunnel.Config) (tunnel.SSHClient, error) {
	r.mu.RLock()
	hosts := r.hosts
	r.mu.RUnlock()
	if hosts == nil {
		return nil, errors.New("app: vault is locked")
	}
	record, err := hosts.Get(ctx, cfg.HostID)
	if err != nil {
		return nil, fmt.Errorf("app: load host %s: %w", cfg.HostID, err)
	}
	client, err := r.dialSSH(ctx, connection.Target{
		HostID:  record.ID,
		Addr:    net.JoinHostPort(record.Addr, fmt.Sprint(record.Port)),
		User:    record.User,
		JumpIDs: append([]string(nil), record.JumpIDs...),
	})
	if err != nil {
		return nil, err
	}
	sshClient, ok := client.(tunnel.SSHClient)
	if !ok {
		_ = client.Close()
		return nil, errors.New("app: SSH client cannot host a tunnel")
	}
	return sshClient, nil
}

// sshConfig builds a client config for one saved host. The returned closer
// owns resources (for example an ssh-agent connection) needed during the
// handshake and must be closed once dialing finishes.
func (r *appRuntime) sshConfig(
	ctx context.Context,
	credID, user, addr string,
) (*ssh.ClientConfig, io.Closer, error) {
	r.mu.RLock()
	creds, verifier, broker := r.creds, r.verifier, r.broker
	r.mu.RUnlock()
	if creds == nil || verifier == nil {
		return nil, nil, errors.New("app: vault is locked")
	}

	cred, err := creds.Get(ctx, credID)
	if err != nil {
		return nil, nil, fmt.Errorf("app: load credential %s: %w", credID, err)
	}
	methods, closer, err := auth.Methods(ctx, cred, auth.MethodOptions{Broker: broker, Host: addr})
	if err != nil {
		return nil, nil, err
	}
	return &ssh.ClientConfig{
		User:            user,
		Auth:            methods,
		HostKeyCallback: verifier.Callback,
		Timeout:         15 * time.Second,
	}, closer, nil
}

// chainClient adapts a jump chain to the connection manager's Client
// interface. Closing it releases every SSH hop, not just the final target.
type chainClient struct {
	*connection.ChainResult
}

func (c *chainClient) OpenChannel(name string, data []byte) (ssh.Channel, <-chan *ssh.Request, error) {
	return c.Target.OpenChannel(name, data)
}

func (c *chainClient) SendRequest(name string, wantReply bool, payload []byte) (bool, []byte, error) {
	return c.Target.SendRequest(name, wantReply, payload)
}

func (c *chainClient) Wait() error {
	return c.Target.Wait()
}

// Dial and Listen let a jump chain back a SOCKS5 tunnel.
func (c *chainClient) Dial(network, addr string) (net.Conn, error) {
	return c.Target.Dial(network, addr)
}

func (c *chainClient) Listen(network, addr string) (net.Listener, error) {
	return c.Target.Listen(network, addr)
}

// SSHClient exposes the underlying client for subsystems such as SFTP that
// need the concrete *ssh.Client type.
func (c *chainClient) SSHClient() *ssh.Client {
	return c.Target
}

func (r *appRuntime) dialSSH(ctx context.Context, target connection.Target) (connection.Client, error) {
	r.mu.RLock()
	hosts := r.hosts
	r.mu.RUnlock()
	if hosts == nil {
		return nil, errors.New("app: vault is locked")
	}

	record, err := hosts.Get(ctx, target.HostID)
	if err != nil {
		return nil, fmt.Errorf("app: load host %s: %w", target.HostID, err)
	}
	targetCfg, targetCloser, err := r.sshConfig(ctx, record.AuthID, target.User, target.Addr)
	if err != nil {
		return nil, err
	}

	closers := make([]io.Closer, 0, len(target.JumpIDs)+1)
	if targetCloser != nil {
		closers = append(closers, targetCloser)
	}
	defer func() {
		for _, closer := range closers {
			_ = closer.Close()
		}
	}()

	hops := make([]connection.Hop, 0, len(target.JumpIDs))
	for _, id := range target.JumpIDs {
		jump, err := hosts.Get(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("app: load jump host %s: %w", id, err)
		}
		addr := net.JoinHostPort(jump.Addr, fmt.Sprint(jump.Port))
		cfg, closer, err := r.sshConfig(ctx, jump.AuthID, jump.User, addr)
		if err != nil {
			return nil, fmt.Errorf("app: jump host %s: %w", id, err)
		}
		if closer != nil {
			closers = append(closers, closer)
		}
		hops = append(hops, connection.Hop{Addr: addr, User: jump.User, Config: cfg})
	}

	result, err := connection.DialChain(ctx, hops, target.Addr, targetCfg, nil)
	if err != nil {
		return nil, err
	}
	return &chainClient{ChainResult: result}, nil
}

func (r *appRuntime) closeSessionsLocked() {
	for id, entry := range r.sessions {
		_ = entry.session.Close()
		_ = entry.channel.Close()
		delete(r.sessions, id)
	}
}

func (r *appRuntime) close() {
	r.stopMCP()
	r.mu.Lock()
	for id, cancel := range r.aiTurns {
		cancel()
		delete(r.aiTurns, id)
	}
	for id, ch := range r.aiApprovals {
		close(ch)
		delete(r.aiApprovals, id)
	}
	r.closeSessionsLocked()
	if r.tunnels != nil {
		_ = r.tunnels.Close()
	}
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
	r.keys, r.verifier, r.conns, r.tunnels = nil, nil, nil, nil
	r.aiProfiles, r.aiHistory, r.aiRegistry, r.mcpRegistry, r.aiPolicy = nil, nil, nil, nil, nil
	r.auditStore = nil
	r.aiToolStore = nil
	r.aiAllowExec = false
	clear(r.aiTranscripts)
	r.mu.Unlock()
}

// aiConversation returns the pane's remembered conversation, oldest first.
func (r *appRuntime) aiConversation(paneID string) []ai.Message {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.aiTranscripts[paneID].Messages()
}

// rememberTurn adds one finished question/answer pair to the pane's
// conversation. Nothing is kept once the runtime has been locked.
func (r *appRuntime) rememberTurn(paneID, question, answer string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	transcript := r.aiTranscripts[paneID]
	if transcript == nil {
		transcript = &ai.Transcript{}
		r.aiTranscripts[paneID] = transcript
	}
	transcript.Append("user", question)
	transcript.Append("assistant", answer)
}

func newID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
