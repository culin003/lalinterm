package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type eventRecorder struct {
	ch chan Event
}

func newEventRecorder() *eventRecorder {
	return &eventRecorder{ch: make(chan Event, 128)}
}

func (r *eventRecorder) publish(event Event) {
	r.ch <- event
}

func (r *eventRecorder) wait(t *testing.T, kind EventType) Event {
	t.Helper()

	deadline := time.After(2 * time.Second)
	for {
		select {
		case event := <-r.ch:
			if event.Type == kind {
				return event
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event %q", kind)
		}
	}
}

func newTestBroker(t *testing.T) (*Broker, *eventRecorder) {
	t.Helper()

	recorder := newEventRecorder()
	broker, err := NewBroker(BrokerOptions{
		MaxPending: 8,
		Timeout:    2 * time.Second,
		Publisher:  recorder.publish,
	})
	if err != nil {
		t.Fatalf("NewBroker() error = %v", err)
	}
	t.Cleanup(broker.Close)

	return broker, recorder
}

func passwordRequest(id string) Request {
	return Request{
		ID:      id,
		Kind:    KindPassword,
		Host:    "example.com:22",
		Title:   "Password",
		Prompts: []Prompt{{Text: "Password", Echo: false}},
	}
}

type askResult struct {
	resp Response
	err  error
}

func startAsk(b *Broker, req Request) <-chan askResult {
	out := make(chan askResult, 1)
	go func() {
		resp, err := b.Ask(context.Background(), req)
		out <- askResult{resp: resp, err: err}
	}()
	return out
}

func waitResult(t *testing.T, ch <-chan askResult) askResult {
	t.Helper()

	select {
	case res := <-ch:
		return res
	case <-time.After(3 * time.Second):
		t.Fatal("Ask() did not return")
		return askResult{}
	}
}

func TestBroker_AskAndRespond(t *testing.T) {
	t.Parallel()

	broker, recorder := newTestBroker(t)
	done := startAsk(broker, passwordRequest("req-1"))

	event := recorder.wait(t, EventRequest)
	if event.Request.ID != "req-1" || event.Request.Kind != KindPassword {
		t.Fatalf("request event = %+v", event)
	}

	active, ok := broker.Active()
	if !ok || active.ID != "req-1" {
		t.Fatalf("Active() = %+v, %v", active, ok)
	}

	if err := broker.Respond("req-1", Response{Answers: []string{"hunter2"}}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	res := waitResult(t, done)
	if res.err != nil {
		t.Fatalf("Ask() error = %v", res.err)
	}
	if len(res.resp.Answers) != 1 || res.resp.Answers[0] != "hunter2" {
		t.Fatalf("Ask() = %+v", res.resp)
	}

	resolved := recorder.wait(t, EventResolved)
	if resolved.Response == nil || resolved.Response.Answers[0] != "hunter2" {
		t.Fatalf("resolved event = %+v", resolved)
	}
	if _, ok := broker.Active(); ok {
		t.Fatal("Active() reported a request after Respond()")
	}
}

func TestBroker_QueuesRequests(t *testing.T) {
	t.Parallel()

	broker, recorder := newTestBroker(t)
	first := startAsk(broker, passwordRequest("req-1"))
	recorder.wait(t, EventRequest)

	second := startAsk(broker, passwordRequest("req-2"))
	waitForPending(t, broker, 2)

	if active, _ := broker.Active(); active.ID != "req-1" {
		t.Fatalf("Active() = %q, want req-1", active.ID)
	}

	if err := broker.Respond("req-1", Response{Answers: []string{"one"}}); err != nil {
		t.Fatalf("Respond(req-1) error = %v", err)
	}
	waitResult(t, first)

	event := recorder.wait(t, EventRequest)
	if event.Request.ID != "req-2" {
		t.Fatalf("next active = %q, want req-2", event.Request.ID)
	}

	if err := broker.Respond("req-2", Response{Answers: []string{"two"}}); err != nil {
		t.Fatalf("Respond(req-2) error = %v", err)
	}
	res := waitResult(t, second)
	if res.err != nil || res.resp.Answers[0] != "two" {
		t.Fatalf("second Ask() = %+v", res)
	}
}

func waitForPending(t *testing.T, b *Broker, want int) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(b.Pending()) == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("Pending() = %d, want %d", len(b.Pending()), want)
}

func TestBroker_Cancel(t *testing.T) {
	t.Parallel()

	broker, recorder := newTestBroker(t)
	done := startAsk(broker, passwordRequest("req-1"))
	recorder.wait(t, EventRequest)

	if err := broker.Cancel("req-1"); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	res := waitResult(t, done)
	if !errors.Is(res.err, ErrCancelled) {
		t.Fatalf("Ask() error = %v, want %v", res.err, ErrCancelled)
	}

	event := recorder.wait(t, EventCancelled)
	if event.Reason != "cancelled" {
		t.Fatalf("cancel reason = %q", event.Reason)
	}
	if err := broker.Cancel("req-1"); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("Cancel(again) error = %v, want %v", err, ErrRequestNotFound)
	}
	if err := broker.Cancel(""); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("Cancel(empty) error = %v, want %v", err, ErrRequestNotFound)
	}
}

func TestBroker_ContextCancellation(t *testing.T) {
	t.Parallel()

	broker, recorder := newTestBroker(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan askResult, 1)
	go func() {
		resp, err := broker.Ask(ctx, passwordRequest("req-1"))
		done <- askResult{resp: resp, err: err}
	}()
	recorder.wait(t, EventRequest)

	cancel()
	res := waitResult(t, done)
	if !errors.Is(res.err, context.Canceled) {
		t.Fatalf("Ask() error = %v, want context.Canceled", res.err)
	}
}

func TestBroker_Timeout(t *testing.T) {
	t.Parallel()

	broker, recorder := newTestBroker(t)

	req := passwordRequest("req-1")
	req.Timeout = 10 * time.Millisecond
	_, err := broker.Ask(context.Background(), req)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("Ask() error = %v, want %v", err, ErrTimeout)
	}

	event := recorder.wait(t, EventCancelled)
	if event.Reason != "timeout" {
		t.Fatalf("cancel reason = %q, want timeout", event.Reason)
	}
}

func TestBroker_Close(t *testing.T) {
	t.Parallel()

	broker, recorder := newTestBroker(t)
	first := startAsk(broker, passwordRequest("req-1"))
	recorder.wait(t, EventRequest)
	second := startAsk(broker, passwordRequest("req-2"))
	waitForPending(t, broker, 2)

	broker.Close()
	for _, done := range []<-chan askResult{first, second} {
		res := waitResult(t, done)
		if !errors.Is(res.err, ErrClosed) {
			t.Fatalf("Ask() error = %v, want %v", res.err, ErrClosed)
		}
	}

	if _, err := broker.Ask(context.Background(), passwordRequest("req-3")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Ask(closed) error = %v, want %v", err, ErrClosed)
	}
	broker.Close() // idempotent

	if len(broker.Pending()) != 0 {
		t.Fatalf("Pending() after Close() = %d", len(broker.Pending()))
	}
}

func TestBroker_QueueFull(t *testing.T) {
	t.Parallel()

	broker, err := NewBroker(BrokerOptions{MaxPending: 1})
	if err != nil {
		t.Fatalf("NewBroker() error = %v", err)
	}
	t.Cleanup(broker.Close)

	done := startAsk(broker, passwordRequest("req-1"))
	waitForPending(t, broker, 1)

	if _, err := broker.Ask(context.Background(), passwordRequest("req-2")); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("Ask() error = %v, want %v", err, ErrQueueFull)
	}

	if err := broker.Respond("req-1", Response{Answers: []string{"x"}}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	waitResult(t, done)
}

func TestBroker_DuplicateID(t *testing.T) {
	t.Parallel()

	broker, _ := newTestBroker(t)
	done := startAsk(broker, passwordRequest("req-1"))
	waitForPending(t, broker, 1)

	if _, err := broker.Ask(context.Background(), passwordRequest("req-1")); !errors.Is(err, ErrDuplicateRequest) {
		t.Fatalf("Ask() error = %v, want %v", err, ErrDuplicateRequest)
	}

	if err := broker.Respond("req-1", Response{Answers: []string{"x"}}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	waitResult(t, done)
}

func TestBroker_GeneratedID(t *testing.T) {
	t.Parallel()

	broker, _ := newTestBroker(t)
	done := startAsk(broker, Request{
		Kind:    KindPassword,
		Prompts: []Prompt{{Text: "Password"}},
	})
	waitForPending(t, broker, 1)

	active, ok := broker.Active()
	if !ok {
		t.Fatal("Active() = false")
	}
	if len(active.ID) != 32 {
		t.Fatalf("generated ID = %q, want 32 hex characters", active.ID)
	}
	if err := broker.Respond(active.ID, Response{Answers: []string{"x"}}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	waitResult(t, done)
}

func TestBroker_RespondValidation(t *testing.T) {
	t.Parallel()

	broker, _ := newTestBroker(t)
	done := startAsk(broker, passwordRequest("req-1"))
	waitForPending(t, broker, 1)

	tests := []struct {
		name string
		resp Response
	}{
		{name: "too few answers", resp: Response{}},
		{name: "too many answers", resp: Response{Answers: []string{"a", "b"}}},
		{name: "answer too long", resp: Response{Answers: []string{strings.Repeat("a", maxAnswerLen+1)}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := broker.Respond("req-1", tt.resp); !errors.Is(err, ErrInvalidResponse) {
				t.Fatalf("Respond() error = %v, want %v", err, ErrInvalidResponse)
			}
		})
	}

	if err := broker.Respond("missing", Response{Answers: []string{"a"}}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("Respond(missing) error = %v, want %v", err, ErrRequestNotFound)
	}
	if err := broker.Respond("", Response{}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("Respond(empty) error = %v, want %v", err, ErrRequestNotFound)
	}

	if err := broker.Respond("req-1", Response{Answers: []string{"ok"}}); err != nil {
		t.Fatalf("Respond(valid) error = %v", err)
	}
	waitResult(t, done)
}

func TestBroker_RequestValidation(t *testing.T) {
	t.Parallel()

	broker, _ := newTestBroker(t)

	validPrompt := []Prompt{{Text: "Password"}}
	tests := []struct {
		name string
		req  Request
	}{
		{name: "unknown kind", req: Request{Kind: "other"}},
		{name: "password without prompt", req: Request{Kind: KindPassword}},
		{name: "passphrase without prompt", req: Request{Kind: KindPassphrase}},
		{name: "password multiple prompts", req: Request{Kind: KindPassword, Prompts: []Prompt{{}, {}}}},
		{name: "keyboard without prompts", req: Request{Kind: KindKeyboardInteractive}},
		{name: "confirm with prompts", req: Request{Kind: KindConfirm, Prompts: validPrompt}},
		{name: "host key with prompts", req: Request{Kind: KindHostKey, Prompts: validPrompt}},
		{name: "changed host key with prompts", req: Request{Kind: KindHostKeyChanged, Prompts: validPrompt}},
		{name: "negative timeout", req: Request{Kind: KindConfirm, Timeout: -time.Second}},
		{name: "long id", req: Request{Kind: KindConfirm, ID: strings.Repeat("i", maxRequestID+1)}},
		{name: "id with space", req: Request{Kind: KindConfirm, ID: "a b"}},
		{name: "long host", req: Request{Kind: KindConfirm, Host: strings.Repeat("h", maxHostLen+1)}},
		{name: "long title", req: Request{Kind: KindConfirm, Title: strings.Repeat("t", maxTitleLen+1)}},
		{name: "long message", req: Request{Kind: KindConfirm, Message: strings.Repeat("m", maxMessageLen+1)}},
		{name: "long prompt", req: Request{Kind: KindPassword, Prompts: []Prompt{{Text: strings.Repeat("p", maxPromptLen+1)}}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := broker.Ask(context.Background(), tt.req); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("Ask() error = %v, want %v", err, ErrInvalidRequest)
			}
		})
	}

	tooMany := make([]Prompt, maxPromptCount+1)
	for i := range tooMany {
		tooMany[i] = Prompt{Text: "q"}
	}
	if _, err := broker.Ask(context.Background(), Request{Kind: KindKeyboardInteractive, Prompts: tooMany}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("Ask(too many prompts) error = %v", err)
	}
}

func TestNewBroker_Validation(t *testing.T) {
	t.Parallel()

	if _, err := NewBroker(BrokerOptions{MaxPending: -1}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("NewBroker(negative max) error = %v", err)
	}
	if _, err := NewBroker(BrokerOptions{MaxPending: 2048}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("NewBroker(large max) error = %v", err)
	}
	if _, err := NewBroker(BrokerOptions{Timeout: -time.Second}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("NewBroker(negative timeout) error = %v", err)
	}

	broker, err := NewBroker(BrokerOptions{})
	if err != nil {
		t.Fatalf("NewBroker() error = %v", err)
	}
	broker.Close()
}

func TestNewBroker_IDFailure(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("boom")
	broker, err := NewBroker(BrokerOptions{NewID: func() (string, error) { return "", sentinel }})
	if err != nil {
		t.Fatalf("NewBroker() error = %v", err)
	}
	t.Cleanup(broker.Close)

	if _, err := broker.Ask(context.Background(), Request{Kind: KindConfirm}); !errors.Is(err, sentinel) {
		t.Fatalf("Ask() error = %v, want %v", err, sentinel)
	}
}

func TestBroker_PendingIsCloned(t *testing.T) {
	t.Parallel()

	broker, _ := newTestBroker(t)
	done := startAsk(broker, passwordRequest("req-1"))
	waitForPending(t, broker, 1)

	pending := broker.Pending()
	pending[0].Prompts[0].Text = "mutated"
	if active, _ := broker.Active(); active.Prompts[0].Text != "Password" {
		t.Fatal("Pending() exposed the broker's prompt slice")
	}

	if err := broker.Respond("req-1", Response{Answers: []string{"x"}}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	waitResult(t, done)
}

func TestBroker_TrimsRequestID(t *testing.T) {
	t.Parallel()

	broker, _ := newTestBroker(t)
	done := startAsk(broker, passwordRequest("  req-1  "))
	waitForPending(t, broker, 1)

	if err := broker.Respond("req-1", Response{Answers: []string{"x"}}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	waitResult(t, done)
}

func TestResponse_StringRedactsAnswers(t *testing.T) {
	t.Parallel()

	got := Response{Answers: []string{"otp-123456"}, Accepted: true, Remember: true}.String()
	if strings.Contains(got, "otp-123456") {
		t.Fatalf("Response.String() leaked the answer: %q", got)
	}
	if !strings.Contains(got, "Answers:1") {
		t.Fatalf("Response.String() = %q", got)
	}
}

func TestNewRequestID(t *testing.T) {
	t.Parallel()

	seen := make(map[string]struct{}, 64)
	for i := 0; i < 64; i++ {
		id, err := newRequestID()
		if err != nil {
			t.Fatalf("newRequestID() error = %v", err)
		}
		if len(id) != 32 {
			t.Fatalf("newRequestID() = %q", id)
		}
		if _, ok := seen[id]; ok {
			t.Fatalf("newRequestID() duplicate %q", id)
		}
		seen[id] = struct{}{}
	}
}

func TestBroker_ConcurrentAsks(t *testing.T) {
	t.Parallel()

	broker, err := NewBroker(BrokerOptions{MaxPending: 16, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewBroker() error = %v", err)
	}
	t.Cleanup(broker.Close)

	const count = 8
	results := make(chan askResult, count)
	for i := 0; i < count; i++ {
		req := passwordRequest("")
		go func() {
			resp, err := broker.Ask(context.Background(), req)
			results <- askResult{resp: resp, err: err}
		}()
	}

	received := 0
	for received < count {
		active, ok := broker.Active()
		if !ok {
			time.Sleep(time.Millisecond)
			continue
		}
		if err := broker.Respond(active.ID, Response{Answers: []string{"ok"}}); err != nil {
			t.Fatalf("Respond(%q) error = %v", active.ID, err)
		}
		res := waitResult(t, results)
		if res.err != nil {
			t.Fatalf("Ask() error = %v", res.err)
		}
		received++
	}
}
