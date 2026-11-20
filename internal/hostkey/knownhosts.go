// Package hostkey verifies SSH host keys against an app-managed known_hosts
// file and implements trusted-on-first-use (TOFU) confirmation.
//
// The file uses the plain OpenSSH known_hosts line format:
//
//	host[,host...] keytype base64-key [comment]
//
// Hashed host names and wildcard patterns are rejected instead of being
// misinterpreted, so strict verification always fails closed.
package hostkey

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

const (
	// DefaultPort is assumed when a host string has no port.
	DefaultPort = 22
	// maxFileSize bounds the known_hosts file read and write size.
	maxFileSize = 8 << 20
	// maxEntries bounds memory use for large imported files.
	maxEntries = 100_000
	// maxKeysPerHost allows a few algorithms per host while bounding growth.
	maxKeysPerHost = 8
	maxHostLen     = 512
	// maxLineLen bounds a single known_hosts line.
	maxLineLen = 16 << 10
)

var (
	// ErrNotFound means the host has no known key.
	ErrNotFound = errors.New("hostkey: host not found")
	// ErrInvalidHost means a host string could not be parsed.
	ErrInvalidHost = errors.New("hostkey: invalid host")
	// ErrFileTooLarge means the known_hosts file exceeds maxFileSize.
	ErrFileTooLarge = errors.New("hostkey: known_hosts file too large")
	// ErrTooManyEntries means the entry limit was reached.
	ErrTooManyEntries = errors.New("hostkey: too many known host entries")
	// ErrCorrupt means the known_hosts file could not be parsed.
	ErrCorrupt = errors.New("hostkey: corrupt known_hosts")
	// ErrUnsupportedPattern means a hashed or wildcard host was found.
	ErrUnsupportedPattern = errors.New("hostkey: hashed and wildcard hosts are not supported")
)

// Entry is a known host key in presentation form.
type Entry struct {
	// Host is the normalized known_hosts host token.
	Host string `json:"host"`
	// KeyType is the SSH key algorithm, for example "ssh-ed25519".
	KeyType string `json:"key_type"`
	// Fingerprint is the SHA256 fingerprint shown to the user.
	Fingerprint string `json:"fingerprint"`
	// PublicKey is the base64 key blob.
	PublicKey string `json:"public_key"`
}

// Store is a concurrency-safe OpenSSH known_hosts file.
type Store struct {
	path string

	mu      sync.Mutex
	entries map[string][]ssh.PublicKey
}

// Open loads path, creating the parent directory when necessary. A missing
// file yields an empty store.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("%w: path is required", ErrInvalidHost)
	}

	s := &Store{path: path, entries: make(map[string][]ssh.PublicKey)}

	data, err := readLimited(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}

	entries, err := parseKnownHosts(data)
	if err != nil {
		return nil, err
	}
	s.entries = entries

	return s, nil
}

// Path returns the backing file path.
func (s *Store) Path() string {
	return s.path
}

// Lookup returns a copy of the keys recorded for host:port.
func (s *Store) Lookup(hostport string) []ssh.PublicKey {
	host, err := NormalizeHostPort(hostport)
	if err != nil {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	keys := s.entries[host]
	out := make([]ssh.PublicKey, len(keys))
	copy(out, keys)
	return out
}

// Set replaces all keys for host:port with key and persists the file.
func (s *Store) Set(hostport string, key ssh.PublicKey) error {
	host, err := NormalizeHostPort(hostport)
	if err != nil {
		return err
	}
	if key == nil {
		return fmt.Errorf("%w: nil key", ErrCorrupt)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	previous, existed := s.entries[host]
	s.entries[host] = []ssh.PublicKey{key}
	if !existed && len(s.entries) > maxEntries {
		delete(s.entries, host)
		return ErrTooManyEntries
	}
	if err := s.writeLocked(); err != nil {
		if existed {
			s.entries[host] = previous
		} else {
			delete(s.entries, host)
		}
		return err
	}

	return nil
}

// Delete removes every key for host:port.
func (s *Store) Delete(hostport string) error {
	host, err := NormalizeHostPort(hostport)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	previous, ok := s.entries[host]
	if !ok {
		return ErrNotFound
	}
	delete(s.entries, host)
	if err := s.writeLocked(); err != nil {
		s.entries[host] = previous
		return err
	}

	return nil
}

// Entries returns every known key sorted by host and key type.
func (s *Store) Entries() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]Entry, 0, len(s.entries))
	for host, keys := range s.entries {
		for _, key := range keys {
			out = append(out, Entry{
				Host:        host,
				KeyType:     key.Type(),
				Fingerprint: ssh.FingerprintSHA256(key),
				PublicKey:   base64.StdEncoding.EncodeToString(key.Marshal()),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		return out[i].KeyType < out[j].KeyType
	})

	return out
}

// Import merges plain OpenSSH known_hosts lines from r. It returns the number
// of newly added keys. Unsupported hashed or wildcard hosts reject the whole
// import so the store never silently loses trust information.
func (s *Store) Import(r io.Reader) (int, error) {
	if r == nil {
		return 0, fmt.Errorf("%w: nil import reader", ErrCorrupt)
	}

	data, err := io.ReadAll(io.LimitReader(r, maxFileSize+1))
	if err != nil {
		return 0, fmt.Errorf("hostkey: read import: %w", err)
	}
	if len(data) > maxFileSize {
		return 0, ErrFileTooLarge
	}

	parsed, err := parseKnownHosts(data)
	if err != nil {
		return 0, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	next := cloneEntries(s.entries)
	added := 0
	for host, keys := range parsed {
		for _, key := range keys {
			if containsKey(next[host], key) {
				continue
			}
			if len(next[host]) >= maxKeysPerHost {
				return 0, ErrTooManyEntries
			}
			if len(next) >= maxEntries && len(next[host]) == 0 {
				return 0, ErrTooManyEntries
			}
			next[host] = append(next[host], key)
			added++
		}
	}

	if added == 0 {
		return 0, nil
	}

	previous := s.entries
	s.entries = next
	if err := s.writeLocked(); err != nil {
		s.entries = previous
		return 0, err
	}

	return added, nil
}

func cloneEntries(src map[string][]ssh.PublicKey) map[string][]ssh.PublicKey {
	out := make(map[string][]ssh.PublicKey, len(src))
	for host, keys := range src {
		out[host] = append([]ssh.PublicKey(nil), keys...)
	}
	return out
}

func containsKey(keys []ssh.PublicKey, want ssh.PublicKey) bool {
	for _, key := range keys {
		if bytes.Equal(key.Marshal(), want.Marshal()) {
			return true
		}
	}
	return false
}

func (s *Store) writeLocked() error {
	var buf bytes.Buffer
	hosts := make([]string, 0, len(s.entries))
	for host := range s.entries {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)

	for _, host := range hosts {
		for _, key := range s.entries[host] {
			buf.WriteString(host)
			buf.WriteByte(' ')
			buf.WriteString(key.Type())
			buf.WriteByte(' ')
			buf.WriteString(base64.StdEncoding.EncodeToString(key.Marshal()))
			buf.WriteByte('\n')
		}
	}
	if buf.Len() > maxFileSize {
		return ErrFileTooLarge
	}

	return writeFileAtomic(s.path, buf.Bytes())
}

// NormalizeHostPort converts host or host:port into the token written to
// known_hosts: a bare host for port 22, otherwise [host]:port.
func NormalizeHostPort(hostport string) (string, error) {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return "", fmt.Errorf("%w: empty host", ErrInvalidHost)
	}
	if len(hostport) > maxHostLen {
		return "", fmt.Errorf("%w: host is longer than %d bytes", ErrInvalidHost, maxHostLen)
	}

	host := hostport
	port := strconv.Itoa(DefaultPort)
	if strings.HasPrefix(hostport, "[") {
		parsedHost, parsedPort, err := net.SplitHostPort(hostport)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvalidHost, err)
		}
		host, port = parsedHost, parsedPort
	} else if strings.Count(hostport, ":") == 1 {
		parsedHost, parsedPort, err := net.SplitHostPort(hostport)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvalidHost, err)
		}
		host, port = parsedHost, parsedPort
	}

	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return "", fmt.Errorf("%w: empty host", ErrInvalidHost)
	}
	if strings.ContainsAny(host, " \t\r\n") {
		return "", fmt.Errorf("%w: host contains whitespace", ErrInvalidHost)
	}

	portNum, err := strconv.Atoi(port)
	if err != nil || portNum < 1 || portNum > 65535 {
		return "", fmt.Errorf("%w: invalid port %q", ErrInvalidHost, port)
	}

	if portNum == DefaultPort && !strings.Contains(host, ":") {
		return host, nil
	}
	return net.JoinHostPort(host, strconv.Itoa(portNum)), nil
}

func readLimited(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%w: %s is a directory", ErrCorrupt, path)
	}
	if info.Size() > maxFileSize {
		return nil, ErrFileTooLarge
	}

	f, err := os.Open(path) //nolint:gosec // The known_hosts path is selected by the app.
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("hostkey: read known_hosts: %w", err)
	}
	if len(data) > maxFileSize {
		return nil, ErrFileTooLarge
	}

	return data, nil
}

func parseKnownHosts(data []byte) (map[string][]ssh.PublicKey, error) {
	entries := make(map[string][]ssh.PublicKey)

	lines := bytes.Split(data, []byte{'\n'})
	for i, raw := range lines {
		line := strings.TrimSpace(string(raw))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > maxLineLen {
			return nil, fmt.Errorf("%w: line %d is too long", ErrCorrupt, i+1)
		}

		hosts, key, err := parseKnownHostsLine(line)
		if err != nil {
			return nil, fmt.Errorf("%w: line %d: %w", ErrCorrupt, i+1, err)
		}
		for _, host := range hosts {
			if containsKey(entries[host], key) {
				continue
			}
			if len(entries[host]) >= maxKeysPerHost {
				return nil, ErrTooManyEntries
			}
			if len(entries) >= maxEntries && len(entries[host]) == 0 {
				return nil, ErrTooManyEntries
			}
			entries[host] = append(entries[host], key)
		}
	}

	return entries, nil
}

func parseKnownHostsLine(line string) ([]string, ssh.PublicKey, error) {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return nil, nil, errors.New("expected host, key type, and key")
	}

	blob, err := base64.StdEncoding.DecodeString(fields[2])
	if err != nil {
		return nil, nil, fmt.Errorf("invalid key encoding: %w", err)
	}
	key, err := ssh.ParsePublicKey(blob)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid public key: %w", err)
	}
	if key.Type() != fields[1] {
		return nil, nil, fmt.Errorf("key type %q does not match encoded type %q", fields[1], key.Type())
	}

	hosts, err := parseHostTokens(fields[0])
	if err != nil {
		return nil, nil, err
	}

	return hosts, key, nil
}

func parseHostTokens(token string) ([]string, error) {
	if token == "" {
		return nil, errors.New("empty host token")
	}
	if strings.HasPrefix(token, "|") {
		return nil, ErrUnsupportedPattern
	}

	rawHosts := strings.Split(token, ",")
	hosts := make([]string, 0, len(rawHosts))
	for _, raw := range rawHosts {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return nil, errors.New("empty host in list")
		}
		if strings.HasPrefix(raw, "!") {
			return nil, ErrUnsupportedPattern
		}
		if strings.ContainsAny(raw, "*?") {
			return nil, ErrUnsupportedPattern
		}

		host, err := NormalizeHostPort(raw)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, host)
	}

	return hosts, nil
}

// fingerprintToken returns a short SHA256 identifier for internal comparisons.
func fingerprintToken(key ssh.PublicKey) string {
	sum := sha256.Sum256(key.Marshal())
	return base64.RawStdEncoding.EncodeToString(sum[:])
}
