package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cooper/lalinterm/internal/agent"
	"github.com/cooper/lalinterm/internal/snippet"
)

func TestAIToolsReadOnlyAndExecGate(t *testing.T) {
	t.Parallel()

	service := newAITestService(t)
	ctx := context.Background()

	result, err := service.rt.aiRegistry.Call(ctx, agent.CallRequest{
		Tool:     "list_hosts",
		ClientID: "test",
		Input:    json.RawMessage(`{}`),
		Approved: true,
	})
	if err != nil {
		t.Fatalf("list_hosts error = %v", err)
	}
	if !strings.HasPrefix(string(result), "[") {
		t.Fatalf("list_hosts result = %s", result)
	}

	if !service.rt.aiRegistry.IsReadOnly("read_terminal") || service.rt.aiRegistry.IsReadOnly("exec_command") {
		t.Fatal("read-only flags are wrong")
	}

	_, err = service.rt.aiRegistry.Call(ctx, agent.CallRequest{
		Tool:     "exec_command",
		ClientID: "test",
		Input:    json.RawMessage(`{"host_id":"h1","command":"uptime"}`),
		Approved: true,
	})
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("exec_command error = %v, want disabled", err)
	}

	missing, err := service.rt.aiRegistry.Call(ctx, agent.CallRequest{
		Tool:     "read_tool_result",
		ClientID: "test",
		Input:    json.RawMessage(`{"id":"does-not-exist"}`),
		Approved: true,
	})
	if err != nil {
		t.Fatalf("read_tool_result(missing) Go error = %v, want JSON result", err)
	}
	if !strings.Contains(string(missing), "tool result not found") || !strings.Contains(string(missing), "list_tool_results") {
		t.Fatalf("read_tool_result(missing) = %s", missing)
	}

	_, err = service.rt.aiRegistry.Call(ctx, agent.CallRequest{
		Tool:     "get_session_info",
		ClientID: "test",
		Input:    json.RawMessage(`not json`),
		Approved: true,
	})
	if err == nil {
		t.Fatal("get_session_info(bad input) = nil, want error")
	}
}

func TestAIToolListSnippets(t *testing.T) {
	t.Parallel()

	service := newAITestService(t)
	ctx := context.Background()

	if _, err := service.SnippetCreate(snippet.Snippet{
		Name: "disk",
		Body: "df -h ${mount:-/}",
	}); err != nil {
		t.Fatalf("SnippetCreate() error = %v", err)
	}

	if !service.rt.aiRegistry.IsReadOnly("list_snippets") {
		t.Fatal("list_snippets must be read-only")
	}

	result, err := service.rt.aiRegistry.Call(ctx, agent.CallRequest{
		Tool:     "list_snippets",
		ClientID: "test",
		Input:    json.RawMessage(`{}`),
		Approved: true,
	})
	if err != nil {
		t.Fatalf("list_snippets error = %v", err)
	}
	if !strings.Contains(string(result), "df -h ${mount:-/}") {
		t.Fatalf("list_snippets result = %s", result)
	}
}
