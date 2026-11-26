package ai

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/cooper/lalinterm/internal/vault"
)

func newTestProfileStore(t *testing.T) (*ProfileStore, *vault.Vault) {
	t.Helper()

	v, err := vault.New(vault.Options{
		Path: filepath.Join(t.TempDir(), "vault.bin"),
		KDF:  vault.KDFParams{Time: 1, Memory: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatalf("vault.New() error = %v", err)
	}
	if err := v.Create(context.Background(), "master-password"); err != nil {
		t.Fatalf("vault.Create() error = %v", err)
	}
	store, err := NewProfileStore(v)
	if err != nil {
		t.Fatalf("NewProfileStore() error = %v", err)
	}
	return store, v
}

func TestProfileStoreLifecycle(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, v := newTestProfileStore(t)

	if profiles, err := store.List(ctx); err != nil || len(profiles) != 0 {
		t.Fatalf("initial List() = %v, %v", profiles, err)
	}

	created, err := store.Create(ctx, validProfile())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == "" {
		t.Fatal("Create() did not assign an ID")
	}

	got, err := store.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Model != validProfile().Model || got.APIKey != validProfile().APIKey {
		t.Fatalf("Get() = %+v", got)
	}

	created.Model = "changed-model"
	if _, err := store.Update(ctx, created); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	got, err = store.Get(ctx, created.ID)
	if err != nil || got.Model != "changed-model" {
		t.Fatalf("after Update: %+v, %v", got, err)
	}

	if err := store.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := store.Get(ctx, created.ID); !errors.Is(err, ErrProfileNotFound) {
		t.Fatalf("Get(deleted) error = %v, want %v", err, ErrProfileNotFound)
	}
	if err := store.Delete(ctx, created.ID); !errors.Is(err, ErrProfileNotFound) {
		t.Fatalf("Delete(deleted) error = %v, want %v", err, ErrProfileNotFound)
	}

	v.Lock()
	if _, err := store.List(ctx); !errors.Is(err, vault.ErrLocked) {
		t.Fatalf("List(locked) error = %v, want %v", err, vault.ErrLocked)
	}
}

func TestProfileStoreValidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, _ := newTestProfileStore(t)

	remote := validProfile()
	remote.BaseURL = "https://api.openai.com/v1"
	if _, err := store.Create(ctx, remote); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Create(remote without cloud) error = %v, want %v", err, ErrInvalidConfig)
	}

	profile := validProfile()
	profile.ID = "fixed-id"
	if _, err := store.Create(ctx, profile); err != nil {
		t.Fatalf("Create(fixed id) error = %v", err)
	}
	if _, err := store.Create(ctx, profile); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Create(duplicate) error = %v, want %v", err, ErrInvalidConfig)
	}
	if _, err := store.Update(ctx, Profile{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Update(no id) error = %v, want %v", err, ErrInvalidConfig)
	}
	if err := store.Delete(ctx, ""); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Delete(empty) error = %v, want %v", err, ErrInvalidConfig)
	}
}

func TestProfileStoreMaxProfiles(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, v := newTestProfileStore(t)

	doc := profileDocument{Version: profileDocVersion}
	for i := 0; i < MaxProfiles; i++ {
		profile := validProfile()
		profile.ID = "p" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		doc.Profiles = append(doc.Profiles, profile)
	}
	if err := v.Put(ctx, profilesBucket, doc); err != nil {
		t.Fatalf("vault.Put() error = %v", err)
	}

	if _, err := store.Create(ctx, validProfile()); !errors.Is(err, ErrTooManyProfiles) {
		t.Fatalf("Create(full) error = %v, want %v", err, ErrTooManyProfiles)
	}
}

func TestNewProfileStoreNilVault(t *testing.T) {
	t.Parallel()

	if _, err := NewProfileStore(nil); !errors.Is(err, ErrNilVault) {
		t.Fatalf("NewProfileStore(nil) error = %v, want %v", err, ErrNilVault)
	}
}
