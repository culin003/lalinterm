package terminal

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type sshServerState struct {
	mu      sync.Mutex
	ptyTerm string
	ptyRows int
	ptyCols int
	resizes [][2]int
	input   string
}

func (s *sshServerState) snapshot() (string, int, int, [][2]int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ptyTerm, s.ptyRows, s.ptyCols, append([][2]int(nil), s.resizes...), s.input
}

func startTerminalSSHServer(t *testing.T) (string, *sshServerState) {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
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

	state := &sshServerState{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}

	var wg sync.WaitGroup
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				serveTerminalConn(conn, cfg, state)
			}()
		}
	}()

	t.Cleanup(func() {
		_ = ln.Close()
		<-acceptDone
		wg.Wait()
	})

	return ln.Addr().String(), state
}

func serveTerminalConn(conn net.Conn, cfg *ssh.ServerConfig, state *sshServerState) {
	defer func() { _ = conn.Close() }()

	sconn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	defer func() { _ = sconn.Close() }()
	go ssh.DiscardRequests(reqs)

	var handlers sync.WaitGroup
	var shellWG sync.WaitGroup
	for newChannel := range chans {
		channel, channelReqs, err := newChannel.Accept()
		if err != nil {
			continue
		}
		handlers.Add(1)
		go func() {
			defer handlers.Done()
			defer func() { shellWG.Wait(); _ = channel.Close() }()
			for req := range channelReqs {
				switch req.Type {
				case "pty-req":
					var payload struct {
						Term    string
						Width   uint32
						Height  uint32
						PixelsX uint32
						PixelsY uint32
						Modes   string
					}
					if err := ssh.Unmarshal(req.Payload, &payload); err == nil {
						state.mu.Lock()
						state.ptyTerm = payload.Term
						state.ptyCols = int(payload.Width)
						state.ptyRows = int(payload.Height)
						state.mu.Unlock()
					}
					_ = req.Reply(true, nil)
				case "window-change":
					var payload struct {
						Width   uint32
						Height  uint32
						PixelsX uint32
						PixelsY uint32
					}
					if err := ssh.Unmarshal(req.Payload, &payload); err == nil {
						state.mu.Lock()
						state.resizes = append(state.resizes, [2]int{int(payload.Height), int(payload.Width)})
						state.mu.Unlock()
					}
					_ = req.Reply(true, nil)
				case "shell":
					_ = req.Reply(true, nil)
					shellWG.Add(1)
					go func() {
						defer shellWG.Done()
						input := make([]byte, 3)
						if _, err := io.ReadFull(channel, input); err == nil {
							state.mu.Lock()
							state.input = string(input)
							state.mu.Unlock()
						}
						_, _ = channel.Write([]byte("\x1b]0;remote\x07hello from ssh\r\n"))
						// Keep the session alive until the client closes stdin.
						_, _ = io.Copy(io.Discard, channel)
						_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
					}()
				default:
					_ = req.Reply(false, nil)
				}
			}
		}()
	}
	handlers.Wait()
}

func mustState(s *sshServerState) (string, int, int, [][2]int, string) {
	return s.snapshot()
}

func TestSession_RealSSHPty(t *testing.T) {
	t.Parallel()

	addr, state := startTerminalSSHServer(t)
	client, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            "tester",
		Auth:            []ssh.AuthMethod{ssh.Password("pw")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // Local test server.
		Timeout:         3 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh.Dial() error = %v", err)
	}

	sshSession, err := client.NewSession()
	if err != nil {
		t.Fatalf("NewSession() error = %v", err)
	}

	events := newSessionEvents()
	session, err := NewSession(SessionOptions{
		Session:        sshSession,
		Publisher:      events.publish,
		Rows:           30,
		Cols:           100,
		ResizeDebounce: 10 * time.Millisecond,
		DrainTimeout:   500 * time.Millisecond,
		FlowOptions:    FlowOptions{ChunkSize: 64, Interval: 5 * time.Millisecond},
	})
	if err != nil {
		t.Fatalf("NewSession() error = %v", err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		_ = client.Close()
	})

	if err := session.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if _, err := session.Write([]byte("ls\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	if event := events.wait(t, EventTitle); event.Text != "remote" {
		t.Fatalf("title = %+v", event)
	}
	output := events.wait(t, EventOutput)
	if output.Chunk == nil || !strings.Contains(string(output.Chunk.Data), "hello from ssh") {
		t.Fatalf("output = %+v", output.Chunk)
	}
	if err := session.Ack(output.Chunk.Seq); err != nil {
		t.Fatalf("Ack() error = %v", err)
	}

	session.Resize(120, 160)
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, _, _, resizes, _ := state.snapshot()
		if len(resizes) > 0 {
			if resizes[len(resizes)-1] != [2]int{120, 160} {
				t.Fatalf("resizes = %v", resizes)
			}
			break
		}
		if time.Now().After(deadline) {
			term, r, c, rz, in := mustState(state)
			t.Fatalf("server did not receive window-change; pty=%q %dx%d resizes=%v input=%q", term, r, c, rz, in)
		}
		time.Sleep(5 * time.Millisecond)
	}

	term, rows, cols, _, input := state.snapshot()
	if term != DefaultTerm || rows != 30 || cols != 100 {
		t.Fatalf("pty = %q %dx%d", term, rows, cols)
	}
	if input != "ls\n" {
		t.Fatalf("input = %q", input)
	}
	if lines := session.Scrollback(); len(lines) != 1 || lines[0] != "hello from ssh" {
		t.Fatalf("Scrollback() = %v", lines)
	}
}
