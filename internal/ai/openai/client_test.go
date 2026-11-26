package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cooper/lalinterm/internal/ai"
)

func testProfile(baseURL string) ai.Profile {
	return ai.Profile{
		ID:            "p1",
		Name:          "test",
		Kind:          ai.ProviderOpenAI,
		BaseURL:       baseURL,
		APIKey:        "sk-test-1234",
		Model:         "test-model",
		TimeoutSec:    5,
		MaxTokens:     1024,
		ContextWindow: 8192,
		OutputReserve: 1024,
	}
}

func TestStreamDeltas(t *testing.T) {
	t.Parallel()

	var gotAuth, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"hel"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"lo"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client, err := New(testProfile(server.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	var texts []string
	result, err := client.Stream(context.Background(), ai.Request{Messages: []ai.Message{{Role: "user", Content: "hi"}}}, func(delta ai.Delta) error {
		texts = append(texts, delta.Text)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if result.Text != "hello" || strings.Join(texts, "") != "hello" {
		t.Fatalf("result = %+v, deltas = %v", result, texts)
	}
	if gotAuth != "Bearer sk-test-1234" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	var request map[string]any
	if err := json.Unmarshal([]byte(gotBody), &request); err != nil {
		t.Fatalf("request body invalid: %v", err)
	}
	if request["stream"] != true || request["model"] != "test-model" {
		t.Fatalf("request body = %s", gotBody)
	}
}

func TestStreamToolCalls(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"df","arguments":"{\"path\":"}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"/\"}"}}]}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client, err := New(testProfile(server.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	result, err := client.Stream(context.Background(), ai.Request{}, func(ai.Delta) error { return nil })
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if result.Finish != "tool_calls" || len(result.ToolCalls) != 1 || result.ToolCalls[0].Name != "df" {
		t.Fatalf("result = %+v", result)
	}
	if string(result.ToolCalls[0].Input) != `{"path":"/"}` {
		t.Fatalf("tool input = %s", result.ToolCalls[0].Input)
	}
}

func TestToolMessagesAreConverted(t *testing.T) {
	t.Parallel()

	var gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client, err := New(testProfile(server.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	_, err = client.Stream(context.Background(), ai.Request{Messages: []ai.Message{
		{Role: "assistant", ToolCalls: []ai.ToolCall{{ID: "tc1", Name: "df", Input: json.RawMessage(`{"path":"/"}`)}}},
		{Role: "tool", ToolCallID: "tc1", Name: "df", Content: "result"},
	}}, func(ai.Delta) error { return nil })
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if !strings.Contains(gotBody, `"tool_calls"`) || !strings.Contains(gotBody, `"tool_call_id":"tc1"`) {
		t.Fatalf("request body = %s", gotBody)
	}
}

func TestRetryAndError(t *testing.T) {
	t.Parallel()

	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "slow down")
			return
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client, err := New(testProfile(server.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, err := client.Stream(context.Background(), ai.Request{}, func(ai.Delta) error { return nil }); err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}

	fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "bad request")
	}))
	defer fail.Close()
	failing, err := New(testProfile(fail.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, err := failing.Stream(context.Background(), ai.Request{}, func(ai.Delta) error { return nil }); err == nil {
		t.Fatal("Stream(400) = nil, want error")
	}
}

func TestStreamCancellation(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	client, err := New(testProfile(server.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Stream(ctx, ai.Request{}, func(ai.Delta) error { return nil }); err == nil {
		t.Fatal("Stream(cancelled) = nil, want error")
	}
}
