package connection

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"

	"golang.org/x/crypto/ssh"
)

var (
	// ErrInvalidJump means a hop is malformed.
	ErrInvalidJump = errors.New("connection: invalid jump host")
	// ErrTooManyJumps means the chain exceeds maxJumps.
	ErrTooManyJumps = errors.New("connection: too many jump hosts")
)

// Hop describes one SSH jump in a chain.
type Hop struct {
	Addr   string
	User   string
	Config *ssh.ClientConfig
}

func (h Hop) validate() error {
	if strings.TrimSpace(h.Addr) == "" || len(h.Addr) > maxTargetLen {
		return fmt.Errorf("%w: invalid address", ErrInvalidJump)
	}
	if h.Config == nil {
		return fmt.Errorf("%w: missing client config", ErrInvalidJump)
	}
	return nil
}

// ChainClient is the subset needed to open channels through a jump host.
type ChainClient interface {
	Dial(network, addr string) (net.Conn, error)
	Close() error
}

// ChainFactory opens a client for one hop. It is replaceable in tests.
type ChainFactory func(ctx context.Context, hop Hop) (ChainClient, error)

// DefaultChainFactory dials hops with x/crypto/ssh.
func DefaultChainFactory(ctx context.Context, hop Hop) (ChainClient, error) {
	if err := hop.validate(); err != nil {
		return nil, err
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", hop.Addr)
	if err != nil {
		return nil, err
	}
	clientConn, chans, reqs, err := ssh.NewClientConn(conn, hop.Addr, hop.Config)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return ssh.NewClient(clientConn, chans, reqs), nil
}

// ChainResult owns every client in a jump chain.
type ChainResult struct {
	Target  *ssh.Client
	clients []ChainClient
}

// Close releases every client from target back to the first jump.
func (r *ChainResult) Close() error {
	var firstErr error
	if r.Target != nil {
		if err := r.Target.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for i := len(r.clients) - 1; i >= 0; i-- {
		if err := r.clients[i].Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// DialChain connects to targetAddr through hops in order. Every hop and the
// final target are closed together via the returned ChainResult.
func DialChain(
	ctx context.Context,
	hops []Hop,
	targetAddr string,
	targetConfig *ssh.ClientConfig,
	factory ChainFactory,
) (*ChainResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(hops) > maxJumps {
		return nil, ErrTooManyJumps
	}
	if strings.TrimSpace(targetAddr) == "" || targetConfig == nil {
		return nil, ErrInvalidJump
	}
	if factory == nil {
		factory = DefaultChainFactory
	}

	result := &ChainResult{}
	closeAll := func() {
		_ = result.Close()
	}

	var current ChainClient
	for i, hop := range hops {
		if err := ctx.Err(); err != nil {
			closeAll()
			return nil, err
		}
		if err := hop.validate(); err != nil {
			closeAll()
			return nil, err
		}

		client, err := factory(ctx, hop)
		if err != nil {
			closeAll()
			return nil, fmt.Errorf("connection: jump %d (%s): %w", i+1, hop.Addr, err)
		}
		if client == nil {
			closeAll()
			return nil, fmt.Errorf("connection: jump %d returned a nil client", i+1)
		}
		result.clients = append(result.clients, client)
		current = client
	}

	address := targetAddr
	if current != nil {
		conn, err := current.Dial("tcp", targetAddr)
		if err != nil {
			closeAll()
			return nil, fmt.Errorf("connection: jump chain dial %s: %w", targetAddr, err)
		}
		clientConn, chans, reqs, err := ssh.NewClientConn(conn, address, targetConfig)
		if err != nil {
			_ = conn.Close()
			closeAll()
			return nil, fmt.Errorf("connection: target handshake %s: %w", targetAddr, err)
		}
		result.Target = ssh.NewClient(clientConn, chans, reqs)
		return result, nil
	}

	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		closeAll()
		return nil, err
	}
	clientConn, chans, reqs, err := ssh.NewClientConn(conn, address, targetConfig)
	if err != nil {
		_ = conn.Close()
		closeAll()
		return nil, err
	}
	result.Target = ssh.NewClient(clientConn, chans, reqs)
	return result, nil
}

var _ io.Closer = (*ChainResult)(nil)
