package vault

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"
)

// TestMain fails the package if a test leaves goroutines behind.
func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

type fakeKeyring struct {
	mu      sync.Mutex
	entries map[string][]byte
	getErr  error
	setErr  error
	delErr  error
}

func newFakeKeyring() *fakeKeyring {
	return &fakeKeyring{entries: make(map[string][]byte)}
}

func keyringKey(service, user string) string {
	return service + "/" + user
}

func (f *fakeKeyring) Get(service, user string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return nil, f.getErr
	}
	value, ok := f.entries[keyringKey(service, user)]
	if !ok {
		return nil, os.ErrNotExist
	}
	return bytes.Clone(value), nil
}

func (f *fakeKeyring) Set(service, user string, secret []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.entries[keyringKey(service, user)] = bytes.Clone(secret)
	return nil
}

func (f *fakeKeyring) Delete(service, user string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.delErr != nil {
		return f.delErr
	}
	delete(f.entries, keyringKey(service, user))
	return nil
}

func (f *fakeKeyring) entry(service, user string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	value, ok := f.entries[keyringKey(service, user)]
	return bytes.Clone(value), ok
}

type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
	err    error
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.sleeps = append(c.sleeps, d)
	if c.err != nil {
		return c.err
	}
	return ctx.Err()
}

func testOptions(t *testing.T) Options {
	t.Helper()

	return Options{
		Path: filepath.Join(t.TempDir(), "config", "vault.bin"),
		KDF:  KDFParams{Time: 1, Memory: 1024, Threads: 1},
	}
}

func newTestVault(t *testing.T) *Vault {
	t.Helper()

	v, err := New(testOptions(t))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return v
}

func TestNew_ValidatesOptions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		opts    Options
		wantErr error
	}{
		{name: "empty path", opts: Options{}, wantErr: ErrInvalidPath},
		{name: "blank path", opts: Options{Path: "   "}, wantErr: ErrInvalidPath},
		{name: "zero kdf uses defaults", opts: Options{Path: "vault.bin"}},
		{name: "time too high", opts: Options{Path: "vault.bin", KDF: KDFParams{Time: 11, Memory: 1024, Threads: 1}}, wantErr: ErrInvalidKDF},
		{name: "memory too low", opts: Options{Path: "vault.bin", KDF: KDFParams{Time: 1, Memory: 512, Threads: 1}}, wantErr: ErrInvalidKDF},
		{name: "memory too high", opts: Options{Path: "vault.bin", KDF: KDFParams{Time: 1, Memory: 2 * 1024 * 1024, Threads: 1}}, wantErr: ErrInvalidKDF},
		{name: "threads zero", opts: Options{Path: "vault.bin", KDF: KDFParams{Time: 1, Memory: 1024}}, wantErr: ErrInvalidKDF},
		{name: "threads too high", opts: Options{Path: "vault.bin", KDF: KDFParams{Time: 1, Memory: 1024, Threads: 65}}, wantErr: ErrInvalidKDF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			v, err := New(tt.opts)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("New() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("New() error = %v, want nil", err)
			}
			if v.now == nil || v.sleep == nil {
				t.Fatal("New() left clock or sleeper nil")
			}
		})
	}
}

func TestVault_DefaultKDFParams(t *testing.T) {
	t.Parallel()

	v, err := New(Options{Path: filepath.Join(t.TempDir(), "vault.bin")})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	want := KDFParams{Time: 3, Memory: 64 * 1024, Threads: 4}
	if v.kdf != want {
		t.Fatalf("New() KDF = %+v, want %+v", v.kdf, want)
	}
	if v.Path() == "" {
		t.Fatal("Path() is empty")
	}
}

func TestVault_Initialized(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)

	got, err := v.Initialized()
	if err != nil {
		t.Fatalf("Initialized() error = %v", err)
	}
	if got {
		t.Fatal("Initialized() = true before create")
	}
	if err := v.Create(context.Background(), "correct horse"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	got, err = v.Initialized()
	if err != nil {
		t.Fatalf("Initialized() error = %v", err)
	}
	if !got {
		t.Fatal("Initialized() = false after create")
	}
}

func TestVault_InitializedRejectsDirectory(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	v, err := New(Options{Path: dir, KDF: KDFParams{Time: 1, Memory: 1024, Threads: 1}})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	_, err = v.Initialized()
	if err == nil {
		t.Fatal("Initialized() error = nil, want directory error")
	}
}

func TestVault_CreateUnlockLock(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()

	if err := v.Create(ctx, "correct horse"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	info, err := os.Stat(v.Path())
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("vault file mode = %o, want 600", perm)
	}
	dirInfo, err := os.Stat(filepath.Dir(v.Path()))
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("vault dir mode = %o, want 700", perm)
	}

	if err := v.Create(ctx, "another"); !errors.Is(err, ErrAlreadyInitialized) {
		t.Fatalf("second Create() error = %v, want %v", err, ErrAlreadyInitialized)
	}

	if err := v.Put(ctx, "hosts", []string{"alpha", "beta"}); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	var hosts []string
	if err := v.Get(ctx, "hosts", &hosts); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(hosts) != 2 || hosts[0] != "alpha" {
		t.Fatalf("Get() = %v, want [alpha beta]", hosts)
	}

	v.Lock()
	if err := v.Get(ctx, "hosts", &hosts); !errors.Is(err, ErrLocked) {
		t.Fatalf("Get() after Lock() error = %v, want %v", err, ErrLocked)
	}
	if err := v.Put(ctx, "hosts", []string{"x"}); !errors.Is(err, ErrLocked) {
		t.Fatalf("Put() after Lock() error = %v, want %v", err, ErrLocked)
	}

	if err := v.Unlock(ctx, "wrong"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("Unlock(wrong) error = %v, want %v", err, ErrInvalidPassword)
	}
	if err := v.Unlock(ctx, "correct horse"); err != nil {
		t.Fatalf("Unlock() error = %v", err)
	}
	if err := v.Unlock(ctx, "correct horse"); err != nil {
		t.Fatalf("Unlock() while unlocked error = %v", err)
	}
	if err := v.Get(ctx, "hosts", &hosts); err != nil {
		t.Fatalf("Get() after Unlock() error = %v", err)
	}

	v.Lock()
	v.Lock()
}

func TestVault_UpdateRollbackOnCallbackError(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "value", "before"); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	sentinel := errors.New("abort")
	err := v.Update(ctx, func(tx Tx) error {
		if putErr := tx.Put("value", "after"); putErr != nil {
			return putErr
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Update() error = %v, want %v", err, sentinel)
	}

	var got string
	if err := v.Get(ctx, "value", &got); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != "before" {
		t.Fatalf("Get() = %q, want %q", got, "before")
	}
}

func TestVault_UpdateWithoutChangesDoesNotWrite(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	err := v.Update(ctx, func(tx Tx) error {
		_ = tx.Keys()
		return nil
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if _, err := os.Stat(v.Path() + ".bak"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup exists after no-op update, err = %v", err)
	}
}

func TestVault_Buckets(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	type host struct {
		Name string `json:"name"`
		Port int    `json:"port"`
	}
	want := host{Name: "alpha", Port: 22}
	if err := v.Put(ctx, "hosts", want); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if err := v.Put(ctx, "z-last", 1); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if err := v.Put(ctx, "a-first", 2); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	var got host
	if err := v.Get(ctx, "hosts", &got); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != want {
		t.Fatalf("Get() = %+v, want %+v", got, want)
	}

	keys, err := v.Keys(ctx)
	if err != nil {
		t.Fatalf("Keys() error = %v", err)
	}
	if strings.Join(keys, ",") != "a-first,hosts,z-last" {
		t.Fatalf("Keys() = %v", keys)
	}

	if err := v.Delete(ctx, "hosts"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if err := v.Get(ctx, "hosts", &got); !errors.Is(err, ErrBucketNotFound) {
		t.Fatalf("Get(deleted) error = %v, want %v", err, ErrBucketNotFound)
	}

	if err := v.Put(ctx, "", 1); !errors.Is(err, ErrInvalidBucketKey) {
		t.Fatalf("Put(empty key) error = %v, want %v", err, ErrInvalidBucketKey)
	}
	if err := v.Put(ctx, strings.Repeat("k", 129), 1); !errors.Is(err, ErrInvalidBucketKey) {
		t.Fatalf("Put(long key) error = %v, want %v", err, ErrInvalidBucketKey)
	}
	if err := v.Get(ctx, "hosts", nil); !errors.Is(err, ErrNilDestination) {
		t.Fatalf("Get(nil) error = %v, want %v", err, ErrNilDestination)
	}
	if err := v.Update(ctx, nil); !errors.Is(err, ErrNilUpdate) {
		t.Fatalf("Update(nil) error = %v, want %v", err, ErrNilUpdate)
	}
}

func TestVault_TxValidation(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	var value string
	err := v.Update(ctx, func(tx Tx) error {
		if getErr := tx.Get("", &value); !errors.Is(getErr, ErrInvalidBucketKey) {
			return getErr
		}
		if getErr := tx.Get("missing", nil); !errors.Is(getErr, ErrNilDestination) {
			return getErr
		}
		if getErr := tx.Get("missing", &value); !errors.Is(getErr, ErrBucketNotFound) {
			return getErr
		}
		if putErr := tx.Put("", value); !errors.Is(putErr, ErrInvalidBucketKey) {
			return putErr
		}
		if tx.Delete("") {
			return errors.New("Delete(empty) = true")
		}
		if tx.Delete("missing") {
			return errors.New("Delete(missing) = true")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
}

func TestVault_ChangePassword(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "old password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "hosts", "data"); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	if err := v.ChangePassword(ctx, "wrong", "new password"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("ChangePassword(wrong) error = %v, want %v", err, ErrInvalidPassword)
	}
	if err := v.ChangePassword(ctx, "old password", "new password"); err != nil {
		t.Fatalf("ChangePassword() error = %v", err)
	}
	if _, err := os.Stat(v.Path() + ".bak"); err != nil {
		t.Fatalf("backup after password change: %v", err)
	}

	v.Lock()
	if err := v.Unlock(ctx, "old password"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("Unlock(old) error = %v, want %v", err, ErrInvalidPassword)
	}
	if err := v.Unlock(ctx, "new password"); err != nil {
		t.Fatalf("Unlock(new) error = %v", err)
	}
	var got string
	if err := v.Get(ctx, "hosts", &got); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != "data" {
		t.Fatalf("Get() = %q, want data", got)
	}

	// The backup must also be re-encrypted so the old password no longer works.
	if err := os.Remove(v.Path()); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	v.Lock()
	if err := v.Unlock(ctx, "old password"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("Unlock(old, backup) error = %v, want %v", err, ErrInvalidPassword)
	}
	if err := v.Unlock(ctx, "new password"); err != nil {
		t.Fatalf("Unlock(new, backup) error = %v", err)
	}

	v.Lock()
	if err := v.ChangePassword(ctx, "new password", "x"); !errors.Is(err, ErrLocked) {
		t.Fatalf("ChangePassword(locked) error = %v, want %v", err, ErrLocked)
	}
}

func TestVault_PasswordValidation(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()

	if err := v.Create(ctx, ""); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("Create(empty) error = %v, want %v", err, ErrEmptyPassword)
	}
	if err := v.Create(ctx, strings.Repeat("x", maxPasswordLen+1)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("Create(long) error = %v, want %v", err, ErrPasswordTooLong)
	}
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.ChangePassword(ctx, "", "new"); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("ChangePassword(empty old) error = %v, want %v", err, ErrEmptyPassword)
	}
	if err := v.ChangePassword(ctx, "password", ""); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("ChangePassword(empty new) error = %v, want %v", err, ErrEmptyPassword)
	}
}

func TestVault_CorruptMainFallsBackToBackup(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "value", "first"); err != nil {
		t.Fatalf("Put(first) error = %v", err)
	}
	if err := v.Put(ctx, "value", "second"); err != nil {
		t.Fatalf("Put(second) error = %v", err)
	}
	if err := os.WriteFile(v.Path(), []byte("not a vault"), 0o600); err != nil {
		t.Fatalf("corrupt main: %v", err)
	}

	v.Lock()
	if err := v.Unlock(ctx, "password"); err != nil {
		t.Fatalf("Unlock() error = %v", err)
	}
	var got string
	if err := v.Get(ctx, "value", &got); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != "first" {
		t.Fatalf("Get() = %q, want first from backup", got)
	}
}

func TestVault_MissingMainFallsBackToBackup(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "value", "first"); err != nil {
		t.Fatalf("Put(first) error = %v", err)
	}
	if err := v.Put(ctx, "value", "second"); err != nil {
		t.Fatalf("Put(second) error = %v", err)
	}
	if err := os.Remove(v.Path()); err != nil {
		t.Fatalf("remove main: %v", err)
	}

	v.Lock()
	if err := v.Unlock(ctx, "password"); err != nil {
		t.Fatalf("Unlock() error = %v", err)
	}
	var got string
	if err := v.Get(ctx, "value", &got); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != "first" {
		t.Fatalf("Get() = %q, want first from backup", got)
	}
}

func TestVault_CorruptWithoutBackup(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := os.WriteFile(v.Path(), []byte("not a vault"), 0o600); err != nil {
		t.Fatalf("corrupt main: %v", err)
	}
	_ = os.Remove(v.Path() + ".bak")

	v.Lock()
	if err := v.Unlock(ctx, "password"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Unlock() error = %v, want %v", err, ErrCorrupt)
	}
}

func TestVault_UnsupportedVersion(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	data, err := os.ReadFile(v.Path())
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	binary.BigEndian.PutUint16(data[8:10], 99)
	if err := os.WriteFile(v.Path(), data, 0o600); err != nil { //nolint:gosec // Test-controlled temporary path.
		t.Fatalf("WriteFile() error = %v", err)
	}

	v.Lock()
	if err := v.Unlock(ctx, "password"); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("Unlock() error = %v, want %v", err, ErrUnsupportedVersion)
	}
}

func TestVault_NoPlaintextOnDisk(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	secret := "super-secret-value-42"
	if err := v.Put(ctx, "secret", secret); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	data, err := os.ReadFile(v.Path())
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if bytes.Contains(data, []byte(secret)) {
		t.Fatal("vault file contains plaintext secret")
	}
}

func TestVault_Keyring(t *testing.T) {
	t.Parallel()

	keyring := newFakeKeyring()
	opts := testOptions(t)
	opts.Keyring = keyring
	v, err := New(opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "value", "keyring data"); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if err := v.EnableKeyring(ctx); err != nil {
		t.Fatalf("EnableKeyring() error = %v", err)
	}

	v.mu.RLock()
	id := v.header.ID
	v.mu.RUnlock()
	secret, ok := keyring.entry(ServiceName, keyringUser(id))
	if !ok || len(secret) != keySize {
		t.Fatalf("keyring entry = %v, ok = %v", len(secret), ok)
	}

	v.Lock()
	if err := v.UnlockWithKeyring(ctx); err != nil {
		t.Fatalf("UnlockWithKeyring() error = %v", err)
	}
	var got string
	if err := v.Get(ctx, "value", &got); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != "keyring data" {
		t.Fatalf("Get() = %q, want keyring data", got)
	}

	if err := v.DisableKeyring(ctx); err != nil {
		t.Fatalf("DisableKeyring() error = %v", err)
	}
	if _, ok := keyring.entry(ServiceName, keyringUser(id)); ok {
		t.Fatal("keyring entry still exists after disable")
	}
	v.Lock()
	if err := v.UnlockWithKeyring(ctx); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("UnlockWithKeyring() after disable error = %v, want %v", err, ErrKeyringUnavailable)
	}
}

func TestVault_KeyringErrorsAndFallback(t *testing.T) {
	t.Parallel()

	t.Run("not configured", func(t *testing.T) {
		t.Parallel()

		v := newTestVault(t)
		if err := v.EnableKeyring(context.Background()); !errors.Is(err, ErrKeyringNotConfigured) {
			t.Fatalf("EnableKeyring() error = %v", err)
		}
		if err := v.DisableKeyring(context.Background()); !errors.Is(err, ErrKeyringNotConfigured) {
			t.Fatalf("DisableKeyring() error = %v", err)
		}
		if err := v.UnlockWithKeyring(context.Background()); !errors.Is(err, ErrKeyringNotConfigured) {
			t.Fatalf("UnlockWithKeyring() error = %v", err)
		}
	})

	t.Run("set and delete errors", func(t *testing.T) {
		t.Parallel()

		keyring := newFakeKeyring()
		opts := testOptions(t)
		opts.Keyring = keyring
		v, err := New(opts)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		ctx := context.Background()
		if err := v.Create(ctx, "password"); err != nil {
			t.Fatalf("Create() error = %v", err)
		}

		keyring.setErr = errors.New("set failed")
		if err := v.EnableKeyring(ctx); !errors.Is(err, ErrKeyringUnavailable) {
			t.Fatalf("EnableKeyring() error = %v, want %v", err, ErrKeyringUnavailable)
		}
		keyring.setErr = nil
		if err := v.EnableKeyring(ctx); err != nil {
			t.Fatalf("EnableKeyring() error = %v", err)
		}
		keyring.delErr = errors.New("delete failed")
		if err := v.DisableKeyring(ctx); !errors.Is(err, ErrKeyringUnavailable) {
			t.Fatalf("DisableKeyring() error = %v, want %v", err, ErrKeyringUnavailable)
		}
		keyring.delErr = nil
	})

	t.Run("stale entry", func(t *testing.T) {
		t.Parallel()

		keyring := newFakeKeyring()
		opts := testOptions(t)
		opts.Keyring = keyring
		v, err := New(opts)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		ctx := context.Background()
		if err := v.Create(ctx, "password"); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		v.mu.RLock()
		id := v.header.ID
		v.mu.RUnlock()
		if err := keyring.Set(ServiceName, keyringUser(id), []byte("wrong")); err != nil {
			t.Fatalf("Set() error = %v", err)
		}

		v.Lock()
		if err := v.UnlockWithKeyring(ctx); !errors.Is(err, ErrInvalidKeyringData) {
			t.Fatalf("UnlockWithKeyring() error = %v, want %v", err, ErrInvalidKeyringData)
		}
	})

	t.Run("disabled while locked", func(t *testing.T) {
		t.Parallel()

		keyring := newFakeKeyring()
		opts := testOptions(t)
		opts.Keyring = keyring
		v, err := New(opts)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		ctx := context.Background()
		if err := v.Create(ctx, "password"); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if err := v.EnableKeyring(ctx); err != nil {
			t.Fatalf("EnableKeyring() error = %v", err)
		}
		v.Lock()
		if err := v.DisableKeyring(ctx); err != nil {
			t.Fatalf("DisableKeyring() while locked error = %v", err)
		}
	})

	t.Run("enable while locked", func(t *testing.T) {
		t.Parallel()

		keyring := newFakeKeyring()
		opts := testOptions(t)
		opts.Keyring = keyring
		v, err := New(opts)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		if err := v.EnableKeyring(context.Background()); !errors.Is(err, ErrLocked) {
			t.Fatalf("EnableKeyring() error = %v, want %v", err, ErrLocked)
		}
	})
}

func TestVault_KeyringUnlockUsesBackup(t *testing.T) {
	t.Parallel()

	keyring := newFakeKeyring()
	opts := testOptions(t)
	opts.Keyring = keyring
	v, err := New(opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "value", "first"); err != nil {
		t.Fatalf("Put(first) error = %v", err)
	}
	if err := v.Put(ctx, "value", "second"); err != nil {
		t.Fatalf("Put(second) error = %v", err)
	}
	if err := v.EnableKeyring(ctx); err != nil {
		t.Fatalf("EnableKeyring() error = %v", err)
	}
	if err := os.WriteFile(v.Path(), []byte("corrupt"), 0o600); err != nil {
		t.Fatalf("corrupt main: %v", err)
	}

	v.Lock()
	if err := v.UnlockWithKeyring(ctx); err != nil {
		t.Fatalf("UnlockWithKeyring() error = %v", err)
	}
	var got string
	if err := v.Get(ctx, "value", &got); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != "first" {
		t.Fatalf("Get() = %q, want first", got)
	}
}

func TestVault_Lockout(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{now: time.Unix(0, 0)}
	opts := testOptions(t)
	opts.Now = clock.Now
	opts.Sleep = clock.Sleep
	v, err := New(opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	v.Lock()

	for i := 0; i < lockoutThreshold; i++ {
		if err := v.Unlock(ctx, "wrong"); !errors.Is(err, ErrInvalidPassword) {
			t.Fatalf("Unlock(wrong) #%d error = %v", i+1, err)
		}
	}
	if len(clock.sleeps) != 1 || clock.sleeps[0] != lockoutBase {
		t.Fatalf("sleeps = %v, want [%v]", clock.sleeps, lockoutBase)
	}
	if err := v.Unlock(ctx, "password"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("Unlock(during lockout) error = %v, want %v", err, ErrTooManyAttempts)
	}

	clock.now = clock.now.Add(lockoutBase)
	if err := v.Unlock(ctx, "password"); err != nil {
		t.Fatalf("Unlock(after lockout) error = %v", err)
	}
}

func TestVault_RecordFailureBackoff(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{now: time.Unix(0, 0)}
	opts := testOptions(t)
	opts.Now = clock.Now
	v, err := New(opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	want := []time.Duration{0, 0, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second}
	for i, wantDelay := range want {
		got := v.recordFailure()
		if got != wantDelay {
			t.Fatalf("recordFailure() #%d = %v, want %v", i+1, got, wantDelay)
		}
	}
}

func TestVault_LockoutSleepContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	sleeper := &fakeClock{now: time.Unix(0, 0), err: context.Canceled}
	opts := testOptions(t)
	opts.Now = sleeper.Now
	opts.Sleep = sleeper.Sleep
	v, err := New(opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := v.Create(context.Background(), "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	v.Lock()
	if err := v.Unlock(ctx, "wrong"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Unlock() error = %v, want context.Canceled", err)
	}
}

func TestVault_ContextCancellation(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	if err := v.Create(context.Background(), "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var value string
	if err := v.Get(ctx, "key", &value); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get() error = %v", err)
	}
	if err := v.Put(ctx, "key", value); !errors.Is(err, context.Canceled) {
		t.Fatalf("Put() error = %v", err)
	}
	if _, err := v.Keys(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Keys() error = %v", err)
	}
	if err := v.Update(ctx, func(Tx) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("Update() error = %v", err)
	}
	v.Lock()
	if err := v.Unlock(ctx, "password"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Unlock() error = %v", err)
	}
	if err := v.ChangePassword(ctx, "password", "new"); !errors.Is(err, context.Canceled) {
		t.Fatalf("ChangePassword() error = %v", err)
	}
}

func TestVault_ConcurrentUpdates(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "counter", 0); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	const workers = 8
	const increments = 5
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < increments; j++ {
				err := v.Update(ctx, func(tx Tx) error {
					var current int
					if getErr := tx.Get("counter", &current); getErr != nil {
						return getErr
					}
					return tx.Put("counter", current+1)
				})
				if err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Update() error = %v", err)
	}

	var got int
	if err := v.Get(ctx, "counter", &got); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != workers*increments {
		t.Fatalf("counter = %d, want %d", got, workers*increments)
	}
}

// TestVault_BackoffDoesNotHoldOperationLock pins the retry backoff to the
// window outside opMu: sleeping while holding it would block Lock() — the
// automatic lock is itself a security control — and every writer for up to
// lockoutMax.
func TestVault_BackoffDoesNotHoldOperationLock(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	release := make(chan struct{})

	clock := &fakeClock{now: time.Unix(0, 0)}
	opts := testOptions(t)
	opts.Now = clock.Now
	opts.Sleep = func(ctx context.Context, _ time.Duration) error {
		close(entered)
		<-release
		return ctx.Err()
	}

	v, err := New(opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	v.Lock()

	// The third failure enters the backoff sleep, so the failing unlocks have
	// to run in the background for the test to observe that window.
	failed := make(chan error, 1)
	go func() {
		var err error
		for i := 0; i < lockoutThreshold; i++ {
			err = v.Unlock(ctx, "wrong")
		}
		failed <- err
	}()

	<-entered // the backoff sleep is now in progress

	locked := make(chan struct{})
	go func() {
		v.Lock()
		close(locked)
	}()

	select {
	case <-locked:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("Lock() blocked behind the unlock backoff")
	}
	close(release)

	if err := <-failed; !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("Unlock() error = %v, want ErrInvalidPassword", err)
	}
}
