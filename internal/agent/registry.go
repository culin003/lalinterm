// Package agent implements the local MCP tool registry and server.
// Tools never receive raw credentials and every call is policy-checked and
// rate-limited.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/cooper/lalinterm/internal/audit"
	"github.com/cooper/lalinterm/internal/policy"
)

const (
	// MaxTools bounds the registry size.
	MaxTools = 256
	// MaxRequestBytes bounds a single tool call payload.
	MaxRequestBytes = 1 << 20
	// MaxTokenBytes bounds the MCP token file read.
	MaxTokenBytes = 4096
	// DefaultRate is the refill rate of the per-client token bucket.
	DefaultRate = 2.0
	// DefaultBurst is the per-client token bucket capacity.
	DefaultBurst = 10
	maxClients   = 1024
)

var (
	// ErrInvalidTool means a tool definition failed validation.
	ErrInvalidTool = errors.New("agent: invalid tool")
	// ErrToolNotFound means the tool is not registered.
	ErrToolNotFound = errors.New("agent: tool not found")
	// ErrDenied means policy blocked the call.
	ErrDenied = errors.New("agent: call denied by policy")
	// ErrApprovalRequired means the caller must ask the user for approval.
	ErrApprovalRequired = errors.New("agent: approval required")
	// ErrRateLimited means the client exceeded its request budget.
	ErrRateLimited = errors.New("agent: rate limited")
	// ErrNilRegistry means no tool registry was provided.
	ErrNilRegistry = errors.New("agent: nil registry")
	// ErrInvalidToken means the MCP token file is missing or unsafe.
	ErrInvalidToken = errors.New("agent: invalid token")
	// ErrInvalidSocket means the MCP socket permissions are unsafe.
	ErrInvalidSocket = errors.New("agent: unsafe socket permissions")
)

var toolNamePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,63}$`)

// Tool is one MCP-exposed operation.
type Tool struct {
	Name        string                                                                    `json:"name"`
	Description string                                                                    `json:"description,omitempty"`
	InputSchema json.RawMessage                                                           `json:"input_schema"`
	ReadOnly    bool                                                                      `json:"read_only"`
	Handler     func(ctx context.Context, input json.RawMessage) (json.RawMessage, error) `json:"-"`
}

// CallRequest describes one tool invocation.
type CallRequest struct {
	Tool     string
	ClientID string
	Input    json.RawMessage
	Approved bool
}

// Registry validates, stores, and invokes tools.
type Registry struct {
	mu      sync.Mutex
	tools   map[string]Tool
	policy  *policy.Set
	rate    float64
	burst   int
	buckets map[string]*bucket
	clients []string
	onCall  func(tool string, decision string)
}

type bucket struct {
	tokens float64
	last   time.Time
}

// RegistryOptions configures a Registry.
type RegistryOptions struct {
	Policy *policy.Set
	Rate   float64
	Burst  int
	OnCall func(tool string, decision string)
}

// NewRegistry creates a tool registry.
func NewRegistry(opts RegistryOptions) *Registry {
	if opts.Policy == nil {
		opts.Policy = policy.Default()
	}
	if opts.Rate <= 0 {
		opts.Rate = DefaultRate
	}
	if opts.Burst <= 0 {
		opts.Burst = DefaultBurst
	}
	return &Registry{
		tools:   make(map[string]Tool),
		policy:  opts.Policy,
		rate:    opts.Rate,
		burst:   opts.Burst,
		buckets: make(map[string]*bucket),
		onCall:  opts.OnCall,
	}
}

// Register validates and adds a tool.
func (r *Registry) Register(tool Tool) error {
	if !toolNamePattern.MatchString(tool.Name) {
		return fmt.Errorf("%w: invalid name %q", ErrInvalidTool, tool.Name)
	}
	if len(tool.Description) > 4096 || tool.Handler == nil {
		return fmt.Errorf("%w: description too long or missing handler", ErrInvalidTool)
	}
	if len(tool.InputSchema) == 0 || len(tool.InputSchema) > MaxRequestBytes {
		return fmt.Errorf("%w: invalid schema size", ErrInvalidTool)
	}
	var schema map[string]any
	if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
		return fmt.Errorf("%w: schema is not an object: %w", ErrInvalidTool, err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.tools) >= MaxTools {
		return fmt.Errorf("%w: registry is full", ErrInvalidTool)
	}
	if _, exists := r.tools[tool.Name]; exists {
		return fmt.Errorf("%w: duplicate %q", ErrInvalidTool, tool.Name)
	}
	r.tools[tool.Name] = tool
	return nil
}

// IsReadOnly reports whether tool is marked read-only. Unknown tools are
// treated as write operations so they never bypass approval.
func (r *Registry) IsReadOnly(tool string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.tools[tool]
	return ok && entry.ReadOnly
}

// List returns public tool definitions.
func (r *Registry) List() []Tool {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]Tool, 0, len(r.tools))
	for _, tool := range r.tools {
		out = append(out, Tool{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: append(json.RawMessage(nil), tool.InputSchema...),
			ReadOnly:    tool.ReadOnly,
		})
	}
	return out
}

// Call checks policy and rate limits before invoking a tool handler.
func (r *Registry) Call(ctx context.Context, request CallRequest) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	request.Input = stripSecretFields(request.Input)

	r.mu.Lock()
	tool, ok := r.tools[request.Tool]
	if !ok {
		r.mu.Unlock()
		return nil, fmt.Errorf("%w: %s", ErrToolNotFound, request.Tool)
	}
	if len(request.Input) > MaxRequestBytes {
		r.mu.Unlock()
		return nil, fmt.Errorf("%w: input too large", ErrInvalidTool)
	}
	decision := r.policy.CanUseAI(tool.Name, tool.ReadOnly)
	if decision == policy.DecisionDeny {
		r.mu.Unlock()
		r.notify(tool.Name, string(decision))
		return nil, ErrDenied
	}
	if decision == policy.DecisionConfirm && !request.Approved {
		r.mu.Unlock()
		r.notify(tool.Name, string(decision))
		return nil, ErrApprovalRequired
	}

	client := request.ClientID
	if client == "" {
		client = "default"
	}
	if err := r.takeLocked(client); err != nil {
		r.mu.Unlock()
		return nil, err
	}
	handler := tool.Handler
	r.mu.Unlock()

	r.notify(tool.Name, string(decision))
	result, err := handler(ctx, request.Input)
	if err != nil {
		return nil, errors.New(audit.Redact(err.Error()))
	}
	if len(result) > MaxRequestBytes {
		return nil, fmt.Errorf("%w: output too large", ErrInvalidTool)
	}
	return result, nil
}

func (r *Registry) takeLocked(client string) error {
	now := time.Now()
	entry, exists := r.buckets[client]
	if !exists {
		if len(r.buckets) >= maxClients {
			oldest := r.clients[0]
			delete(r.buckets, oldest)
			r.clients = r.clients[1:]
		}
		entry = &bucket{tokens: float64(r.burst), last: now}
		r.buckets[client] = entry
		r.clients = append(r.clients, client)
	}

	elapsed := now.Sub(entry.last).Seconds()
	entry.tokens = min(float64(r.burst), entry.tokens+elapsed*r.rate)
	entry.last = now
	if entry.tokens < 1 {
		return ErrRateLimited
	}
	entry.tokens--
	return nil
}

func (r *Registry) notify(tool, decision string) {
	if r.onCall != nil {
		r.onCall(tool, decision)
	}
}

// LoadToken reads a token file that must be owned by the user and mode 0600.
func LoadToken(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%w: token path is a directory", ErrInvalidToken)
	}
	// Windows has no POSIX permission bits: Go reports regular files as 0666
	// there, so enforcing 0600 would reject every valid token file.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%w: token file must be 0600", ErrInvalidToken)
	}
	if info.Size() > MaxTokenBytes {
		return "", fmt.Errorf("%w: token file too large", ErrInvalidToken)
	}

	data, err := os.ReadFile(path) //nolint:gosec // Path is provided by the app configuration.
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	token := strings.TrimSpace(string(data))
	if len(token) < 16 || len(token) > 256 {
		return "", fmt.Errorf("%w: invalid token length", ErrInvalidToken)
	}
	return token, nil
}

// CheckSocket verifies that a unix socket is not world/group accessible.
func CheckSocket(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSocket, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: not a socket", ErrInvalidSocket)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: socket is accessible by others", ErrInvalidSocket)
	}
	return nil
}

func stripSecretFields(input json.RawMessage) json.RawMessage {
	if len(input) == 0 {
		return input
	}
	var value map[string]any
	if err := json.Unmarshal(input, &value); err != nil {
		return input
	}
	changed := false
	for key := range value {
		if isSecretKey(key) {
			value[key] = "[redacted]"
			changed = true
		}
	}
	if !changed {
		return input
	}
	cleaned, err := json.Marshal(value)
	if err != nil {
		return input
	}
	return cleaned
}

func isSecretKey(key string) bool {
	lower := strings.ToLower(key)
	for _, candidate := range []string{"password", "secret", "token", "api_key", "apikey", "private_key", "passphrase", "otp"} {
		if strings.Contains(lower, candidate) {
			return true
		}
	}
	return false
}
