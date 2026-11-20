package terminal

import (
	"net/url"
	"strings"
	"unicode"
)

// OSCKind classifies a sanitized OSC event.
type OSCKind string

const (
	// OSCKindTitle is OSC 0/2 (window title).
	OSCKindTitle OSCKind = "title"
	// OSCKindDir is OSC 7 (current directory).
	OSCKindDir OSCKind = "dir"
	// OSCKindLink is OSC 8 (hyperlink). An empty Text closes the link.
	OSCKindLink OSCKind = "link"
	// OSCKindClipboard is OSC 52 (clipboard write).
	OSCKindClipboard OSCKind = "clipboard"
)

// OSCEvent is a sanitized terminal escape sequence.
type OSCEvent struct {
	Kind OSCKind `json:"kind"`
	Text string  `json:"text"`
}

// ParserOptions configures an OSC Parser.
type ParserOptions struct {
	// AllowClipboard emits OSC 52 events. Disabled by default because
	// clipboard writes from remote output are a security risk.
	AllowClipboard bool
}

const (
	maxOSCBytes  = 16 << 10
	maxTitleLen  = 256
	maxDirLen    = 4096
	maxLinkLen   = 2048
	maxClipboard = 4096
	maxOSCEvents = 16
)

// Parser extracts and removes OSC sequences from terminal output. Parsing
// state survives chunk boundaries; oversized or malformed sequences are
// dropped instead of buffered without bound.
type Parser struct {
	allowClipboard bool

	buf        []byte
	inOSC      bool
	discarding bool
	escPending bool
	escInOSC   bool
}

// NewParser creates an OSC parser.
func NewParser(opts ParserOptions) *Parser {
	return &Parser{
		allowClipboard: opts.AllowClipboard,
		buf:            make([]byte, 0, 256),
	}
}

// Parse returns data with OSC sequences removed and the sanitized events.
func (p *Parser) Parse(data []byte) ([]byte, []OSCEvent) {
	clean := make([]byte, 0, len(data))
	events := make([]OSCEvent, 0, 2)

	for i := 0; i < len(data); {
		if p.inOSC {
			switch {
			case p.escInOSC:
				p.escInOSC = false
				if data[i] == '\\' {
					p.finish(&events)
					i++
					continue
				}
				p.append(data[i])
				i++
				continue
			case data[i] == 0x07:
				p.finish(&events)
				i++
				continue
			case data[i] == 0x1b:
				if i+1 >= len(data) {
					p.escInOSC = true
					i++
					continue
				}
				if data[i+1] == '\\' { //nolint:gosec // Bounds checked immediately above.
					p.finish(&events)
					i += 2
					continue
				}
				p.append(data[i])
				i++
				continue
			default:
				p.append(data[i])
				i++
				continue
			}
		}

		if p.escPending {
			p.escPending = false
			switch data[i] {
			case '\\':
				i++
				continue
			case ']':
				p.startOSC()
				i++
				continue
			}
			clean = append(clean, 0x1b)
		}

		if data[i] == 0x1b {
			if i+1 >= len(data) {
				p.escPending = true
				i++
				continue
			}
			if data[i+1] == ']' { //nolint:gosec // Bounds checked immediately above.
				p.startOSC()
				i += 2
				continue
			}
			if data[i+1] == '\\' { //nolint:gosec // Bounds checked immediately above.
				i += 2
				continue
			}
			clean = append(clean, 0x1b)
			i++
			continue
		}

		clean = append(clean, data[i])
		i++
	}

	return clean, events
}

// Reset drops any partially parsed sequence.
func (p *Parser) Reset() {
	p.buf = p.buf[:0]
	p.inOSC = false
	p.discarding = false
	p.escPending = false
	p.escInOSC = false
}

func (p *Parser) startOSC() {
	p.buf = p.buf[:0]
	p.discarding = false
	p.inOSC = true
}

func (p *Parser) append(b byte) {
	if p.discarding || len(p.buf) >= maxOSCBytes {
		p.discarding = true
		p.buf = p.buf[:0]
		return
	}
	p.buf = append(p.buf, b)
}

func (p *Parser) finish(events *[]OSCEvent) {
	p.inOSC = false
	p.escInOSC = false
	if p.discarding || len(p.buf) == 0 {
		p.buf = p.buf[:0]
		p.discarding = false
		return
	}

	event, ok := parseOSC(string(p.buf), p.allowClipboard)
	if ok && len(*events) < maxOSCEvents {
		*events = append(*events, event)
	}
	p.buf = p.buf[:0]
	p.discarding = false
}

func parseOSC(raw string, allowClipboard bool) (OSCEvent, bool) {
	code, payload := raw, ""
	if index := strings.IndexByte(raw, ';'); index >= 0 {
		code = raw[:index]
		payload = raw[index+1:]
	}

	switch code {
	case "0", "2":
		return OSCEvent{Kind: OSCKindTitle, Text: sanitizeText(payload, maxTitleLen)}, true

	case "7":
		path, ok := parseDirURI(payload)
		if !ok {
			return OSCEvent{}, false
		}
		return OSCEvent{Kind: OSCKindDir, Text: path}, true

	case "8":
		link := payload
		if parts := strings.SplitN(payload, ";", 3); len(parts) == 3 {
			link = parts[2]
		} else if len(parts) == 2 {
			link = parts[1]
		}
		if link == "" {
			return OSCEvent{Kind: OSCKindLink, Text: ""}, true
		}
		if !safeURL(link) {
			return OSCEvent{}, false
		}
		return OSCEvent{Kind: OSCKindLink, Text: link}, true

	case "52":
		if !allowClipboard {
			return OSCEvent{}, false
		}
		if index := strings.IndexByte(payload, ';'); index >= 0 {
			payload = payload[index+1:]
		}
		return OSCEvent{Kind: OSCKindClipboard, Text: sanitizeText(payload, maxClipboard)}, true

	default:
		return OSCEvent{}, false
	}
}

func parseDirURI(payload string) (string, bool) {
	u, err := url.Parse(payload)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	path, err := url.PathUnescape(u.Path)
	if err != nil || path == "" || strings.ContainsFunc(path, func(r rune) bool {
		return unicode.IsControl(r) || r == '\x00'
	}) {
		return "", false
	}
	if len(path) > maxDirLen {
		return "", false
	}

	return strings.ToValidUTF8(path, ""), true
}

func safeURL(raw string) bool {
	if len(raw) > maxLinkLen || strings.ContainsAny(raw, "\x00\r\n\t") {
		return false
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) }) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}

func sanitizeText(raw string, max int) string {
	value := strings.ToValidUTF8(raw, "")
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	if len(value) <= max {
		return value
	}

	runes := []rune(value)
	limit := max
	if limit > len(runes) {
		limit = len(runes)
	}
	return string(runes[:limit])
}
