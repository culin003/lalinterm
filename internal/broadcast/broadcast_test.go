package broadcast

import (
	"errors"
	"strings"
	"testing"

	"github.com/cooper/lalinterm/internal/policy"
)

func TestManager_ArmFiltersProtected(t *testing.T) {
	t.Parallel()

	var events []Event
	manager := NewManager(policy.Default(), func(event Event) { events = append(events, event) })

	ids, err := manager.Arm([]Session{
		{ID: "b", HostID: "h1"},
		{ID: "a", HostID: "h2"},
		{ID: "protected", HostID: "h3", Protected: true},
		{ID: "a", HostID: "h2"},
	})
	if err != nil {
		t.Fatalf("Arm() error = %v", err)
	}
	if strings.Join(ids, ",") != "a,b" {
		t.Fatalf("Arm() = %v", ids)
	}
	if !manager.IsArmed("a") || manager.IsArmed("protected") {
		t.Fatal("armed snapshot is wrong")
	}
	if got := manager.Armed(); strings.Join(got, ",") != "a,b" {
		t.Fatalf("Armed() = %v", got)
	}
	if len(events) != 1 || events[0].Type != "armed" {
		t.Fatalf("events = %+v", events)
	}

	permissive := NewManager(mustPolicy(t, policy.Options{BroadcastProtected: false}), nil)
	ids, err = permissive.Arm([]Session{{ID: "protected", Protected: true}})
	if err != nil || len(ids) != 1 {
		t.Fatalf("Arm(permissive) = %v, %v", ids, err)
	}
}

func mustPolicy(t *testing.T, opts policy.Options) *policy.Set {
	t.Helper()

	set, err := policy.New(opts)
	if err != nil {
		t.Fatalf("policy.New() error = %v", err)
	}
	return set
}

func TestManager_ArmValidation(t *testing.T) {
	t.Parallel()

	manager := NewManager(nil, nil)
	if _, err := manager.Arm([]Session{{ID: " "}}); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("Arm(empty id) error = %v", err)
	}
	targets := make([]Session, maxTargets+1)
	for i := range targets {
		targets[i] = Session{ID: string(rune(i + 1))}
	}
	if _, err := manager.Arm(targets); !errors.Is(err, ErrTooManyTargets) {
		t.Fatalf("Arm(too many) error = %v", err)
	}
}

func TestManager_DisarmAndSelection(t *testing.T) {
	t.Parallel()

	var events []Event
	manager := NewManager(nil, func(event Event) { events = append(events, event) })
	if _, err := manager.Arm([]Session{{ID: "a"}, {ID: "b"}}); err != nil {
		t.Fatalf("Arm() error = %v", err)
	}

	manager.SetSelection([]string{"a", "b"})
	if len(manager.Armed()) != 2 {
		t.Fatal("same selection disarmed the broadcast")
	}
	manager.SetSelection([]string{"a"})
	if len(manager.Armed()) != 0 {
		t.Fatal("changed selection did not disarm")
	}
	if events[len(events)-1].Type != "disarmed" {
		t.Fatalf("events = %+v", events)
	}

	if _, err := manager.Arm([]Session{{ID: "a"}}); err != nil {
		t.Fatalf("Arm() error = %v", err)
	}
	manager.Disarm()
	if len(manager.Armed()) != 0 {
		t.Fatal("Disarm() left targets")
	}
	before := len(events)
	manager.Disarm()
	if len(events) != before {
		t.Fatal("Disarm() published a duplicate event")
	}
}

func TestManager_BroadcastAndPaste(t *testing.T) {
	t.Parallel()

	var events []Event
	manager := NewManager(nil, func(event Event) { events = append(events, event) })

	if err := manager.Broadcast("x", false); !errors.Is(err, ErrNoTargets) {
		t.Fatalf("Broadcast(no targets) error = %v", err)
	}
	if _, err := manager.Arm([]Session{{ID: "a"}, {ID: "b"}}); err != nil {
		t.Fatalf("Arm() error = %v", err)
	}

	before := len(events)
	if err := manager.Broadcast("half", true); err != nil {
		t.Fatalf("Broadcast(composing) error = %v", err)
	}
	if len(events) != before {
		t.Fatal("IME composition was broadcast")
	}
	if err := manager.Broadcast(strings.Repeat("x", maxCommandLen+1), false); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("Broadcast(large) error = %v", err)
	}
	if err := manager.Paste("secret", false); !errors.Is(err, ErrPasteUnconfirmed) {
		t.Fatalf("Paste(unconfirmed) error = %v", err)
	}
	if err := manager.Paste("secret", true); err != nil {
		t.Fatalf("Paste() error = %v", err)
	}

	last := events[len(events)-1]
	if last.Type != "input" || last.Input != "secret" || strings.Join(last.Targets, ",") != "a,b" {
		t.Fatalf("last event = %+v", last)
	}
}
