package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/auth"
	"github.com/cooper/lalinterm/internal/connection"
)

type jumpTCPIPPayload struct {
	Host       string
	Port       uint32
	OriginHost string
	OriginPort uint32
}

// testSSHServer accepts password auth, direct-tcpip forwarding (jump role)
// and session channels (target role).
type testSSHServer struct {
	listener  net.Listener
	done      chan struct{}
	mu        sync.Mutex
	conns     []*ssh.ServerConn
	forward   atomic.Int32
	forwardWG sync.WaitGroup
}

func startTestSSHServer(t *testing.T) (*testSSHServer, string) {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("NewSignerFromKey() error = %v", err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if string(password) != "pw" {
				return nil, ssh.ErrNoAuth
			}
			return &ssh.Permissions{}, nil
		},
	}
	cfg.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	server := &testSSHServer{listener: listener, done: make(chan struct{})}
	go func() {
		defer close(server.done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(conn, cfg)
		}
	}()
	t.Cleanup(server.close)
	return server, listener.Addr().String()
}

func (s *testSSHServer) serve(conn net.Conn, cfg *ssh.ServerConfig) {
	defer func() { _ = conn.Close() }()
	serverConn, channels, requests, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.conns = append(s.conns, serverConn)
	s.mu.Unlock()
	defer func() {
		_ = serverConn.Close()
		s.mu.Lock()
		for i, item := range s.conns {
			if item == serverConn {
				s.conns = append(s.conns[:i], s.conns[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
	}()
	go ssh.DiscardRequests(requests)

	for incoming := range channels {
		switch incoming.ChannelType() {
		case "direct-tcpip":
			var payload jumpTCPIPPayload
			if err := ssh.Unmarshal(incoming.ExtraData(), &payload); err != nil {
				_ = incoming.Reject(ssh.ConnectionFailed, "bad payload")
				continue
			}
			channel, channelRequests, err := incoming.Accept()
			if err != nil {
				continue
			}
			s.forward.Add(1)
			go ssh.DiscardRequests(channelRequests)
			upstream, err := net.Dial("tcp", net.JoinHostPort(payload.Host, strconv.Itoa(int(payload.Port))))
			if err != nil {
				_ = channel.Close()
				continue
			}
			closeBoth := sync.OnceFunc(func() {
				_ = channel.Close()
				_ = upstream.Close()
			})
			s.forwardWG.Add(2)
			go func() {
				defer s.forwardWG.Done()
				_, _ = io.Copy(channel, upstream)
				closeBoth()
			}()
			go func() {
				defer s.forwardWG.Done()
				_, _ = io.Copy(upstream, channel)
				closeBoth()
			}()
		case "session":
			channel, channelRequests, err := incoming.Accept()
			if err != nil {
				continue
			}
			go func() {
				for request := range channelRequests {
					if request.Type == "subsystem" {
						var payload struct{ Name string }
						if ssh.Unmarshal(request.Payload, &payload) == nil && payload.Name == "sftp" {
							_ = request.Reply(true, nil)
							if server, err := sftp.NewServer(channel); err == nil {
								_ = server.Serve()
								_ = server.Close()
							}
							return
						}
					}
					if request.WantReply {
						_ = request.Reply(true, nil)
					}
				}
			}()
		default:
			_ = incoming.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

func (s *testSSHServer) close() {
	_ = s.listener.Close()
	s.mu.Lock()
	conns := append([]*ssh.ServerConn(nil), s.conns...)
	s.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
	<-s.done
	s.forwardWG.Wait()
}

func splitTestAddr(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("SplitHostPort(%s) error = %v", addr, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("Atoi(%s) error = %v", portText, err)
	}
	return host, port
}

// TestJumpChainEndToEnd proves TerminalConnect really opens the target through
// the configured jump host, for both saved-host and inline jump definitions.
func TestJumpChainEndToEnd(t *testing.T) {
	jumpServer, jumpAddr := startTestSSHServer(t)
	targetServer, targetAddr := startTestSSHServer(t)
	jumpHost, jumpPort := splitTestAddr(t, jumpAddr)
	targetHost, targetPort := splitTestAddr(t, targetAddr)

	service := NewServiceWithOptions(ServiceOptions{
		Version: "v1", ConfigDir: filepath.Join(t.TempDir(), "config"),
	})
	// TOFU host keys are auto-accepted so the handshake can complete.
	service.rt.emit = func(name string, data any) {
		if name != "auth:prompt" {
			return
		}
		event, ok := data.(auth.Event)
		if !ok || event.Type != auth.EventRequest {
			return
		}
		_ = service.PromptRespond(event.Request.ID, true, nil)
	}
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	t.Cleanup(service.VaultLock)

	savedJump, err := service.HostCreate(HostInput{
		Name: "saved-jump", Addr: jumpHost, Port: jumpPort, User: "tester", Password: "pw",
	})
	if err != nil {
		t.Fatalf("HostCreate(saved jump) error = %v", err)
	}
	savedTarget, err := service.HostCreate(HostInput{
		Name: "saved-target", Addr: targetHost, Port: targetPort, User: "tester", Password: "pw",
		JumpIDs: []string{savedJump.ID},
	})
	if err != nil {
		t.Fatalf("HostCreate(saved target) error = %v", err)
	}
	inlineTarget, err := service.HostCreate(HostInput{
		Name: "inline-target", Addr: targetHost, Port: targetPort, User: "tester", Password: "pw",
		Jumps: []JumpInput{{
			Name: "inline-jump", Addr: jumpHost, Port: jumpPort, User: "tester", Password: "pw",
		}},
	})
	if err != nil {
		t.Fatalf("HostCreate(inline target) error = %v", err)
	}

	for _, pane := range []struct {
		id     string
		hostID string
	}{
		{id: "saved-pane", hostID: savedTarget.ID},
		{id: "inline-pane", hostID: inlineTarget.ID},
	} {
		if err := service.TerminalConnect(pane.id, pane.hostID, 24, 80); err != nil {
			t.Errorf("TerminalConnect(%s) through jump error = %v", pane.id, err)
			continue
		}
		service.rt.mu.RLock()
		_, ok := service.rt.sessions[pane.id]
		service.rt.mu.RUnlock()
		if !ok {
			t.Errorf("TerminalConnect(%s) did not register a session", pane.id)
		}
		if err := service.TerminalDisconnect(pane.id); err != nil {
			t.Errorf("TerminalDisconnect(%s) error = %v", pane.id, err)
		}
	}

	if got := jumpServer.forward.Load(); got < 2 {
		t.Errorf("jump server forwarded %d connections, want at least 2", got)
	}
	if got := targetServer.forward.Load(); got != 0 {
		t.Errorf("target server was dialed directly %d times, want 0", got)
	}
}

// TestSFTPClientUnwrapFromJumpChain guards the regression where SFTP rejected
// the chainClient wrapper returned by dialSSH.
func TestSFTPClientUnwrapFromJumpChain(t *testing.T) {
	_, addr := startTestSSHServer(t)
	host, port := splitTestAddr(t, addr)
	cfg := &ssh.ClientConfig{
		User:            "tester",
		Auth:            []ssh.AuthMethod{ssh.Password("pw")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // Local test server.
		Timeout:         3 * time.Second,
	}
	raw, err := ssh.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)), cfg)
	if err != nil {
		t.Fatalf("ssh.Dial() error = %v", err)
	}
	defer func() { _ = raw.Close() }()

	wrapped := &chainClient{ChainResult: &connection.ChainResult{Target: raw}}
	got, err := underlyingSSHClient(wrapped)
	if err != nil || got != raw {
		t.Fatalf("underlyingSSHClient(wrapped) = %p, %v; want %p", got, err, raw)
	}
	got, err = underlyingSSHClient(raw)
	if err != nil || got != raw {
		t.Fatalf("underlyingSSHClient(direct) = %p, %v; want %p", got, err, raw)
	}
}

// TestHostTestThroughJump proves the add-host connection test dials through the
// jump chain and does not persist anything.
func TestHostTestThroughJump(t *testing.T) {
	jumpServer, jumpAddr := startTestSSHServer(t)
	_, targetAddr := startTestSSHServer(t)
	jumpHost, jumpPort := splitTestAddr(t, jumpAddr)
	targetHost, targetPort := splitTestAddr(t, targetAddr)

	service := NewServiceWithOptions(ServiceOptions{
		Version: "v1", ConfigDir: filepath.Join(t.TempDir(), "config"),
	})
	service.rt.emit = func(name string, data any) {
		if name != "auth:prompt" {
			return
		}
		event, ok := data.(auth.Event)
		if !ok || event.Type != auth.EventRequest {
			return
		}
		_ = service.PromptRespond(event.Request.ID, true, nil)
	}
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	t.Cleanup(service.VaultLock)

	result, err := service.HostTest(HostInput{
		Name: "test-target", Addr: targetHost, Port: targetPort, User: "tester", Password: "pw",
		Jumps: []JumpInput{{
			Name: "test-jump", Addr: jumpHost, Port: jumpPort, User: "tester", Password: "pw",
		}},
	})
	if err != nil || !result.OK {
		t.Fatalf("HostTest() = %+v, %v", result, err)
	}
	if result.Hops != 1 || result.ServerVersion == "" {
		t.Fatalf("HostTest() = %+v, want 1 hop and a server version", result)
	}
	if jumpServer.forward.Load() == 0 {
		t.Fatal("jump server did not carry the test connection")
	}
	if saved, err := service.HostList(); err != nil || len(saved) != 0 {
		t.Fatalf("HostTest persisted hosts: %+v, %v", saved, err)
	}

	if _, err := service.HostTest(HostInput{
		Name: "bad", Addr: targetHost, Port: targetPort, User: "tester", Password: "wrong",
	}); err == nil {
		t.Fatal("HostTest(wrong password) error = nil")
	}
}

// TestHostTestReusesStoredCredential covers editing: no new credential means
// the test uses the host's saved password/key.
func TestHostTestReusesStoredCredential(t *testing.T) {
	_, addr := startTestSSHServer(t)
	host, port := splitTestAddr(t, addr)

	service := NewServiceWithOptions(ServiceOptions{
		Version: "v1", ConfigDir: filepath.Join(t.TempDir(), "config"),
	})
	service.rt.emit = func(name string, data any) {
		if name != "auth:prompt" {
			return
		}
		event, ok := data.(auth.Event)
		if !ok || event.Type != auth.EventRequest {
			return
		}
		_ = service.PromptRespond(event.Request.ID, true, nil)
	}
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	t.Cleanup(service.VaultLock)

	created, err := service.HostCreate(HostInput{
		Name: "saved", Addr: host, Port: port, User: "tester", Password: "pw",
	})
	if err != nil {
		t.Fatalf("HostCreate() error = %v", err)
	}
	result, err := service.HostTest(HostInput{
		HostID: created.ID, Name: created.Name, Addr: host, Port: port, User: "tester",
	})
	if err != nil || !result.OK {
		t.Fatalf("HostTest(stored credential) = %+v, %v", result, err)
	}
	if _, err := service.HostTest(HostInput{
		Name: "without-id", Addr: host, Port: port, User: "tester",
	}); err == nil {
		t.Fatal("HostTest(no credential, no host id) error = nil")
	}
}

// TestSFTPThroughJumpEndToEnd runs a real SFTP subsystem over a host that is
// only reachable through a jump server.
func TestSFTPThroughJumpEndToEnd(t *testing.T) {
	jumpServer, jumpAddr := startTestSSHServer(t)
	_, targetAddr := startTestSSHServer(t)
	jumpHost, jumpPort := splitTestAddr(t, jumpAddr)
	targetHost, targetPort := splitTestAddr(t, targetAddr)

	service := NewServiceWithOptions(ServiceOptions{
		Version: "v1", ConfigDir: filepath.Join(t.TempDir(), "config"),
	})
	service.rt.emit = func(name string, data any) {
		if name != "auth:prompt" {
			return
		}
		event, ok := data.(auth.Event)
		if !ok || event.Type != auth.EventRequest {
			return
		}
		_ = service.PromptRespond(event.Request.ID, true, nil)
	}
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	t.Cleanup(service.VaultLock)

	target, err := service.HostCreate(HostInput{
		Name: "sftp-target", Addr: targetHost, Port: targetPort, User: "tester", Password: "pw",
		Jumps: []JumpInput{{
			Name: "sftp-jump", Addr: jumpHost, Port: jumpPort, User: "tester", Password: "pw",
		}},
	})
	if err != nil {
		t.Fatalf("HostCreate() error = %v", err)
	}

	entries, err := service.SftpList(target.ID, "/")
	if err != nil {
		t.Fatalf("SftpList() through jump error = %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("SftpList() returned no entries")
	}
	if jumpServer.forward.Load() == 0 {
		t.Fatal("jump server did not carry the SFTP connection")
	}
}

// TestProxyThroughJumpEndToEnd proves the SOCKS5 proxy really forwards traffic
// through the host's jump chain and exposes the OS-chosen bind address.
func TestProxyThroughJumpEndToEnd(t *testing.T) {
	jumpServer, jumpAddr := startTestSSHServer(t)
	_, targetAddr := startTestSSHServer(t)
	jumpHost, jumpPort := splitTestAddr(t, jumpAddr)
	targetHost, targetPort := splitTestAddr(t, targetAddr)

	service := NewServiceWithOptions(ServiceOptions{
		Version: "v1", ConfigDir: filepath.Join(t.TempDir(), "config"),
	})
	service.rt.emit = func(name string, data any) {
		if name != "auth:prompt" {
			return
		}
		event, ok := data.(auth.Event)
		if !ok || event.Type != auth.EventRequest {
			return
		}
		_ = service.PromptRespond(event.Request.ID, true, nil)
	}
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	t.Cleanup(service.VaultLock)

	target, err := service.HostCreate(HostInput{
		Name: "proxy-target", Addr: targetHost, Port: targetPort, User: "tester", Password: "pw",
		Jumps: []JumpInput{{
			Name: "proxy-jump", Addr: jumpHost, Port: jumpPort, User: "tester", Password: "pw",
		}},
	})
	if err != nil {
		t.Fatalf("HostCreate() error = %v", err)
	}

	info, err := service.ProxyStart(target.ID)
	if err != nil {
		t.Fatalf("ProxyStart() error = %v", err)
	}
	if info.HostID != target.ID || info.HostName != "proxy-target" {
		t.Fatalf("ProxyInfo host = %s/%s, want %s/proxy-target", info.HostID, info.HostName, target.ID)
	}
	if info.BindAddr == "" || info.BindAddr == "127.0.0.1:0" || info.SocksURL != "socks5://"+info.BindAddr {
		t.Fatalf("ProxyInfo bind = %q, url = %q", info.BindAddr, info.SocksURL)
	}
	if jumpServer.forward.Load() == 0 {
		t.Fatal("jump server did not see the proxy connection")
	}

	// Minimal SOCKS5 CONNECT; success proves the listener can reach the host.
	conn, err := net.Dial("tcp", info.BindAddr)
	if err != nil {
		t.Fatalf("dial SOCKS5 listener error = %v", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatalf("SOCKS greeting error = %v", err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("SOCKS greeting reply error = %v", err)
	}
	if reply[1] != 0x00 {
		t.Fatalf("SOCKS greeting rejected: %x", reply)
	}
	request := []byte{0x05, 0x01, 0x00, 0x01, 127, 0, 0, 1, 0, 0}
	// #nosec G115 -- the port came from a local listener and is <= 65535.
	request[8], request[9] = byte(targetPort>>8), byte(targetPort)
	if _, err := conn.Write(request); err != nil {
		t.Fatalf("SOCKS CONNECT error = %v", err)
	}
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("SOCKS CONNECT reply error = %v", err)
	}
	if reply[1] != 0x00 {
		t.Fatalf("SOCKS CONNECT rejected: %x", reply)
	}

	listed, err := service.ProxyList()
	if err != nil {
		t.Fatalf("ProxyList() error = %v", err)
	}
	if len(listed) != 1 || listed[0].ID != info.ID {
		t.Fatalf("ProxyList() = %+v", listed)
	}
	if err := service.ProxyStop(info.ID); err != nil {
		t.Fatalf("ProxyStop() error = %v", err)
	}
	if listed, err := service.ProxyList(); err != nil || len(listed) != 0 {
		t.Fatalf("ProxyList() after stop = %+v, %v", listed, err)
	}
}
