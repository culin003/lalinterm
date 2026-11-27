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
	// maxToolResultPresentation bounds one tool result inside the prompt.
	maxToolResultPresentation = 8 << 10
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
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ResultID   string     `json:"result_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

// ToolCall is a structured tool invocation requested by the model.
type ToolCall struct {
	ID    string          `json:"id,omitempty"`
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
	// EventToolUI carries a structured client hint returned by a tool in its
	// "ui" envelope. It is never shown to the model.
	EventToolUI EventType = "tool_ui"
	// EventApproval asks the user to approve a tool call.
	EventApproval EventType = "approval"
	// EventDone ends the turn.
	EventDone EventType = "done"
	// EventError reports a non-fatal error.
	EventError EventType = "error"
)

// Event is one streamed AI event.
type Event struct {
	Type  EventType       `json:"type"`
	Text  string          `json:"text,omitempty"`
	Call  *ToolCall       `json:"call,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

// Publisher receives AI events. It must not block.
type Publisher func(Event)

// Request is one model call. System instructions may be present as a
// system-role message; adapters extract them as needed.
type Request struct {
	Model       string
	Messages    []Message
	Tools       []ToolSpec
	MaxTokens   int
	Temperature float64
}

// Delta is one streamed chunk. Tool calls may arrive split across chunks.
type Delta struct {
	Text      string
	ToolCalls []ToolCall
}

// Result is the accumulated outcome of a streamed call.
type Result struct {
	Text      string
	ToolCalls []ToolCall
	Finish    string
}

// ToolSpec is the provider-neutral description of an available tool.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// Provider streams model output for a sanitized prompt.
type Provider interface {
	Stream(ctx context.Context, req Request, emit func(Delta) error) (Result, error)
}

// ApprovalDecision is the user's answer to a tool approval request.
type ApprovalDecision struct {
	Approved bool `json:"approved"`
	Remember bool `json:"remember"`
}

// ApprovalFunc asks the user to approve a tool call.
type ApprovalFunc func(ctx context.Context, call ToolCall) (ApprovalDecision, error)

// OrchestratorOptions configures an Orchestrator.
type OrchestratorOptions struct {
	Provider      Provider
	Registry      *agent.Registry
	Policy        *policy.Set
	Audit         *audit.Store
	Publisher     Publisher
	Approval      ApprovalFunc
	MaxContext    int
	Model         string
	MaxTokens     int
	Temperature   float64
	ToolStore     *ToolResultStore
	Compactor     *Compactor
	MaxIterations int
	Tools         []ToolSpec
}

// Orchestrator drives one AI turn at a time.
type Orchestrator struct {
	provider      Provider
	registry      *agent.Registry
	policy        *policy.Set
	audit         *audit.Store
	publisher     Publisher
	approval      ApprovalFunc
	maxContext    int
	model         string
	maxTokens     int
	temperature   float64
	toolStore     *ToolResultStore
	compactor     *Compactor
	maxIterations int
	tools         []ToolSpec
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
	if opts.ToolStore == nil {
		opts.ToolStore = NewToolResultStore()
	}
	if opts.MaxIterations <= 0 {
		opts.MaxIterations = 6
	}
	if opts.MaxIterations > 32 {
		return nil, fmt.Errorf("%w: too many iterations", ErrInvalidRequest)
	}
	return &Orchestrator{
		provider:      opts.Provider,
		registry:      opts.Registry,
		policy:        opts.Policy,
		audit:         opts.Audit,
		publisher:     opts.Publisher,
		approval:      opts.Approval,
		maxContext:    opts.MaxContext,
		model:         opts.Model,
		maxTokens:     opts.MaxTokens,
		temperature:   opts.Temperature,
		toolStore:     opts.ToolStore,
		compactor:     opts.Compactor,
		maxIterations: opts.MaxIterations,
		tools:         append([]ToolSpec(nil), opts.Tools...),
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
	current := append([]Message(nil), messages...)
	externalCalls := append([]ToolCall(nil), calls...)

	for iteration := 0; iteration < o.maxIterations; iteration++ {
		if o.compactor != nil &&
			EstimateTokens(joinMessages(current)) > int(float64(o.maxContext)*CompactRatio) {
			compacted, err := o.compactor.Compact(ctx, current, DefaultKeepTurns)
			if err != nil {
				_ = emit(Event{Type: EventError, Error: audit.Redact(err.Error())})
				return text.String(), err
			}
			current = compacted
		}

		requestMessages := MaskObservation(current, 2)
		result, err := o.provider.Stream(ctx, Request{
			Model:       o.model,
			Messages:    requestMessages,
			Tools:       o.tools,
			MaxTokens:   o.maxTokens,
			Temperature: o.temperature,
		}, func(delta Delta) error {
			if len(delta.Text) > MaxDeltaBytes {
				return fmt.Errorf("%w: delta too large", ErrLimit)
			}
			text.WriteString(delta.Text)
			return emit(Event{Type: EventDelta, Text: audit.Redact(delta.Text)})
		})
		if err != nil {
			_ = emit(Event{Type: EventError, Error: audit.Redact(err.Error())})
			return text.String(), err
		}

		pending := append([]ToolCall(nil), result.ToolCalls...)
		if iteration == 0 && len(pending) == 0 {
			pending = append(pending, externalCalls...)
		}
		if len(pending) == 0 {
			break
		}
		assistant := Message{Role: "assistant", ToolCalls: pending}
		current = append(current, assistant)

		for i := range pending {
			if pending[i].ID == "" {
				pending[i].ID = fmt.Sprintf("tc_%d_%d", iteration, i)
			}
			if err := o.runTool(ctx, pending[i], emit, &current); err != nil {
				_ = emit(Event{Type: EventError, Error: audit.Redact(err.Error())})
				return text.String(), err
			}
		}
	}

	_ = emit(Event{Type: EventDone})
	return text.String(), nil
}

func (o *Orchestrator) runTool(
	ctx context.Context, call ToolCall, emit func(Event) error, current *[]Message,
) error {
	if call.Name == "" {
		return fmt.Errorf("%w: empty tool name", ErrInvalidRequest)
	}
	readOnly := o.registry.IsReadOnly(call.Name)
	decision := o.policy.CanUseAI(call.Name, readOnly)
	if decision == policy.DecisionDeny {
		o.record(call, "denied")
		return ErrDenied
	}
	_ = emit(Event{Type: EventToolCall, Call: &call})
	if decision == policy.DecisionConfirm {
		if o.approval == nil {
			o.record(call, "approval_missing")
			return ErrApprovalRequired
		}
		_ = emit(Event{Type: EventApproval, Call: &call})
		answer, err := o.approval(ctx, call)
		if err != nil {
			return err
		}
		if !answer.Approved {
			o.record(call, "rejected")
			return ErrApprovalRequired
		}
		if answer.Remember {
			if err := o.policy.RememberSessionApproval(call.Name); err != nil {
				return err
			}
		}
	}

	input := SanitizeToolInput(call.Input)
	result, err := o.registry.Call(ctx, agent.CallRequest{
		Tool: call.Name, ClientID: "ai", Input: input, Approved: true,
	})
	if err != nil {
		o.record(call, "error")
		if ctx.Err() != nil {
			return err
		}
		// A failed tool is data the model can react to, not a fatal turn.
		result, _ = json.Marshal(map[string]string{"error": audit.Redact(err.Error())})
	} else {
		o.record(call, "allowed")
	}

	ui := extractToolUI(result)
	result = stripToolUI(result)

	handle := o.toolStore.Put(call.Name, result)
	presentation := SanitizeToolOutput(string(result))
	if len(presentation) > maxToolResultPresentation {
		presentation = headTail(presentation, 2<<10, 6<<10)
	}
	content := fmt.Sprintf("[tool result id=%s]\n%s", handle, presentation)
	*current = append(*current, Message{
		Role:       "tool",
		ToolCallID: call.ID,
		ResultID:   handle,
		Name:       call.Name,
		Content:    content,
	})
	if ui != nil {
		_ = emit(Event{Type: EventToolUI, Call: &call, Data: ui})
	}
	return emit(Event{Type: EventToolResult, Call: &call, Text: content})
}

// extractToolUI pulls the optional "ui" envelope out of a tool result. Tools
// use it to send structured hints to the client without exposing them to the
// model.
func extractToolUI(result json.RawMessage) json.RawMessage {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(result, &envelope); err != nil {
		return nil
	}
	ui, ok := envelope["ui"]
	if !ok || len(ui) == 0 || string(ui) == "null" {
		return nil
	}
	return ui
}

// stripToolUI removes the "ui" envelope so the model only sees the tool data.
func stripToolUI(result json.RawMessage) json.RawMessage {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(result, &envelope); err != nil {
		return result
	}
	if _, ok := envelope["ui"]; !ok {
		return result
	}
	delete(envelope, "ui")
	stripped, err := json.Marshal(envelope)
	if err != nil {
		return result
	}
	return stripped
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
