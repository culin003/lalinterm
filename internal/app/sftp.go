package app

import (
	"context"
	"errors"
	"fmt"
	"net"

	"golang.org/x/crypto/ssh"

	"github.com/cooper/lalinterm/internal/connection"
	remotesftp "github.com/cooper/lalinterm/internal/sftp"
)

// SftpList lists a remote directory on a saved host. An empty path uses the
// remote working directory.
func (s *Service) SftpList(hostID, path string) ([]remotesftp.Entry, error) {
	s.rt.mu.RLock()
	hosts, manager := s.rt.hosts, s.rt.conns
	s.rt.mu.RUnlock()
	if hosts == nil || manager == nil {
		return nil, errors.New("app: vault is locked")
	}

	record, err := hosts.Get(context.Background(), hostID)
	if err != nil {
		return nil, err
	}
	target := connection.Target{
		HostID:  hostID,
		Addr:    net.JoinHostPort(record.Addr, fmt.Sprint(record.Port)),
		User:    record.User,
		JumpIDs: append([]string(nil), record.JumpIDs...),
	}

	ctx := context.Background()
	lease, err := manager.Acquire(ctx, target)
	if err != nil {
		return nil, err
	}
	defer lease.Release()

	sshClient, ok := lease.Client().(*ssh.Client)
	if !ok {
		return nil, errors.New("app: SFTP requires a direct SSH client")
	}
	client, err := remotesftp.NewRemoteClient(sshClient)
	if err != nil {
		return nil, err
	}
	defer func() { _ = client.Close() }()

	if path == "" {
		path, err = client.Getwd()
		if err != nil {
			return nil, err
		}
	}

	return remotesftp.List(ctx, remotesftp.NewRemoteFS(client), path, remotesftp.ListOptions{
		Limit: remotesftp.DefaultListLimit,
	})
}
