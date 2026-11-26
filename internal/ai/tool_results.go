package ai

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// MaxToolResults bounds the number of retained tool outputs.
	MaxToolResults = 256
	// MaxToolResultBytes bounds one retained output.
	MaxToolResultBytes = 1 << 20
	// maxToolStoreBytes bounds the whole store.
	maxToolStoreBytes = 16 << 20
)

var (
	// ErrToolResultNotFound means the requested handle is unknown.
	ErrToolResultNotFound = errors.New("ai: tool result not found")
	// ErrInvalidRange means offset/limit are out of bounds.
	ErrInvalidRange = errors.New("ai: invalid tool result range")
)

// ToolResult is one sanitized tool output kept outside the prompt.
type ToolResult struct {
	ID      string    `json:"id"`
	Tool    string    `json:"tool"`
	Data    []byte    `json:"data"`
	Created time.Time `json:"created"`
}

// ToolResultInfo is a handle listed for the model.
type ToolResultInfo struct {
	ID   string `json:"id"`
	Tool string `json:"tool"`
	Size int    `json:"size"`
}

// ToolResultStore keeps bounded tool outputs available for just-in-time
// retrieval. Contents are sanitized when stored and again when read.
type ToolResultStore struct {
	mu      sync.Mutex
	entries map[string]*ToolResult
	order   []string
	bytes   int64
}

// NewToolResultStore creates an empty store.
func NewToolResultStore() *ToolResultStore {
	return &ToolResultStore{entries: make(map[string]*ToolResult)}
}

// Put stores data and returns a handle. Oversized data is truncated; the
// oldest entries are evicted when limits are reached.
func (s *ToolResultStore) Put(tool string, data []byte) string {
	sanitized := []byte(sanitizeText(string(data)))
	if len(sanitized) > MaxToolResultBytes {
		sanitized = sanitized[:MaxToolResultBytes]
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	id := newToolResultIDLocked()
	s.entries[id] = &ToolResult{
		ID:      id,
		Tool:    tool,
		Data:    sanitized,
		Created: time.Now(),
	}
	s.order = append(s.order, id)
	s.bytes += int64(len(sanitized))
	for len(s.order) > MaxToolResults || s.bytes > maxToolStoreBytes {
		oldest := s.order[0]
		s.order = s.order[1:]
		s.bytes -= int64(len(s.entries[oldest].Data))
		delete(s.entries, oldest)
	}
	return id
}

// Get returns a bounded slice of one result.
func (s *ToolResultStore) Get(id string, offset, limit int) ([]byte, error) {
	if offset < 0 || limit <= 0 {
		return nil, ErrInvalidRange
	}
	s.mu.Lock()
	entry, ok := s.entries[id]
	var data []byte
	if ok {
		end := len(entry.Data)
		if offset < end {
			end = min(end, offset+limit)
			data = append([]byte(nil), entry.Data[offset:end]...)
		}
	}
	s.mu.Unlock()
	if !ok {
		return nil, ErrToolResultNotFound
	}
	return []byte(SanitizeToolOutput(string(data))), nil
}

// Search returns matching lines from one result. The pattern is a substring,
// case-insensitive.
func (s *ToolResultStore) Search(id, pattern string) ([]byte, error) {
	if strings.TrimSpace(pattern) == "" {
		return nil, ErrInvalidRange
	}
	s.mu.Lock()
	entry, ok := s.entries[id]
	var lines []string
	if ok {
		needle := strings.ToLower(pattern)
		for _, line := range strings.Split(string(entry.Data), "\n") {
			if strings.Contains(strings.ToLower(line), needle) {
				lines = append(lines, line)
			}
		}
	}
	s.mu.Unlock()
	if !ok {
		return nil, ErrToolResultNotFound
	}
	result := strings.Join(lines, "\n")
	if len(result) > MaxToolResultBytes {
		result = result[:MaxToolResultBytes]
	}
	return []byte(SanitizeToolOutput(result)), nil
}

// List returns handles for all retained results, oldest first.
func (s *ToolResultStore) List() []ToolResultInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ToolResultInfo, 0, len(s.order))
	for _, id := range s.order {
		entry, ok := s.entries[id]
		if !ok {
			continue
		}
		out = append(out, ToolResultInfo{ID: id, Tool: entry.Tool, Size: len(entry.Data)})
	}
	return out
}

// Len returns the number of retained results.
func (s *ToolResultStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// Clear forgets every retained result. Call this when the vault locks.
func (s *ToolResultStore) Clear() {
	s.mu.Lock()
	s.entries = make(map[string]*ToolResult)
	s.order = nil
	s.bytes = 0
	s.mu.Unlock()
}

// MaskObservation replaces older tool results with one-line placeholders.
// The keep newest results remain verbatim.
func MaskObservation(messages []Message, keep int) []Message {
	out := append([]Message(nil), messages...)
	seen := 0
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Role != "tool" {
			continue
		}
		seen++
		if seen <= keep {
			continue
		}
		handle := out[i].ResultID
		if handle == "" {
			handle = out[i].ToolCallID
		}
		out[i].Content = fmt.Sprintf(
			"[tool result elided: tool=%s size=%d id=%s; call list_tool_results or read_tool_result to view]",
			out[i].Name, len(out[i].Content), handle,
		)
	}
	return out
}

// ExtractToolResultID parses an elided placeholder back into its handle.
func ExtractToolResultID(content string) string {
	matches := elidedPattern.FindStringSubmatch(content)
	if len(matches) == 2 {
		return matches[1]
	}
	return ""
}

var elidedPattern = regexp.MustCompile(`id=([A-Za-z0-9_-]+)`)

func newToolResultIDLocked() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		// Fallback is unique within a process because the store is locked and
		// the counter advances with each insertion.
		return fmt.Sprintf("%024x", time.Now().UnixNano())
	}
	return hex.EncodeToString(raw[:])
}
