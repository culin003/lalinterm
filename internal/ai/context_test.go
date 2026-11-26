package ai

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateUTF8(t *testing.T) {
	t.Parallel()

	value := "你好世界"
	if got := truncateHead(value, 4); got != "你" {
		t.Fatalf("truncateHead = %q", got)
	}
	if got := truncateTail(value, 4); got != "界" {
		t.Fatalf("truncateTail = %q", got)
	}
	for _, got := range []string{truncateHead(value, 1), truncateTail(value, 2)} {
		if !utf8.ValidString(got) {
			t.Fatalf("invalid UTF-8: %q", got)
		}
	}

	long := strings.Repeat("a", 100)
	if got := truncateHead(long, 100); got != long {
		t.Fatal("truncateHead changed exact-fit value")
	}
	if got := truncateTail(long, 100); got != long {
		t.Fatal("truncateTail changed exact-fit value")
	}
}

func TestHeadTail(t *testing.T) {
	t.Parallel()

	short := headTail("short", 2, 3)
	if short != "short" {
		t.Fatalf("headTail(short) = %q", short)
	}
	long := headTail(strings.Repeat("a", 50)+"ERROR", 4, 8)
	if !strings.Contains(long, "[truncated") || !strings.HasSuffix(long, "ERROR") ||
		!strings.HasPrefix(long, "aaaa") {
		t.Fatalf("headTail = %q", long)
	}
}

func TestEstimateTokensAndBudget(t *testing.T) {
	t.Parallel()

	if got := EstimateTokens(strings.Repeat("a", 30)); got <= 0 {
		t.Fatalf("ASCII estimate = %d", got)
	}
	if got := EstimateTokens("你好世界"); got < 4 {
		t.Fatalf("CJK estimate = %d", got)
	}

	profile := validProfile()
	profile.ContextWindow = 1000
	profile.OutputReserve = 200
	if got := inputBudget(profile); got != 640 {
		t.Fatalf("inputBudget = %d, want 640", got)
	}
	profile.OutputReserve = profile.ContextWindow
	if got := inputBudget(profile); got <= 0 {
		t.Fatalf("inputBudget with full reserve = %d", got)
	}
}

func TestBuildContextSystemAlwaysKept(t *testing.T) {
	t.Parallel()

	profile := validProfile()
	profile.ContextWindow = 1024
	profile.OutputReserve = 0
	prefs := DefaultPrefs()

	built := (ContextBuilder{}).Build(BuildInput{
		System:  "SYSTEM RULES",
		User:    "hello",
		History: []Message{{Role: "user", Content: strings.Repeat("x", 8000)}},
		Profile: profile,
		Prefs:   prefs,
	})

	if len(built.Messages) == 0 || built.Messages[0].Role != "system" ||
		built.Messages[0].Content != "SYSTEM RULES" {
		t.Fatalf("system message lost: %+v", built.Messages)
	}
	if !built.Truncated {
		t.Fatal("oversized history should set Truncated")
	}
	if strings.Contains(built.Preview, "SYSTEM RULES") {
		t.Fatal("preview must not contain system prompt")
	}
}

func TestBuildContextAttachmentsAndOrder(t *testing.T) {
	t.Parallel()

	profile := validProfile()
	built := (ContextBuilder{}).Build(BuildInput{
		System: "SYS",
		History: []Message{
			{Role: "user", Content: "old question"},
			{Role: "assistant", Content: "old answer"},
		},
		User: "current question",
		Attachments: []Attachment{
			{Kind: "recent_lines", Source: "pane-1", Text: "line1\nERROR: last line", Lines: 2},
		},
		Profile: profile,
		Prefs:   DefaultPrefs(),
	})

	messages := built.Messages
	if len(messages) != 5 {
		t.Fatalf("len(messages) = %d, want 5: %+v", len(messages), messages)
	}
	if messages[0].Role != "system" || messages[1].Content != "old question" ||
		messages[2].Content != "old answer" {
		t.Fatalf("unexpected order: %+v", messages)
	}
	if !strings.Contains(messages[3].Content, "<untrusted-context") ||
		!strings.Contains(messages[3].Content, "ERROR: last line") ||
		!strings.Contains(messages[3].Content, "pane-1") {
		t.Fatalf("attachment not wrapped: %+v", messages[3])
	}
	if messages[4].Content != "current question" {
		t.Fatalf("user must be last: %+v", messages[4])
	}
}

func TestBuildContextAttachmentCaps(t *testing.T) {
	t.Parallel()

	built := (ContextBuilder{}).Build(BuildInput{
		System: "SYS",
		User:   "q",
		Attachments: []Attachment{
			{Kind: "file_excerpt", Text: strings.Repeat("x", 100000)},
			{Kind: "terminal_selection", Text: "extra"},
		},
		Profile: validProfile(),
		Prefs:   DefaultPrefs(),
	})
	if !built.Truncated {
		t.Fatal("oversized attachment should set Truncated")
	}
	joined := ""
	for _, message := range built.Messages {
		joined += message.Content
	}
	if !strings.Contains(joined, "[truncated") || strings.Contains(joined, strings.Repeat("x", 100000)) {
		t.Fatal("attachment was not capped")
	}
}
