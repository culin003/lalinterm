// Package audit records redacted operation summaries. It never stores
// passwords, OTPs, private keys, API keys, or terminal content.
package audit

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// MaxEventBytes bounds one serialized event.
	MaxEventBytes = 64 << 10
	// MaxFieldBytes bounds a single text field.
	MaxFieldBytes = 4 << 10
	// DefaultMaxFileBytes is the rotation threshold.
	DefaultMaxFileBytes = 4 << 20
	// DefaultMaxFiles bounds retained rotations.
	DefaultMaxFiles = 5
)

var (
	// ErrInvalidEvent means an event failed validation.
	ErrInvalidEvent = errors.New("audit: invalid event")
	// ErrInvalidOptions means store options were invalid.
	ErrInvalidOptions = errors.New("audit: invalid options")
)

// Actor identifies who triggered an event.
type Actor string

const (
	// ActorUser is a local user action.
	ActorUser Actor = "user"
	// ActorAI is an AI-initiated action.
	ActorAI Actor = "ai"
	// ActorMCP is a tool/MCP initiated action.
	ActorMCP Actor = "mcp"
)

// Event is one audit record. Params are hashed, never stored verbatim.
type Event struct {
	Time      time.Time `json:"time"`
	Actor     Actor     `json:"actor"`
	Action    string    `json:"action"`
	Host      string    `json:"host,omitempty"`
	Session   string    `json:"session,omitempty"`
	ParamsSHA string    `json:"params_sha256,omitempty"`
	Result    string    `json:"result,omitempty"`
	Approval  string    `json:"approval,omitempty"`
}

// Query filters events.
type Query struct {
	From   time.Time
	To     time.Time
	Host   string
	Action string
	Limit  int
}

// Store appends events to a bounded, rotating JSON-lines file.
type Store struct {
	path     string
	maxBytes int64
	maxFiles int
	now      func() time.Time
	mu       sync.Mutex
}

// Options configures a Store.
type Options struct {
	Path     string
	MaxBytes int64
	MaxFiles int
	Now      func() time.Time
}

// NewStore creates an audit store.
func NewStore(opts Options) (*Store, error) {
	if strings.TrimSpace(opts.Path) == "" {
		return nil, fmt.Errorf("%w: path is required", ErrInvalidOptions)
	}
	if opts.MaxBytes == 0 {
		opts.MaxBytes = DefaultMaxFileBytes
	}
	if opts.MaxFiles == 0 {
		opts.MaxFiles = DefaultMaxFiles
	}
	if opts.MaxBytes < 1024 || opts.MaxFiles < 1 || opts.MaxFiles > 64 {
		return nil, fmt.Errorf("%w: invalid limits", ErrInvalidOptions)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Store{
		path:     opts.Path,
		maxBytes: opts.MaxBytes,
		maxFiles: opts.MaxFiles,
		now:      opts.Now,
	}, nil
}

// Path returns the active log path.
func (s *Store) Path() string {
	return s.path
}

// Append validates, timestamps, and writes one event.
func (s *Store) Append(event Event) error {
	if err := validate(event); err != nil {
		return err
	}
	if event.Time.IsZero() {
		event.Time = s.now().UTC()
	}

	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > MaxEventBytes {
		return fmt.Errorf("%w: event too large", ErrInvalidEvent)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("audit: mkdir: %w", err)
	}
	if info, err := os.Stat(s.path); err == nil && info.Size()+int64(len(data)) > s.maxBytes {
		if err := s.rotateLocked(); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	file, err := os.OpenFile(s.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) //nolint:gosec // Audit log is private.
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	if _, err := file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}

func validate(event Event) error {
	switch event.Actor {
	case ActorUser, ActorAI, ActorMCP:
	default:
		return fmt.Errorf("%w: unknown actor %q", ErrInvalidEvent, event.Actor)
	}
	for field, value := range map[string]string{
		"action":   event.Action,
		"host":     event.Host,
		"session":  event.Session,
		"result":   event.Result,
		"approval": event.Approval,
	} {
		if len(value) > MaxFieldBytes {
			return fmt.Errorf("%w: %s too long", ErrInvalidEvent, field)
		}
		if strings.ContainsFunc(value, func(r rune) bool { return r == '\n' || r == '\r' }) {
			return fmt.Errorf("%w: %s contains a newline", ErrInvalidEvent, field)
		}
	}
	if strings.TrimSpace(event.Action) == "" {
		return fmt.Errorf("%w: action is required", ErrInvalidEvent)
	}
	return nil
}

func (s *Store) rotateLocked() error {
	// Drop the oldest rotation before shifting the rest.
	oldest := s.path + "." + fmt.Sprint(s.maxFiles)
	if err := os.Remove(oldest); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for i := s.maxFiles - 1; i >= 1; i-- {
		src := s.path + "." + fmt.Sprint(i)
		dst := s.path + "." + fmt.Sprint(i+1)
		if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	return os.Rename(s.path, s.path+".1")
}

// Query returns matching events, newest first.
func (s *Store) Query(query Query) ([]Event, error) {
	if query.Limit == 0 {
		query.Limit = 1000
	}
	if query.Limit < 0 || query.Limit > 100_000 {
		return nil, fmt.Errorf("%w: invalid limit", ErrInvalidOptions)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	files := []string{s.path}
	for i := 1; i <= s.maxFiles; i++ {
		name := s.path + "." + fmt.Sprint(i)
		if _, err := os.Stat(name); err == nil {
			files = append(files, name)
		}
	}

	var events []Event
	for _, name := range files {
		file, err := os.Open(name) //nolint:gosec // Store-controlled path.
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}

		decoder := json.NewDecoder(io.LimitReader(file, s.maxBytes))
		for decoder.More() {
			var event Event
			if err := decoder.Decode(&event); err != nil {
				// A single truncated or corrupt record (for example after a
				// crash mid-write) must not hide every other event: stop
				// reading this file and keep what has already been collected.
				break
			}
			if !matches(event, query) {
				continue
			}
			events = append(events, event)
			if len(events) >= query.Limit {
				_ = file.Close()
				return sortEvents(events), nil
			}
		}
		_ = file.Close()
	}

	return sortEvents(events), nil
}

func matches(event Event, query Query) bool {
	if !query.From.IsZero() && event.Time.Before(query.From) {
		return false
	}
	if !query.To.IsZero() && event.Time.After(query.To) {
		return false
	}
	if query.Host != "" && !strings.EqualFold(event.Host, query.Host) {
		return false
	}
	if query.Action != "" && event.Action != query.Action {
		return false
	}
	return true
}

func sortEvents(events []Event) []Event {
	sort.Slice(events, func(i, j int) bool {
		return events[i].Time.After(events[j].Time)
	})
	return events
}

// Export renders events as JSON or CSV with free-form fields redacted.
func Export(events []Event, format string) ([]byte, error) {
	redacted := make([]Event, len(events))
	for i, event := range events {
		redacted[i] = event
		redacted[i].Result = Redact(event.Result)
		redacted[i].Host = Redact(event.Host)
		redacted[i].Session = Redact(event.Session)
	}

	switch strings.ToLower(format) {
	case "json":
		return json.MarshalIndent(redacted, "", "  ")
	case "csv":
		var buf strings.Builder
		writer := csv.NewWriter(&buf)
		header := []string{"time", "actor", "action", "host", "session", "params_sha256", "result", "approval"}
		if err := writer.Write(header); err != nil {
			return nil, err
		}
		for _, event := range redacted {
			row := []string{
				event.Time.UTC().Format(time.RFC3339Nano),
				string(event.Actor), event.Action, event.Host, event.Session,
				event.ParamsSHA, event.Result, event.Approval,
			}
			if err := writer.Write(row); err != nil {
				return nil, err
			}
		}
		writer.Flush()
		if err := writer.Error(); err != nil {
			return nil, err
		}
		return []byte(buf.String()), nil
	default:
		return nil, fmt.Errorf("audit: unknown export format %q", format)
	}
}

// secretRules are applied in order. Each rule knows how to replace one of
// its matches: key=value rules keep their prefix so exports stay readable,
// while block rules (PEM private keys) must be replaced wholesale because
// they have no separator to preserve — a PEM body contains no ":" at all and
// only an "=" base64 padding character near the very end, so trimming at the
// first separator would leave almost the entire key in place.
type secretRule struct {
	pattern *regexp.Regexp
	redact  func(match string) string
}

var secretRules = []secretRule{
	{
		pattern: regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key|private[_-]?key|otp)\s*[:=]\s*\S+`),
		redact: func(match string) string {
			index := strings.IndexAny(match, ":=")
			if index < 0 {
				return "[redacted]"
			}
			return match[:index+1] + " [redacted]"
		},
	},
	{
		pattern: regexp.MustCompile(`(?i)-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
		redact:  func(string) string { return "[redacted]" },
	},
}

// Redact removes common secret shapes from free-form text before it is
// included in an export or a user-visible summary.
func Redact(text string) string {
	value := text
	for _, rule := range secretRules {
		value = rule.pattern.ReplaceAllStringFunc(value, rule.redact)
	}
	return value
}

// HashParams returns a stable SHA-256 identifier for unstructured parameters.
func HashParams(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
