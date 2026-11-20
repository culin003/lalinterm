package connection

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type directTCPIPPayload struct {
	Host       string
	Port       uint32
	OriginHost string
	OriginPort uint32
}

func startJumpSSHServer(t *testing.T) string {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("NewSignerFromKey() error = %v", err)
	}

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if string(password) != "pw" {
				return nil, ssh.ErrNoAuth
			}
			return &ssh.Permissions{}, nil
		},
	}
	cfg.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}

	var wg sync.WaitGroup
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				serveJumpConn(conn, cfg)
			}()
		}
	}()

	t.Cleanup(func() {
		_ = listener.Close()
		<-acceptDone
		wg.Wait()
	})

	return listener.Addr().String()
}

func serveJumpConn(conn net.Conn, cfg *ssh.ServerConfig) {
	defer func() { _ = conn.Close() }()

	serverConn, channels, requests, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	defer func() { _ = serverConn.Close() }()
	go ssh.DiscardRequests(requests)

	var forwardWG sync.WaitGroup
	for incoming := range channels {
		if incoming.ChannelType() != "direct-tcpip" {
			_ = incoming.Reject(ssh.UnknownChannelType, "only direct-tcpip")
			continue
		}

		var payload directTCPIPPayload
		if err := ssh.Unmarshal(incoming.ExtraData(), &payload); err != nil {
			_ = incoming.Reject(ssh.ConnectionFailed, "bad payload")
			continue
		}
		channel, channelRequests, err := incoming.Accept()
		if err != nil {
			continue
		}
		go ssh.DiscardRequests(channelRequests)

		upstream, err := net.Dial("tcp", net.JoinHostPort(payload.Host, strconv.Itoa(int(payload.Port))))
		if err != nil {
			_ = channel.Close()
			continue
		}

		// Do not block the accept loop on either copy direction. Closing both
		// ends when the first direction finishes releases the other.
		done := make(chan struct{})
		closeBoth := sync.OnceFunc(func() {
			_ = channel.Close()
			_ = upstream.Close()
			close(done)
		})
		forwardWG.Add(2)
		go func() {
			defer forwardWG.Done()
			_, _ = io.Copy(channel, upstream)
			closeBoth()
		}()
		go func() {
			defer forwardWG.Done()
			_, _ = io.Copy(upstream, channel)
			closeBoth()
		}()
	}
	forwardWG.Wait()
}

func startJumpEchoServer(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return listener.Addr().String()
}

func jumpClientConfig() *ssh.ClientConfig {
	return &ssh.ClientConfig{
		User:            "tester",
		Auth:            []ssh.AuthMethod{ssh.Password("pw")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // Local test servers.
		Timeout:         3 * time.Second,
	}
}

func TestDialChain_ThroughTwoServers(t *testing.T) {
	t.Parallel()

	jump := startJumpSSHServer(t)
	target := startJumpSSHServer(t)
	echo := startJumpEchoServer(t)

	hops := []Hop{{Addr: jump, User: "tester", Config: jumpClientConfig()}}
	result, err := DialChain(context.Background(), hops, target, jumpClientConfig(), nil)
	if err != nil {
		t.Fatalf("DialChain() error = %v", err)
	}
	t.Cleanup(func() { _ = result.Close() })

	conn, err := result.Target.Dial("tcp", echo)
	if err != nil {
		t.Fatalf("Target.Dial() error = %v", err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = conn.Write([]byte("through-jump"))
	buf := make([]byte, len("through-jump"))
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("ReadFull() error = %v", err)
	}
	if string(buf) != "through-jump" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestDialChain_DirectAndValidation(t *testing.T) {
	t.Parallel()

	target := startJumpSSHServer(t)
	echo := startJumpEchoServer(t)

	result, err := DialChain(context.Background(), nil, target, jumpClientConfig(), nil)
	if err != nil {
		t.Fatalf("DialChain(direct) error = %v", err)
	}
	conn, err := result.Target.Dial("tcp", echo)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	_ = conn.Close()
	_ = result.Close()

	tooMany := make([]Hop, maxJumps+1)
	for i := range tooMany {
		tooMany[i] = Hop{Addr: "127.0.0.1:22", Config: jumpClientConfig()}
	}
	if _, err := DialChain(context.Background(), tooMany, target, jumpClientConfig(), nil); !errors.Is(err, ErrTooManyJumps) {
		t.Fatalf("DialChain(too many) error = %v, want %v", err, ErrTooManyJumps)
	}
	if _, err := DialChain(context.Background(), []Hop{{}}, target, jumpClientConfig(), nil); !errors.Is(err, ErrInvalidJump) {
		t.Fatalf("DialChain(invalid hop) error = %v", err)
	}
	if _, err := DialChain(context.Background(), nil, "", jumpClientConfig(), nil); !errors.Is(err, ErrInvalidJump) {
		t.Fatalf("DialChain(empty target) error = %v", err)
	}
	if _, err := DialChain(context.Background(), nil, target, nil, nil); !errors.Is(err, ErrInvalidJump) {
		t.Fatalf("DialChain(nil config) error = %v", err)
	}
}

func TestDialChain_FactoryErrors(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("jump auth failed")
	factory := func(context.Context, Hop) (ChainClient, error) { return nil, sentinel }
	hops := []Hop{{Addr: "127.0.0.1:22", Config: jumpClientConfig()}}
	if _, err := DialChain(context.Background(), hops, "127.0.0.1:22", jumpClientConfig(), factory); !errors.Is(err, sentinel) {
		t.Fatalf("DialChain() error = %v, want %v", err, sentinel)
	}

	nilFactory := func(context.Context, Hop) (ChainClient, error) { return nil, nil }
	if _, err := DialChain(context.Background(), hops, "127.0.0.1:22", jumpClientConfig(), nilFactory); err == nil {
		t.Fatal("DialChain(nil client) error = nil")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DialChain(ctx, hops, "127.0.0.1:22", jumpClientConfig(), factory); !errors.Is(err, context.Canceled) {
		t.Fatalf("DialChain(canceled) error = %v", err)
	}
}
