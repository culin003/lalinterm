package auth

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cooper/lalinterm/internal/vault"
)

func newTestStore(t *testing.T) (*Store, *vault.Vault) {
	t.Helper()

	v, err := vault.New(vault.Options{
		Path: filepath.Join(t.TempDir(), "config", "vault.bin"),
		KDF:  vault.KDFParams{Time: 1, Memory: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatalf("vault.New() error = %v", err)
	}
	if err := v.Create(context.Background(), "password"); err != nil {
		t.Fatalf("vault.Create() error = %v", err)
	}

	s, err := NewStore(v)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	t.Cleanup(v.Lock)
	return s, v
}

func validCredential() Credential {
	return Credential{
		ID:     "cred-1",
		Name:   "Deploy password",
		Type:   CredPassword,
		Secret: []byte("hunter2"),
	}
}

func TestNewStore_NilVault(t *testing.T) {
	t.Parallel()

	if _, err := NewStore(nil); !errors.Is(err, ErrNilVault) {
		t.Fatalf("NewStore(nil) error = %v, want %v", err, ErrNilVault)
	}
}

func TestStore_CreateAndGet(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	created, err := s.Create(ctx, validCredential())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if string(created.Secret) != "hunter2" {
		t.Fatalf("Create() secret = %q", created.Secret)
	}

	got, err := s.Get(ctx, "cred-1")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Name != "Deploy password" || string(got.Secret) != "hunter2" {
		t.Fatalf("Get() = %+v", got)
	}

	// Mutating a returned secret must not affect the stored copy.
	got.Secret[0] = 'X'
	again, err := s.Get(ctx, "cred-1")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if string(again.Secret) != "hunter2" {
		t.Fatalf("stored secret mutated: %q", again.Secret)
	}

	if _, err := s.Get(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(missing) error = %v, want %v", err, ErrNotFound)
	}
	if _, err := s.Get(ctx, " "); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("Get(empty) error = %v, want %v", err, ErrInvalidCredential)
	}
}

func TestStore_CreateGeneratesID(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	cred := validCredential()
	cred.ID = ""
	created, err := s.Create(ctx, cred)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if len(created.ID) != 32 {
		t.Fatalf("Create() ID = %q, want 32 hex characters", created.ID)
	}

	if _, err := s.Create(ctx, created); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("Create(duplicate) error = %v, want %v", err, ErrInvalidCredential)
	}
}

func TestStore_CredentialTypes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cred Credential
	}{
		{name: "password", cred: Credential{Name: "p", Type: CredPassword, Secret: []byte("x")}},
		{name: "inline key", cred: Credential{Name: "k", Type: CredKey, Secret: []byte("key")}},
		{name: "key path", cred: Credential{Name: "k2", Type: CredKey, KeyPath: "/home/u/.ssh/id_ed25519"}},
		{name: "key with passphrase", cred: Credential{Name: "k3", Type: CredKey, Secret: []byte("key"), Passphrase: []byte("pass")}},
		{name: "agent", cred: Credential{Name: "a", Type: CredAgent}},
		{name: "keyboard interactive", cred: Credential{Name: "ki", Type: CredKeyboardInteractive}},
		{name: "keyboard interactive with token", cred: Credential{Name: "ki2", Type: CredKeyboardInteractive, Secret: []byte("token")}},
	}

	s, _ := newTestStore(t)
	ctx := context.Background()
	for i, tt := range tests {
		cred := tt.cred
		cred.ID = fmt.Sprintf("cred-%d", i)
		if _, err := s.Create(ctx, cred); err != nil {
			t.Fatalf("Create(%s) error = %v", tt.name, err)
		}
	}
}

func TestNormalizeCredential_Validation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*Credential)
		wantErr error
	}{
		{name: "empty id", mutate: func(c *Credential) { c.ID = "" }, wantErr: ErrInvalidCredential},
		{name: "id control", mutate: func(c *Credential) { c.ID = "a\x00b" }, wantErr: ErrInvalidCredential},
		{name: "id too long", mutate: func(c *Credential) { c.ID = strings.Repeat("i", maxIDLen+1) }, wantErr: ErrInvalidCredential},
		{name: "name control", mutate: func(c *Credential) { c.Name = "a\x01b" }, wantErr: ErrInvalidCredential},
		{name: "name too long", mutate: func(c *Credential) { c.Name = strings.Repeat("n", maxNameLen+1) }, wantErr: ErrInvalidCredential},
		{name: "key path control", mutate: func(c *Credential) { c.Type = CredKey; c.KeyPath = "/tmp/\x02" }, wantErr: ErrInvalidCredential},
		{name: "key path too long", mutate: func(c *Credential) { c.Type = CredKey; c.KeyPath = strings.Repeat("p", maxKeyPathLen+1) }, wantErr: ErrInvalidCredential},
		{name: "secret too large", mutate: func(c *Credential) { c.Secret = make([]byte, maxCredentialSecret+1) }, wantErr: ErrInvalidCredential},
		{name: "passphrase too large", mutate: func(c *Credential) { c.Passphrase = make([]byte, maxPassphraseSize+1) }, wantErr: ErrInvalidCredential},
		{name: "password without secret", mutate: func(c *Credential) { c.Secret = nil }, wantErr: ErrInvalidCredential},
		{name: "key without material", mutate: func(c *Credential) { c.Type = CredKey; c.Secret = nil; c.KeyPath = "" }, wantErr: ErrInvalidCredential},
		{name: "unknown type", mutate: func(c *Credential) { c.Type = "other" }, wantErr: ErrUnsupportedCredential},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cred := validCredential()
			tt.mutate(&cred)
			if _, err := normalizeCredential(cred); !errors.Is(err, tt.wantErr) {
				t.Fatalf("normalizeCredential() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestStore_Update(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	created, err := s.Create(ctx, validCredential())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	created.Name = "Rotated"
	created.Secret = []byte("new-secret")
	updated, err := s.Update(ctx, created)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "Rotated" || string(updated.Secret) != "new-secret" {
		t.Fatalf("Update() = %+v", updated)
	}

	got, err := s.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Name != "Rotated" || string(got.Secret) != "new-secret" {
		t.Fatalf("Get() after Update() = %+v", got)
	}

	missing := validCredential()
	missing.ID = "missing"
	if _, err := s.Update(ctx, missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(missing) error = %v, want %v", err, ErrNotFound)
	}

	invalid := got
	invalid.Name = "\x00"
	if _, err := s.Update(ctx, invalid); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("Update(invalid) error = %v, want %v", err, ErrInvalidCredential)
	}
	if unchanged, err := s.Get(ctx, created.ID); err != nil || unchanged.Name != "Rotated" {
		t.Fatalf("credential changed after invalid update: %+v, %v", unchanged, err)
	}
}

func TestStore_Delete(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	created, err := s.Create(ctx, validCredential())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := s.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := s.Get(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(deleted) error = %v, want %v", err, ErrNotFound)
	}
	if err := s.Delete(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete(deleted) error = %v, want %v", err, ErrNotFound)
	}
	if err := s.Delete(ctx, ""); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("Delete(empty) error = %v, want %v", err, ErrInvalidCredential)
	}
}

func TestStore_ListSortsAndEmpty(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	empty, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List(empty) error = %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("List(empty) = %d", len(empty))
	}

	for i, name := range []string{"zeta", "Alpha", "beta"} {
		cred := validCredential()
		cred.ID = fmt.Sprintf("cred-%d", i)
		cred.Name = name
		if _, err := s.Create(ctx, cred); err != nil {
			t.Fatalf("Create(%q) error = %v", name, err)
		}
	}

	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	names := make([]string, len(list))
	for i, cred := range list {
		names[i] = cred.Name
	}
	if strings.Join(names, ",") != "Alpha,beta,zeta" {
		t.Fatalf("List() = %v", names)
	}
}

func TestStore_Locked(t *testing.T) {
	t.Parallel()

	s, v := newTestStore(t)
	ctx := context.Background()

	v.Lock()
	if _, err := s.List(ctx); !errors.Is(err, vault.ErrLocked) {
		t.Fatalf("List(locked) error = %v, want %v", err, vault.ErrLocked)
	}
	if _, err := s.Create(ctx, validCredential()); !errors.Is(err, vault.ErrLocked) {
		t.Fatalf("Create(locked) error = %v, want %v", err, vault.ErrLocked)
	}
}

func TestStore_ContextCancellation(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := s.Create(ctx, validCredential()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := s.Update(ctx, validCredential()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Update() error = %v", err)
	}
	if err := s.Delete(ctx, "id"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := s.Get(ctx, "id"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get() error = %v", err)
	}
	if _, err := s.List(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("List() error = %v", err)
	}
}

func TestStore_UnsupportedSchema(t *testing.T) {
	t.Parallel()

	s, v := newTestStore(t)
	ctx := context.Background()

	if err := v.Update(ctx, func(tx vault.Tx) error {
		return tx.Put(credentialsBucket, credentialSet{Version: schemaVersion + 1})
	}); err != nil {
		t.Fatalf("write schema error = %v", err)
	}

	if _, err := s.List(ctx); !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("List() error = %v, want %v", err, ErrUnsupportedSchema)
	}
}

func TestStore_TooManyCredentialsOnRead(t *testing.T) {
	t.Parallel()

	s, v := newTestStore(t)
	ctx := context.Background()

	creds := make([]Credential, maxCredentials+1)
	for i := range creds {
		creds[i] = Credential{ID: fmt.Sprintf("c-%d", i), Name: "c", Type: CredAgent}
	}
	if err := v.Update(ctx, func(tx vault.Tx) error {
		return tx.Put(credentialsBucket, credentialSet{Version: schemaVersion, Credentials: creds})
	}); err != nil {
		t.Fatalf("write credentials error = %v", err)
	}

	if _, err := s.List(ctx); !errors.Is(err, ErrTooManyCredentials) {
		t.Fatalf("List() error = %v, want %v", err, ErrTooManyCredentials)
	}
}

func TestStore_ConcurrentCreates(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	const workers = 8
	const perWorker = 4

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				cred := validCredential()
				cred.ID = ""
				cred.Name = fmt.Sprintf("cred-%d-%d", worker, j)
				if _, err := s.Create(ctx, cred); err != nil {
					errs <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("Create() error = %v", err)
	}

	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(list) != workers*perWorker {
		t.Fatalf("List() = %d, want %d", len(list), workers*perWorker)
	}
}

func TestCredential_StringRedactsSecrets(t *testing.T) {
	t.Parallel()

	got := Credential{
		ID:         "cred-1",
		Name:       "prod",
		Type:       CredPassword,
		Secret:     []byte("hunter2"),
		Passphrase: []byte("pass"),
	}.String()
	if strings.Contains(got, "hunter2") || strings.Contains(got, "passphrase") {
		t.Fatalf("Credential.String() leaked secrets: %q", got)
	}
	if !strings.Contains(got, "cred-1") {
		t.Fatalf("Credential.String() = %q", got)
	}
}

func TestZeroCredential(t *testing.T) {
	t.Parallel()

	cred := Credential{Secret: []byte("secret"), Passphrase: []byte("pass")}
	secret := cred.Secret
	passphrase := cred.Passphrase

	zeroCredential(&cred)
	if cred.Secret != nil || cred.Passphrase != nil {
		t.Fatalf("zeroCredential() = %+v", cred)
	}
	for _, b := range secret {
		if b != 0 {
			t.Fatal("zeroCredential() left secret bytes")
		}
	}
	for _, b := range passphrase {
		if b != 0 {
			t.Fatal("zeroCredential() left passphrase bytes")
		}
	}
}
