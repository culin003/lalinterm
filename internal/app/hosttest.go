package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/auth"
	"github.com/cooper/lalinterm/internal/connection"
	"github.com/cooper/lalinterm/internal/host"
)

// HostTestResult reports the outcome of a non-persisting connection test.
type HostTestResult struct {
	OK            bool   `json:"ok"`
	ServerVersion string `json:"server_version,omitempty"`
	LatencyMS     int64  `json:"latency_ms"`
	Hops          int    `json:"hops"`
}

// testConfig builds a client config from an in-memory credential. It uses the
// same host-key verifier and prompt broker as real connections.
func (s *Service) testConfig(
	ctx context.Context,
	cred auth.Credential,
	user, addr string,
) (*ssh.ClientConfig, io.Closer, error) {
	s.rt.mu.RLock()
	verifier, broker := s.rt.verifier, s.rt.broker
	s.rt.mu.RUnlock()
	if verifier == nil {
		return nil, nil, errors.New("app: vault is locked")
	}
	methods, closer, err := auth.Methods(ctx, cred, auth.MethodOptions{Broker: broker, Host: addr})
	if err != nil {
		return nil, nil, err
	}
	return &ssh.ClientConfig{
		User:            user,
		Auth:            methods,
		HostKeyCallback: verifier.Callback,
		Timeout:         15 * time.Second,
	}, closer, nil
}

// HostTest dials the proposed host (through any configured jump chain) without
// saving the host or its credentials. It reuses the same dial/verification path
// as TerminalConnect so a successful test predicts a working connection.
func (s *Service) HostTest(input HostInput) (HostTestResult, error) {
	s.rt.mu.RLock()
	hosts, creds, verifier := s.rt.hosts, s.rt.creds, s.rt.verifier
	s.rt.mu.RUnlock()
	if verifier == nil {
		return HostTestResult{}, errors.New("app: vault is locked")
	}
	addr := strings.TrimSpace(input.Addr)
	user := strings.TrimSpace(input.User)
	if addr == "" || user == "" {
		return HostTestResult{}, fmt.Errorf("app: address and user are required")
	}
	port := input.Port
	if port == 0 {
		port = host.DefaultPort
	}
	ctx := context.Background()
	start := time.Now()

	closers := make([]io.Closer, 0, len(input.JumpIDs)+len(input.Jumps)+1)
	defer func() {
		for _, closer := range closers {
			_ = closer.Close()
		}
	}()

	// 编辑主机时未改动认证信息：复用已保存的凭据，只测试连接的其余部分。
	hasNewCredential := input.Password != "" ||
		strings.TrimSpace(input.KeyPath) != "" || strings.TrimSpace(input.PrivateKey) != ""
	var targetCred auth.Credential
	var err error
	if hasNewCredential {
		targetCred, err = credentialFromFields(
			input.Name, input.Password, input.KeyPath, input.PrivateKey, input.Passphrase,
		)
		if err != nil {
			return HostTestResult{}, err
		}
	} else {
		if strings.TrimSpace(input.HostID) == "" {
			return HostTestResult{}, errors.New("app: password or private key is required")
		}
		if hosts == nil || creds == nil {
			return HostTestResult{}, errors.New("app: vault is locked")
		}
		record, err := hosts.Get(ctx, input.HostID)
		if err != nil {
			return HostTestResult{}, fmt.Errorf("app: load host %s: %w", input.HostID, err)
		}
		targetCred, err = creds.Get(ctx, record.AuthID)
		if err != nil {
			return HostTestResult{}, fmt.Errorf("app: load credential %s: %w", record.AuthID, err)
		}
	}
	targetAddr := net.JoinHostPort(addr, fmt.Sprint(port))
	targetCfg, targetCloser, err := s.testConfig(ctx, targetCred, user, targetAddr)
	if err != nil {
		return HostTestResult{}, err
	}
	if targetCloser != nil {
		closers = append(closers, targetCloser)
	}

	hops := make([]connection.Hop, 0, len(input.JumpIDs)+len(input.Jumps))
	for _, id := range input.JumpIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if hosts == nil || creds == nil {
			return HostTestResult{}, errors.New("app: vault is locked")
		}
		record, err := hosts.Get(ctx, id)
		if err != nil {
			return HostTestResult{}, fmt.Errorf("app: jump host %s: %w", id, err)
		}
		cred, err := creds.Get(ctx, record.AuthID)
		if err != nil {
			return HostTestResult{}, fmt.Errorf("app: jump credential %s: %w", record.AuthID, err)
		}
		jumpAddr := net.JoinHostPort(record.Addr, fmt.Sprint(record.Port))
		cfg, closer, err := s.testConfig(ctx, cred, record.User, jumpAddr)
		if err != nil {
			return HostTestResult{}, fmt.Errorf("app: jump host %s: %w", id, err)
		}
		if closer != nil {
			closers = append(closers, closer)
		}
		hops = append(hops, connection.Hop{Addr: jumpAddr, User: record.User, Config: cfg})
	}

	for i, jump := range input.Jumps {
		jumpAddr := strings.TrimSpace(jump.Addr)
		jumpUser := strings.TrimSpace(jump.User)
		if jumpAddr == "" || jumpUser == "" {
			return HostTestResult{}, fmt.Errorf("app: jump %d: address and user are required", i+1)
		}
		jumpPort := jump.Port
		if jumpPort == 0 {
			jumpPort = host.DefaultPort
		}
		cred, err := credentialFromFields(
			fmt.Sprintf("jump-%d", i+1), jump.Password, jump.KeyPath, jump.PrivateKey, jump.Passphrase,
		)
		if err != nil {
			return HostTestResult{}, fmt.Errorf("app: jump %d: %w", i+1, err)
		}
		full := net.JoinHostPort(jumpAddr, fmt.Sprint(jumpPort))
		cfg, closer, err := s.testConfig(ctx, cred, jumpUser, full)
		if err != nil {
			return HostTestResult{}, fmt.Errorf("app: jump %d: %w", i+1, err)
		}
		if closer != nil {
			closers = append(closers, closer)
		}
		hops = append(hops, connection.Hop{Addr: full, User: jumpUser, Config: cfg})
	}

	result, err := connection.DialChain(ctx, hops, targetAddr, targetCfg, nil)
	if err != nil {
		return HostTestResult{}, err
	}
	defer func() { _ = result.Close() }()

	version := ""
	if result.Target != nil {
		version = string(result.Target.ServerVersion())
	}
	return HostTestResult{
		OK:            true,
		ServerVersion: version,
		LatencyMS:     time.Since(start).Milliseconds(),
		Hops:          len(hops),
	}, nil
}
