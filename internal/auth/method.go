package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const (
	// maxKeySize bounds private key files and inlined key material.
	maxKeySize = 64 << 10
	// maxAgentSigners bounds how many agent keys are exposed to the handshake.
	maxAgentSigners = 64
)

var (
	// ErrMissingSecret means the credential lacks required key material.
	ErrMissingSecret = errors.New("auth: credential is missing secret material")
	// ErrInvalidKey means the private key could not be parsed.
	ErrInvalidKey = errors.New("auth: invalid private key")
	// ErrKeyTooLarge means key material exceeds maxKeySize.
	ErrKeyTooLarge = errors.New("auth: private key too large")
	// ErrPassphraseRequired means a key needs a passphrase and no broker is
	// available to ask for one.
	ErrPassphraseRequired = errors.New("auth: private key passphrase required")
	// ErrPromptCancelled means the user dismissed a prompt.
	ErrPromptCancelled = errors.New("auth: prompt cancelled")
	// ErrBrokerRequired means an interactive method was used without a broker.
	ErrBrokerRequired = errors.New("auth: prompt broker required")
	// ErrAgentUnavailable means the SSH agent socket is missing or unusable.
	ErrAgentUnavailable = errors.New("auth: ssh agent unavailable")
)

// MethodOptions configures Methods.
type MethodOptions struct {
	// Broker handles interactive prompts. Required for keyboard-interactive
	// and encrypted keys without a stored passphrase.
	Broker *Broker
	// Host labels prompts, normally "host:port".
	Host string
	// AgentSocket overrides SSH_AUTH_SOCK. Mainly used by tests.
	AgentSocket string
	// Dial overrides agent dialing. Mainly used by tests.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// Methods converts a credential into SSH client auth methods.
//
// The returned closer owns any resources acquired for the method (currently
// the SSH agent connection) and must be closed after the handshake.
func Methods(ctx context.Context, cred Credential, opts MethodOptions) ([]ssh.AuthMethod, io.Closer, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cred = cloneCredential(cred)
	defer zeroCredential(&cred)

	switch cred.Type {
	case CredPassword:
		if len(cred.Secret) == 0 {
			return nil, nil, ErrMissingSecret
		}
		return []ssh.AuthMethod{ssh.Password(string(cred.Secret))}, nopCloser{}, nil

	case CredKey:
		return keyMethods(ctx, cred, opts)

	case CredAgent:
		return agentMethods(ctx, opts)

	case CredKeyboardInteractive:
		return keyboardInteractiveMethods(ctx, cred, opts)

	default:
		return nil, nil, fmt.Errorf("%w: %q", ErrUnsupportedCredential, cred.Type)
	}
}

func keyMethods(ctx context.Context, cred Credential, opts MethodOptions) ([]ssh.AuthMethod, io.Closer, error) {
	keyBytes := cred.Secret
	if len(keyBytes) == 0 {
		loaded, err := readKeyFile(cred.KeyPath)
		if err != nil {
			return nil, nil, err
		}
		keyBytes = loaded
	}
	if len(keyBytes) > maxKeySize {
		return nil, nil, ErrKeyTooLarge
	}
	defer zeroBytes(keyBytes)

	signer, err := parseSigner(keyBytes, cred.Passphrase)
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if !errors.As(err, &missing) {
			return nil, nil, fmt.Errorf("%w: %w", ErrInvalidKey, err)
		}

		passphrase, askErr := askPassphrase(ctx, opts)
		if askErr != nil {
			return nil, nil, askErr
		}
		signer, err = parseSigner(keyBytes, passphrase)
		zeroBytes(passphrase)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %w", ErrInvalidKey, err)
		}
	}

	return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nopCloser{}, nil
}

func parseSigner(keyBytes, passphrase []byte) (ssh.Signer, error) {
	if len(passphrase) > 0 {
		return ssh.ParsePrivateKeyWithPassphrase(keyBytes, passphrase)
	}
	return ssh.ParsePrivateKey(keyBytes)
}

func askPassphrase(ctx context.Context, opts MethodOptions) ([]byte, error) {
	if opts.Broker == nil {
		return nil, ErrPassphraseRequired
	}

	resp, err := opts.Broker.Ask(ctx, Request{
		Kind:    KindPassphrase,
		Host:    opts.Host,
		Title:   "Private key passphrase",
		Prompts: []Prompt{{Text: "Passphrase", Echo: false}},
	})
	if err != nil {
		return nil, err
	}
	if !resp.Accepted || len(resp.Answers) != 1 || resp.Answers[0] == "" {
		return nil, ErrPromptCancelled
	}
	return []byte(resp.Answers[0]), nil
}

func readKeyFile(path string) ([]byte, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, ErrMissingSecret
	}

	f, err := os.Open(path) //nolint:gosec // The key path is chosen by the user in settings.
	if err != nil {
		return nil, fmt.Errorf("%w: open key file: %w", ErrInvalidKey, err)
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxKeySize+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read key file: %w", ErrInvalidKey, err)
	}
	if len(data) > maxKeySize {
		zeroBytes(data)
		return nil, ErrKeyTooLarge
	}
	return data, nil
}

func agentMethods(ctx context.Context, opts MethodOptions) ([]ssh.AuthMethod, io.Closer, error) {
	socket := strings.TrimSpace(opts.AgentSocket)
	if socket == "" {
		socket = strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK"))
	}
	if socket == "" {
		return nil, nil, fmt.Errorf("%w: SSH_AUTH_SOCK is not set", ErrAgentUnavailable)
	}

	dial := opts.Dial
	if dial == nil {
		var dialer net.Dialer
		dial = dialer.DialContext
	}

	conn, err := dial(ctx, "unix", socket)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: dial agent: %w", ErrAgentUnavailable, err)
	}

	client := agent.NewClient(conn)
	return []ssh.AuthMethod{
		ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			signers, err := client.Signers()
			if err != nil {
				return nil, fmt.Errorf("%w: list agent keys: %w", ErrAgentUnavailable, err)
			}
			if len(signers) > maxAgentSigners {
				signers = signers[:maxAgentSigners]
			}
			return signers, nil
		}),
	}, conn, nil
}

func keyboardInteractiveMethods(ctx context.Context, cred Credential, opts MethodOptions) ([]ssh.AuthMethod, io.Closer, error) {
	if opts.Broker == nil {
		return nil, nil, ErrBrokerRequired
	}

	callback := func(name, instruction string, questions []string, echos []bool) ([]string, error) {
		if len(questions) == 0 {
			return nil, nil
		}
		if len(questions) > maxPromptCount {
			return nil, fmt.Errorf("%w: too many questions: %d", ErrInvalidRequest, len(questions))
		}

		prompts := make([]Prompt, len(questions))
		for i, question := range questions {
			echo := false
			if i < len(echos) {
				echo = echos[i]
			}
			prompts[i] = Prompt{Text: question, Echo: echo}
		}

		message := instruction
		if message == "" {
			message = name
		}
		resp, err := opts.Broker.Ask(ctx, Request{
			Kind:    KindKeyboardInteractive,
			Host:    opts.Host,
			Title:   name,
			Message: message,
			Prompts: prompts,
		})
		if err != nil {
			return nil, err
		}
		if !resp.Accepted {
			return nil, ErrPromptCancelled
		}
		return append([]string(nil), resp.Answers...), nil
	}

	// An optional pre-shared secret is still offered first so servers that
	// accept both password and keyboard-interactive keep working.
	methods := make([]ssh.AuthMethod, 0, 2)
	if len(cred.Secret) > 0 {
		methods = append(methods, ssh.Password(string(cred.Secret)))
	}
	methods = append(methods, ssh.KeyboardInteractive(callback))

	return methods, nopCloser{}, nil
}

type nopCloser struct{}

func (nopCloser) Close() error { return nil }
