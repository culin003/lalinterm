package terminal

import (
	"strings"
	"testing"
)

func TestParser_Title(t *testing.T) {
	t.Parallel()

	parser := NewParser(ParserOptions{})
	clean, events := parser.Parse([]byte("\x1b]0;My Title\x07hello"))
	if string(clean) != "hello" {
		t.Fatalf("clean = %q", clean)
	}
	if len(events) != 1 || events[0].Kind != OSCKindTitle || events[0].Text != "My Title" {
		t.Fatalf("events = %+v", events)
	}

	clean, events = parser.Parse([]byte("\x1b]2;Second\x1b\\end"))
	if string(clean) != "end" || len(events) != 1 || events[0].Text != "Second" {
		t.Fatalf("ST parse: clean=%q events=%+v", clean, events)
	}
}

func TestParser_TitleSanitization(t *testing.T) {
	t.Parallel()

	parser := NewParser(ParserOptions{})
	_, events := parser.Parse([]byte("\x1b]0;a\x00b\x01c\x07"))
	if len(events) != 1 || events[0].Text != "a b c" {
		t.Fatalf("events = %+v", events)
	}

	parser.Reset()
	_, events = parser.Parse([]byte("\x1b]0;" + strings.Repeat("x", 1000) + "\x07"))
	if len(events) != 1 || len(events[0].Text) != maxTitleLen {
		t.Fatalf("long title = %+v", events)
	}
}

func TestParser_Dir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "simple", input: "\x1b]7;file:///srv/app\x07", want: "/srv/app"},
		{name: "escaped", input: "\x1b]7;file:///tmp/%20work\x07", want: "/tmp/ work"},
		{name: "localhost", input: "\x1b]7;file://localhost/home/u\x07", want: "/home/u"},
		{name: "remote host", input: "\x1b]7;file://evil.example.com/x\x07", want: ""},
		{name: "not file", input: "\x1b]7;https://example.com\x07", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			parser := NewParser(ParserOptions{})
			clean, events := parser.Parse([]byte(tt.input))
			if len(clean) != 0 {
				t.Fatalf("clean = %q", clean)
			}
			if tt.want == "" {
				if len(events) != 0 {
					t.Fatalf("events = %+v", events)
				}
				return
			}
			if len(events) != 1 || events[0].Kind != OSCKindDir || events[0].Text != tt.want {
				t.Fatalf("events = %+v, want dir %q", events, tt.want)
			}
		})
	}
}

func TestParser_Links(t *testing.T) {
	t.Parallel()

	parser := NewParser(ParserOptions{})
	clean, events := parser.Parse([]byte("\x1b]8;;https://example.com/a\x07link\x1b]8;;\x07"))
	if string(clean) != "link" {
		t.Fatalf("clean = %q", clean)
	}
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].Kind != OSCKindLink || events[0].Text != "https://example.com/a" {
		t.Fatalf("link event = %+v", events[0])
	}
	if events[1].Kind != OSCKindLink || events[1].Text != "" {
		t.Fatalf("close event = %+v", events[1])
	}

	for _, raw := range []string{
		"\x1b]8;;javascript:alert(1)\x07bad\x1b]8;;\x07",
		"\x1b]8;;file:///etc/passwd\x07bad\x1b]8;;\x07",
		"\x1b]8;;https://\x07bad\x1b]8;;\x07",
	} {
		parser := NewParser(ParserOptions{})
		clean, events := parser.Parse([]byte(raw))
		if string(clean) != "bad" || len(events) != 1 || events[0].Text != "" {
			t.Fatalf("unsafe link: clean=%q events=%+v", clean, events)
		}
	}
}

func TestParser_Clipboard(t *testing.T) {
	t.Parallel()

	raw := []byte("\x1b]52;c;c2VjcmV0\x07")

	parser := NewParser(ParserOptions{})
	clean, events := parser.Parse(raw)
	if len(clean) != 0 || len(events) != 0 {
		t.Fatalf("clipboard should be dropped by default: %q %+v", clean, events)
	}

	parser = NewParser(ParserOptions{AllowClipboard: true})
	_, events = parser.Parse(raw)
	if len(events) != 1 || events[0].Kind != OSCKindClipboard || events[0].Text != "c2VjcmV0" {
		t.Fatalf("events = %+v", events)
	}
}

func TestParser_PartialAndOversized(t *testing.T) {
	t.Parallel()

	parser := NewParser(ParserOptions{})
	clean, events := parser.Parse([]byte("a\x1b]0;Ti"))
	if string(clean) != "a" || len(events) != 0 {
		t.Fatalf("partial: clean=%q events=%+v", clean, events)
	}
	clean, events = parser.Parse([]byte("tle\x07b"))
	if string(clean) != "b" || len(events) != 1 || events[0].Text != "Title" {
		t.Fatalf("finished: clean=%q events=%+v", clean, events)
	}

	parser = NewParser(ParserOptions{})
	clean, events = parser.Parse([]byte("\x1b]0;" + strings.Repeat("a", maxOSCBytes+1) + "\x07tail"))
	if string(clean) != "tail" || len(events) != 0 {
		t.Fatalf("oversized: clean=%q events=%+v", clean, events)
	}

	parser = NewParser(ParserOptions{})
	clean, _ = parser.Parse([]byte{0x1b})
	clean, _ = parser.Parse(append(clean, ']'))
	clean, events = parser.Parse(append(clean, []byte("0;X\x07")...))
	if len(clean) != 0 || len(events) != 1 || events[0].Text != "X" {
		t.Fatalf("split start: clean=%q events=%+v", clean, events)
	}
}

func TestParser_Passthrough(t *testing.T) {
	t.Parallel()

	parser := NewParser(ParserOptions{})
	clean, events := parser.Parse([]byte("\x1b[31mred\x1b\\tail"))
	if string(clean) != "\x1b[31mredtail" || len(events) != 0 {
		t.Fatalf("clean=%q events=%+v", clean, events)
	}

	parser.Reset()
	clean, events = parser.Parse([]byte("\x1b]99;unknown\x07ok"))
	if string(clean) != "ok" || len(events) != 0 {
		t.Fatalf("unknown OSC: clean=%q events=%+v", clean, events)
	}
}

func TestParser_EventLimit(t *testing.T) {
	t.Parallel()

	parser := NewParser(ParserOptions{})
	var input strings.Builder
	for i := 0; i < maxOSCEvents+5; i++ {
		input.WriteString("\x1b]0;title\x07")
	}
	_, events := parser.Parse([]byte(input.String()))
	if len(events) != maxOSCEvents {
		t.Fatalf("events = %d, want %d", len(events), maxOSCEvents)
	}
}
