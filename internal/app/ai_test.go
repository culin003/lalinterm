package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type aiEventSink struct {
	mu        sync.Mutex
	events    []AIEvent
	approvals []AIApprovalEvent
	done      chan struct{}
	approval  chan string
}

func newAIEventSink() *aiEventSink {
	return &aiEventSink{done: make(chan struct{}, 1), approval: make(chan string, 1)}
}

func (s *aiEventSink) emit(name string, data any) {
	if name == "ai:approval" {
		event, ok := data.(AIApprovalEvent)
		if !ok {
			return
		}
		s.mu.Lock()
		s.approvals = append(s.approvals, event)
		s.mu.Unlock()
		select {
		case s.approval <- event.ID:
		default:
		}
		return
	}
	if name != aiEventName {
		return
	}
	event, ok := data.(AIEvent)
	if !ok {
		return
	}
	s.mu.Lock()
	s.events = append(s.events, event)
	s.mu.Unlock()
	if event.Type == "done" {
		select {
		case s.done <- struct{}{}:
		default:
		}
	}
}

func (s *aiEventSink) snapshot() []AIEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]AIEvent(nil), s.events...)
}

func newAIServiceWithSink(t *testing.T, sink *aiEventSink) *Service {
	t.Helper()
	service := NewServiceWithOptions(ServiceOptions{
		Version:   "test",
		ConfigDir: t.TempDir(),
		Emit:      sink.emit,
	})
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	return service
}

func aiServer(t *testing.T, cloud bool) AIProfileInput {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"hello"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)

	profile := validAIProfileInput()
	profile.BaseURL = server.URL + "/v1"
	profile.Cloud = cloud
	return profile
}

func waitAIDone(t *testing.T, sink *aiEventSink) {
	t.Helper()
	select {
	case <-sink.done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for ai done event")
	}
}

func TestAIChatStreamsEvents(t *testing.T) {
	t.Parallel()

	sink := newAIEventSink()
	service := newAIServiceWithSink(t, sink)
	profile := aiServer(t, false)
	if _, err := service.AIProfileCreate(profile); err != nil {
		t.Fatalf("AIProfileCreate() error = %v", err)
	}

	consent, err := service.AIChat("turn-1", "pane-1", "hi", nil, false)
	if err != nil || consent.Required {
		t.Fatalf("AIChat() = %+v, %v", consent, err)
	}
	waitAIDone(t, sink)

	var text string
	var sawDone bool
	for _, event := range sink.snapshot() {
		if event.TurnID != "turn-1" || event.PaneID != "pane-1" {
			t.Fatalf("event routing wrong: %+v", event)
		}
		if event.Type == "delta" {
			text += event.Text
		}
		if event.Type == "done" {
			sawDone = true
		}
	}
	if text != "hello" || !sawDone {
		t.Fatalf("text = %q, done = %v, events = %+v", text, sawDone, sink.snapshot())
	}
	if err := service.AICancel("missing"); err != nil {
		t.Fatalf("AICancel(missing) error = %v", err)
	}
}

func TestAIChatCloudConsent(t *testing.T) {
	t.Parallel()

	sink := newAIEventSink()
	service := newAIServiceWithSink(t, sink)
	profile := aiServer(t, true)
	profile.APIKey = ""
	if _, err := service.AIProfileCreate(profile); err != nil {
		t.Fatalf("AIProfileCreate() error = %v", err)
	}

	consent, err := service.AIChat("turn-2", "pane-2", "question", []AIAttachment{
		{Kind: "terminal_selection", Source: "pane-2", Text: "selected output"},
	}, false)
	if err != nil {
		t.Fatalf("AIChat(preview) error = %v", err)
	}
	if !consent.Required || !strings.Contains(consent.Preview, "selected output") {
		t.Fatalf("consent = %+v", consent)
	}
	if len(sink.snapshot()) != 0 {
		t.Fatal("no events should be emitted before consent")
	}

	consent, err = service.AIChat("turn-2", "pane-2", "question", nil, true)
	if err != nil || consent.Required {
		t.Fatalf("AIChat(consent) = %+v, %v", consent, err)
	}
	waitAIDone(t, sink)

	list, err := aiProfileStore(t, service).List(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("profiles = %v, %v", list, err)
	}
}

func TestAIChatApprovalFlow(t *testing.T) {
	t.Parallel()

	sink := newAIEventSink()
	service := newAIServiceWithSink(t, sink)

	var mu sync.Mutex
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		requests++
		current := requests
		mu.Unlock()
		if current == 1 {
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"tc1","function":{"name":"list_hosts","arguments":"{}"}}]}}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	profile := validAIProfileInput()
	profile.BaseURL = server.URL + "/v1"
	if _, err := service.AIProfileCreate(profile); err != nil {
		t.Fatalf("AIProfileCreate() error = %v", err)
	}

	consent, err := service.AIChat("turn-3", "pane-3", "list hosts", nil, false)
	if err != nil || consent.Required {
		t.Fatalf("AIChat() = %+v, %v", consent, err)
	}

	select {
	case id := <-sink.approval:
		if err := service.AIApprovalRespond(id, true, false); err != nil {
			t.Fatalf("AIApprovalRespond() error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for approval event")
	}
	waitAIDone(t, sink)

	var types []string
	for _, event := range sink.snapshot() {
		types = append(types, event.Type)
	}
	joined := strings.Join(types, ",")
	if !strings.Contains(joined, "tool_call") || !strings.Contains(joined, "tool_result") ||
		!strings.Contains(joined, "done") {
		t.Fatalf("events = %+v", sink.snapshot())
	}
	if err := service.AIApprovalRespond("missing", true, false); err == nil {
		t.Fatal("AIApprovalRespond(missing) = nil, want error")
	}
}

type roleContent struct {
	Role    string
	Content string
}

// chatRequestRecorder remembers the messages of every chat completion request.
type chatRequestRecorder struct {
	mu       sync.Mutex
	requests [][]roleContent
	url      string
}

func recordingAIServer(t *testing.T, answer string) *chatRequestRecorder {
	t.Helper()

	recorder := &chatRequestRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
		messages := make([]roleContent, 0, len(body.Messages))
		for _, message := range body.Messages {
			messages = append(messages, roleContent{Role: message.Role, Content: message.Content})
		}
		recorder.mu.Lock()
		recorder.requests = append(recorder.requests, messages)
		recorder.mu.Unlock()

		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"`+answer+`"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)
	recorder.url = server.URL + "/v1"
	return recorder
}

func (r *chatRequestRecorder) snapshot() [][]roleContent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]roleContent(nil), r.requests...)
}

// sentMessages returns the request messages after the system prompt.
func sentMessages(t *testing.T, request []roleContent) []roleContent {
	t.Helper()

	if len(request) == 0 || request[0].Role != "system" {
		t.Fatalf("request has no leading system message: %+v", request)
	}
	return request[1:]
}

func containsContent(messages []roleContent, want string) bool {
	for _, message := range messages {
		if strings.Contains(message.Content, want) {
			return true
		}
	}
	return false
}

func TestAIChatCarriesConversationContext(t *testing.T) {
	t.Parallel()

	sink := newAIEventSink()
	service := newAIServiceWithSink(t, sink)
	recorder := recordingAIServer(t, "hello")
	profile := validAIProfileInput()
	profile.BaseURL = recorder.url
	if _, err := service.AIProfileCreate(profile); err != nil {
		t.Fatalf("AIProfileCreate() error = %v", err)
	}
	chat := func(turnID, paneID, prompt string) {
		t.Helper()
		consent, err := service.AIChat(turnID, paneID, prompt, nil, false)
		if err != nil || consent.Required {
			t.Fatalf("AIChat(%s) = %+v, %v", turnID, consent, err)
		}
		waitAIDone(t, sink)
	}

	chat("turn-1", "pane-1", "my server is web-01")
	chat("turn-2", "pane-1", "what did I just say")

	requests := recorder.snapshot()
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(requests))
	}
	want := []roleContent{
		{Role: "user", Content: "my server is web-01"},
		{Role: "assistant", Content: "hello"},
		{Role: "user", Content: "what did I just say"},
	}
	if got := sentMessages(t, requests[1]); !slices.Equal(got, want) {
		t.Fatalf("second request lost the conversation:\n got %+v\nwant %+v", got, want)
	}

	chat("turn-3", "pane-2", "other pane")
	if containsContent(sentMessages(t, recorder.snapshot()[2]), "web-01") {
		t.Fatal("another pane inherited the conversation")
	}

	service.AIConversationClear("pane-1")
	chat("turn-4", "pane-1", "fresh start")
	fourth := sentMessages(t, recorder.snapshot()[3])
	if containsContent(fourth, "web-01") || containsContent(fourth, "hello") {
		t.Fatalf("cleared conversation is still sent: %+v", fourth)
	}

	service.VaultLock()
	if transcripts := service.rt.aiTranscripts; transcripts == nil || len(transcripts) != 0 {
		t.Fatalf("locked runtime still holds conversations: %+v", transcripts)
	}
}

func TestAIChatValidation(t *testing.T) {
	t.Parallel()

	sink := newAIEventSink()
	service := newAIServiceWithSink(t, sink)
	if _, err := service.AIChat("", "pane", "hi", nil, false); err == nil {
		t.Fatal("AIChat(empty turn) = nil, want error")
	}
	if _, err := service.AIChat("t", "", "hi", nil, false); err == nil {
		t.Fatal("AIChat(empty pane) = nil, want error")
	}
	if _, err := service.AIChat("t", "p", "", nil, false); err == nil {
		t.Fatal("AIChat(empty prompt) = nil, want error")
	}
}
