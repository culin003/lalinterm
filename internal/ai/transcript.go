package ai

import (
	"strings"
)

// Transcript is the in-memory conversation of one pane. It only ever holds
// user questions and model answers, so it stays as ephemeral as attachments:
// it is never persisted and is dropped when the vault locks. Access must be
// serialized by the caller.
type Transcript struct {
	messages []Message
	bytes    int
}

const (
	// MaxTranscriptMessages bounds the remembered messages of one pane.
	MaxTranscriptMessages = 60
	// maxTranscriptBytes bounds the remembered bytes of one pane.
	maxTranscriptBytes = 128 << 10
)

// Append remembers one message. Blank content is skipped because a provider
// rejects empty messages. The oldest entries are dropped once either limit is
// exceeded.
func (t *Transcript) Append(role, content string) {
	content = truncateHead(sanitizeText(content), MaxMessageBytes)
	if strings.TrimSpace(content) == "" {
		return
	}
	t.messages = append(t.messages, Message{Role: role, Content: content})
	t.bytes += len(content)
	for len(t.messages) > MaxTranscriptMessages || t.bytes > maxTranscriptBytes {
		t.bytes -= len(t.messages[0].Content)
		copy(t.messages, t.messages[1:])
		t.messages = t.messages[:len(t.messages)-1]
	}
}

// Messages returns the remembered messages in chronological order.
func (t *Transcript) Messages() []Message {
	if t == nil {
		return nil
	}
	return append([]Message(nil), t.messages...)
}
