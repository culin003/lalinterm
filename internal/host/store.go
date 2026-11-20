package host

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/cooper/lalinterm/internal/vault"
)

const (
	hostBucket    = "hosts.v1"
	schemaVersion = 1
)

type hostSet struct {
	Version int    `json:"version"`
	Hosts   []Host `json:"hosts"`
}

// Store persists hosts in a vault bucket.
type Store struct {
	vault *vault.Vault
}

// New returns a host store backed by v.
func New(v *vault.Vault) (*Store, error) {
	if v == nil {
		return nil, ErrNilVault
	}
	return &Store{vault: v}, nil
}

// Create validates and stores a new host.
//
// A random ID is generated when h.ID is empty. Defaults are applied for the
// port, host key policy, keep-alive, and dial timeout.
func (s *Store) Create(ctx context.Context, h Host) (Host, error) {
	var created Host

	err := s.vault.Update(ctx, func(tx vault.Tx) error {
		set, err := readSetTx(tx)
		if err != nil {
			return err
		}
		if len(set.Hosts) >= maxHosts {
			return ErrTooManyHosts
		}

		if h.ID == "" {
			id, err := newHostID()
			if err != nil {
				return err
			}
			h.ID = id
		}

		h, err = normalizeHost(h)
		if err != nil {
			return err
		}
		for _, existing := range set.Hosts {
			if existing.ID == h.ID {
				return invalidf("duplicate host id %q", h.ID)
			}
		}

		set.Hosts = append(set.Hosts, h)
		sortHosts(set.Hosts)
		if err := putSet(tx, set); err != nil {
			return err
		}

		created = h
		return nil
	})
	if err != nil {
		return Host{}, err
	}

	return created, nil
}

// Update replaces an existing host. The ID identifies the host and cannot be
// used to rename it.
func (s *Store) Update(ctx context.Context, h Host) (Host, error) {
	var updated Host

	err := s.vault.Update(ctx, func(tx vault.Tx) error {
		set, err := readSetTx(tx)
		if err != nil {
			return err
		}

		h, err = normalizeHost(h)
		if err != nil {
			return err
		}

		index := findHost(set.Hosts, h.ID)
		if index < 0 {
			return ErrNotFound
		}
		set.Hosts[index] = h
		sortHosts(set.Hosts)

		if err := putSet(tx, set); err != nil {
			return err
		}

		updated = h
		return nil
	})
	if err != nil {
		return Host{}, err
	}

	return updated, nil
}

// Delete removes a host by ID.
func (s *Store) Delete(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return invalidf("id is required")
	}

	return s.vault.Update(ctx, func(tx vault.Tx) error {
		set, err := readSetTx(tx)
		if err != nil {
			return err
		}

		index := findHost(set.Hosts, id)
		if index < 0 {
			return ErrNotFound
		}

		set.Hosts = append(set.Hosts[:index], set.Hosts[index+1:]...)
		return putSet(tx, set)
	})
}

// Get returns a single host by ID.
func (s *Store) Get(ctx context.Context, id string) (Host, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Host{}, invalidf("id is required")
	}

	set, err := s.readSet(ctx)
	if err != nil {
		return Host{}, err
	}

	index := findHost(set.Hosts, id)
	if index < 0 {
		return Host{}, ErrNotFound
	}

	return set.Hosts[index], nil
}

// List returns all hosts sorted by name, address, and ID.
func (s *Store) List(ctx context.Context) ([]Host, error) {
	set, err := s.readSet(ctx)
	if err != nil {
		return nil, err
	}

	return append([]Host(nil), set.Hosts...), nil
}

// Search returns hosts matching filter, in the same order as List.
func (s *Store) Search(ctx context.Context, filter Filter) ([]Host, error) {
	set, err := s.readSet(ctx)
	if err != nil {
		return nil, err
	}

	result := make([]Host, 0, len(set.Hosts))
	for _, h := range set.Hosts {
		if filter.matches(h) {
			result = append(result, h)
		}
	}

	return result, nil
}

// Groups returns the distinct group names in sorted order.
func (s *Store) Groups(ctx context.Context) ([]string, error) {
	set, err := s.readSet(ctx)
	if err != nil {
		return nil, err
	}

	return uniqueSorted(set.Hosts, func(h Host) []string {
		if h.Group == "" {
			return nil
		}
		return []string{h.Group}
	}), nil
}

// Tags returns the distinct tags in sorted order.
func (s *Store) Tags(ctx context.Context) ([]string, error) {
	set, err := s.readSet(ctx)
	if err != nil {
		return nil, err
	}

	return uniqueSorted(set.Hosts, func(h Host) []string {
		return h.Tags
	}), nil
}

func (f Filter) matches(h Host) bool {
	if group := strings.TrimSpace(f.Group); group != "" && !strings.EqualFold(group, h.Group) {
		return false
	}
	for _, tag := range f.Tags {
		tag = strings.TrimSpace(tag)
		if tag != "" && !hasTag(h.Tags, tag) {
			return false
		}
	}

	query := strings.ToLower(strings.TrimSpace(f.Query))
	if query == "" {
		return true
	}

	fields := []string{
		h.ID,
		h.Name,
		h.Addr,
		h.User,
		h.Group,
		h.StartDir,
		fmt.Sprintf("%s:%d", h.Addr, h.Port),
	}
	fields = append(fields, h.Tags...)
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), query) {
			return true
		}
	}

	return false
}

func hasTag(tags []string, want string) bool {
	for _, tag := range tags {
		if strings.EqualFold(tag, want) {
			return true
		}
	}
	return false
}

func readSetTx(tx vault.Tx) (*hostSet, error) {
	var set hostSet
	err := tx.Get(hostBucket, &set)
	if errors.Is(err, vault.ErrBucketNotFound) {
		return newHostSet(), nil
	}
	if err != nil {
		return nil, err
	}
	return validateSet(&set)
}

func (s *Store) readSet(ctx context.Context) (*hostSet, error) {
	var set hostSet
	err := s.vault.Get(ctx, hostBucket, &set)
	if errors.Is(err, vault.ErrBucketNotFound) {
		return newHostSet(), nil
	}
	if err != nil {
		return nil, err
	}
	return validateSet(&set)
}

func putSet(tx vault.Tx, set *hostSet) error {
	set.Version = schemaVersion
	if set.Hosts == nil {
		set.Hosts = []Host{}
	}
	return tx.Put(hostBucket, set)
}

func validateSet(set *hostSet) (*hostSet, error) {
	if set.Version != schemaVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedSchema, set.Version, schemaVersion)
	}
	if len(set.Hosts) > maxHosts {
		return nil, ErrTooManyHosts
	}
	if set.Hosts == nil {
		set.Hosts = []Host{}
	}
	sortHosts(set.Hosts)

	return set, nil
}

func newHostSet() *hostSet {
	return &hostSet{Version: schemaVersion, Hosts: []Host{}}
}

func findHost(hosts []Host, id string) int {
	for i := range hosts {
		if hosts[i].ID == id {
			return i
		}
	}
	return -1
}

func sortHosts(hosts []Host) {
	sort.SliceStable(hosts, func(i, j int) bool {
		a, b := hosts[i], hosts[j]
		if byName := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); byName != 0 {
			return byName < 0
		}
		if byAddr := strings.Compare(strings.ToLower(a.Addr), strings.ToLower(b.Addr)); byAddr != 0 {
			return byAddr < 0
		}
		return a.ID < b.ID
	})
}

func uniqueSorted(hosts []Host, pick func(Host) []string) []string {
	seen := make(map[string]string)
	for _, h := range hosts {
		for _, value := range pick(h) {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			key := strings.ToLower(value)
			if _, ok := seen[key]; !ok {
				seen[key] = value
			}
		}
	}

	values := make([]string, 0, len(seen))
	for _, value := range seen {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		return strings.ToLower(values[i]) < strings.ToLower(values[j])
	})

	return values
}
