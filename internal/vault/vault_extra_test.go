package vault

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestVault_UninitializedOperations(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()

	if err := v.Unlock(ctx, "password"); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("Unlock() error = %v, want %v", err, ErrNotInitialized)
	}

	var value string
	if err := v.Get(ctx, "key", &value); !errors.Is(err, ErrLocked) {
		t.Fatalf("Get() error = %v, want %v", err, ErrLocked)
	}
	if err := v.Put(ctx, "key", value); !errors.Is(err, ErrLocked) {
		t.Fatalf("Put() error = %v, want %v", err, ErrLocked)
	}
	if err := v.Delete(ctx, "key"); !errors.Is(err, ErrLocked) {
		t.Fatalf("Delete() error = %v, want %v", err, ErrLocked)
	}
	if _, err := v.Keys(ctx); !errors.Is(err, ErrLocked) {
		t.Fatalf("Keys() error = %v, want %v", err, ErrLocked)
	}
}

func TestVault_KeyringUninitializedVault(t *testing.T) {
	t.Parallel()

	opts := testOptions(t)
	opts.Keyring = newFakeKeyring()
	v, err := New(opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()

	if err := v.UnlockWithKeyring(ctx); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("UnlockWithKeyring() error = %v, want %v", err, ErrNotInitialized)
	}
	if err := v.DisableKeyring(ctx); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("DisableKeyring() error = %v, want %v", err, ErrNotInitialized)
	}
}

func TestVault_FileSystemErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	parent := filepath.Join(dir, "parent")
	if err := os.WriteFile(parent, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	v, err := New(Options{
		Path: filepath.Join(parent, "vault.bin"),
		KDF:  KDFParams{Time: 1, Memory: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if _, err := v.Initialized(); err == nil {
		t.Fatal("Initialized() error = nil, want stat error")
	}
	if err := v.Create(context.Background(), "password"); err == nil {
		t.Fatal("Create() error = nil, want stat error")
	}
}

func TestVault_CreateOnExistingDirectory(t *testing.T) {
	t.Parallel()

	v, err := New(Options{Path: t.TempDir(), KDF: KDFParams{Time: 1, Memory: 1024, Threads: 1}})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := v.Create(context.Background(), "password"); err == nil {
		t.Fatal("Create() on directory path error = nil")
	}
}

func TestVault_ContextCancellationOnKeyringOperations(t *testing.T) {
	t.Parallel()

	opts := testOptions(t)
	opts.Keyring = newFakeKeyring()
	v, err := New(opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := v.Create(context.Background(), "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := v.EnableKeyring(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("EnableKeyring() error = %v", err)
	}
	if err := v.DisableKeyring(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("DisableKeyring() error = %v", err)
	}
	v.Lock()
	if err := v.UnlockWithKeyring(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("UnlockWithKeyring() error = %v", err)
	}
}

func TestVault_UnlockRejectsOversizedFile(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	if err := os.MkdirAll(filepath.Dir(v.Path()), 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	f, err := os.Create(v.Path())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := f.Truncate(maxFileSize + 1); err != nil {
		t.Fatalf("Truncate() error = %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	if err := v.Unlock(context.Background(), "password"); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("Unlock() error = %v, want %v", err, ErrFileTooLarge)
	}
}

func TestVault_UnlockPayloadCorruption(t *testing.T) {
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
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(v.Path(), data, 0o600); err != nil { //nolint:gosec // Test-controlled temporary path.
		t.Fatalf("WriteFile() error = %v", err)
	}

	v.Lock()
	if err := v.Unlock(ctx, "password"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Unlock() error = %v, want %v", err, ErrCorrupt)
	}
}

func TestVault_DisableKeyringReadHeaderFallback(t *testing.T) {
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
		t.Fatalf("Put() error = %v", err)
	}
	if err := v.EnableKeyring(ctx); err != nil {
		t.Fatalf("EnableKeyring() error = %v", err)
	}
	if err := os.WriteFile(v.Path(), []byte("corrupt"), 0o600); err != nil {
		t.Fatalf("corrupt main: %v", err)
	}

	v.Lock()
	if err := v.DisableKeyring(ctx); err != nil {
		t.Fatalf("DisableKeyring() error = %v", err)
	}
	if len(keyring.entries) != 0 {
		t.Fatalf("keyring still has %d entries", len(keyring.entries))
	}
}

func TestVault_DisableKeyringCorruptVault(t *testing.T) {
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
	if err := os.WriteFile(v.Path(), []byte("corrupt"), 0o600); err != nil {
		t.Fatalf("corrupt main: %v", err)
	}

	v.Lock()
	if err := v.DisableKeyring(ctx); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("DisableKeyring() error = %v, want %v", err, ErrCorrupt)
	}
}

func TestVault_KeyringGetAndDataErrors(t *testing.T) {
	t.Parallel()

	t.Run("get error", func(t *testing.T) {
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
		keyring.getErr = errors.New("keyring unavailable")

		v.Lock()
		if err := v.UnlockWithKeyring(ctx); !errors.Is(err, ErrKeyringUnavailable) {
			t.Fatalf("UnlockWithKeyring() error = %v, want %v", err, ErrKeyringUnavailable)
		}
	})

	t.Run("wrong length", func(t *testing.T) {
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
		v.mu.RLock()
		id := v.header.ID
		v.mu.RUnlock()
		if err := keyring.Set(ServiceName, keyringUser(id), []byte("short")); err != nil {
			t.Fatalf("Set() error = %v", err)
		}

		v.Lock()
		if err := v.UnlockWithKeyring(ctx); !errors.Is(err, ErrInvalidKeyringData) {
			t.Fatalf("UnlockWithKeyring() error = %v, want %v", err, ErrInvalidKeyringData)
		}
	})

	t.Run("payload mismatch", func(t *testing.T) {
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
		if err := keyring.Set(ServiceName, keyringUser(id), make([]byte, keySize)); err != nil {
			t.Fatalf("Set() error = %v", err)
		}

		v.Lock()
		if err := v.UnlockWithKeyring(ctx); !errors.Is(err, ErrInvalidKeyringData) {
			t.Fatalf("UnlockWithKeyring() error = %v, want %v", err, ErrInvalidKeyringData)
		}
	})

	t.Run("already unlocked", func(t *testing.T) {
		t.Parallel()

		opts := testOptions(t)
		opts.Keyring = newFakeKeyring()
		v, err := New(opts)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		ctx := context.Background()
		if err := v.Create(ctx, "password"); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if err := v.UnlockWithKeyring(ctx); err != nil {
			t.Fatalf("UnlockWithKeyring() error = %v", err)
		}
	})
}

func TestVault_WriteFailureKeepsInMemoryState(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "value", 1); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	bak := v.Path() + ".bak"
	if err := os.Remove(bak); err != nil {
		t.Fatalf("Remove(backup) error = %v", err)
	}
	if err := os.Mkdir(bak, 0o700); err != nil {
		t.Fatalf("Mkdir(backup) error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(bak, "child"), []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := v.Put(ctx, "value", 2); err == nil {
		t.Fatal("Put() error = nil, want backup rotation error")
	}
	if err := v.ChangePassword(ctx, "password", "new password"); err == nil {
		t.Fatal("ChangePassword() error = nil, want backup rotation error")
	}

	var got int
	if err := v.Get(ctx, "value", &got); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got != 1 {
		t.Fatalf("Get() = %d, want 1", got)
	}

	// The original password must still work after the failed change.
	v.Lock()
	if err := v.Unlock(ctx, "password"); err != nil {
		t.Fatalf("Unlock() error = %v", err)
	}
}

func TestVault_UpdateContextCanceledInsideCallback(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	if err := v.Create(context.Background(), "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	err := v.Update(ctx, func(tx Tx) error {
		cancel()
		return tx.Put("value", 1)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Update() error = %v, want context.Canceled", err)
	}

	var got int
	if getErr := v.Get(context.Background(), "value", &got); !errors.Is(getErr, ErrBucketNotFound) {
		t.Fatalf("Get() error = %v, want %v", getErr, ErrBucketNotFound)
	}
}

func TestVault_InitializedWithOnlyBackup(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "value", 1); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if err := os.Remove(v.Path()); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}

	got, err := v.Initialized()
	if err != nil {
		t.Fatalf("Initialized() error = %v", err)
	}
	if !got {
		t.Fatal("Initialized() = false with backup present")
	}
	if err := v.Create(ctx, "new password"); !errors.Is(err, ErrAlreadyInitialized) {
		t.Fatalf("Create() error = %v, want %v", err, ErrAlreadyInitialized)
	}
}

func TestVault_UnlockCorruptBackupOnly(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "value", 1); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if err := os.Remove(v.Path()); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if err := os.WriteFile(v.Path()+".bak", []byte("corrupt"), 0o600); err != nil {
		t.Fatalf("corrupt backup: %v", err)
	}

	v.Lock()
	if err := v.Unlock(ctx, "password"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Unlock() error = %v, want %v", err, ErrCorrupt)
	}
}

func TestVault_UnsupportedVersionDoesNotFallBack(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := v.Put(ctx, "value", 1); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if _, err := os.Stat(v.Path() + ".bak"); err != nil {
		t.Fatalf("backup missing: %v", err)
	}

	data, err := os.ReadFile(v.Path())
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	binary.BigEndian.PutUint16(data[8:10], formatVersion+1)
	if err := os.WriteFile(v.Path(), data, 0o600); err != nil { //nolint:gosec // Test-controlled temporary path.
		t.Fatalf("WriteFile() error = %v", err)
	}

	v.Lock()
	if err := v.Unlock(ctx, "password"); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("Unlock() error = %v, want %v", err, ErrUnsupportedVersion)
	}
}

func TestVault_KeyringFallsBackToPassword(t *testing.T) {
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

	keyring.getErr = errors.New("keyring unavailable")
	v.Lock()
	if err := v.UnlockWithKeyring(ctx); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("UnlockWithKeyring() error = %v, want %v", err, ErrKeyringUnavailable)
	}

	keyring.getErr = nil
	if err := v.Unlock(ctx, "password"); err != nil {
		t.Fatalf("Unlock() fallback error = %v", err)
	}
	if v.dek == nil || v.doc == nil {
		t.Fatal("Unlock() did not restore key material")
	}
}

func TestVault_LockClearsSecrets(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	v.Lock()

	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.dek != nil || v.doc != nil || v.unlocked {
		t.Fatalf("Lock() left dek=%v doc=%v unlocked=%v", v.dek, v.doc, v.unlocked)
	}
	if v.header != (fileHeader{}) {
		t.Fatal("Lock() left header populated")
	}
}

func TestSealDocumentLimit(t *testing.T) {
	t.Parallel()

	doc := newDocument()
	doc.Buckets["big"] = json.RawMessage(`"0123456789"`)
	if _, _, err := sealDocumentLimited(make([]byte, keySize), doc, 8); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("sealDocumentLimited() error = %v, want %v", err, ErrFileTooLarge)
	}
}

func TestRememberError(t *testing.T) {
	t.Parallel()

	notExist := os.ErrNotExist
	corrupt := ErrCorrupt
	sentinel := errors.New("sentinel")

	tests := []struct {
		name string
		init error
		i    int
		err  error
		want error
	}{
		{name: "first wins", init: sentinel, i: 0, err: corrupt, want: corrupt},
		{name: "second ignored", init: sentinel, i: 1, err: corrupt, want: sentinel},
		{name: "not exist replaced", init: notExist, i: 1, err: corrupt, want: corrupt},
		{name: "nil replaced", init: nil, i: 1, err: corrupt, want: corrupt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := tt.init
			rememberError(&got, tt.i, tt.err)
			if !errors.Is(got, tt.want) {
				t.Fatalf("rememberError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestVault_BucketValidationAndDecodeError(t *testing.T) {
	t.Parallel()

	v := newTestVault(t)
	ctx := context.Background()
	if err := v.Create(ctx, "password"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	var value string
	if err := v.Get(ctx, "", &value); !errors.Is(err, ErrInvalidBucketKey) {
		t.Fatalf("Get(empty key) error = %v, want %v", err, ErrInvalidBucketKey)
	}
	if err := v.Delete(ctx, ""); !errors.Is(err, ErrInvalidBucketKey) {
		t.Fatalf("Delete(empty key) error = %v, want %v", err, ErrInvalidBucketKey)
	}

	if err := v.Update(ctx, func(tx Tx) error {
		if putErr := tx.Put("key", "value"); putErr != nil {
			return putErr
		}
		if keys := tx.Keys(); len(keys) != 1 {
			t.Fatalf("Keys() = %v, want 1 key", keys)
		}
		return nil
	}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	v.mu.Lock()
	v.doc.Buckets["broken"] = json.RawMessage("{")
	v.mu.Unlock()
	if err := v.Get(ctx, "broken", &value); err == nil {
		t.Fatal("Get(broken) error = nil")
	}
}
