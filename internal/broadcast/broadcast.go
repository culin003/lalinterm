// Package broadcast coordinates multi-session keyboard broadcast and
// one-shot command execution with bounded output and explicit protection.
package broadcast

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cooper/lalinterm/internal/policy"
)

const (
	defaultConcurrency = 5
	maxConcurrency     = 32
	defaultTimeout     = 30 * time.Second
	defaultMaxOutput   = 64 << 10
	maxCommandLen      = 16 << 10
	maxTargets         = 256
)

var (
	// ErrInvalidTarget means a session descriptor is invalid.
	ErrInvalidTarget = errors.New("broadcast: invalid target")
	// ErrTooManyTargets means the target limit was reached.
	ErrTooManyTargets = errors.New("broadcast: too many targets")
	// ErrPasteUnconfirmed means a paste was not confirmed by the user.
	ErrPasteUnconfirmed = errors.New("broadcast: paste not confirmed")
	// ErrNoTargets means no sessions are armed.
	ErrNoTargets = errors.New("broadcast: no armed sessions")
)

// Session identifies one terminal pane in a broadcast.
type Session struct {
	ID        string `json:"id"`
	HostID    string `json:"host_id"`
	Protected bool   `json:"protected"`
}

// Event is published when broadcast state changes.
type Event struct {
	Type    string   `json:"type"`
	Targets []string `json:"targets,omitempty"`
	Input   string   `json:"-"`
}

// Manager owns the armed selection.
type Manager struct {
	mu        sync.Mutex
	armed     map[string]struct{}
	policy    *policy.Set
	publisher func(Event)
}

// NewManager creates a broadcast manager. A nil policy falls back to the
// safe defaults.
func NewManager(p *policy.Set, publisher func(Event)) *Manager {
	if p == nil {
		p = policy.Default()
	}
	return &Manager{armed: make(map[string]struct{}), policy: p, publisher: publisher}
}

// Arm replaces the armed selection. Protected hosts are excluded by policy.
func (m *Manager) Arm(sessions []Session) ([]string, error) {
	if len(sessions) > maxTargets {
		return nil, ErrTooManyTargets
	}

	ids := make([]string, 0, len(sessions))
	armed := make(map[string]struct{}, len(sessions))
	for _, session := range sessions {
		if strings.TrimSpace(session.ID) == "" {
			return nil, ErrInvalidTarget
		}
		if !m.policy.CanBroadcast(session.Protected) {
			continue
		}
		if _, exists := armed[session.ID]; exists {
			continue
		}
		armed[session.ID] = struct{}{}
		ids = append(ids, session.ID)
	}
	sort.Strings(ids)

	m.mu.Lock()
	m.armed = armed
	m.mu.Unlock()

	m.publish(Event{Type: "armed", Targets: ids})
	return ids, nil
}

// Disarm clears the selection.
func (m *Manager) Disarm() {
	m.mu.Lock()
	if len(m.armed) == 0 {
		m.mu.Unlock()
		return
	}
	m.armed = make(map[string]struct{})
	m.mu.Unlock()
	m.publish(Event{Type: "disarmed"})
}

// SetSelection disarms immediately when the visible selection changes.
func (m *Manager) SetSelection(ids []string) {
	m.mu.Lock()
	changed := len(m.armed) != len(ids)
	if !changed {
		for _, id := range ids {
			if _, ok := m.armed[id]; !ok {
				changed = true
				break
			}
		}
	}
	if changed {
		m.armed = make(map[string]struct{})
	}
	m.mu.Unlock()

	if changed {
		m.publish(Event{Type: "disarmed"})
	}
}

// Armed returns a sorted snapshot of armed IDs.
func (m *Manager) Armed() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	ids := make([]string, 0, len(m.armed))
	for id := range m.armed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// IsArmed reports whether a session is currently armed.
func (m *Manager) IsArmed(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.armed[id]
	return ok
}

// Broadcast sends input to all armed sessions. IME composition input is
// ignored so half-formed characters are never forwarded.
func (m *Manager) Broadcast(input string, composing bool) error {
	if composing {
		return nil
	}
	if len(input) > maxCommandLen {
		return fmt.Errorf("%w: input is too large", ErrInvalidTarget)
	}

	m.mu.Lock()
	targets := make([]string, 0, len(m.armed))
	for id := range m.armed {
		targets = append(targets, id)
	}
	m.mu.Unlock()
	sort.Strings(targets)
	if len(targets) == 0 {
		return ErrNoTargets
	}

	m.publish(Event{Type: "input", Targets: targets, Input: input})
	return nil
}

// Paste broadcasts pasted text only after explicit confirmation.
func (m *Manager) Paste(input string, confirmed bool) error {
	if !confirmed {
		return ErrPasteUnconfirmed
	}
	return m.Broadcast(input, false)
}

func (m *Manager) publish(event Event) {
	if m.publisher != nil {
		m.publisher(event)
	}
}
