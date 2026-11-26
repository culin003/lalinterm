package ai

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"strings"
)

const (
	// MaxProfiles bounds the number of saved provider profiles.
	MaxProfiles = 32

	maxIDBytes        = 128
	maxNameBytes      = 128
	maxURLBytes       = 512
	maxModelBytes     = 128
	maxKeyBytes       = 256
	maxProxyBytes     = 512
	maxRules          = 64
	maxRuleBytes      = 512
	maxHeaders        = 32
	maxHeaderKeyBytes = 128
	maxHeaderValBytes = 1024
	maxTimeoutSec     = 300
	maxMaxTokens      = 2_000_000
	minContextWindow  = 1024
	maxContextWindow  = 2_000_000
)

// ErrInvalidConfig means a profile or preference failed validation.
var ErrInvalidConfig = errors.New("ai: invalid config")

// ProviderKind selects the wire protocol for a profile.
type ProviderKind string

const (
	// ProviderOpenAI covers OpenAI-compatible Chat Completions APIs,
	// including Ollama /v1.
	ProviderOpenAI ProviderKind = "openai_compatible"
	// ProviderOpenAIResponses covers the OpenAI Responses API (/responses).
	ProviderOpenAIResponses ProviderKind = "openai_responses"
	// ProviderAnthropic covers the Anthropic Messages API.
	ProviderAnthropic ProviderKind = "anthropic"
)

// Profile describes one model provider connection. API keys are stored in
// the encrypted vault and never returned to the frontend in plaintext.
type Profile struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Kind          ProviderKind      `json:"kind"`
	BaseURL       string            `json:"base_url"`
	APIKey        string            `json:"api_key,omitempty"`
	Model         string            `json:"model"`
	TimeoutSec    int               `json:"timeout_sec"`
	MaxTokens     int               `json:"max_tokens"`
	ContextWindow int               `json:"context_window"`
	OutputReserve int               `json:"output_reserve"`
	Headers       map[string]string `json:"headers,omitempty"`
	Proxy         string            `json:"proxy,omitempty"`
	// Cloud must be true for any non-loopback endpoint. It is the explicit
	// consent flag that gates sending user-selected context off the machine.
	Cloud bool `json:"cloud"`
}

// Validate checks all user-editable profile fields.
func (p Profile) Validate() error {
	if !validText(p.ID, 1, maxIDBytes) {
		return fmt.Errorf("%w: invalid id", ErrInvalidConfig)
	}
	if !validText(p.Name, 1, maxNameBytes) {
		return fmt.Errorf("%w: invalid name", ErrInvalidConfig)
	}

	switch p.Kind {
	case ProviderOpenAI, ProviderOpenAIResponses, ProviderAnthropic:
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidConfig, p.Kind)
	}

	base, err := url.Parse(p.BaseURL)
	if err != nil || base.Scheme == "" || base.Host == "" || len(p.BaseURL) > maxURLBytes {
		return fmt.Errorf("%w: invalid base url", ErrInvalidConfig)
	}
	if base.User != nil || base.Fragment != "" {
		return fmt.Errorf("%w: base url must not contain userinfo or fragment", ErrInvalidConfig)
	}
	switch base.Scheme {
	case "http", "https":
	default:
		return fmt.Errorf("%w: unsupported scheme %q", ErrInvalidConfig, base.Scheme)
	}
	host := base.Hostname()
	if host == "" {
		return fmt.Errorf("%w: missing host", ErrInvalidConfig)
	}
	local := isLoopbackHost(host)
	if !p.Cloud && !local {
		return fmt.Errorf("%w: remote endpoint requires cloud=true", ErrInvalidConfig)
	}
	if p.Cloud && !local && base.Scheme != "https" {
		return fmt.Errorf("%w: remote cloud endpoint requires https", ErrInvalidConfig)
	}

	if len(p.APIKey) > maxKeyBytes || hasControl(p.APIKey) {
		return fmt.Errorf("%w: invalid api key", ErrInvalidConfig)
	}
	if !validText(p.Model, 1, maxModelBytes) {
		return fmt.Errorf("%w: invalid model", ErrInvalidConfig)
	}
	if p.TimeoutSec < 1 || p.TimeoutSec > maxTimeoutSec {
		return fmt.Errorf("%w: timeout out of range", ErrInvalidConfig)
	}
	if p.MaxTokens < 1 || p.MaxTokens > maxMaxTokens {
		return fmt.Errorf("%w: max tokens out of range", ErrInvalidConfig)
	}
	if p.ContextWindow < minContextWindow || p.ContextWindow > maxContextWindow {
		return fmt.Errorf("%w: context window out of range", ErrInvalidConfig)
	}
	if p.OutputReserve < 0 || p.OutputReserve >= p.ContextWindow {
		return fmt.Errorf("%w: output reserve out of range", ErrInvalidConfig)
	}

	if len(p.Headers) > maxHeaders {
		return fmt.Errorf("%w: too many headers", ErrInvalidConfig)
	}
	for key, value := range p.Headers {
		if key == "" || len(key) > maxHeaderKeyBytes || len(value) > maxHeaderValBytes ||
			hasControl(key) || hasControl(value) {
			return fmt.Errorf("%w: invalid header", ErrInvalidConfig)
		}
		switch strings.ToLower(key) {
		case "host", "content-length", "connection", "authorization":
			return fmt.Errorf("%w: reserved header %q", ErrInvalidConfig, key)
		}
	}

	if p.Proxy != "" {
		if len(p.Proxy) > maxProxyBytes || hasControl(p.Proxy) {
			return fmt.Errorf("%w: invalid proxy", ErrInvalidConfig)
		}
		proxy, err := url.Parse(p.Proxy)
		if err != nil || proxy.Host == "" {
			return fmt.Errorf("%w: invalid proxy url", ErrInvalidConfig)
		}
		switch proxy.Scheme {
		case "http", "https", "socks5":
		default:
			return fmt.Errorf("%w: unsupported proxy scheme", ErrInvalidConfig)
		}
	}
	return nil
}

// Redacted returns a copy safe to show in lists and logs. The API key is
// replaced by a masked form; headers are copied so callers cannot mutate the
// original profile.
func (p Profile) Redacted() Profile {
	out := p
	switch {
	case p.APIKey == "":
		out.APIKey = ""
	case len(p.APIKey) <= 4:
		out.APIKey = "[redacted]"
	default:
		out.APIKey = "****" + p.APIKey[len(p.APIKey)-4:]
	}
	if p.Headers != nil {
		out.Headers = maps.Clone(p.Headers)
	}
	return out
}

// Prefs contains non-secret AI preferences. These live in settings.json;
// secrets and provider definitions live in the vault.
type Prefs struct {
	DefaultProfileID      string   `json:"default_profile_id,omitempty"`
	PreviewBeforeSend     bool     `json:"preview_before_send"`
	RedactionRules        []string `json:"redaction_rules,omitempty"`
	ContextLines          int      `json:"context_lines"`
	ApprovalMode          string   `json:"approval_mode"`
	AllowCommandExecution bool     `json:"allow_command_execution"`
}

// DefaultPrefs returns safe defaults. Command execution is off until M6b.
func DefaultPrefs() Prefs {
	return Prefs{
		PreviewBeforeSend: true,
		ContextLines:      50,
		ApprovalMode:      "once",
	}
}

// Validate checks user-editable preference bounds.
func (p Prefs) Validate() error {
	if len(p.DefaultProfileID) > maxIDBytes || hasControl(p.DefaultProfileID) {
		return fmt.Errorf("%w: invalid default profile id", ErrInvalidConfig)
	}
	if len(p.RedactionRules) > maxRules {
		return fmt.Errorf("%w: too many redaction rules", ErrInvalidConfig)
	}
	for _, rule := range p.RedactionRules {
		if strings.TrimSpace(rule) == "" || len(rule) > maxRuleBytes || hasControl(rule) {
			return fmt.Errorf("%w: invalid redaction rule", ErrInvalidConfig)
		}
	}
	if p.ContextLines < 0 || p.ContextLines > 200 {
		return fmt.Errorf("%w: context lines out of range", ErrInvalidConfig)
	}
	switch p.ApprovalMode {
	case "", "once", "session", "always", "deny", "readonly":
	default:
		return fmt.Errorf("%w: unknown approval mode %q", ErrInvalidConfig, p.ApprovalMode)
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func validText(value string, minLen, maxLen int) bool {
	if len(strings.TrimSpace(value)) < minLen || len(value) > maxLen {
		return false
	}
	return !hasControl(value)
}

func hasControl(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool {
		return r < 0x20 || r == 0x7f
	})
}
