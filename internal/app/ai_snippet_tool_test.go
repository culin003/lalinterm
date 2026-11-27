package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cooper/lalinterm/internal/agent"
	"github.com/cooper/lalinterm/internal/snippet"
)

func callResolveSnippet(t *testing.T, service *Service, input string) map[string]any {
	t.Helper()

	const tool = "resolve_snippet"
	raw, err := service.rt.aiRegistry.Call(context.Background(), agent.CallRequest{
		Tool:     tool,
		ClientID: "test",
		Input:    json.RawMessage(input),
		Approved: true,
	})
	if err != nil {
		t.Fatalf("%s Go error = %v", tool, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s result is not JSON: %s (%v)", tool, raw, err)
	}
	return out
}

func TestResolveSnippetToolRendersAndScoresPolicy(t *testing.T) {
	t.Parallel()

	service := newAITestService(t)
	created, err := service.SnippetCreate(snippet.Snippet{
		Name:      "disk",
		Body:      "df -h ${mount:-/}",
		Variables: []snippet.Var{{Name: "mount", Default: "/"}},
	})
	if err != nil {
		t.Fatalf("SnippetCreate() error = %v", err)
	}

	out := callResolveSnippet(t, service, `{"snippet_id":"`+created.ID+`"}`)
	if out["name"] != "disk" {
		t.Fatalf("resolve_snippet name = %v", out["name"])
	}
	if out["command"] != "df -h /" {
		t.Fatalf("resolve_snippet command = %v, want default applied", out["command"])
	}
	if missing, ok := out["missing"].([]any); !ok || len(missing) != 0 {
		t.Fatalf("resolve_snippet missing = %v, want empty", out["missing"])
	}
	if out["policy"] == "" || out["risk"] == "" {
		t.Fatalf("resolve_snippet policy/risk missing: %+v", out)
	}
	ui, ok := out["ui"].(map[string]any)
	if !ok || ui["type"] != "snippet" {
		t.Fatalf("resolve_snippet ui = %v", out["ui"])
	}
}

func TestResolveSnippetToolReportsMissingVariables(t *testing.T) {
	t.Parallel()

	service := newAITestService(t)
	created, err := service.SnippetCreate(snippet.Snippet{
		Name:      "pods",
		Body:      "kubectl -n ${ns} get pods",
		Variables: []snippet.Var{{Name: "ns"}},
	})
	if err != nil {
		t.Fatalf("SnippetCreate() error = %v", err)
	}

	out := callResolveSnippet(t, service, `{"snippet_id":"`+created.ID+`"}`)
	missing, ok := out["missing"].([]any)
	if !ok || len(missing) != 1 || missing[0] != "ns" {
		t.Fatalf("resolve_snippet missing = %v, want [ns]", out["missing"])
	}
	if hint, _ := out["hint"].(string); hint == "" {
		t.Fatalf("resolve_snippet hint missing: %+v", out)
	}
	if _, hasPolicy := out["policy"]; hasPolicy {
		t.Fatalf("resolve_snippet scored policy despite missing vars: %+v", out)
	}

	filled := callResolveSnippet(t, service, `{"snippet_id":"`+created.ID+`","variables":{"ns":"kube-system"}}`)
	if filled["command"] != "kubectl -n kube-system get pods" {
		t.Fatalf("resolve_snippet command = %v", filled["command"])
	}
}

func TestResolveSnippetToolEnforcesHostScope(t *testing.T) {
	t.Parallel()

	service := newAITestService(t)
	hostRecord, err := service.HostCreate(HostInput{
		Name: "web-1", Addr: "10.0.0.5", Port: 22, User: "tester", Password: "pw",
	})
	if err != nil {
		t.Fatalf("HostCreate() error = %v", err)
	}
	service.rt.mu.RLock()
	hosts := service.rt.hosts
	service.rt.mu.RUnlock()
	hostRecord.Tags = []string{"prod"}
	if _, err := hosts.Update(context.Background(), hostRecord); err != nil {
		t.Fatalf("hosts.Update(tags) error = %v", err)
	}
	hostSnippet, err := service.SnippetCreate(snippet.Snippet{
		Name: "host-only", Body: "uptime", Scope: snippet.ScopeHost, ScopeRef: hostRecord.ID,
	})
	if err != nil {
		t.Fatalf("SnippetCreate(host scope) error = %v", err)
	}
	tagSnippet, err := service.SnippetCreate(snippet.Snippet{
		Name: "tag-only", Body: "uptime", Scope: snippet.ScopeTag, ScopeRef: "prod",
	})
	if err != nil {
		t.Fatalf("SnippetCreate(tag scope) error = %v", err)
	}

	out := callResolveSnippet(t, service, `{"snippet_id":"`+hostSnippet.ID+`"}`)
	if msg, _ := out["error"].(string); !strings.Contains(msg, "pane_id") {
		t.Fatalf("host-scoped snippet without pane = %+v", out)
	}

	service.rt.mu.Lock()
	service.rt.sessions["pane-1"] = &sessionEntry{hostID: hostRecord.ID}
	service.rt.sessions["pane-2"] = &sessionEntry{hostID: "other-host"}
	service.rt.mu.Unlock()

	out = callResolveSnippet(t, service, `{"snippet_id":"`+hostSnippet.ID+`","pane_id":"pane-2"}`)
	if msg, _ := out["error"].(string); !strings.Contains(msg, "仅限主机") {
		t.Fatalf("host-scoped snippet on other host = %+v", out)
	}

	out = callResolveSnippet(t, service, `{"snippet_id":"`+hostSnippet.ID+`","pane_id":"pane-1"}`)
	if out["command"] != "uptime" {
		t.Fatalf("host-scoped snippet on matching host = %+v", out)
	}
	if out["variables"].(map[string]any)["host"] != "web-1" {
		t.Fatalf("builtin host not filled: %+v", out["variables"])
	}

	out = callResolveSnippet(t, service, `{"snippet_id":"`+tagSnippet.ID+`","pane_id":"pane-1"}`)
	if out["command"] != "uptime" {
		t.Fatalf("tag-scoped snippet should match prod host = %+v", out)
	}
}

func TestResolveSnippetToolRequiresUnlockedVault(t *testing.T) {
	t.Parallel()

	rt := &appRuntime{}
	_, err := rt.toolResolveSnippet(context.Background(), json.RawMessage(`{"snippet_id":"x"}`))
	if err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("toolResolveSnippet(locked) error = %v", err)
	}
	if _, err := rt.hostRecord(context.Background(), "h1"); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("hostRecord(locked) error = %v", err)
	}
}

func TestSnippetBuiltinHelpers(t *testing.T) {
	t.Parallel()

	values := map[string]string{"user": "alice", "host": ""}
	setSnippetDefault(values, "user", "bob")
	setSnippetDefault(values, "host", "web-1")
	setSnippetDefault(values, "hostname", "")
	if values["user"] != "alice" || values["host"] != "web-1" {
		t.Fatalf("setSnippetDefault values = %+v", values)
	}
	if _, ok := values["hostname"]; ok {
		t.Fatalf("setSnippetDefault wrote empty value: %+v", values)
	}

	rt := &appRuntime{}
	rt.fillSnippetBuiltins(context.Background(), values, "")
	if len(values) != 2 {
		t.Fatalf("fillSnippetBuiltins without host changed values: %+v", values)
	}
}
