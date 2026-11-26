// Package policy centralizes safety decisions used by broadcast, tunnels,
// remote editing, and AI tool calls.
package policy

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
)

const (
	// MaxRules bounds custom dangerous-command patterns.
	MaxRules      = 256
	maxPatternLen = 512
)

var (
	// ErrInvalidPolicy means a policy value failed validation.
	ErrInvalidPolicy = errors.New("policy: invalid value")
	// ErrTooManyRules means the custom rule limit was reached.
	ErrTooManyRules = errors.New("policy: too many rules")
	// ErrBlocked means the requested action is not allowed.
	ErrBlocked = errors.New("policy: action blocked")
)

// Approval controls how often the user must approve AI tool calls.
type Approval string

const (
	// ApprovalOnce asks once per call.
	ApprovalOnce Approval = "once"
	// ApprovalSession asks once per session.
	ApprovalSession Approval = "session"
	// ApprovalAlways trusts the tool type permanently.
	ApprovalAlways Approval = "always"
	// ApprovalDeny blocks all tool calls.
	ApprovalDeny Approval = "deny"
	// ApprovalReadOnly allows only read-only tools.
	ApprovalReadOnly Approval = "readonly"
)

// Decision reports a policy check result.
type Decision string

const (
	// DecisionAllow permits the action.
	DecisionAllow Decision = "allow"
	// DecisionConfirm requires explicit user confirmation.
	DecisionConfirm Decision = "confirm"
	// DecisionDeny blocks the action.
	DecisionDeny Decision = "deny"
)

// Change is emitted whenever a policy is updated.
type Change struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// ChangeFunc receives policy changes so they can be audited. It must not
// block or mutate the policy synchronously.
type ChangeFunc func(Change)

// Set is a concurrency-safe policy document.
type Set struct {
	mu sync.RWMutex

	broadcastProtected bool
	dangerousRules     []string
	compiled           []*regexp.Regexp
	aiApproval         Approval
	tunnelExposure     bool
	editConflict       string
	onChange           ChangeFunc

	// sessionApprovals remembers per-tool approvals for the current unlock
	// session only. It is cleared when the vault locks.
	sessionApprovals map[string]bool
}

// Options configures a policy Set.
type Options struct {
	BroadcastProtected bool
	DangerousRules     []string
	AIApproval         Approval
	TunnelExposure     bool
	EditConflict       string
	OnChange           ChangeFunc
}

// Default returns the safe defaults: protected hosts excluded from broadcast,
// dangerous commands confirmed, per-call AI approval, no external tunnel
// exposure, and edit conflicts surfaced to the user.
func Default() *Set {
	set := &Set{
		broadcastProtected: true,
		aiApproval:         ApprovalOnce,
		editConflict:       "ask",
		sessionApprovals:   make(map[string]bool),
	}
	for _, pattern := range defaultDangerousRules {
		_ = set.addRuleLocked(pattern)
	}
	return set
}

var defaultDangerousRules = []string{
	`(?i)(^|\s)rm\s+-[a-z]*r[a-z]*f(\s|$)`,
	`(?i)(^|\s)find\s+.+\s+-delete(\s|$)`,
	`(?i)(^|\s)(mv|cp)\s+.*\s+(/|~|\$HOME)\S*(\s|$)`,
	`(?i)(^|\s)dd\s+.*if=/`,
	`(?i)(^|\s)mkfs(\.|\s)`,
	`(?i)(^|\s)(fdisk|parted)(\s|$)`,
	`(?i)(^|\s)(mount|umount)\s+`,
	`(?i)(^|\s)(shutdown|poweroff|halt|reboot)(\s|$)`,
	`(?i)(^|\s)(apt(-get)?|yum|dnf|apk|pacman)\s+(update|upgrade|install|remove|purge|dist-upgrade)(\s|$)`,
	`(?i)(^|\s)(chmod|chown)\s+-[a-z]*R(\s|$)`,
	`(?i)(^|\s)systemctl\s+(stop|disable|mask)\s+`,
	`(?i)(^|\s)(kill\s+-9|pkill|killall)\s+`,
	`(?i)(^|\s)git\s+reset\s+--hard(\s|$)`,
	`(?i)(^|\s)docker\s+(system\s+)?prune(\s|$)`,
	`(?i)(^|\s)iptables\s+-F(\s|$)`,
	`(?i)(^|\s)(userdel|crontab\s+-r)(\s|$)`,
}

// New creates a policy Set from opts.
func New(opts Options) (*Set, error) {
	set := Default()
	if opts.AIApproval != "" {
		set.aiApproval = opts.AIApproval
	}
	if opts.EditConflict != "" {
		set.editConflict = opts.EditConflict
	}
	set.broadcastProtected = opts.BroadcastProtected
	set.tunnelExposure = opts.TunnelExposure
	set.onChange = opts.OnChange

	if err := set.validateApproval(set.aiApproval); err != nil {
		return nil, err
	}
	if err := set.validateConflict(set.editConflict); err != nil {
		return nil, err
	}

	if len(opts.DangerousRules) > MaxRules {
		return nil, ErrTooManyRules
	}
	for _, raw := range opts.DangerousRules {
		if err := set.addRuleLocked(raw); err != nil {
			return nil, err
		}
	}

	return set, nil
}

// CanBroadcast reports whether a host may join a broadcast session.
func (s *Set) CanBroadcast(protected bool) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return !s.broadcastProtected || !protected
}

// SetBroadcastProtected updates the broadcast protection policy.
func (s *Set) SetBroadcastProtected(enabled bool) {
	s.mu.Lock()
	s.broadcastProtected = enabled
	s.mu.Unlock()
	s.notify("broadcast_protected", fmt.Sprint(enabled))
}

// CheckCommand returns the decision for a shell command.
func (s *Set) CheckCommand(command string) Decision {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if strings.TrimSpace(command) == "" {
		return DecisionDeny
	}
	for _, rule := range s.compiled {
		if rule.MatchString(command) {
			return DecisionConfirm
		}
	}
	return DecisionAllow
}

// AddDangerousRule compiles and adds a custom rule.
func (s *Set) AddDangerousRule(pattern string) error {
	s.mu.Lock()
	err := s.addRuleLocked(pattern)
	s.mu.Unlock()
	if err == nil {
		s.notify("dangerous_rule", pattern)
	}
	return err
}

func (s *Set) addRuleLocked(pattern string) error {
	if strings.TrimSpace(pattern) == "" || len(pattern) > maxPatternLen {
		return fmt.Errorf("%w: invalid rule length", ErrInvalidPolicy)
	}
	if len(s.compiled) >= MaxRules {
		return ErrTooManyRules
	}
	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("%w: bad regex: %w", ErrInvalidPolicy, err)
	}
	for _, existing := range s.dangerousRules {
		if existing == pattern {
			return nil
		}
	}
	s.dangerousRules = append(s.dangerousRules, pattern)
	s.compiled = append(s.compiled, compiled)
	return nil
}

// DangerousRules returns a copy of the custom rules.
func (s *Set) DangerousRules() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.dangerousRules...)
}

// AIApproval returns the current AI approval mode.
func (s *Set) AIApproval() Approval {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.aiApproval
}

// SetAIApproval updates the AI approval mode.
func (s *Set) SetAIApproval(mode Approval) error {
	if err := s.validateApproval(mode); err != nil {
		return err
	}
	s.mu.Lock()
	s.aiApproval = mode
	s.mu.Unlock()
	s.notify("ai_approval", string(mode))
	return nil
}

func (s *Set) validateApproval(mode Approval) error {
	switch mode {
	case ApprovalOnce, ApprovalSession, ApprovalAlways, ApprovalDeny, ApprovalReadOnly:
		return nil
	default:
		return fmt.Errorf("%w: unknown approval mode %q", ErrInvalidPolicy, mode)
	}
}

// RememberSessionApproval records that tool was approved for the current
// unlock session. It is scoped by tool type and never persisted.
func (s *Set) RememberSessionApproval(tool string) error {
	if strings.TrimSpace(tool) == "" {
		return fmt.Errorf("%w: tool is required", ErrInvalidPolicy)
	}
	s.mu.Lock()
	if s.sessionApprovals == nil {
		s.sessionApprovals = make(map[string]bool)
	}
	s.sessionApprovals[tool] = true
	s.mu.Unlock()
	s.notify("ai_session_approval", tool)
	return nil
}

// ClearSessionApprovals forgets all session-scoped approvals. Call this when
// the vault locks.
func (s *Set) ClearSessionApprovals() {
	s.mu.Lock()
	s.sessionApprovals = make(map[string]bool)
	s.mu.Unlock()
}

// CanUseAI reports whether an AI tool call is allowed by the approval mode.
func (s *Set) CanUseAI(tool string, readOnly bool) Decision {
	s.mu.RLock()
	defer s.mu.RUnlock()

	switch s.aiApproval {
	case ApprovalDeny:
		return DecisionDeny
	case ApprovalReadOnly:
		if readOnly {
			return DecisionAllow
		}
		return DecisionDeny
	}
	if s.sessionApprovals[tool] {
		return DecisionAllow
	}
	if s.aiApproval == ApprovalAlways {
		return DecisionAllow
	}
	if strings.TrimSpace(tool) == "" {
		return DecisionDeny
	}
	return DecisionConfirm
}

// CheckTunnelExposure reports whether bind is allowed with the user's
// confirmation flag.
func (s *Set) CheckTunnelExposure(bind string, confirmed bool) Decision {
	s.mu.RLock()
	exposureAllowed := s.tunnelExposure
	s.mu.RUnlock()

	host, _, err := net.SplitHostPort(bind)
	if err != nil {
		return DecisionDeny
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		return DecisionAllow
	}
	if strings.EqualFold(host, "localhost") {
		return DecisionAllow
	}
	if !confirmed {
		return DecisionConfirm
	}
	if !exposureAllowed {
		return DecisionDeny
	}
	return DecisionAllow
}

// SetTunnelExposure updates whether external binds may be confirmed.
func (s *Set) SetTunnelExposure(allowed bool) {
	s.mu.Lock()
	s.tunnelExposure = allowed
	s.mu.Unlock()
	s.notify("tunnel_exposure", fmt.Sprint(allowed))
}

// EditConflict returns the configured remote-edit conflict strategy.
func (s *Set) EditConflict() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.editConflict
}

// SetEditConflict updates the remote-edit conflict strategy.
func (s *Set) SetEditConflict(value string) error {
	if err := s.validateConflict(value); err != nil {
		return err
	}
	s.mu.Lock()
	s.editConflict = value
	s.mu.Unlock()
	s.notify("edit_conflict", value)
	return nil
}

func (s *Set) validateConflict(value string) error {
	switch value {
	case "ask", "overwrite", "skip":
		return nil
	default:
		return fmt.Errorf("%w: unknown conflict policy %q", ErrInvalidPolicy, value)
	}
}

func (s *Set) notify(field, value string) {
	s.mu.RLock()
	callback := s.onChange
	s.mu.RUnlock()
	if callback != nil {
		callback(Change{Field: field, Value: value})
	}
}
