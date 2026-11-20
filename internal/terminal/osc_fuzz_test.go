package terminal

import "testing"

// FuzzParserParse checks that OSC parsing never panics and always emits a
// bounded clean buffer.
func FuzzParserParse(f *testing.F) {
	f.Add([]byte("plain text"))
	f.Add([]byte("\x1b]0;title\x07text"))
	f.Add([]byte("\x1b]8;;https://example.com\x07link\x1b]8;;\x07"))
	f.Add([]byte("\x1b]7;file:///tmp\x1b\\"))
	f.Add([]byte("\x1b]52;c;YWJj\x07"))
	f.Add([]byte("\x1b"))
	f.Fuzz(func(t *testing.T, data []byte) {
		parser := NewParser(ParserOptions{AllowClipboard: len(data)%2 == 0})
		clean, events := parser.Parse(data)
		if len(clean) > len(data) {
			t.Fatalf("clean output grew: %d > %d", len(clean), len(data))
		}
		if len(events) > maxOSCEvents {
			t.Fatalf("too many events: %d", len(events))
		}
		for _, event := range events {
			if len(event.Text) > maxTitleLen+maxDirLen+maxLinkLen+maxClipboard {
				t.Fatalf("event text is unbounded: %d", len(event.Text))
			}
		}
	})
}
