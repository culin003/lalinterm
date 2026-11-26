package openairesponses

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
		Name:          "responses",
		Kind:          ai.ProviderOpenAIResponses,
		BaseURL:       baseURL,
		APIKey:        "test-key",
		Model:         "spark-x2.6",
		TimeoutSec:    5,
		MaxTokens:     1024,
		ContextWindow: 8192,
		OutputReserve: 1024,
		Cloud:         true,
	}
}

func writeEvent(w http.ResponseWriter, event, data string) {
	_, _ = io.WriteString(w, "event: "+event+"\ndata: "+data+"\n\n")
}

func TestStreamTextAndToolCalls(t *testing.T) {
	t.Parallel()

	var gotAuth, gotPath, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		writeEvent(w, "response.output_text.delta", `{"type":"response.output_text.delta","delta":"hel"}`)
		writeEvent(w, "response.output_text.delta", `{"type":"response.output_text.delta","delta":"lo"}`)
		writeEvent(w, "response.output_item.added", `{"type":"response.output_item.added","item":{"type":"function_call","call_id":"call1","name":"df","arguments":""}}`)
		writeEvent(w, "response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","call_id":"call1","delta":"{\"path\":\"/\"}"}`)
		writeEvent(w, "response.output_item.done", `{"type":"response.output_item.done","item":{"type":"function_call","call_id":"call1","name":"df","arguments":"{\"path\":\"/\"}"}}`)
		writeEvent(w, "response.completed", `{"type":"response.completed"}`)
	}))
	defer server.Close()

	client, err := New(testProfile(server.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	var texts []string
	result, err := client.Stream(context.Background(), ai.Request{
		Messages: []ai.Message{{Role: "system", Content: "SYS"}, {Role: "user", Content: "hi"}},
		Tools: []ai.ToolSpec{{
			Name:        "df",
			Description: "disk",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}},
	}, func(delta ai.Delta) error {
		texts = append(texts, delta.Text)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if result.Text != "hello" || strings.Join(texts, "") != "hello" || result.Finish != "stop" {
		t.Fatalf("result = %+v, texts = %v", result, texts)
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].ID != "call1" ||
		result.ToolCalls[0].Name != "df" || string(result.ToolCalls[0].Input) != `{"path":"/"}` {
		t.Fatalf("tool calls = %+v", result.ToolCalls)
	}
	if gotPath != "/responses" || gotAuth != "Bearer test-key" {
		t.Fatalf("path = %q, auth = %q", gotPath, gotAuth)
	}
	var request chatRequest
	if err := json.Unmarshal([]byte(gotBody), &request); err != nil {
		t.Fatalf("body invalid: %v", err)
	}
	if request.Stream != true || len(request.Input) != 1 || request.Input[0].Type != "message" ||
		request.Instructions != "SYS" || len(request.Tools) != 1 || request.Tools[0].Type != "function" {
		t.Fatalf("request = %+v", request)
	}
}

func TestStreamError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "bad request")
	}))
	defer server.Close()

	client, err := New(testProfile(server.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, err := client.Stream(context.Background(), ai.Request{}, func(ai.Delta) error { return nil }); err == nil {
		t.Fatal("Stream(400) = nil, want error")
	}
	if _, err := New(ai.Profile{Kind: ai.ProviderOpenAI}); err == nil {
		t.Fatal("New(wrong kind) = nil, want error")
	}
}
