package connection

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func startTestSSHServer(t *testing.T) string {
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
				serveTestConn(conn, cfg)
			}()
		}
	}()

	t.Cleanup(func() {
		_ = ln.Close()
		<-acceptDone
		wg.Wait()
	})

	return ln.Addr().String()
}

func serveTestConn(conn net.Conn, cfg *ssh.ServerConfig) {
	defer func() { _ = conn.Close() }()

	sconn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	defer func() { _ = sconn.Close() }()
	go ssh.DiscardRequests(reqs)

	var channels sync.WaitGroup
	for newChannel := range chans {
		channel, channelReqs, err := newChannel.Accept()
		if err != nil {
			continue
		}
		channels.Add(2)
		go func() {
			defer channels.Done()
			ssh.DiscardRequests(channelReqs)
		}()
		go func() {
			defer channels.Done()
			defer func() { _ = channel.Close() }()
			_, _ = io.Copy(io.Discard, channel)
		}()
	}
	channels.Wait()
}

func realDial(ctx context.Context, target Target) (Client, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", target.Addr)
	if err != nil {
		return nil, err
	}

	clientConn, chans, reqs, err := ssh.NewClientConn(conn, target.Addr, &ssh.ClientConfig{
		User:            target.User,
		Auth:            []ssh.AuthMethod{ssh.Password("pw")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // Local test server.
		Timeout:         3 * time.Second,
	})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	return ssh.NewClient(clientConn, chans, reqs), nil
}

func TestManager_RealSSHChannels(t *testing.T) {
	t.Parallel()

	addr := startTestSSHServer(t)
	manager, err := NewManager(ManagerOptions{
		Dial:             realDial,
		DisableKeepAlive: true,
		MaxConnections:   4,
		DialTimeout:      3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	target := Target{HostID: "local", Addr: addr, User: "tester"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	first, err := manager.OpenChannel(ctx, target, "session", nil)
	if err != nil {
		t.Fatalf("OpenChannel() error = %v", err)
	}
	second, err := manager.OpenChannel(ctx, target, "session", nil)
	if err != nil {
		t.Fatalf("OpenChannel() error = %v", err)
	}
	if _, err := first.Write([]byte("hello")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	stats := manager.Stats()
	if len(stats) != 1 || stats[0].Connections != 1 || stats[0].Active != 2 {
		t.Fatalf("Stats() = %+v", stats)
	}

	if err := first.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if active := manager.Stats()[0].Active; active != 0 {
		t.Fatalf("Active = %d, want 0", active)
	}

	// A lease exposes the raw client for SFTP and tunnel setup.
	lease, err := manager.Acquire(ctx, target)
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	rawChannel, _, err := lease.Client().OpenChannel("session", nil)
	if err != nil {
		t.Fatalf("Client().OpenChannel() error = %v", err)
	}
	_ = rawChannel.Close()
	lease.Release()

	if err := manager.Reconnect(ctx, target); err != nil {
		t.Fatalf("Reconnect() error = %v", err)
	}
	if stats := manager.Stats(); len(stats) != 1 || stats[0].Connections != 1 {
		t.Fatalf("Stats() after Reconnect() = %+v", stats)
	}
}
