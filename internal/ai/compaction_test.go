package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestFallbackSessionState(t *testing.T) {
	t.Parallel()

	state := FallbackSessionState([]Message{
		{Role: "user", Content: "排查 prod-01 的 nginx 502"},
		{Role: "tool", Name: "df", Content: "Filesystem 92%\nERROR: disk full"},
		{Role: "assistant", Content: "$ df -h\n后端是否存活？"},
	})
	if !strings.Contains(state.Goal, "nginx") {
		t.Fatalf("goal = %q", state.Goal)
	}
	if len(state.Evidence) == 0 || !strings.Contains(state.Evidence[0], "ERROR") {
		t.Fatalf("evidence = %+v", state.Evidence)
	}
	if len(state.Commands) == 0 || !strings.Contains(state.Commands[0].Command, "df") {
		t.Fatalf("commands = %+v", state.Commands)
	}
	if len(state.OpenQuestions) == 0 {
		t.Fatalf("open questions = %+v", state.OpenQuestions)
	}
}

func TestSessionStateValidateAndMessage(t *testing.T) {
	t.Parallel()

	state := SessionState{Goal: "ok", Commands: []CommandRecord{{Command: "df -h", Exit: 0}}}
	if err := state.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	message, err := state.ToMessage()
	if err != nil || !strings.HasPrefix(message.Content, "[session state] ") {
		t.Fatalf("ToMessage() = %+v, %v", message, err)
	}
	var decoded SessionState
	raw := strings.TrimPrefix(message.Content, "[session state] ")
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("invalid state JSON: %v", err)
	}

	bad := SessionState{Commands: make([]CommandRecord, 33)}
	if err := bad.Validate(); !errors.Is(err, ErrLimit) {
		t.Fatalf("Validate(bad) error = %v", err)
	}
}

func TestCompactorUsesModelAndFallsBack(t *testing.T) {
	t.Parallel()

	messages := []Message{
		{Role: "user", Content: "first question"},
		{Role: "assistant", Content: "first answer"},
		{Role: "user", Content: "second question"},
		{Role: "assistant", Content: "second answer"},
		{Role: "user", Content: "current"},
	}

	state := SessionState{Goal: "compressed goal", Hosts: []string{"prod-01"}}
	data, _ := json.Marshal(state)
	compactor, err := NewCompactor(&fakeProvider{deltas: []string{string(data)}}, "model", 1024)
	if err != nil {
		t.Fatalf("NewCompactor() error = %v", err)
	}
	compacted, err := compactor.Compact(context.Background(), messages, 1)
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if len(compacted) != 2 || !strings.Contains(compacted[0].Content, "compressed goal") ||
		compacted[1].Content != "current" {
		t.Fatalf("compacted = %+v", compacted)
	}

	broken, err := NewCompactor(&fakeProvider{deltas: []string{"not json"}}, "model", 1024)
	if err != nil {
		t.Fatalf("NewCompactor(broken) error = %v", err)
	}
	fallback, err := broken.Compact(context.Background(), messages, 1)
	if err != nil || len(fallback) != 2 || !strings.Contains(fallback[0].Content, "first question") {
		t.Fatalf("fallback = %+v, %v", fallback, err)
	}

	if _, err := NewCompactor(nil, "model", 1024); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("NewCompactor(nil) error = %v", err)
	}
	short, err := compactor.Compact(context.Background(), messages[:2], 4)
	if err != nil || len(short) != 2 {
		t.Fatalf("Compact(short) = %+v, %v", short, err)
	}
}
