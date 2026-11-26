package app

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cooper/lalinterm/internal/agent"
)

func TestMCPServerLifecycle(t *testing.T) {
	runtimeDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	configDir := t.TempDir()

	service := NewServiceWithOptions(ServiceOptions{ConfigDir: configDir, EnableMCP: true})
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}

	socketPath := MCPSocketPath()
	socketInfo, err := os.Stat(socketPath)
	if err != nil {
		t.Fatalf("socket missing: %v", err)
	}
	if socketInfo.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %o", socketInfo.Mode().Perm())
	}
	tokenPath := MCPTokenPath(configDir)
	token, err := agent.LoadToken(tokenPath)
	if err != nil {
		t.Fatalf("LoadToken() error = %v", err)
	}
	tokenInfo, err := os.Stat(tokenPath)
	if err != nil || tokenInfo.Mode().Perm() != 0o600 {
		t.Fatalf("token mode = %v, %v", tokenInfo, err)
	}

	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	defer func() { _ = conn.Close() }()
	request := map[string]any{"id": 1, "method": "tools/list", "token": token}
	data, _ := json.Marshal(request)
	if _, err := conn.Write(append(data, '\n')); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() error = %v", err)
	}
	if !strings.Contains(line, "list_hosts") || strings.Contains(line, "error") {
		t.Fatalf("tools/list response = %s", line)
	}

	service.VaultLock()
	if _, err := os.Stat(socketPath); !os.IsNotExist(err) {
		t.Fatalf("socket after lock = %v", err)
	}
	if _, err := os.Stat(tokenPath); !os.IsNotExist(err) {
		t.Fatalf("token after lock = %v", err)
	}
}

func TestMCPBridgeUnavailableWithoutApp(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	configDir := t.TempDir()
	if err := RunMCPClient(configDir); err == nil {
		t.Fatal("RunMCPClient() = nil, want error")
	}
}
