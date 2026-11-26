package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cooper/lalinterm/internal/ai"
)

func testProfile(baseURL string) ai.Profile {
	return ai.Profile{
		ID:            "p1",
		Name:          "anthropic",
		Kind:          ai.ProviderAnthropic,
		BaseURL:       baseURL,
		APIKey:        "ant-test-key",
		Model:         "claude-test",
		TimeoutSec:    5,
		MaxTokens:     1024,
		ContextWindow: 8192,
		OutputReserve: 1024,
	}
}

func writeEvent(w http.ResponseWriter, event string, payload string) {
	_, _ = io.WriteString(w, "event: "+event+"\ndata: "+payload+"\n\n")
}

func TestStreamExtractsSystemAndText(t *testing.T) {
	t.Parallel()

	var gotKey, gotVersion, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)

		writeEvent(w, "message_start", `{"type":"message_start"}`)
		writeEvent(w, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hel"}}`)
		writeEvent(w, "content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lo"}}`)
		writeEvent(w, "message_stop", `{"type":"message_stop"}`)
	}))
	defer server.Close()

	client, err := New(testProfile(server.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	var texts []string
	result, err := client.Stream(context.Background(), ai.Request{
		Messages: []ai.Message{
			{Role: "system", Content: "Be brief."},
			{Role: "user", Content: "hi"},
		},
	}, func(delta ai.Delta) error {
		texts = append(texts, delta.Text)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if result.Text != "hello" || stringsJoin(texts) != "hello" || result.Finish != "stop" {
		t.Fatalf("result = %+v, deltas = %v", result, texts)
	}
	if gotKey != "ant-test-key" || gotVersion != apiVersion {
		t.Fatalf("headers key=%q version=%q", gotKey, gotVersion)
	}
	var request chatRequest
	if err := json.Unmarshal([]byte(gotBody), &request); err != nil {
		t.Fatalf("body invalid: %v", err)
	}
	if request.System != "Be brief." || len(request.Messages) != 1 || request.Messages[0].Role != "user" {
		t.Fatalf("request = %+v", request)
	}
}

func stringsJoin(values []string) string {
	out := ""
	for _, value := range values {
		out += value
	}
	return out
}

func TestStreamErrorEvent(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeEvent(w, "error", `{"type":"error","error":{"message":"overloaded"}}`)
	}))
	defer server.Close()

	client, err := New(testProfile(server.URL))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, err := client.Stream(context.Background(), ai.Request{}, func(ai.Delta) error { return nil }); err == nil {
		t.Fatal("Stream(error event) = nil, want error")
	}
}
