package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/cooper/lalinterm/internal/auth"
	"github.com/cooper/lalinterm/internal/connection"
	"github.com/cooper/lalinterm/internal/host"
	"github.com/cooper/lalinterm/internal/terminal"
)

// VaultState reports whether a vault file exists and whether it is unlocked.
func (s *Service) VaultState() (VaultState, error) {
	v, err := s.rt.vaultHandle()
	if err != nil {
		return VaultState{}, err
	}
	initialized, err := v.Initialized()
	if err != nil {
		return VaultState{}, err
	}

	s.rt.mu.RLock()
	unlocked := s.rt.vault != nil
	s.rt.mu.RUnlock()

	return VaultState{Initialized: initialized, Unlocked: unlocked}, nil
}

// VaultCreate initializes a new vault with the master password.
func (s *Service) VaultCreate(password string) error {
	if strings.TrimSpace(password) == "" {
		return errors.New("app: password is required")
	}
	return s.rt.initialize(password)
}

// VaultUnlock unlocks an existing vault with the master password.
func (s *Service) VaultUnlock(password string) error {
	return s.rt.unlock(password)
}

// VaultLock locks the vault and closes all sessions.
func (s *Service) VaultLock() {
	s.rt.close()
}

// HostList returns saved hosts.
func (s *Service) HostList() ([]host.Host, error) {
	s.rt.mu.RLock()
	hosts := s.rt.hosts
	s.rt.mu.RUnlock()
	if hosts == nil {
		return nil, errors.New("app: vault is locked")
	}
	return hosts.List(context.Background())
}

// HostCreate saves a host and its password credential.
func (s *Service) HostCreate(input HostInput) (host.Host, error) {
	s.rt.mu.RLock()
	hosts, creds := s.rt.hosts, s.rt.creds
	s.rt.mu.RUnlock()
	if hosts == nil || creds == nil {
		return host.Host{}, errors.New("app: vault is locked")
	}
	if strings.TrimSpace(input.Addr) == "" || strings.TrimSpace(input.User) == "" {
		return host.Host{}, fmt.Errorf("app: address and user are required")
	}
	if input.Port == 0 {
		input.Port = host.DefaultPort
	}

	credID, err := newCredentialID()
	if err != nil {
		return host.Host{}, err
	}

	credential := auth.Credential{ID: credID, Name: "auth-" + input.Name}
	if input.KeyPath != "" {
		credential.Type = auth.CredKey
		credential.KeyPath = input.KeyPath
	} else {
		if input.Password == "" {
			return host.Host{}, fmt.Errorf("app: password is required")
		}
		credential.Type = auth.CredPassword
		credential.Secret = []byte(input.Password)
	}
	if _, err := creds.Create(context.Background(), credential); err != nil {
		return host.Host{}, err
	}

	return hosts.Create(context.Background(), host.Host{
		Name:          input.Name,
		Addr:          input.Addr,
		Port:          input.Port,
		User:          input.User,
		AuthID:        credID,
		HostKeyPolicy: host.HostKeyTOFU,
	})
}

// HostDelete removes a host.
func (s *Service) HostDelete(id string) error {
	s.rt.mu.RLock()
	hosts := s.rt.hosts
	s.rt.mu.RUnlock()
	if hosts == nil {
		return errors.New("app: vault is locked")
	}
	return hosts.Delete(context.Background(), id)
}

// PromptRespond answers an interactive authentication or host key prompt.
func (s *Service) PromptRespond(id string, accepted bool, answers []string) error {
	s.rt.mu.RLock()
	broker := s.rt.broker
	s.rt.mu.RUnlock()
	if broker == nil {
		return errors.New("app: vault is locked")
	}
	return broker.Respond(id, auth.Response{Accepted: accepted, Answers: answers})
}

// TerminalConnect starts a PTY session for paneID against hostID.
func (s *Service) TerminalConnect(paneID, hostID string, rows, cols uint16) error {
	s.rt.mu.RLock()
	hosts, manager := s.rt.hosts, s.rt.conns
	s.rt.mu.RUnlock()
	if hosts == nil || manager == nil {
		return errors.New("app: vault is locked")
	}
	if strings.TrimSpace(paneID) == "" || strings.TrimSpace(hostID) == "" {
		return fmt.Errorf("app: pane and host are required")
	}

	record, err := hosts.Get(context.Background(), hostID)
	if err != nil {
		return err
	}
	target := connection.Target{
		HostID:  hostID,
		Addr:    net.JoinHostPort(record.Addr, fmt.Sprint(record.Port)),
		User:    record.User,
		JumpIDs: append([]string(nil), record.JumpIDs...),
	}

	ctx := context.Background()
	channel, err := manager.OpenChannel(ctx, target, "session", nil)
	if err != nil {
		return err
	}

	adapter := newChannelSession(channel)
	session, err := terminal.NewSession(terminal.SessionOptions{
		Session: adapter,
		Rows:    rows,
		Cols:    cols,
		Publisher: func(event terminal.Event) {
			s.rt.emit("terminal:event", TerminalEvent{
				PaneID: paneID,
				Type:   event.Type,
				Chunk:  event.Chunk,
				Text:   event.Text,
				Err:    event.Err,
			})
		},
	})
	if err != nil {
		_ = channel.Close()
		return err
	}
	if err := session.Start(ctx); err != nil {
		_ = session.Close()
		_ = channel.Close()
		return err
	}

	s.rt.mu.Lock()
	if old := s.rt.sessions[paneID]; old != nil {
		_ = old.session.Close()
		_ = old.channel.Close()
	}
	s.rt.sessions[paneID] = &sessionEntry{session: session, channel: channel}
	s.rt.mu.Unlock()

	return nil
}

func (s *Service) session(paneID string) (*sessionEntry, error) {
	s.rt.mu.RLock()
	entry := s.rt.sessions[paneID]
	s.rt.mu.RUnlock()
	if entry == nil {
		return nil, fmt.Errorf("app: no session for pane %s", paneID)
	}
	return entry, nil
}

// TerminalInput sends user input to a PTY session.
func (s *Service) TerminalInput(paneID string, data []byte) error {
	entry, err := s.session(paneID)
	if err != nil {
		return err
	}
	_, err = entry.session.Write(data)
	return err
}

// TerminalAck acknowledges output chunks.
func (s *Service) TerminalAck(paneID string, seq uint64) error {
	entry, err := s.session(paneID)
	if err != nil {
		return err
	}
	return entry.session.Ack(seq)
}

// TerminalResize changes the PTY window size.
func (s *Service) TerminalResize(paneID string, rows, cols uint16) error {
	entry, err := s.session(paneID)
	if err != nil {
		return err
	}
	entry.session.Resize(rows, cols)
	return nil
}

// TerminalScrollback returns remembered lines for a pane.
func (s *Service) TerminalScrollback(paneID string) ([]string, error) {
	entry, err := s.session(paneID)
	if err != nil {
		return nil, err
	}
	return entry.session.Scrollback(), nil
}

// TerminalDisconnect closes a PTY session.
func (s *Service) TerminalDisconnect(paneID string) error {
	s.rt.mu.Lock()
	entry := s.rt.sessions[paneID]
	delete(s.rt.sessions, paneID)
	s.rt.mu.Unlock()
	if entry == nil {
		return nil
	}
	_ = entry.session.Close()
	_ = entry.channel.Close()
	return nil
}
