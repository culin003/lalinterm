package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/cooper/lalinterm/internal/policy"
)

const testToken = "tok-0123456789abcdef0123456789abcdef"

func startTestServer(t *testing.T, registry *Registry, token string) net.Conn {
	t.Helper()

	server, err := NewServer(registry, token)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	serverConn, clientConn := net.Pipe()
	go func() { _ = server.Serve(context.Background(), serverConn) }()
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
	})
	return clientConn
}

func requestLine(t *testing.T, conn net.Conn, request any) {
	t.Helper()

	data, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if _, err := conn.Write(append(data, '\n')); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
}

func readReply(t *testing.T, conn net.Conn) rpcResponse {
	t.Helper()

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() error = %v", err)
	}
	var reply rpcResponse
	if err := json.Unmarshal([]byte(line), &reply); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	return reply
}

func policyAlways() policy.Options {
	return policy.Options{AIApproval: policy.ApprovalAlways}
}

func TestNewServerValidation(t *testing.T) {
	t.Parallel()

	if _, err := NewServer(nil, testToken); !errors.Is(err, ErrNilRegistry) {
		t.Fatalf("NewServer(nil registry) error = %v", err)
	}
	if _, err := NewServer(NewRegistry(RegistryOptions{}), "short"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("NewServer(short token) error = %v", err)
	}
}

func TestServerProtocol(t *testing.T) {
	t.Parallel()

	registry := NewRegistry(RegistryOptions{Policy: mustPolicy(t, policyAlways())})
	if err := registry.Register(echoTool("echo", true)); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	conn := startTestServer(t, registry, testToken)

	requestLine(t, conn, map[string]any{"id": 1, "method": "tools/list", "token": testToken})
	reply := readReply(t, conn)
	if reply.Error != "" || !strings.Contains(string(reply.Result), "echo") {
		t.Fatalf("tools/list reply = %+v", reply)
	}

	requestLine(t, conn, map[string]any{
		"id":     2,
		"method": "tools/call",
		"token":  testToken,
		"params": map[string]any{"tool": "echo", "client_id": "cli", "input": map[string]any{"ok": true}},
	})
	reply = readReply(t, conn)
	if reply.Error != "" || !strings.Contains(string(reply.Result), "ok") {
		t.Fatalf("tools/call reply = %+v", reply)
	}
}

func TestServerErrors(t *testing.T) {
	t.Parallel()

	registry := NewRegistry(RegistryOptions{Policy: mustPolicy(t, policyAlways())})
	_ = registry.Register(echoTool("echo", true))
	conn := startTestServer(t, registry, testToken)

	requestLine(t, conn, map[string]any{"id": 3, "method": "tools/list", "token": "wrong-token-000000000000000000000000"})
	reply := readReply(t, conn)
	if !strings.Contains(reply.Error, ErrUnauthorized.Error()) {
		t.Fatalf("unauthorized reply = %+v", reply)
	}

	if _, err := conn.Write([]byte("{invalid}\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	reply = readReply(t, conn)
	if reply.Error != "invalid JSON" {
		t.Fatalf("invalid JSON reply = %+v", reply)
	}

	requestLine(t, conn, map[string]any{"id": 4, "method": "unknown", "token": testToken})
	reply = readReply(t, conn)
	if !strings.Contains(reply.Error, ErrUnknownMethod.Error()) {
		t.Fatalf("unknown method reply = %+v", reply)
	}

	requestLine(t, conn, map[string]any{"id": 5, "method": "tools/call", "token": testToken, "params": "bad"})
	reply = readReply(t, conn)
	if reply.Error != "invalid params" {
		t.Fatalf("invalid params reply = %+v", reply)
	}

	requestLine(t, conn, map[string]any{"id": 6, "method": "tools/call", "token": testToken, "params": map[string]any{"tool": "missing"}})
	reply = readReply(t, conn)
	if !strings.Contains(reply.Error, ErrToolNotFound.Error()) {
		t.Fatalf("missing tool reply = %+v", reply)
	}
}

func TestServerCancelAndOversizedLine(t *testing.T) {
	t.Parallel()

	registry := NewRegistry(RegistryOptions{Policy: mustPolicy(t, policyAlways())})
	_ = registry.Register(echoTool("echo", true))
	server, err := NewServer(registry, testToken)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	t.Run("cancel", func(t *testing.T) {
		serverConn, clientConn := net.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		done := make(chan error, 1)
		go func() { done <- server.Serve(ctx, serverConn) }()
		_, _ = clientConn.Write([]byte("{}\n"))
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Serve() error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Serve() did not return after cancellation")
		}
		_ = clientConn.Close()
	})

	t.Run("oversized", func(t *testing.T) {
		serverConn, clientConn := net.Pipe()
		done := make(chan error, 1)
		go func() { done <- server.Serve(context.Background(), serverConn) }()

		go func() {
			_, _ = clientConn.Write(append([]byte(strings.Repeat("x", maxLineBytes+1)), '\n'))
			_ = clientConn.Close()
		}()

		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Serve() error = nil for oversized line")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Serve() did not return for oversized line")
		}
		_ = serverConn.Close()
	})
}
