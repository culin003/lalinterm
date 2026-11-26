package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	// CompactRatio triggers compaction when estimated input tokens exceed
	// this fraction of the usable budget.
	CompactRatio = 0.7
	// DefaultKeepTurns is the number of recent messages kept verbatim.
	DefaultKeepTurns = 4

	maxStateBytes   = 2 << 10
	maxCompactInput = 16 << 10
	maxStateTokens  = 1024
)

// CommandRecord is one command worth preserving across compaction.
type CommandRecord struct {
	Command string `json:"command"`
	Exit    int    `json:"exit"`
	Key     string `json:"key,omitempty"`
}

// SessionState is a structured, bounded summary of older turns. Structured
// fields survive summarization better than free-form prose.
type SessionState struct {
	Goal          string          `json:"goal"`
	Hosts         []string        `json:"hosts,omitempty"`
	Symptoms      []string        `json:"symptoms,omitempty"`
	Evidence      []string        `json:"evidence,omitempty"`
	Commands      []CommandRecord `json:"commands,omitempty"`
	Decisions     []string        `json:"decisions,omitempty"`
	OpenQuestions []string        `json:"open_questions,omitempty"`
	NextSteps     []string        `json:"next_steps,omitempty"`
}

// Validate bounds a session state before it enters the prompt.
func (s SessionState) Validate() error {
	if len(s.Goal) > maxStateBytes/4 {
		return fmt.Errorf("%w: goal too long", ErrLimit)
	}
	fields := [][]string{s.Hosts, s.Symptoms, s.Evidence, s.Decisions, s.OpenQuestions, s.NextSteps}
	for _, field := range fields {
		if len(field) > 32 {
			return fmt.Errorf("%w: too many state entries", ErrLimit)
		}
		for _, value := range field {
			if len(value) > 512 {
				return fmt.Errorf("%w: state entry too long", ErrLimit)
			}
		}
	}
	if len(s.Commands) > 32 {
		return fmt.Errorf("%w: too many commands", ErrLimit)
	}
	for _, command := range s.Commands {
		if len(command.Command) > 512 || len(command.Key) > 512 {
			return fmt.Errorf("%w: command entry too long", ErrLimit)
		}
	}
	return nil
}

// ToMessage renders the state as a system-adjacent message.
func (s SessionState) ToMessage() (Message, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return Message{}, err
	}
	if len(data) > maxStateBytes {
		return Message{}, fmt.Errorf("%w: session state too large", ErrLimit)
	}
	return Message{Role: "system", Content: "[session state] " + string(data)}, nil
}

var (
	commandPattern  = regexp.MustCompile(`(?:^|\$\s)([a-z][a-z0-9_.-]{1,40}(?:\s+[^\n]{0,200})?)`)
	errorPattern    = regexp.MustCompile(`(?i)(error|fail|exception|timeout|refused|panic)`)
	hostPattern     = regexp.MustCompile(`\b(?:[a-z0-9-]+\.)+[a-z]{2,}\b|\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	questionPattern = regexp.MustCompile(`[?？]\s*$`)
)

// FallbackSessionState extracts a deterministic summary without a model call.
func FallbackSessionState(messages []Message) SessionState {
	var state SessionState
	if len(messages) > 0 {
		for _, message := range messages {
			if message.Role == "user" {
				state.Goal = truncateHead(message.Content, 512)
				break
			}
		}
	}
	for _, message := range messages {
		if message.Role == "tool" {
			for _, line := range strings.Split(message.Content, "\n") {
				line = strings.TrimSpace(line)
				if errorPattern.MatchString(line) && len(state.Evidence) < 16 {
					state.Evidence = append(state.Evidence, truncateHead(line, 256))
				}
			}
			continue
		}
		if matches := hostPattern.FindAllString(message.Content, -1); len(matches) > 0 {
			for _, host := range matches {
				if !containsString(state.Hosts, host) && len(state.Hosts) < 16 {
					state.Hosts = append(state.Hosts, host)
				}
			}
		}
		if message.Role == "assistant" {
			for _, line := range strings.Split(message.Content, "\n") {
				line = strings.TrimSpace(line)
				if questionPattern.MatchString(line) && len(state.OpenQuestions) < 8 {
					state.OpenQuestions = append(state.OpenQuestions, truncateHead(line, 256))
					continue
				}
				if match := commandPattern.FindString(line); match != "" && len(state.Commands) < 16 {
					state.Commands = append(state.Commands, CommandRecord{Command: truncateHead(strings.TrimSpace(match), 256)})
				}
			}
		}
	}
	return state
}

// Compactor summarizes older turns using the model, with a deterministic
// fallback when the model output cannot be parsed or validated.
type Compactor struct {
	provider  Provider
	model     string
	maxTokens int
}

// NewCompactor creates a compactor.
func NewCompactor(provider Provider, model string, maxTokens int) (*Compactor, error) {
	if provider == nil {
		return nil, ErrInvalidRequest
	}
	return &Compactor{provider: provider, model: model, maxTokens: maxTokens}, nil
}

// Compact replaces messages before the last keep entries with one structured
// session state message. It never summarizes an existing summary.
func (c *Compactor) Compact(ctx context.Context, messages []Message, keep int) ([]Message, error) {
	if keep < 1 {
		keep = DefaultKeepTurns
	}
	if len(messages) <= keep+1 {
		return append([]Message(nil), messages...), nil
	}
	cut := len(messages) - keep
	older, recent := messages[:cut], messages[cut:]

	state, err := c.summarize(ctx, older)
	if err != nil || state.Validate() != nil {
		state = FallbackSessionState(older)
	}
	stateMessage, err := state.ToMessage()
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(recent)+1)
	out = append(out, stateMessage)
	out = append(out, recent...)
	return out, nil
}

func (c *Compactor) summarize(ctx context.Context, older []Message) (SessionState, error) {
	transcript := joinMessages(older)
	transcript = truncateTail(transcript, maxCompactInput)
	prompt := []Message{
		{Role: "system", Content: "你是会话压缩器。只输出一个 JSON 对象，不要输出解释或 Markdown。"},
		{Role: "user", Content: "把下面的对话压缩为指定 schema。保留主机名、命令、退出码、错误和数字；不要编造；不要包含密码或 token。\n" +
			`schema: {"goal":"","hosts":[],"symptoms":[],"evidence":[],"commands":[{"command":"","exit":0,"key":""}],"decisions":[],"open_questions":[],"next_steps":[]}` + "\n" + transcript},
	}
	var text strings.Builder
	result, err := c.provider.Stream(ctx, Request{
		Model:     c.model,
		Messages:  prompt,
		MaxTokens: maxStateTokens,
	}, func(delta Delta) error {
		if text.Len()+len(delta.Text) > maxStateBytes {
			return fmt.Errorf("%w: compaction output too large", ErrLimit)
		}
		text.WriteString(delta.Text)
		return nil
	})
	if err != nil {
		return SessionState{}, err
	}
	raw := strings.TrimSpace(result.Text)
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return SessionState{}, errors.New("ai: compaction returned no JSON object")
	}
	var state SessionState
	if err := json.Unmarshal([]byte(raw[start:end+1]), &state); err != nil {
		return SessionState{}, err
	}
	return state, nil
}

func joinMessages(messages []Message) string {
	var buf strings.Builder
	for _, message := range messages {
		buf.WriteString(message.Role)
		buf.WriteString(": ")
		buf.WriteString(message.Content)
		buf.WriteString("\n")
	}
	return buf.String()
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
