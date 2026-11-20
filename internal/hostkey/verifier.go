package hostkey

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/auth"
)

// Policy selects how unknown or changed host keys are handled.
type Policy string

const (
	// PolicyTOFU asks the user to confirm an unknown key, then records it.
	PolicyTOFU Policy = "tofu"
	// PolicyStrict requires every key to be present in known_hosts.
	PolicyStrict Policy = "strict"
)

var (
	// ErrUnknownHost means the host has no known key and confirmation is not
	// possible.
	ErrUnknownHost = errors.New("hostkey: unknown host key")
	// ErrHostKeyChanged means the presented key differs from every known key.
	ErrHostKeyChanged = errors.New("hostkey: host key changed")
	// ErrHostKeyRejected means the user rejected a new key.
	ErrHostKeyRejected = errors.New("hostkey: host key rejected")
	// ErrNoPromptBroker means TOFU needed a prompt but no broker was set.
	ErrNoPromptBroker = errors.New("hostkey: prompt broker required")
	// ErrNilStore means the verifier was created without a store.
	ErrNilStore = errors.New("hostkey: nil store")
)

// VerifierOptions configures a Verifier.
type VerifierOptions struct {
	// Store is the known_hosts store. Required.
	Store *Store
	// Broker asks the user to confirm unknown or changed keys.
	Broker *auth.Broker
	// Policy defaults to PolicyTOFU.
	Policy Policy
}

// Verifier checks host keys and deduplicates concurrent checks per host.
type Verifier struct {
	store  *Store
	broker *auth.Broker
	policy Policy

	mu      sync.Mutex
	flights map[string]*flight
}

type flight struct {
	fingerprint string
	done        chan struct{}
	err         error
}

// NewVerifier creates a host key verifier.
func NewVerifier(opts VerifierOptions) (*Verifier, error) {
	if opts.Store == nil {
		return nil, ErrNilStore
	}
	if opts.Policy == "" {
		opts.Policy = PolicyTOFU
	}
	if opts.Policy != PolicyTOFU && opts.Policy != PolicyStrict {
		return nil, fmt.Errorf("hostkey: unknown policy %q", opts.Policy)
	}

	return &Verifier{
		store:   opts.Store,
		broker:  opts.Broker,
		policy:  opts.Policy,
		flights: make(map[string]*flight),
	}, nil
}

// Callback adapts Check to ssh.ClientConfig.HostKeyCallback. It has no
// context; callers that need cancellation should use Check directly.
func (v *Verifier) Callback(hostname string, _ net.Addr, key ssh.PublicKey) error {
	return v.Check(context.Background(), hostname, key)
}

// Check verifies key for host:port.
//
// Concurrent checks for the same host share a single prompt. If two
// simultaneous checks present different keys, only the first key can be
// accepted; the other fails with ErrHostKeyChanged.
func (v *Verifier) Check(ctx context.Context, hostport string, key ssh.PublicKey) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if key == nil {
		return fmt.Errorf("%w: nil key", ErrUnknownHost)
	}

	host, err := NormalizeHostPort(hostport)
	if err != nil {
		return err
	}
	fingerprint := fingerprintToken(key)

	// Fast path: already trusted, no prompt and no flight bookkeeping.
	if containsKey(v.store.Lookup(host), key) {
		return nil
	}

	v.mu.Lock()
	f, active := v.flights[host]
	if !active {
		f = &flight{fingerprint: fingerprint, done: make(chan struct{})}
		v.flights[host] = f
	}
	v.mu.Unlock()

	if active {
		select {
		case <-f.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if f.fingerprint != fingerprint {
			return fmt.Errorf("%w: %s", ErrHostKeyChanged, host)
		}
		return f.err
	}

	err = v.verify(ctx, host, key)

	v.mu.Lock()
	f.err = err
	delete(v.flights, host)
	close(f.done)
	v.mu.Unlock()

	return err
}

func (v *Verifier) verify(ctx context.Context, host string, key ssh.PublicKey) error {
	keys := v.store.Lookup(host)
	if containsKey(keys, key) {
		return nil
	}

	strict := v.policy == PolicyStrict
	known := len(keys) > 0
	if strict {
		if !known {
			return fmt.Errorf("%w: %s", ErrUnknownHost, host)
		}
		return fmt.Errorf("%w: %s", ErrHostKeyChanged, host)
	}
	if v.broker == nil {
		return fmt.Errorf("%w: %s", ErrNoPromptBroker, host)
	}

	request := auth.Request{
		Kind:  auth.KindHostKey,
		Host:  host,
		Title: "Unknown host key",
		Message: fmt.Sprintf(
			"The authenticity of %s can't be established.\n%s key fingerprint is %s.",
			host, key.Type(), ssh.FingerprintSHA256(key),
		),
	}
	if known {
		request.Kind = auth.KindHostKeyChanged
		request.Title = "Host key changed"
		request.Message = fmt.Sprintf(
			"WARNING: the host key for %s has changed.\nOld: %s\nNew: %s %s",
			host, describeKeys(keys), key.Type(), ssh.FingerprintSHA256(key),
		)
	}

	resp, err := v.broker.Ask(ctx, request)
	if err != nil {
		return err
	}
	if !resp.Accepted {
		if known {
			return fmt.Errorf("%w: user rejected the new key for %s", ErrHostKeyChanged, host)
		}
		return fmt.Errorf("%w: %s", ErrHostKeyRejected, host)
	}

	if err := v.store.Set(host, key); err != nil {
		return err
	}

	return nil
}

func describeKeys(keys []ssh.PublicKey) string {
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key.Type()+" "+ssh.FingerprintSHA256(key))
	}
	return strings.Join(parts, ", ")
}
