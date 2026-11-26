package ai

import (
	"strings"
	"testing"
)

func TestTranscriptAppendKeepsOrder(t *testing.T) {
	t.Parallel()

	var transcript Transcript
	transcript.Append("user", "first")
	transcript.Append("assistant", "second")
	transcript.Append("assistant", "")
	transcript.Append("user", "  \n")

	messages := transcript.Messages()
	if len(messages) != 2 {
		t.Fatalf("len(Messages()) = %d, want 2: %+v", len(messages), messages)
	}
	if messages[0].Role != "user" || messages[0].Content != "first" ||
		messages[1].Role != "assistant" || messages[1].Content != "second" {
		t.Fatalf("unexpected order: %+v", messages)
	}

	messages[0].Content = "mutated"
	if transcript.Messages()[0].Content != "first" {
		t.Fatal("Messages() must return a copy")
	}
}

func TestTranscriptAppendCapsEntries(t *testing.T) {
	t.Parallel()

	var transcript Transcript
	for i := 0; i < MaxTranscriptMessages+5; i++ {
		transcript.Append("user", "message")
	}

	messages := transcript.Messages()
	if len(messages) != MaxTranscriptMessages {
		t.Fatalf("len(Messages()) = %d, want %d", len(messages), MaxTranscriptMessages)
	}
	if messages[0].Content != "message" || transcript.bytes != MaxTranscriptMessages*len("message") {
		t.Fatalf("oldest entries were not dropped: bytes = %d", transcript.bytes)
	}
}

func TestTranscriptAppendCapsBytes(t *testing.T) {
	t.Parallel()

	var transcript Transcript
	for total := 0; total <= maxTranscriptBytes; {
		transcript.Append("assistant", strings.Repeat("a", MaxMessageBytes))
		total += MaxMessageBytes
	}

	if transcript.bytes > maxTranscriptBytes {
		t.Fatalf("bytes = %d, want <= %d", transcript.bytes, maxTranscriptBytes)
	}
	if got := len(transcript.Messages()); got != maxTranscriptBytes/MaxMessageBytes {
		t.Fatalf("len(Messages()) = %d, want %d", got, maxTranscriptBytes/MaxMessageBytes)
	}
}

func TestTranscriptAppendSanitizesContent(t *testing.T) {
	t.Parallel()

	var transcript Transcript
	transcript.Append("user", strings.Repeat("b", MaxMessageBytes+10))
	transcript.Append("assistant", "token=abc123 answer")

	messages := transcript.Messages()
	if len(messages[0].Content) != MaxMessageBytes {
		t.Fatalf("long message kept %d bytes", len(messages[0].Content))
	}
	if strings.Contains(messages[1].Content, "abc123") {
		t.Fatalf("secret was not redacted: %q", messages[1].Content)
	}
}

func TestTranscriptNilIsEmpty(t *testing.T) {
	t.Parallel()

	var transcript *Transcript
	if messages := transcript.Messages(); messages != nil {
		t.Fatalf("nil transcript Messages() = %+v, want nil", messages)
	}
}
