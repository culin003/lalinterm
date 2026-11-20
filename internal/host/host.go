// Package host stores and validates SSH host definitions inside the vault.
//
// The package deliberately has no networking code: it is the persistent model
// layer used by the connection and UI layers.
package host

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

const (
	// DefaultPort is used when a host does not specify a port.
	DefaultPort = 22
	// DefaultKeepAlive is the keep-alive interval applied to new hosts.
	DefaultKeepAlive = 30 * time.Second
	// DefaultDialTimeout is the dial timeout applied to new hosts.
	DefaultDialTimeout = 10 * time.Second

	maxHosts       = 10000
	maxJumpDepth   = 8
	maxTags        = 32
	maxAlgoRules   = 32
	maxNameLen     = 128
	maxAddrLen     = 255
	maxUserLen     = 128
	maxIDLen       = 128
	maxGroupLen    = 64
	maxColorLen    = 64
	maxStartDirLen = 4096
	maxTagLen      = 64
	maxAlgoLen     = 128

	maxKeepAlive   = time.Hour
	maxDialTimeout = 5 * time.Minute
)

// HostKeyPolicy controls how a host key is trusted.
type HostKeyPolicy string

const (
	// HostKeyStrict requires the key to match known_hosts exactly.
	HostKeyStrict HostKeyPolicy = "strict"
	// HostKeyTOFU trusts and remembers an unknown key after confirmation.
	HostKeyTOFU HostKeyPolicy = "tofu"
)

// Host is a saved SSH endpoint.
type Host struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Addr          string        `json:"addr"`
	Port          int           `json:"port"`
	User          string        `json:"user"`
	AuthID        string        `json:"auth_id,omitempty"`
	JumpIDs       []string      `json:"jump_ids,omitempty"`
	Tags          []string      `json:"tags,omitempty"`
	Group         string        `json:"group,omitempty"`
	Color         string        `json:"color,omitempty"`
	StartDir      string        `json:"start_dir,omitempty"`
	KeepAlive     time.Duration `json:"keep_alive_ns,omitempty"`
	DialTimeout   time.Duration `json:"dial_timeout_ns,omitempty"`
	AgentForward  bool          `json:"agent_forward,omitempty"`
	HostKeyPolicy HostKeyPolicy `json:"host_key_policy,omitempty"`
	AlgoOverrides []string      `json:"algo_overrides,omitempty"`
	Protected     bool          `json:"protected,omitempty"`
}

// Filter narrows Search results. Zero values match every host.
type Filter struct {
	// Query matches the host ID, name, address, user, group, start directory,
	// tags, or "addr:port" case-insensitively.
	Query string
	// Group matches the group name case-insensitively when non-empty.
	Group string
	// Tags must all be present, compared case-insensitively.
	Tags []string
}

var (
	// ErrNilVault means the store was constructed without a vault.
	ErrNilVault = errors.New("host: nil vault")
	// ErrNotFound means the requested host does not exist.
	ErrNotFound = errors.New("host: not found")
	// ErrInvalid means a host field failed validation.
	ErrInvalid = errors.New("host: invalid")
	// ErrTooManyHosts means the host limit was reached.
	ErrTooManyHosts = errors.New("host: too many hosts")
	// ErrUnsupportedSchema means the stored host document uses a newer version.
	ErrUnsupportedSchema = errors.New("host: unsupported schema version")
)

func newHostID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("host: generate id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}
