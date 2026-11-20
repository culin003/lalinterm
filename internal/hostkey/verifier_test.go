package hostkey

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/auth"
)

func newTestBroker(t *testing.T) (*auth.Broker, <-chan auth.Event) {
	t.Helper()

	events := make(chan auth.Event, 256)
	broker, err := auth.NewBroker(auth.BrokerOptions{
		Timeout:   2 * time.Second,
		Publisher: func(event auth.Event) { events <- event },
	})
	if err != nil {
		t.Fatalf("auth.NewBroker() error = %v", err)
	}
	t.Cleanup(broker.Close)

	return broker, events
}

func waitPrompt(t *testing.T, events <-chan auth.Event) auth.Event {
	t.Helper()

	deadline := time.After(2 * time.Second)
	for {
		select {
		case event := <-events:
			if event.Type == auth.EventRequest {
				return event
			}
		case <-deadline:
			t.Fatal("timed out waiting for a prompt")
		}
	}
}

func drainRequests(events <-chan auth.Event) int {
	count := 0
	for {
		select {
		case event := <-events:
			if event.Type == auth.EventRequest {
				count++
			}
		default:
			return count
		}
	}
}

func seededVerifier(t *testing.T, policy Policy, broker *auth.Broker) (*Verifier, *Store, ssh.PublicKey) {
	t.Helper()

	store, _ := newTestStore(t)
	key := newKey(t)
	if err := store.Set("example.com:22", key); err != nil {
		t.Fatalf("Set() error = %v", err)
	}

	verifier, err := NewVerifier(VerifierOptions{Store: store, Broker: broker, Policy: policy})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	return verifier, store, key
}

func startCheck(verifier *Verifier, ctx context.Context, key ssh.PublicKey) <-chan error {
	out := make(chan error, 1)
	go func() {
		out <- verifier.Check(ctx, "example.com:22", key)
	}()
	return out
}

func waitCheck(t *testing.T, ch <-chan error) error {
	t.Helper()

	select {
	case err := <-ch:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("Check() did not return")
		return nil
	}
}

func TestNewVerifier_Validation(t *testing.T) {
	t.Parallel()

	if _, err := NewVerifier(VerifierOptions{}); !errors.Is(err, ErrNilStore) {
		t.Fatalf("NewVerifier() error = %v, want %v", err, ErrNilStore)
	}

	store, _ := newTestStore(t)
	if _, err := NewVerifier(VerifierOptions{Store: store, Policy: "other"}); err == nil {
		t.Fatal("NewVerifier(bad policy) error = nil")
	}

	verifier, err := NewVerifier(VerifierOptions{Store: store})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}
	if verifier.policy != PolicyTOFU {
		t.Fatalf("policy = %q, want %q", verifier.policy, PolicyTOFU)
	}
}

func TestVerifier_KnownKey(t *testing.T) {
	t.Parallel()

	verifier, _, key := seededVerifier(t, PolicyStrict, nil)

	if err := verifier.Check(context.Background(), "EXAMPLE.com:22", key); err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	if err := verifier.Callback("example.com:22", nil, key); err != nil {
		t.Fatalf("Callback() error = %v", err)
	}

	other := newKey(t)
	if err := verifier.Check(context.Background(), "example.com:22", other); !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("Check(other key) error = %v, want %v", err, ErrHostKeyChanged)
	}
}

func TestVerifier_Validation(t *testing.T) {
	t.Parallel()

	verifier, _, _ := seededVerifier(t, PolicyTOFU, nil)

	if err := verifier.Check(context.Background(), "example.com:22", nil); !errors.Is(err, ErrUnknownHost) {
		t.Fatalf("Check(nil key) error = %v", err)
	}
	if err := verifier.Check(context.Background(), "", newKey(t)); !errors.Is(err, ErrInvalidHost) {
		t.Fatalf("Check(empty host) error = %v", err)
	}
}

func TestVerifier_StrictUnknownHost(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	broker, events := newTestBroker(t)
	verifier, err := NewVerifier(VerifierOptions{Store: store, Broker: broker, Policy: PolicyStrict})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	if err := verifier.Check(context.Background(), "example.com:22", newKey(t)); !errors.Is(err, ErrUnknownHost) {
		t.Fatalf("Check() error = %v, want %v", err, ErrUnknownHost)
	}
	if count := drainRequests(events); count != 0 {
		t.Fatalf("strict mode published %d prompts", count)
	}
}

func TestVerifier_TOFUAccept(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	broker, events := newTestBroker(t)
	verifier, err := NewVerifier(VerifierOptions{Store: store, Broker: broker})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}
	key := newKey(t)

	done := startCheck(verifier, context.Background(), key)
	event := waitPrompt(t, events)
	if event.Request.Kind != auth.KindHostKey || event.Request.Host != "example.com" {
		t.Fatalf("prompt = %+v", event.Request)
	}
	if !strings.Contains(event.Request.Message, ssh.FingerprintSHA256(key)) ||
		!strings.Contains(event.Request.Message, key.Type()) {
		t.Fatalf("prompt message = %q", event.Request.Message)
	}

	if err := broker.Respond(event.Request.ID, auth.Response{Accepted: true}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	if err := waitCheck(t, done); err != nil {
		t.Fatalf("Check() error = %v", err)
	}

	keys := store.Lookup("example.com:22")
	if len(keys) != 1 || !strings.EqualFold(keys[0].Type(), key.Type()) {
		t.Fatalf("Lookup() = %v", keys)
	}
}

func TestVerifier_TOFUReject(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	broker, events := newTestBroker(t)
	verifier, err := NewVerifier(VerifierOptions{Store: store, Broker: broker})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	done := startCheck(verifier, context.Background(), newKey(t))
	event := waitPrompt(t, events)
	if err := broker.Respond(event.Request.ID, auth.Response{Accepted: false}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	if err := waitCheck(t, done); !errors.Is(err, ErrHostKeyRejected) {
		t.Fatalf("Check() error = %v, want %v", err, ErrHostKeyRejected)
	}
	if len(store.Entries()) != 0 {
		t.Fatal("rejected key was stored")
	}
}

func TestVerifier_NoBroker(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	verifier, err := NewVerifier(VerifierOptions{Store: store})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	if err := verifier.Check(context.Background(), "example.com:22", newKey(t)); !errors.Is(err, ErrNoPromptBroker) {
		t.Fatalf("Check() error = %v, want %v", err, ErrNoPromptBroker)
	}
}

func TestVerifier_ChangedReject(t *testing.T) {
	t.Parallel()

	broker, events := newTestBroker(t)
	verifier, store, oldKey := seededVerifier(t, PolicyTOFU, broker)
	newKey := newKey(t)

	done := startCheck(verifier, context.Background(), newKey)
	event := waitPrompt(t, events)
	if event.Request.Kind != auth.KindHostKeyChanged {
		t.Fatalf("prompt kind = %q", event.Request.Kind)
	}
	message := event.Request.Message
	if !strings.Contains(message, ssh.FingerprintSHA256(oldKey)) ||
		!strings.Contains(message, ssh.FingerprintSHA256(newKey)) {
		t.Fatalf("prompt message = %q", message)
	}

	if err := broker.Respond(event.Request.ID, auth.Response{Accepted: false}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	if err := waitCheck(t, done); !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("Check() error = %v, want %v", err, ErrHostKeyChanged)
	}

	keys := store.Lookup("example.com")
	if len(keys) != 1 || !strings.EqualFold(keys[0].Type(), oldKey.Type()) {
		t.Fatal("rejected key replaced the old key")
	}
}

func TestVerifier_ChangedAccept(t *testing.T) {
	t.Parallel()

	broker, events := newTestBroker(t)
	verifier, store, _ := seededVerifier(t, PolicyTOFU, broker)
	newKey := newKey(t)

	done := startCheck(verifier, context.Background(), newKey)
	event := waitPrompt(t, events)
	if err := broker.Respond(event.Request.ID, auth.Response{Accepted: true}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	if err := waitCheck(t, done); err != nil {
		t.Fatalf("Check() error = %v", err)
	}

	keys := store.Lookup("example.com")
	if len(keys) != 1 || keys[0].Type() != newKey.Type() {
		t.Fatalf("Lookup() = %v", keys)
	}
}

func TestVerifier_ContextCancellation(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	broker, events := newTestBroker(t)
	verifier, err := NewVerifier(VerifierOptions{Store: store, Broker: broker})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := startCheck(verifier, ctx, newKey(t))
	waitPrompt(t, events)

	cancel()
	if err := waitCheck(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Check() error = %v, want context.Canceled", err)
	}
	if len(store.Entries()) != 0 {
		t.Fatal("cancelled check stored a key")
	}
}

func TestVerifier_BrokerClosed(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	broker, _ := newTestBroker(t)
	broker.Close()

	verifier, err := NewVerifier(VerifierOptions{Store: store, Broker: broker})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}
	if err := verifier.Check(context.Background(), "example.com", newKey(t)); !errors.Is(err, auth.ErrClosed) {
		t.Fatalf("Check() error = %v, want %v", err, auth.ErrClosed)
	}
}

func TestVerifier_ConcurrentSameKey(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	broker, events := newTestBroker(t)
	verifier, err := NewVerifier(VerifierOptions{Store: store, Broker: broker})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}
	key := newKey(t)

	const checks = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, checks)
	for i := 0; i < checks; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- verifier.Check(context.Background(), "example.com:22", key)
		}()
	}
	close(start)

	event := waitPrompt(t, events)
	if err := broker.Respond(event.Request.ID, auth.Response{Accepted: true}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("Check() error = %v", err)
		}
	}
	if count := drainRequests(events); count != 0 {
		t.Fatalf("published %d extra prompts", count)
	}
}

func TestVerifier_WaitsForExistingFlight(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	verifier, err := NewVerifier(VerifierOptions{Store: store})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	host, err := NormalizeHostPort("example.com:22")
	if err != nil {
		t.Fatalf("NormalizeHostPort() error = %v", err)
	}
	key := newKey(t)

	done := make(chan struct{})
	close(done)
	sentinel := errors.New("first result")

	verifier.mu.Lock()
	verifier.flights[host] = &flight{fingerprint: fingerprintToken(key), done: done, err: sentinel}
	verifier.mu.Unlock()
	if err := verifier.Check(context.Background(), host, key); !errors.Is(err, sentinel) {
		t.Fatalf("Check() error = %v, want %v", err, sentinel)
	}

	verifier.mu.Lock()
	verifier.flights[host] = &flight{fingerprint: fingerprintToken(newKey(t)), done: done, err: sentinel}
	verifier.mu.Unlock()
	if err := verifier.Check(context.Background(), host, key); !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("Check(different flight) error = %v, want %v", err, ErrHostKeyChanged)
	}
}

func TestVerifier_StoreWriteFailure(t *testing.T) {
	t.Parallel()

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	store := &Store{path: filepath.Join(blocker, "known_hosts"), entries: make(map[string][]ssh.PublicKey)}

	broker, events := newTestBroker(t)
	verifier, err := NewVerifier(VerifierOptions{Store: store, Broker: broker})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	done := startCheck(verifier, context.Background(), newKey(t))
	event := waitPrompt(t, events)
	if err := broker.Respond(event.Request.ID, auth.Response{Accepted: true}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	if err := waitCheck(t, done); err == nil {
		t.Fatal("Check() error = nil when the store cannot persist")
	}
}

func TestVerifier_FlightWaitCancelled(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	verifier, err := NewVerifier(VerifierOptions{Store: store})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	host, err := NormalizeHostPort("example.com:22")
	if err != nil {
		t.Fatalf("NormalizeHostPort() error = %v", err)
	}
	key := newKey(t)

	verifier.mu.Lock()
	verifier.flights[host] = &flight{fingerprint: fingerprintToken(key), done: make(chan struct{})}
	verifier.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := verifier.Check(ctx, host, key); !errors.Is(err, context.Canceled) {
		t.Fatalf("Check() error = %v, want context.Canceled", err)
	}
}

func TestDescribeKeys(t *testing.T) {
	t.Parallel()

	key := newKey(t)
	got := describeKeys([]ssh.PublicKey{key})
	if !strings.Contains(got, key.Type()) || !strings.Contains(got, ssh.FingerprintSHA256(key)) {
		t.Fatalf("describeKeys() = %q", got)
	}
	if describeKeys(nil) != "" {
		t.Fatalf("describeKeys(nil) = %q", describeKeys(nil))
	}
}
