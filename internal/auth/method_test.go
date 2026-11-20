package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func generateSigner(t *testing.T) ssh.Signer {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("NewSignerFromKey() error = %v", err)
	}
	return signer
}

func marshalOpenSSHKey(t *testing.T, passphrase string) ([]byte, ssh.Signer) {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}

	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(priv, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatalf("MarshalPrivateKey() error = %v", err)
	}

	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("NewSignerFromKey() error = %v", err)
	}
	return pem.EncodeToMemory(block), signer
}

func TestMethods_Password(t *testing.T) {
	t.Parallel()

	methods, closer, err := Methods(context.Background(), Credential{
		Type:   CredPassword,
		Secret: []byte("hunter2"),
	}, MethodOptions{})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	if len(methods) != 1 {
		t.Fatalf("Methods() = %d methods, want 1", len(methods))
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	if _, _, err := Methods(context.Background(), Credential{Type: CredPassword}, MethodOptions{}); !errors.Is(err, ErrMissingSecret) {
		t.Fatalf("Methods(empty password) error = %v, want %v", err, ErrMissingSecret)
	}
}

func TestMethods_UnknownType(t *testing.T) {
	t.Parallel()

	if _, _, err := Methods(context.Background(), Credential{Type: "other"}, MethodOptions{}); !errors.Is(err, ErrUnsupportedCredential) {
		t.Fatalf("Methods() error = %v, want %v", err, ErrUnsupportedCredential)
	}
}

func TestMethods_KeyInline(t *testing.T) {
	t.Parallel()

	keyPEM, _ := marshalOpenSSHKey(t, "")
	methods, closer, err := Methods(context.Background(), Credential{Type: CredKey, Secret: keyPEM}, MethodOptions{})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	if len(methods) != 1 {
		t.Fatalf("Methods() = %d methods, want 1", len(methods))
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

func TestMethods_KeyFromFile(t *testing.T) {
	t.Parallel()

	keyPEM, _ := marshalOpenSSHKey(t, "")
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, keyPEM, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	methods, _, err := Methods(context.Background(), Credential{Type: CredKey, KeyPath: path}, MethodOptions{})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	if len(methods) != 1 {
		t.Fatalf("Methods() = %d methods, want 1", len(methods))
	}

	if _, _, err := Methods(context.Background(), Credential{Type: CredKey, KeyPath: filepath.Join(t.TempDir(), "missing")}, MethodOptions{}); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("Methods(missing file) error = %v, want %v", err, ErrInvalidKey)
	}
	if _, _, err := Methods(context.Background(), Credential{Type: CredKey}, MethodOptions{}); !errors.Is(err, ErrMissingSecret) {
		t.Fatalf("Methods(no material) error = %v, want %v", err, ErrMissingSecret)
	}
}

func TestMethods_KeyLimits(t *testing.T) {
	t.Parallel()

	if _, _, err := Methods(context.Background(), Credential{Type: CredKey, Secret: make([]byte, maxKeySize+1)}, MethodOptions{}); !errors.Is(err, ErrKeyTooLarge) {
		t.Fatalf("Methods(oversized inline key) error = %v, want %v", err, ErrKeyTooLarge)
	}

	path := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(path, make([]byte, maxKeySize+1), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, _, err := Methods(context.Background(), Credential{Type: CredKey, KeyPath: path}, MethodOptions{}); !errors.Is(err, ErrKeyTooLarge) {
		t.Fatalf("Methods(oversized file) error = %v, want %v", err, ErrKeyTooLarge)
	}
}

func TestMethods_KeyInvalid(t *testing.T) {
	t.Parallel()

	if _, _, err := Methods(context.Background(), Credential{Type: CredKey, Secret: []byte("not a key")}, MethodOptions{}); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("Methods() error = %v, want %v", err, ErrInvalidKey)
	}
}

func TestMethods_KeyStoredPassphrase(t *testing.T) {
	t.Parallel()

	keyPEM, _ := marshalOpenSSHKey(t, "correct horse")
	if _, _, err := Methods(context.Background(), Credential{
		Type:       CredKey,
		Secret:     keyPEM,
		Passphrase: []byte("correct horse"),
	}, MethodOptions{}); err != nil {
		t.Fatalf("Methods() error = %v", err)
	}

	if _, _, err := Methods(context.Background(), Credential{
		Type:       CredKey,
		Secret:     keyPEM,
		Passphrase: []byte("wrong"),
	}, MethodOptions{}); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("Methods(wrong passphrase) error = %v, want %v", err, ErrInvalidKey)
	}
}

func TestMethods_KeyPassphrasePrompt(t *testing.T) {
	t.Parallel()

	keyPEM, _ := marshalOpenSSHKey(t, "s3cret")
	broker, _ := newTestBroker(t)

	ch := asyncMethods(broker, Credential{Type: CredKey, Secret: keyPEM}, MethodOptions{Host: "example.com:22"})
	req := waitActive(t, broker)
	if req.Kind != KindPassphrase || req.Host != "example.com:22" {
		t.Fatalf("prompt = %+v", req)
	}
	if err := broker.Respond(req.ID, Response{Accepted: true, Answers: []string{"s3cret"}}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}

	res := waitMethods(t, ch)
	if res.err != nil {
		t.Fatalf("Methods() error = %v", res.err)
	}
	if len(res.methods) != 1 {
		t.Fatalf("Methods() = %d methods", len(res.methods))
	}
	_ = res.closer.Close()
}

func TestMethods_KeyPassphrasePromptErrors(t *testing.T) {
	t.Parallel()

	keyPEM, _ := marshalOpenSSHKey(t, "s3cret")

	if _, _, err := Methods(context.Background(), Credential{Type: CredKey, Secret: keyPEM}, MethodOptions{}); !errors.Is(err, ErrPassphraseRequired) {
		t.Fatalf("Methods(no broker) error = %v, want %v", err, ErrPassphraseRequired)
	}

	t.Run("rejected", func(t *testing.T) {
		t.Parallel()

		broker, _ := newTestBroker(t)
		ch := asyncMethods(broker, Credential{Type: CredKey, Secret: keyPEM}, MethodOptions{})
		req := waitActive(t, broker)
		if err := broker.Respond(req.ID, Response{Accepted: false, Answers: []string{""}}); err != nil {
			t.Fatalf("Respond() error = %v", err)
		}
		if res := waitMethods(t, ch); !errors.Is(res.err, ErrPromptCancelled) {
			t.Fatalf("Methods() error = %v, want %v", res.err, ErrPromptCancelled)
		}
	})

	t.Run("wrong answer", func(t *testing.T) {
		t.Parallel()

		broker, _ := newTestBroker(t)
		ch := asyncMethods(broker, Credential{Type: CredKey, Secret: keyPEM}, MethodOptions{})
		req := waitActive(t, broker)
		if err := broker.Respond(req.ID, Response{Accepted: true, Answers: []string{"wrong"}}); err != nil {
			t.Fatalf("Respond() error = %v", err)
		}
		if res := waitMethods(t, ch); !errors.Is(res.err, ErrInvalidKey) {
			t.Fatalf("Methods() error = %v, want %v", res.err, ErrInvalidKey)
		}
	})

	t.Run("broker closed", func(t *testing.T) {
		t.Parallel()

		broker, _ := newTestBroker(t)
		ch := asyncMethods(broker, Credential{Type: CredKey, Secret: keyPEM}, MethodOptions{})
		waitActive(t, broker)
		broker.Close()
		if res := waitMethods(t, ch); !errors.Is(res.err, ErrClosed) {
			t.Fatalf("Methods() error = %v, want %v", res.err, ErrClosed)
		}
	})
}

type methodsResult struct {
	methods []ssh.AuthMethod
	closer  io.Closer
	err     error
}

func asyncMethods(broker *Broker, cred Credential, opts MethodOptions) <-chan methodsResult {
	out := make(chan methodsResult, 1)
	opts.Broker = broker
	go func() {
		methods, closer, err := Methods(context.Background(), cred, opts)
		out <- methodsResult{methods: methods, closer: closer, err: err}
	}()
	return out
}

func waitMethods(t *testing.T, ch <-chan methodsResult) methodsResult {
	t.Helper()

	select {
	case res := <-ch:
		return res
	case <-time.After(3 * time.Second):
		t.Fatal("Methods() did not return")
		return methodsResult{}
	}
}

func waitActive(t *testing.T, broker *Broker) Request {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if req, ok := broker.Active(); ok {
			return req
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no active prompt")
	return Request{}
}

func TestParseSigner_Formats(t *testing.T) {
	t.Parallel()

	// PKCS#8 PEM.
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(edKey)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey() error = %v", err)
	}
	pkcs8PEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	if _, err := parseSigner(pkcs8PEM, nil); err != nil {
		t.Fatalf("parseSigner(PKCS#8) error = %v", err)
	}

	// PKCS#1 RSA PEM.
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("GenerateKey(RSA) error = %v", err)
	}
	rsaPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)})
	if _, err := parseSigner(rsaPEM, nil); err != nil {
		t.Fatalf("parseSigner(PKCS#1) error = %v", err)
	}
}

func TestReadKeyFile_EmptyPath(t *testing.T) {
	t.Parallel()

	if _, err := readKeyFile("   "); !errors.Is(err, ErrMissingSecret) {
		t.Fatalf("readKeyFile() error = %v, want %v", err, ErrMissingSecret)
	}
}

func TestMethods_KeyboardInteractive(t *testing.T) {
	t.Parallel()

	broker, _ := newTestBroker(t)
	if _, _, err := Methods(context.Background(), Credential{Type: CredKeyboardInteractive}, MethodOptions{}); !errors.Is(err, ErrBrokerRequired) {
		t.Fatalf("Methods(no broker) error = %v, want %v", err, ErrBrokerRequired)
	}

	methods, closer, err := Methods(context.Background(), Credential{
		Type:   CredKeyboardInteractive,
		Secret: []byte("token"),
	}, MethodOptions{Broker: broker})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	if len(methods) != 2 {
		t.Fatalf("Methods() = %d, want 2 (token + keyboard-interactive)", len(methods))
	}
	_ = closer.Close()
}

func startSSHServer(t *testing.T, configure func(*ssh.ServerConfig)) string {
	t.Helper()

	signer := generateSigner(t)
	cfg := &ssh.ServerConfig{}
	cfg.AddHostKey(signer)
	if configure != nil {
		configure(cfg)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		sconn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
		if err != nil {
			return
		}
		defer func() { _ = sconn.Close() }()
		go ssh.DiscardRequests(reqs)

		for newChannel := range chans {
			_ = newChannel.Reject(ssh.UnknownChannelType, "no channels")
		}
	}()

	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})

	return ln.Addr().String()
}

func dialSSH(t *testing.T, addr string, methods []ssh.AuthMethod) *ssh.Client {
	t.Helper()

	client, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            "tester",
		Auth:            methods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // Test server uses a generated key.
		Timeout:         3 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh.Dial() error = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestSSHHandshake_Password(t *testing.T) {
	t.Parallel()

	addr := startSSHServer(t, func(cfg *ssh.ServerConfig) {
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if string(password) != "hunter2" {
				return nil, errors.New("denied")
			}
			return &ssh.Permissions{}, nil
		}
	})

	methods, closer, err := Methods(context.Background(), Credential{Type: CredPassword, Secret: []byte("hunter2")}, MethodOptions{})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	defer func() { _ = closer.Close() }()

	client := dialSSH(t, addr, methods)
	if client == nil {
		t.Fatal("dialSSH() returned nil")
	}
}

func TestSSHHandshake_PublicKey(t *testing.T) {
	t.Parallel()

	keyPEM, signer := marshalOpenSSHKey(t, "")
	want := signer.PublicKey().Marshal()

	addr := startSSHServer(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if !bytes.Equal(key.Marshal(), want) {
				return nil, errors.New("denied")
			}
			return &ssh.Permissions{}, nil
		}
	})

	methods, closer, err := Methods(context.Background(), Credential{Type: CredKey, Secret: keyPEM}, MethodOptions{})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	defer func() { _ = closer.Close() }()

	dialSSH(t, addr, methods)
}

func TestSSHHandshake_KeyboardInteractive(t *testing.T) {
	t.Parallel()

	addr := startSSHServer(t, func(cfg *ssh.ServerConfig) {
		cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := challenge("Two-factor", "Enter the code", []string{"OTP"}, []bool{false})
			if err != nil {
				return nil, err
			}
			if len(answers) != 1 || answers[0] != "123456" {
				return nil, errors.New("denied")
			}
			return &ssh.Permissions{}, nil
		}
	})

	broker, _ := newTestBroker(t)
	methods, closer, err := Methods(context.Background(), Credential{Type: CredKeyboardInteractive}, MethodOptions{
		Broker: broker,
		Host:   addr,
	})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	defer func() { _ = closer.Close() }()

	done := make(chan error, 1)
	go func() {
		client, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User:            "tester",
			Auth:            methods,
			HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // Test server uses a generated key.
			Timeout:         3 * time.Second,
		})
		if err == nil {
			_ = client.Close()
		}
		done <- err
	}()

	req := waitActive(t, broker)
	if req.Kind != KindKeyboardInteractive || req.Title != "Two-factor" {
		t.Fatalf("prompt = %+v", req)
	}
	if len(req.Prompts) != 1 || req.Prompts[0].Echo {
		t.Fatalf("prompts = %+v", req.Prompts)
	}
	if err := broker.Respond(req.ID, Response{Accepted: true, Answers: []string{"123456"}}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ssh.Dial() error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handshake did not finish")
	}
}

func TestSSHHandshake_KeyboardInteractiveCancelled(t *testing.T) {
	t.Parallel()

	addr := startSSHServer(t, func(cfg *ssh.ServerConfig) {
		cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			if _, err := challenge("Two-factor", "", []string{"OTP"}, []bool{false}); err != nil {
				return nil, err
			}
			return &ssh.Permissions{}, nil
		}
	})

	broker, _ := newTestBroker(t)
	methods, closer, err := Methods(context.Background(), Credential{Type: CredKeyboardInteractive}, MethodOptions{Broker: broker})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	defer func() { _ = closer.Close() }()

	done := make(chan error, 1)
	go func() {
		_, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User:            "tester",
			Auth:            methods,
			HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // Test server uses a generated key.
			Timeout:         3 * time.Second,
		})
		done <- err
	}()

	req := waitActive(t, broker)
	if err := broker.Respond(req.ID, Response{Accepted: false, Answers: []string{""}}); err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ssh.Dial() succeeded after a rejected prompt")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handshake did not finish")
	}
}

func startAgent(t *testing.T) (string, agent.Agent) {
	t.Helper()

	socket := filepath.Join(t.TempDir(), "agent.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("Listen(unix) error = %v", err)
	}

	keyring := agent.NewKeyring()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	if err := keyring.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatalf("agent.Add() error = %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_ = agent.ServeAgent(keyring, conn)
			}()
		}
	}()

	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})

	return socket, keyring
}

func TestMethods_Agent(t *testing.T) {
	t.Parallel()

	socket, keyring := startAgent(t)
	methods, closer, err := Methods(context.Background(), Credential{Type: CredAgent}, MethodOptions{AgentSocket: socket})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	if len(methods) != 1 {
		t.Fatalf("Methods() = %d methods, want 1", len(methods))
	}

	signers, err := keyring.Signers()
	if err != nil || len(signers) != 1 {
		t.Fatalf("keyring.Signers() = %d, %v", len(signers), err)
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

func TestMethods_AgentErrors(t *testing.T) {
	t.Parallel()

	if _, _, err := Methods(context.Background(), Credential{Type: CredAgent}, MethodOptions{AgentSocket: filepath.Join(t.TempDir(), "missing.sock")}); !errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("Methods(missing socket) error = %v, want %v", err, ErrAgentUnavailable)
	}

	sentinel := errors.New("dial failed")
	if _, _, err := Methods(context.Background(), Credential{Type: CredAgent}, MethodOptions{
		AgentSocket: "/tmp/agent.sock",
		Dial: func(context.Context, string, string) (net.Conn, error) {
			return nil, sentinel
		},
	}); !errors.Is(err, ErrAgentUnavailable) || !errors.Is(err, sentinel) {
		t.Fatalf("Methods(dial failure) error = %v", err)
	}
}

func TestMethods_AgentNoSocket(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")

	if _, _, err := Methods(context.Background(), Credential{Type: CredAgent}, MethodOptions{}); !errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("Methods() error = %v, want %v", err, ErrAgentUnavailable)
	}
}

func TestSSHHandshake_Agent(t *testing.T) {
	t.Parallel()

	socket, keyring := startAgent(t)
	signers, err := keyring.Signers()
	if err != nil || len(signers) != 1 {
		t.Fatalf("keyring.Signers() = %d, %v", len(signers), err)
	}
	want := signers[0].PublicKey().Marshal()

	addr := startSSHServer(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if !bytes.Equal(key.Marshal(), want) {
				return nil, errors.New("denied")
			}
			return &ssh.Permissions{}, nil
		}
	})

	methods, closer, err := Methods(context.Background(), Credential{Type: CredAgent}, MethodOptions{AgentSocket: socket})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	defer func() { _ = closer.Close() }()

	dialSSH(t, addr, methods)
}

func TestKeyboardInteractive_TooManyQuestions(t *testing.T) {
	t.Parallel()

	addr := startSSHServer(t, func(cfg *ssh.ServerConfig) {
		cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			questions := make([]string, maxPromptCount+1)
			echos := make([]bool, len(questions))
			for i := range questions {
				questions[i] = "q"
			}
			_, err := challenge("name", "instruction", questions, echos)
			return nil, err
		}
	})

	broker, _ := newTestBroker(t)
	methods, closer, err := Methods(context.Background(), Credential{Type: CredKeyboardInteractive}, MethodOptions{Broker: broker})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	defer func() { _ = closer.Close() }()

	done := make(chan error, 1)
	go func() {
		_, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User:            "tester",
			Auth:            methods,
			HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // Test server uses a generated key.
			Timeout:         3 * time.Second,
		})
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ssh.Dial() succeeded with too many questions")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handshake did not finish")
	}
}

func TestKeyboardInteractive_NoQuestions(t *testing.T) {
	t.Parallel()

	addr := startSSHServer(t, func(cfg *ssh.ServerConfig) {
		cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			if _, err := challenge("name", "instruction", nil, nil); err != nil {
				return nil, err
			}
			return &ssh.Permissions{}, nil
		}
	})

	broker, _ := newTestBroker(t)
	methods, closer, err := Methods(context.Background(), Credential{Type: CredKeyboardInteractive}, MethodOptions{Broker: broker})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	defer func() { _ = closer.Close() }()

	dialSSH(t, addr, methods)
}

func TestMethods_TrimsStrings(t *testing.T) {
	t.Parallel()

	keyPEM, _ := marshalOpenSSHKey(t, "")
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, keyPEM, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if _, _, err := Methods(context.Background(), Credential{
		Type:    CredKey,
		KeyPath: "  " + path + "  ",
	}, MethodOptions{}); err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
}

func TestMethods_AgentSocketTrimmed(t *testing.T) {
	t.Parallel()

	socket, _ := startAgent(t)
	methods, closer, err := Methods(context.Background(), Credential{Type: CredAgent}, MethodOptions{AgentSocket: "  " + socket + "  "})
	if err != nil {
		t.Fatalf("Methods() error = %v", err)
	}
	if len(methods) != 1 {
		t.Fatalf("Methods() = %d methods", len(methods))
	}
	_ = closer.Close()
}
