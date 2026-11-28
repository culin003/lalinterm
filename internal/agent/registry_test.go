package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cooper/lalinterm/internal/policy"
)

func echoTool(name string, readOnly bool) Tool {
	return Tool{
		Name:        name,
		Description: "echo input",
		InputSchema: json.RawMessage(`{"type":"object"}`),
		ReadOnly:    readOnly,
		Handler: func(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
			return input, nil
		},
	}
}

func TestRegistry_RegisterValidation(t *testing.T) {
	t.Parallel()

	registry := NewRegistry(RegistryOptions{})
	if registry.rate != DefaultRate || registry.burst != DefaultBurst {
		t.Fatalf("defaults = %v %d", registry.rate, registry.burst)
	}

	if err := registry.Register(echoTool("echo.ok", true)); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	invalid := []Tool{
		{Name: "1bad", InputSchema: json.RawMessage(`{}`), Handler: func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil }},
		{Name: "long", Description: strings.Repeat("x", 5000), InputSchema: json.RawMessage(`{}`), Handler: func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil }},
		{Name: "nohandler", InputSchema: json.RawMessage(`{}`)},
		{Name: "badsize", InputSchema: json.RawMessage{}, Handler: func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil }},
		{Name: "badschema", InputSchema: json.RawMessage(`[]`), Handler: func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil }},
		{Name: "echo.ok", InputSchema: json.RawMessage(`{}`), Handler: func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil }},
	}
	for i, tool := range invalid {
		if err := registry.Register(tool); !errors.Is(err, ErrInvalidTool) {
			t.Fatalf("Register(invalid %d) error = %v", i, err)
		}
	}

	full := NewRegistry(RegistryOptions{})
	for i := 0; i < MaxTools; i++ {
		if err := full.Register(echoTool(fmt.Sprintf("tool%03d", i), true)); err != nil {
			t.Fatalf("Register(%d) error = %v", i, err)
		}
	}
	if err := full.Register(echoTool("extra", true)); !errors.Is(err, ErrInvalidTool) {
		t.Fatalf("Register(full) error = %v", err)
	}
}

func TestRegistry_ListAndCall(t *testing.T) {
	t.Parallel()

	decisions := make(chan string, 16)
	registry := NewRegistry(RegistryOptions{
		Policy: mustPolicy(t, policy.Options{AIApproval: policy.ApprovalAlways}),
		OnCall: func(_ string, decision string) { decisions <- decision },
	})
	if err := registry.Register(echoTool("echo", true)); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	tools := registry.List()
	if len(tools) != 1 || tools[0].Handler != nil {
		t.Fatalf("List() = %+v", tools)
	}
	tools[0].Name = "mutated"
	if registry.List()[0].Name != "echo" {
		t.Fatal("List() exposed a tool definition")
	}

	result, err := registry.Call(context.Background(), CallRequest{
		Tool: "echo", ClientID: "ui", Input: json.RawMessage(`{"ok":1}`),
	})
	if err != nil || string(result) != `{"ok":1}` {
		t.Fatalf("Call() = %s, %v", result, err)
	}
	select {
	case decision := <-decisions:
		if decision != string(policy.DecisionAllow) {
			t.Fatalf("decision = %q", decision)
		}
	default:
		t.Fatal("no call notification")
	}
}

func mustPolicy(t *testing.T, opts policy.Options) *policy.Set {
	t.Helper()

	set, err := policy.New(opts)
	if err != nil {
		t.Fatalf("policy.New() error = %v", err)
	}
	return set
}

func TestRegistry_PolicyAndValidation(t *testing.T) {
	t.Parallel()

	confirm := NewRegistry(RegistryOptions{Policy: mustPolicy(t, policy.Options{AIApproval: policy.ApprovalOnce})})
	_ = confirm.Register(echoTool("write", false))

	if _, err := confirm.Call(context.Background(), CallRequest{Tool: "missing"}); !errors.Is(err, ErrToolNotFound) {
		t.Fatalf("Call(missing) error = %v", err)
	}
	if _, err := confirm.Call(context.Background(), CallRequest{Tool: "write"}); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("Call(unapproved) error = %v", err)
	}
	approved, err := confirm.Call(context.Background(), CallRequest{Tool: "write", Approved: true, Input: json.RawMessage(`{}`)})
	if err != nil || string(approved) != "{}" {
		t.Fatalf("Call(approved) = %s, %v", approved, err)
	}
	if _, err := confirm.Call(context.Background(), CallRequest{Tool: "write", Approved: true, Input: make([]byte, MaxRequestBytes+1)}); !errors.Is(err, ErrInvalidTool) {
		t.Fatalf("Call(large input) error = %v", err)
	}

	deny := NewRegistry(RegistryOptions{Policy: mustPolicy(t, policy.Options{AIApproval: policy.ApprovalDeny})})
	_ = deny.Register(echoTool("read", true))
	if _, err := deny.Call(context.Background(), CallRequest{Tool: "read"}); !errors.Is(err, ErrDenied) {
		t.Fatalf("Call(denied) error = %v", err)
	}
}

func TestRegistry_RedactionAndHandlerErrors(t *testing.T) {
	t.Parallel()

	registry := NewRegistry(RegistryOptions{Policy: mustPolicy(t, policy.Options{AIApproval: policy.ApprovalAlways})})
	_ = registry.Register(Tool{
		Name: "inspect", InputSchema: json.RawMessage(`{"type":"object"}`),
		Handler: func(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
			if strings.Contains(string(input), "redacted") {
				return input, nil
			}
			return nil, errors.New("failed with password=hunter2")
		},
	})

	result, err := registry.Call(context.Background(), CallRequest{
		Tool: "inspect", Input: json.RawMessage(`{"password":"hunter2","safe":true}`),
	})
	if err != nil || strings.Contains(string(result), "hunter2") || !strings.Contains(string(result), "redacted") {
		t.Fatalf("Call() = %s, %v", result, err)
	}

	_, err = registry.Call(context.Background(), CallRequest{Tool: "inspect", Input: json.RawMessage(`{}`)})
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("handler error = %v", err)
	}

	big := NewRegistry(RegistryOptions{Policy: mustPolicy(t, policy.Options{AIApproval: policy.ApprovalAlways})})
	_ = big.Register(Tool{
		Name: "big", InputSchema: json.RawMessage(`{}`),
		Handler: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			return make(json.RawMessage, MaxRequestBytes+1), nil
		},
	})
	if _, err := big.Call(context.Background(), CallRequest{Tool: "big"}); !errors.Is(err, ErrInvalidTool) {
		t.Fatalf("Call(large output) error = %v", err)
	}
}

func TestRegistry_RateLimit(t *testing.T) {
	t.Parallel()

	registry := NewRegistry(RegistryOptions{
		Policy: mustPolicy(t, policy.Options{AIApproval: policy.ApprovalAlways}),
		Rate:   0.001,
		Burst:  1,
	})
	_ = registry.Register(echoTool("echo", true))

	if _, err := registry.Call(context.Background(), CallRequest{Tool: "echo", ClientID: "c", Input: json.RawMessage(`{}`)}); err != nil {
		t.Fatalf("first Call() error = %v", err)
	}
	if _, err := registry.Call(context.Background(), CallRequest{Tool: "echo", ClientID: "c", Input: json.RawMessage(`{}`)}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("second Call() error = %v", err)
	}
	if _, err := registry.Call(context.Background(), CallRequest{Tool: "echo", ClientID: "other", Input: json.RawMessage(`{}`)}); err != nil {
		t.Fatalf("other client error = %v", err)
	}

	burst := NewRegistry(RegistryOptions{
		Policy: mustPolicy(t, policy.Options{AIApproval: policy.ApprovalAlways}),
		Rate:   100,
		Burst:  2,
	})
	_ = burst.Register(echoTool("echo", true))
	time.Sleep(20 * time.Millisecond)
	if _, err := burst.Call(context.Background(), CallRequest{Tool: "echo", ClientID: "refill"}); err != nil {
		t.Fatalf("Call(after refill) error = %v", err)
	}
}

func TestLoadToken(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	good := filepath.Join(dir, "token")
	token := strings.Repeat("a", 40)
	if err := os.WriteFile(good, []byte(token+"\n"), 0o600); err != nil { //nolint:gosec // Test-owned token file.
		t.Fatalf("WriteFile() error = %v", err)
	}
	got, err := LoadToken(good)
	if err != nil || got != token {
		t.Fatalf("LoadToken() = %q, %v", got, err)
	}

	if _, err := LoadToken(filepath.Join(dir, "missing")); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("LoadToken(missing) error = %v", err)
	}
	if _, err := LoadToken(dir); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("LoadToken(dir) error = %v", err)
	}

	if runtime.GOOS != "windows" {
		loose := filepath.Join(dir, "loose")
		if err := os.WriteFile(loose, []byte(token), 0o644); err != nil { //nolint:gosec // Test-owned token file.
			t.Fatalf("WriteFile() error = %v", err)
		}
		if _, err := LoadToken(loose); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("LoadToken(loose) error = %v", err)
		}
	}

	short := filepath.Join(dir, "short")
	if err := os.WriteFile(short, []byte("short"), 0o600); err != nil { //nolint:gosec // Test-owned token file.
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := LoadToken(short); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("LoadToken(short) error = %v", err)
	}

	large := filepath.Join(dir, "large")
	if err := os.WriteFile(large, make([]byte, MaxTokenBytes+1), 0o600); err != nil { //nolint:gosec // Test-owned token file.
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := LoadToken(large); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("LoadToken(large) error = %v", err)
	}
}

func TestCheckSocket(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix error = %v", err)
	}
	defer func() { _ = listener.Close() }()

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	if err := CheckSocket(path); err != nil {
		t.Fatalf("CheckSocket() error = %v", err)
	}
	if err := os.Chmod(path, 0o666); err != nil { //nolint:gosec // Deliberately unsafe permissions for the test.
		t.Fatalf("Chmod() error = %v", err)
	}
	if err := CheckSocket(path); !errors.Is(err, ErrInvalidSocket) {
		t.Fatalf("CheckSocket(loose) error = %v", err)
	}
	if err := CheckSocket(filepath.Join(dir, "missing")); !errors.Is(err, ErrInvalidSocket) {
		t.Fatalf("CheckSocket(missing) error = %v", err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil { //nolint:gosec // Test-owned path.
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := CheckSocket(file); !errors.Is(err, ErrInvalidSocket) {
		t.Fatalf("CheckSocket(file) error = %v", err)
	}
}

func TestHelpers(t *testing.T) {
	t.Parallel()

	if !isSecretKey("API_KEY") || !isSecretKey("my-password") || isSecretKey("filename") {
		t.Fatal("isSecretKey() is wrong")
	}
	if got := stripSecretFields(nil); got != nil {
		t.Fatalf("stripSecretFields(nil) = %s", got)
	}
	if got := stripSecretFields(json.RawMessage(`not json`)); string(got) != "not json" {
		t.Fatalf("stripSecretFields(invalid) = %s", got)
	}
	if got := stripSecretFields(json.RawMessage(`{"safe":1}`)); string(got) != `{"safe":1}` {
		t.Fatalf("stripSecretFields(safe) = %s", got)
	}
}
