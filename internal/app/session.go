package app

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/connection"
	"github.com/cooper/lalinterm/internal/safego"
)

// channelSession adapts a connection channel to terminal.SSHSession.
// It implements the SSH session requests needed for a PTY and reaps the
// remote exit status on a dedicated goroutine.
type channelSession struct {
	channel  *connection.Channel
	requests <-chan *ssh.Request

	mu        sync.Mutex
	exitErr   error
	exited    bool
	exitCh    chan struct{}
	closeOnce sync.Once
}

func newChannelSession(ch *connection.Channel) *channelSession {
	session := &channelSession{
		channel:  ch,
		requests: ch.Requests(),
		exitCh:   make(chan struct{}),
	}
	safego.Go("channelSession.reqLoop", session.reqLoop)
	return session
}

func (s *channelSession) reqLoop() {
	defer close(s.exitCh)

	for request := range s.requests {
		switch request.Type {
		case "exit-status":
			if len(request.Payload) >= 4 {
				status := binary.BigEndian.Uint32(request.Payload)
				if status != 0 {
					s.mu.Lock()
					s.exitErr = fmt.Errorf("remote command exited with status %d", status)
					s.exited = true
					s.mu.Unlock()
				}
			}
		case "exit-signal":
			var signal struct {
				Name     string
				Core     bool
				Message  string
				Language string
			}
			if err := ssh.Unmarshal(request.Payload, &signal); err == nil {
				s.mu.Lock()
				s.exitErr = fmt.Errorf("remote command terminated by %s", signal.Name)
				s.exited = true
				s.mu.Unlock()
			}
		}
		if request.WantReply {
			_ = request.Reply(true, nil)
		}
	}

	s.mu.Lock()
	s.exited = true
	s.mu.Unlock()
}

func (s *channelSession) RequestPty(term string, height, width int, modes ssh.TerminalModes) error {
	payload := ssh.Marshal(struct {
		Term    string
		Width   uint32
		Height  uint32
		PixelsX uint32
		PixelsY uint32
		Modes   string
	}{
		Term: term, Width: clampUint32(width), Height: clampUint32(height),
	})
	ok, err := s.channel.SendRequest("pty-req", true, payload)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("app: PTY request rejected")
	}
	_ = modes
	return nil
}

func (s *channelSession) Shell() error {
	ok, err := s.channel.SendRequest("shell", true, nil)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("app: shell request rejected")
	}
	return nil
}

func (s *channelSession) StdoutPipe() (io.Reader, error) { return s.channel, nil }

func (s *channelSession) StderrPipe() (io.Reader, error) { return s.channel.Stderr(), nil }

func (s *channelSession) StdinPipe() (io.WriteCloser, error) { return s.channel, nil }

func (s *channelSession) WindowChange(height, width int) error {
	payload := ssh.Marshal(struct {
		Width   uint32
		Height  uint32
		PixelsX uint32
		PixelsY uint32
	}{Width: clampUint32(width), Height: clampUint32(height)})
	_, err := s.channel.SendRequest("window-change", false, payload)
	return err
}

func (s *channelSession) Wait() error {
	<-s.exitCh
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitErr
}

func (s *channelSession) Close() error {
	s.closeOnce.Do(func() { _ = s.channel.Close() })
	return nil
}

func clampUint32(value int) uint32 {
	if value < 0 {
		return 0
	}
	if uint64(value) > uint64(^uint32(0)) {
		return ^uint32(0)
	}
	return uint32(value)
}
