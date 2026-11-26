package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"

	"github.com/cooper/lalinterm/internal/agent"
	"github.com/cooper/lalinterm/internal/safego"
)

const mcpSocketName = "mcp.sock"

var errMCPUnavailable = errors.New("app: MCP server is not running (vault locked or app not started)")

// MCPSocketPath returns the unix socket used by the external MCP bridge.
func MCPSocketPath() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "lalinterm-runtime")
	}
	return filepath.Join(dir, mcpSocketName)
}

// MCPTokenPath returns the 0600 token file read by `lalinterm mcp`.
func MCPTokenPath(configDir string) string {
	return filepath.Join(configDir, "mcp.token")
}

type mcpServerState struct {
	cancel   context.CancelFunc
	listener net.Listener
	conns    map[net.Conn]context.CancelFunc
	mu       sync.Mutex
}

func (r *appRuntime) startMCP(registry *agent.Registry) error {
	token, err := ensureMCPToken(MCPTokenPath(r.configDir))
	if err != nil {
		return err
	}
	socketPath := MCPSocketPath()
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		return err
	}
	if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return err
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = listener.Close()
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	state := &mcpServerState{cancel: cancel, listener: listener, conns: make(map[net.Conn]context.CancelFunc)}
	r.mu.Lock()
	r.mcpServer = state
	r.mu.Unlock()

	safego.Go("mcp.accept", func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			connCtx, connCancel := context.WithCancel(ctx)
			state.mu.Lock()
			state.conns[conn] = connCancel
			state.mu.Unlock()
			safego.Go("mcp.serve", func() {
				defer func() {
					connCancel()
					state.mu.Lock()
					delete(state.conns, conn)
					state.mu.Unlock()
					_ = conn.Close()
				}()
				server, err := agent.NewServer(registry, token)
				if err != nil {
					return
				}
				_ = server.Serve(connCtx, conn)
			})
		}
	})
	return nil
}

func (r *appRuntime) stopMCP() {
	r.mu.Lock()
	state := r.mcpServer
	r.mcpServer = nil
	r.mu.Unlock()
	if state == nil {
		return
	}
	state.cancel()
	_ = state.listener.Close()
	state.mu.Lock()
	for _, cancel := range state.conns {
		cancel()
	}
	state.mu.Unlock()
	_ = os.Remove(MCPSocketPath())
	_ = os.Remove(MCPTokenPath(r.configDir))
}

func ensureMCPToken(path string) (string, error) {
	if token, err := agent.LoadToken(path); err == nil {
		return token, nil
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw[:])
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // Explicit 0600.
	if err != nil {
		return "", err
	}
	if _, err := file.WriteString(token + "\n"); err != nil {
		_ = file.Close()
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return token, nil
}
