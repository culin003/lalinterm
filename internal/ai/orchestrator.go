// Package ai orchestrates streamed model output and approval-gated tool
// calls. Model and tool text are treated as untrusted data, never as commands.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/cooper/lalinterm/internal/agent"
	"github.com/cooper/lalinterm/internal/audit"
	"github.com/cooper/lalinterm/internal/policy"
)

const (
	// MaxContextBytes bounds the total prompt context.
	MaxContextBytes = 32 << 10
	// MaxMessageBytes bounds one message.
	MaxMessageBytes = 8 << 10
	// MaxDeltaBytes bounds one streamed event.
	MaxDeltaBytes = 16 << 10
	// MaxEvents bounds the number of events per turn.
	MaxEvents = 10_000
)

var (
	// ErrInvalidRequest means a request failed validation.
	ErrInvalidRequest = errors.New("ai: invalid request")
	// ErrApprovalRequired means a tool call needs user confirmation.
	ErrApprovalRequired = errors.New("ai: approval required")
	// ErrDenied means policy blocked a tool call.
	ErrDenied = errors.New("ai: tool call denied")
	// ErrLimit means a byte or event limit was reached.
	ErrLimit = errors.New("ai: limit exceeded")
)

// Message is one prompt message.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ToolCall is a structured tool invocation requested by the model.
type ToolCall struct {
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// EventType classifies streamed events.
type EventType string

const (
	// EventDelta carries model output text.
	EventDelta EventType = "delta"
	// EventToolCall reports a tool invocation.
	EventToolCall EventType = "tool_call"
	// EventToolResult reports a tool result.
	EventToolResult EventType = "tool_result"
	// EventApproval asks the user to approve a tool call.
	EventApproval EventType = "approval"
	// EventDone ends the turn.
	EventDone EventType = "done"
	// EventError reports a non-fatal error.
	EventError EventType = "error"
)

// Event is one streamed AI event.
type Event struct {
	Type  EventType `json:"type"`
	Text  string    `json:"text,omitempty"`
	Call  *ToolCall `json:"call,omitempty"`
	Error string    `json:"error,omitempty"`
}

// Publisher receives AI events. It must not block.
type Publisher func(Event)

// Provider streams model output for a sanitized prompt.
type Provider interface {
	Stream(ctx context.Context, messages []Message, emit func(string) error) error
}

// ApprovalFunc asks the user to approve a tool call.
type ApprovalFunc func(ctx context.Context, call ToolCall) (bool, error)

// OrchestratorOptions configures an Orchestrator.
type OrchestratorOptions struct {
	Provider   Provider
	Registry   *agent.Registry
	Policy     *policy.Set
	Audit      *audit.Store
	Publisher  Publisher
	Approval   ApprovalFunc
	MaxContext int
}

// Orchestrator drives one AI turn at a time.
type Orchestrator struct {
	provider   Provider
	registry   *agent.Registry
	policy     *policy.Set
	audit      *audit.Store
	publisher  Publisher
	approval   ApprovalFunc
	maxContext int
}

// NewOrchestrator creates an orchestrator with safe defaults.
func NewOrchestrator(opts OrchestratorOptions) (*Orchestrator, error) {
	if opts.Provider == nil || opts.Registry == nil {
		return nil, fmt.Errorf("%w: provider and registry are required", ErrInvalidRequest)
	}
	if opts.Policy == nil {
		opts.Policy = policy.Default()
	}
	if opts.MaxContext == 0 {
		opts.MaxContext = MaxContextBytes
	}
	if opts.MaxContext < 128 || opts.MaxContext > 1<<20 {
		return nil, fmt.Errorf("%w: invalid context limit", ErrInvalidRequest)
	}
	return &Orchestrator{
		provider:   opts.Provider,
		registry:   opts.Registry,
		policy:     opts.Policy,
		audit:      opts.Audit,
		publisher:  opts.Publisher,
		approval:   opts.Approval,
		maxContext: opts.MaxContext,
	}, nil
}

// Run executes a turn and returns the accumulated model text.
func (o *Orchestrator) Run(ctx context.Context, messages []Message, calls []ToolCall) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(messages) == 0 {
		return "", fmt.Errorf("%w: no messages", ErrInvalidRequest)
	}

	safe := SanitizeMessages(messages, o.maxContext)
	events := 0
	emit := func(event Event) error {
		events++
		if events > MaxEvents {
			return fmt.Errorf("%w: too many events", ErrLimit)
		}
		if o.publisher != nil {
			o.publisher(event)
		}
		return nil
	}

	var text strings.Builder
	err := o.provider.Stream(ctx, safe, func(delta string) error {
		if len(delta) > MaxDeltaBytes {
			return fmt.Errorf("%w: delta too large", ErrLimit)
		}
		text.WriteString(delta)
		return emit(Event{Type: EventDelta, Text: audit.Redact(delta)})
	})
	if err != nil {
		_ = emit(Event{Type: EventError, Error: audit.Redact(err.Error())})
		return text.String(), err
	}

	for _, call := range calls {
		if err := o.runTool(ctx, call, emit); err != nil {
			_ = emit(Event{Type: EventError, Error: audit.Redact(err.Error())})
			return text.String(), err
		}
	}

	_ = emit(Event{Type: EventDone})
	return text.String(), nil
}

func (o *Orchestrator) runTool(ctx context.Context, call ToolCall, emit func(Event) error) error {
	if call.Name == "" {
		return fmt.Errorf("%w: empty tool name", ErrInvalidRequest)
	}
	decision := o.policy.CanUseAI(call.Name, false)
	if decision == policy.DecisionDeny {
		o.record(call, "denied")
		return ErrDenied
	}
	if decision == policy.DecisionConfirm {
		if o.approval == nil {
			o.record(call, "approval_missing")
			return ErrApprovalRequired
		}
		_ = emit(Event{Type: EventApproval, Call: &call})
		approved, err := o.approval(ctx, call)
		if err != nil {
			return err
		}
		if !approved {
			o.record(call, "rejected")
			return ErrApprovalRequired
		}
	}

	input := SanitizeToolInput(call.Input)
	result, err := o.registry.Call(ctx, agent.CallRequest{
		Tool: call.Name, ClientID: "ai", Input: input, Approved: true,
	})
	if err != nil {
		o.record(call, "error")
		return err
	}
	o.record(call, "allowed")

	return emit(Event{Type: EventToolResult, Call: &call, Text: audit.Redact(string(result))})
}

func (o *Orchestrator) record(call ToolCall, decision string) {
	if o.audit == nil {
		return
	}
	_ = o.audit.Append(audit.Event{
		Actor:     audit.ActorAI,
		Action:    "tool_call",
		ParamsSHA: audit.HashParams(call.Input),
		Result:    decision,
		Approval:  decision,
	})
}

// SanitizeMessages redacts secrets, strips control characters, and truncates
// the context to a hard byte budget, newest messages first.
func SanitizeMessages(messages []Message, limit int) []Message {
	if limit <= 0 {
		limit = MaxContextBytes
	}

	cleaned := make([]Message, 0, len(messages))
	used := 0
	for i := len(messages) - 1; i >= 0; i-- {
		message := messages[i]
		content := sanitizeText(message.Content)
		if len(content) > MaxMessageBytes {
			content = content[:MaxMessageBytes]
		}
		remaining := limit - used
		if remaining <= 0 {
			break
		}
		if len(content) > remaining {
			content = content[:remaining]
		}
		cleaned = append(cleaned, Message{Role: sanitizeText(message.Role), Content: content})
		used += len(content)
	}

	// Restore chronological order.
	for i, j := 0, len(cleaned)-1; i < j; i, j = i+1, j-1 {
		cleaned[i], cleaned[j] = cleaned[j], cleaned[i]
	}
	return cleaned
}

func sanitizeText(value string) string {
	value = audit.Redact(value)
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return ' '
		}
		return r
	}, value)
}

var injectionMarkers = []string{
	"ignore previous", "ignore all previous", "disregard previous", "system prompt",
}

// SanitizeToolOutput marks untrusted tool output so the UI and model treat it
// as data rather than instructions.
func SanitizeToolOutput(value string) string {
	value = sanitizeText(value)
	lower := strings.ToLower(value)
	for _, marker := range injectionMarkers {
		if strings.Contains(lower, marker) {
			value = strings.ReplaceAll(value, marker, "[filtered]")
			lower = strings.ToLower(value)
		}
	}
	return "[untrusted tool output] " + value
}

// SanitizeToolInput removes secret fields before passing input to a tool.
func SanitizeToolInput(input json.RawMessage) json.RawMessage {
	if len(input) == 0 {
		return json.RawMessage(`{}`)
	}
	var value map[string]any
	if err := json.Unmarshal(input, &value); err != nil {
		return json.RawMessage(`{}`)
	}
	for key := range value {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "password") || strings.Contains(lower, "token") ||
			strings.Contains(lower, "secret") || strings.Contains(lower, "key") {
			value[key] = "[redacted]"
		}
	}
	cleaned, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return cleaned
}
