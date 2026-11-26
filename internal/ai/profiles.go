package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/cooper/lalinterm/internal/vault"
)

const (
	profilesBucket    = "ai/profiles"
	profileDocVersion = 1
)

var (
	// ErrNilVault means no vault was provided to the store.
	ErrNilVault = errors.New("ai: nil vault")
	// ErrProfileNotFound means the requested profile does not exist.
	ErrProfileNotFound = errors.New("ai: profile not found")
	// ErrTooManyProfiles means the profile limit was reached.
	ErrTooManyProfiles = errors.New("ai: too many profiles")
)

type profileDocument struct {
	Version  int       `json:"version"`
	Profiles []Profile `json:"profiles"`
}

// ProfileStore persists provider profiles in the encrypted vault.
// API keys are stored in plaintext inside the encrypted document and are
// never exposed by List without an explicit conversion step.
type ProfileStore struct {
	vault *vault.Vault
}

// NewProfileStore creates a store backed by v.
func NewProfileStore(v *vault.Vault) (*ProfileStore, error) {
	if v == nil {
		return nil, ErrNilVault
	}
	return &ProfileStore{vault: v}, nil
}

// List returns all saved profiles, including their API keys. Callers that
// cross the UI boundary must use Profile.Redacted().
func (s *ProfileStore) List(ctx context.Context) ([]Profile, error) {
	var doc profileDocument
	if err := s.vault.Get(ctx, profilesBucket, &doc); err != nil {
		if errors.Is(err, vault.ErrBucketNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if doc.Version != profileDocVersion {
		return nil, fmt.Errorf("%w: profile schema %d", ErrInvalidConfig, doc.Version)
	}
	out := make([]Profile, 0, len(doc.Profiles))
	for _, profile := range doc.Profiles {
		profile.Headers = cloneHeaders(profile.Headers)
		out = append(out, profile)
	}
	return out, nil
}

// Get returns one profile by ID, including its API key.
func (s *ProfileStore) Get(ctx context.Context, id string) (Profile, error) {
	profiles, err := s.List(ctx)
	if err != nil {
		return Profile{}, err
	}
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, nil
		}
	}
	return Profile{}, ErrProfileNotFound
}

// Create validates and stores a new profile. An empty ID is generated.
func (s *ProfileStore) Create(ctx context.Context, profile Profile) (Profile, error) {
	if err := s.vault.Update(ctx, func(tx vault.Tx) error {
		doc, err := loadProfiles(tx)
		if err != nil {
			return err
		}
		if len(doc.Profiles) >= MaxProfiles {
			return ErrTooManyProfiles
		}
		if profile.ID == "" {
			id, err := newProfileID()
			if err != nil {
				return err
			}
			profile.ID = id
		}
		for _, existing := range doc.Profiles {
			if existing.ID == profile.ID {
				return fmt.Errorf("%w: %s", ErrInvalidConfig, "duplicate id")
			}
		}
		if err := profile.Validate(); err != nil {
			return err
		}
		doc.Profiles = append(doc.Profiles, profile)
		return tx.Put(profilesBucket, doc)
	}); err != nil {
		return Profile{}, err
	}
	return profile, nil
}

// Update replaces an existing profile. The ID must already exist.
func (s *ProfileStore) Update(ctx context.Context, profile Profile) (Profile, error) {
	if profile.ID == "" {
		return Profile{}, fmt.Errorf("%w: missing id", ErrInvalidConfig)
	}
	if err := profile.Validate(); err != nil {
		return Profile{}, err
	}
	if err := s.vault.Update(ctx, func(tx vault.Tx) error {
		doc, err := loadProfiles(tx)
		if err != nil {
			return err
		}
		for i, existing := range doc.Profiles {
			if existing.ID == profile.ID {
				doc.Profiles[i] = profile
				return tx.Put(profilesBucket, doc)
			}
		}
		return ErrProfileNotFound
	}); err != nil {
		return Profile{}, err
	}
	return profile, nil
}

// Delete removes a profile by ID.
func (s *ProfileStore) Delete(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("%w: missing id", ErrInvalidConfig)
	}
	return s.vault.Update(ctx, func(tx vault.Tx) error {
		doc, err := loadProfiles(tx)
		if err != nil {
			return err
		}
		for i, existing := range doc.Profiles {
			if existing.ID == id {
				doc.Profiles = append(doc.Profiles[:i], doc.Profiles[i+1:]...)
				return tx.Put(profilesBucket, doc)
			}
		}
		return ErrProfileNotFound
	})
}

func loadProfiles(tx vault.Tx) (profileDocument, error) {
	var doc profileDocument
	if err := tx.Get(profilesBucket, &doc); err != nil {
		if errors.Is(err, vault.ErrBucketNotFound) {
			return profileDocument{Version: profileDocVersion}, nil
		}
		return profileDocument{}, err
	}
	if doc.Version != profileDocVersion {
		return profileDocument{}, fmt.Errorf("%w: profile schema %d", ErrInvalidConfig, doc.Version)
	}
	return doc, nil
}

func newProfileID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("ai: generate profile id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func cloneHeaders(headers map[string]string) map[string]string {
	if headers == nil {
		return nil
	}
	out := make(map[string]string, len(headers))
	for key, value := range headers {
		out[key] = value
	}
	return out
}
