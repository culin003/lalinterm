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

// HostAuthType reports how an existing host authenticates ("password" or "key").
// It never exposes the secret itself, only the credential type.
func (s *Service) HostAuthType(id string) (string, error) {
	s.rt.mu.RLock()
	hosts, creds := s.rt.hosts, s.rt.creds
	s.rt.mu.RUnlock()
	if hosts == nil || creds == nil {
		return "", errors.New("app: vault is locked")
	}
	ctx := context.Background()
	record, err := hosts.Get(ctx, id)
	if err != nil {
		return "", err
	}
	cred, err := creds.Get(ctx, record.AuthID)
	if err != nil {
		return "", err
	}
	if cred.Type == auth.CredKey {
		return "key", nil
	}
	return "password", nil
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

// credentialFromFields builds an in-memory credential from the fields shared
// by hosts, inline jump hosts and connection tests. It never persists anything.
func credentialFromFields(
	name, password, keyPath, privateKey, passphrase string,
) (auth.Credential, error) {
	credential := auth.Credential{Name: "auth-" + name}
	keyPath = strings.TrimSpace(keyPath)
	privateKey = strings.TrimSpace(privateKey)
	if keyPath != "" || privateKey != "" {
		// 私钥认证：可直接传入密钥内容，也可指定密钥文件路径；
		// 带口令的密钥由 auth.Methods 在需要时通过 PromptBroker 询问。
		credential.Type = auth.CredKey
		credential.KeyPath = keyPath
		if privateKey != "" {
			credential.Secret = []byte(privateKey)
		}
		if passphrase != "" {
			credential.Passphrase = []byte(passphrase)
		}
	} else {
		if password == "" {
			return auth.Credential{}, errors.New("app: password or private key is required")
		}
		credential.Type = auth.CredPassword
		credential.Secret = []byte(password)
	}
	return credential, nil
}

// createCredential stores a credential from the fields shared by hosts and
// inline jump hosts.
func (s *Service) createCredential(
	ctx context.Context,
	creds *auth.Store,
	name, password, keyPath, privateKey, passphrase string,
) (string, error) {
	credID, err := newID()
	if err != nil {
		return "", err
	}
	credential, err := credentialFromFields(name, password, keyPath, privateKey, passphrase)
	if err != nil {
		return "", err
	}
	credential.ID = credID
	if _, err := creds.Create(ctx, credential); err != nil {
		return "", err
	}
	return credID, nil
}

// jumpReaches reports whether following start's jump chain ever reaches target.
func jumpReaches(ctx context.Context, hosts *host.Store, start, target string) bool {
	seen := make(map[string]bool)
	queue := []string{start}
	for len(queue) > 0 && len(seen) < 64 {
		id := queue[0]
		queue = queue[1:]
		if id == target {
			return true
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		record, err := hosts.Get(ctx, id)
		if err != nil {
			continue
		}
		queue = append(queue, record.JumpIDs...)
	}
	return false
}

// resolveSavedJumps validates referenced jump hosts and returns ordered IDs.
// selfID (when non-empty) must not appear in the chain, directly or indirectly.
func resolveSavedJumps(
	ctx context.Context,
	hosts *host.Store,
	ids []string,
	selfID string,
) ([]string, error) {
	chain := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if id == selfID {
			return nil, fmt.Errorf("app: jump host must not be the host itself")
		}
		if _, err := hosts.Get(ctx, id); err != nil {
			return nil, fmt.Errorf("app: jump host %s: %w", id, err)
		}
		if selfID != "" && jumpReaches(ctx, hosts, id, selfID) {
			return nil, fmt.Errorf("app: jump host %s would create a cycle", id)
		}
		seen[id] = true
		chain = append(chain, id)
	}
	return chain, nil
}

// createInlineJumps persists new jump hosts and returns their IDs plus a
// rollback that removes everything created so far.
func (s *Service) createInlineJumps(
	ctx context.Context,
	hosts *host.Store,
	creds *auth.Store,
	jumps []JumpInput,
) ([]string, func(), error) {
	type createdJump struct {
		hostID string
		credID string
	}
	created := make([]createdJump, 0, len(jumps))
	rollback := func() {
		for i := len(created) - 1; i >= 0; i-- {
			_ = hosts.Delete(ctx, created[i].hostID)
			_ = creds.Delete(ctx, created[i].credID)
		}
	}
	ids := make([]string, 0, len(jumps))
	for i, jump := range jumps {
		addr := strings.TrimSpace(jump.Addr)
		user := strings.TrimSpace(jump.User)
		if addr == "" || user == "" {
			return nil, rollback, fmt.Errorf("app: jump %d: address and user are required", i+1)
		}
		port := jump.Port
		if port == 0 {
			port = host.DefaultPort
		}
		credID, err := s.createCredential(
			ctx, creds, fmt.Sprintf("jump-%d", i+1),
			jump.Password, jump.KeyPath, jump.PrivateKey, jump.Passphrase,
		)
		if err != nil {
			return nil, rollback, fmt.Errorf("app: jump %d: %w", i+1, err)
		}
		name := strings.TrimSpace(jump.Name)
		if name == "" {
			name = fmt.Sprintf("jump-%d-%s", i+1, addr)
		}
		record, err := hosts.Create(ctx, host.Host{
			Name:          name,
			Addr:          addr,
			Port:          port,
			User:          user,
			AuthID:        credID,
			HostKeyPolicy: host.HostKeyTOFU,
		})
		if err != nil {
			_ = creds.Delete(ctx, credID)
			return nil, rollback, fmt.Errorf("app: jump %d: %w", i+1, err)
		}
		created = append(created, createdJump{hostID: record.ID, credID: credID})
		ids = append(ids, record.ID)
	}
	return ids, rollback, nil
}

// HostCreate saves a host and its password credential. Inline jump hosts are
// persisted as regular hosts so the connection layer can reuse their
// credentials, and their IDs form the target's ordered jump chain.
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
	ctx := context.Background()

	// 已保存的跳板主机必须真实存在；连接层按此顺序逐跳建立 SSH 通道。
	chain, err := resolveSavedJumps(ctx, hosts, input.JumpIDs, "")
	if err != nil {
		return host.Host{}, err
	}
	inlineIDs, rollback, err := s.createInlineJumps(ctx, hosts, creds, input.Jumps)
	if err != nil {
		rollback()
		return host.Host{}, err
	}
	chain = append(chain, inlineIDs...)

	credID, err := s.createCredential(
		ctx, creds, input.Name, input.Password, input.KeyPath, input.PrivateKey, input.Passphrase,
	)
	if err != nil {
		rollback()
		return host.Host{}, err
	}
	record, err := hosts.Create(ctx, host.Host{
		Name:          input.Name,
		Addr:          input.Addr,
		Port:          input.Port,
		User:          input.User,
		AuthID:        credID,
		JumpIDs:       chain,
		HostKeyPolicy: host.HostKeyTOFU,
	})
	if err != nil {
		_ = creds.Delete(ctx, credID)
		rollback()
		return host.Host{}, err
	}
	return record, nil
}

// HostUpdate edits an existing host. Blank credential fields keep the stored
// credential; the jump chain is rebuilt from referenced + inline jumps.
func (s *Service) HostUpdate(input HostUpdateInput) (host.Host, error) {
	s.rt.mu.RLock()
	hosts, creds := s.rt.hosts, s.rt.creds
	s.rt.mu.RUnlock()
	if hosts == nil || creds == nil {
		return host.Host{}, errors.New("app: vault is locked")
	}
	if strings.TrimSpace(input.ID) == "" {
		return host.Host{}, fmt.Errorf("app: host id is required")
	}
	if strings.TrimSpace(input.Addr) == "" || strings.TrimSpace(input.User) == "" {
		return host.Host{}, fmt.Errorf("app: address and user are required")
	}
	ctx := context.Background()
	record, err := hosts.Get(ctx, input.ID)
	if err != nil {
		return host.Host{}, err
	}
	port := input.Port
	if port == 0 {
		port = host.DefaultPort
	}

	chain, err := resolveSavedJumps(ctx, hosts, input.JumpIDs, input.ID)
	if err != nil {
		return host.Host{}, err
	}
	inlineIDs, rollback, err := s.createInlineJumps(ctx, hosts, creds, input.Jumps)
	if err != nil {
		rollback()
		return host.Host{}, err
	}
	chain = append(chain, inlineIDs...)

	authID := record.AuthID
	if input.Password != "" || strings.TrimSpace(input.KeyPath) != "" || strings.TrimSpace(input.PrivateKey) != "" {
		newCredID, err := s.createCredential(
			ctx, creds, input.Name, input.Password, input.KeyPath, input.PrivateKey, input.Passphrase,
		)
		if err != nil {
			rollback()
			return host.Host{}, err
		}
		_ = creds.Delete(ctx, record.AuthID)
		authID = newCredID
	}

	record.Name = input.Name
	record.Addr = input.Addr
	record.Port = port
	record.User = input.User
	record.AuthID = authID
	record.JumpIDs = chain
	updated, err := hosts.Update(ctx, record)
	if err != nil {
		rollback()
		return host.Host{}, err
	}
	return updated, nil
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
	s.rt.sessions[paneID] = &sessionEntry{session: session, channel: channel, hostID: hostID}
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
