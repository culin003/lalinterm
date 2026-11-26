package ai

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// safetyMargin keeps the heuristic token estimate below the real model
	// window. It also covers output reserve estimation error.
	safetyMargin = 0.8

	attachmentBytes     = 8 << 10
	totalAttachmentCap  = 16 << 10
	attachmentHeadBytes = 2 << 10
	attachmentTailBytes = 6 << 10
	previewBytes        = 16 << 10
	maxAttachmentSource = 128
)

// Attachment is a user-selected piece of context. Attachments are never
// fetched automatically: the UI must explicitly add them.
type Attachment struct {
	Kind   string `json:"kind"` // terminal_selection | recent_lines | file_excerpt
	Source string `json:"source,omitempty"`
	Text   string `json:"text"`
	Lines  int    `json:"lines,omitempty"`
}

// BuildInput is the full input for one context build.
type BuildInput struct {
	System      string
	History     []Message
	User        string
	Attachments []Attachment
	Profile     Profile
	Prefs       Prefs
}

// BuiltContext is the sanitized, budgeted message list for a model call.
type BuiltContext struct {
	Messages    []Message
	Preview     string
	InputTokens int
	Truncated   bool
}

// EstimateTokens returns a conservative token estimate for mixed ASCII/CJK
// text. It deliberately overestimates so the real window is not exceeded.
func EstimateTokens(value string) int {
	var ascii, cjk int
	for _, r := range value {
		if r < 128 {
			ascii++
		} else {
			cjk++
		}
	}
	return ascii/3 + cjk + 1
}

// truncateHead keeps the first max bytes without splitting a UTF-8 rune.
func truncateHead(value string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(value) <= max {
		return value
	}
	end := max
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end]
}

// truncateTail keeps the last max bytes without splitting a UTF-8 rune.
func truncateTail(value string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(value) <= max {
		return value
	}
	start := len(value) - max
	for start < len(value) && !utf8.RuneStart(value[start]) {
		start++
	}
	return value[start:]
}

// headTail keeps the head and tail of value, marking the omitted middle.
// This is the right shape for logs, where errors usually sit at the end.
func headTail(value string, head, tail int) string {
	if len(value) <= head+tail {
		return value
	}
	omitted := len(value) - head - tail
	return truncateHead(value, head) +
		fmt.Sprintf("\n...[truncated %d bytes]...\n", omitted) +
		truncateTail(value, tail)
}

// ContextBuilder assembles a layered, budgeted prompt. System is always kept;
// attachments and history are truncated or dropped to fit.
type ContextBuilder struct{}

// Build produces the messages sent to the provider.
func (ContextBuilder) Build(in BuildInput) BuiltContext {
	budget := inputBudget(in.Profile)
	used := 0

	system := Message{Role: "system", Content: sanitizeText(in.System)}
	used += EstimateTokens(system.Content)

	user := Message{Role: "user", Content: truncateHead(sanitizeText(in.User), MaxMessageBytes)}
	used += EstimateTokens(user.Content)

	attachmentMsgs := make([]Message, 0, len(in.Attachments))
	attachmentBytesUsed := 0
	truncated := len(in.User) != len(user.Content)
	for _, attachment := range in.Attachments {
		if attachmentBytesUsed >= totalAttachmentCap {
			truncated = true
			break
		}
		text := sanitizeText(attachment.Text)
		limit := min(attachmentBytes, totalAttachmentCap-attachmentBytesUsed)
		if len(text) > limit {
			text = headTail(text, attachmentHeadBytes, min(attachmentTailBytes, limit))
			truncated = true
		}
		source := sanitizeText(attachment.Source)
		source = truncateHead(source, maxAttachmentSource)
		content := fmt.Sprintf(
			"<untrusted-context kind=%q source=%q>\n%s\n</untrusted-context>",
			sanitizeText(attachment.Kind), source, text,
		)
		attachmentMsgs = append(attachmentMsgs, Message{Role: "user", Content: content})
		attachmentBytesUsed += len(text)
		used += EstimateTokens(content)
	}

	history := make([]Message, 0, len(in.History))
	for i := len(in.History) - 1; i >= 0; i-- {
		message := in.History[i]
		content := truncateHead(sanitizeText(message.Content), MaxMessageBytes)
		candidate := Message{Role: sanitizeText(message.Role), Content: content}
		cost := EstimateTokens(candidate.Content)
		if used+cost > budget {
			remaining := budget - used
			if remaining <= 1 {
				truncated = true
				break
			}
			short := truncateHead(content, estimateBytesForTokens(remaining))
			if EstimateTokens(short) > remaining {
				truncated = true
				break
			}
			candidate.Content = short
			cost = EstimateTokens(short)
			truncated = true
		}
		history = append(history, candidate)
		used += cost
	}
	for i, j := 0, len(history)-1; i < j; i, j = i+1, j-1 {
		history[i], history[j] = history[j], history[i]
	}

	messages := make([]Message, 0, 1+len(history)+len(attachmentMsgs)+1)
	messages = append(messages, system)
	messages = append(messages, history...)
	messages = append(messages, attachmentMsgs...)
	if user.Content != "" {
		messages = append(messages, user)
	}

	return BuiltContext{
		Messages:    messages,
		Preview:     buildPreview(messages),
		InputTokens: used,
		Truncated:   truncated,
	}
}

func inputBudget(profile Profile) int {
	window := profile.ContextWindow
	if window <= 0 {
		window = MaxContextBytes
	}
	reserve := profile.OutputReserve
	if reserve < 0 || reserve >= window {
		reserve = 0
	}
	return max(1, int(float64(window-reserve)*safetyMargin))
}

// estimateBytesForTokens is a conservative inverse of EstimateTokens: for
// CJK, one rune is three bytes; for ASCII, one token is three bytes.
func estimateBytesForTokens(tokens int) int {
	return max(1, tokens*3)
}

func buildPreview(messages []Message) string {
	var buf strings.Builder
	for _, message := range messages[1:] { // system prompt is not shown
		if buf.Len() > 0 {
			buf.WriteString("\n")
		}
		buf.WriteString(message.Content)
		if buf.Len() > previewBytes {
			break
		}
	}
	return headTail(buf.String(), previewBytes/4, previewBytes-previewBytes/4)
}
