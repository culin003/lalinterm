package hostkey

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

func newKey(t *testing.T) ssh.PublicKey {
	t.Helper()

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("NewPublicKey() error = %v", err)
	}
	return key
}

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config", "known_hosts")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	return store, path
}

func lineFor(host string, key ssh.PublicKey) string {
	return host + " " + key.Type() + " " + base64.StdEncoding.EncodeToString(key.Marshal()) + "\n"
}

func TestOpen_MissingFile(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	if len(store.Entries()) != 0 {
		t.Fatalf("Entries() = %d, want 0", len(store.Entries()))
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stat() error = %v, want not exist", err)
	}
	if store.Path() != path {
		t.Fatalf("Path() = %q", store.Path())
	}
}

func TestStore_SetLookupAndPersistence(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	key := newKey(t)

	if err := store.Set("Example.COM:22", key); err != nil {
		t.Fatalf("Set() error = %v", err)
	}
	keys := store.Lookup("example.com:22")
	if len(keys) != 1 || !bytes.Equal(keys[0].Marshal(), key.Marshal()) {
		t.Fatalf("Lookup() = %v", keys)
	}
	if len(store.Lookup("other.example.com")) != 0 {
		t.Fatal("Lookup(other) returned keys")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %o, want 600", mode)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if mode := dirInfo.Mode().Perm(); mode != 0o700 {
		t.Fatalf("directory mode = %o, want 700", mode)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("Open(reopen) error = %v", err)
	}
	keys = reopened.Lookup("example.com")
	if len(keys) != 1 || !bytes.Equal(keys[0].Marshal(), key.Marshal()) {
		t.Fatalf("reopened Lookup() = %v", keys)
	}

	entries := reopened.Entries()
	if len(entries) != 1 || entries[0].Host != "example.com" || entries[0].KeyType != key.Type() {
		t.Fatalf("Entries() = %+v", entries)
	}
	if entries[0].Fingerprint != ssh.FingerprintSHA256(key) {
		t.Fatalf("Fingerprint = %q", entries[0].Fingerprint)
	}
	if entries[0].PublicKey != base64.StdEncoding.EncodeToString(key.Marshal()) {
		t.Fatalf("PublicKey = %q", entries[0].PublicKey)
	}
}

func TestStore_SetReplacesKeys(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	oldKey := newKey(t)
	newKey := newKey(t)

	if err := store.Set("host:2222", oldKey); err != nil {
		t.Fatalf("Set(old) error = %v", err)
	}
	if err := store.Set("host:2222", newKey); err != nil {
		t.Fatalf("Set(new) error = %v", err)
	}

	keys := store.Lookup("host:2222")
	if len(keys) != 1 || !bytes.Equal(keys[0].Marshal(), newKey.Marshal()) {
		t.Fatalf("Lookup() = %v", keys)
	}
}

func TestStore_SetValidation(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	key := newKey(t)

	if err := store.Set("", key); !errors.Is(err, ErrInvalidHost) {
		t.Fatalf("Set(empty) error = %v", err)
	}
	if err := store.Set("host:22", nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Set(nil key) error = %v", err)
	}
}

func TestStore_Delete(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	key := newKey(t)
	if err := store.Set("host:22", key); err != nil {
		t.Fatalf("Set() error = %v", err)
	}

	if err := store.Delete("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete(missing) error = %v, want %v", err, ErrNotFound)
	}
	if err := store.Delete(""); !errors.Is(err, ErrInvalidHost) {
		t.Fatalf("Delete(empty) error = %v, want %v", err, ErrInvalidHost)
	}
	if err := store.Delete("host:22"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if len(store.Lookup("host")) != 0 {
		t.Fatal("Lookup() after Delete() returned keys")
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if len(reopened.Entries()) != 0 {
		t.Fatalf("Entries() after reopen = %d", len(reopened.Entries()))
	}
}

func TestStore_Import(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	keyA := newKey(t)
	keyB := newKey(t)

	input := "# comment\n\n" +
		"alpha.example.com " + keyA.Type() + " " + base64.StdEncoding.EncodeToString(keyA.Marshal()) + " comment\n" +
		"beta.example.com,gamma.example.com:2222 " + keyB.Type() + " " + base64.StdEncoding.EncodeToString(keyB.Marshal()) + "\n"

	added, err := store.Import(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if added != 3 {
		t.Fatalf("Import() added = %d, want 3", added)
	}
	for _, host := range []string{"alpha.example.com", "beta.example.com", "gamma.example.com:2222"} {
		if len(store.Lookup(host)) != 1 {
			t.Fatalf("Lookup(%q) = %d keys", host, len(store.Lookup(host)))
		}
	}

	// A second import of the same lines adds nothing.
	added, err = store.Import(strings.NewReader(input))
	if err != nil || added != 0 {
		t.Fatalf("Import(again) = %d, %v", added, err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if len(reopened.Entries()) != 3 {
		t.Fatalf("Entries() = %d, want 3", len(reopened.Entries()))
	}
}

func TestStore_ImportRejectsUnsupportedLines(t *testing.T) {
	t.Parallel()

	key := newKey(t)
	blob := base64.StdEncoding.EncodeToString(key.Marshal())

	tests := []struct {
		name  string
		input string
	}{
		{name: "short line", input: "host ssh-ed25519\n"},
		{name: "bad base64", input: "host ssh-ed25519 !!!\n"},
		{name: "bad key", input: "host ssh-ed25519 " + base64.StdEncoding.EncodeToString([]byte("x")) + "\n"},
		{name: "type mismatch", input: "host ssh-rsa " + blob + "\n"},
		{name: "hashed", input: "|1|abc|def " + key.Type() + " " + blob + "\n"},
		{name: "wildcard", input: "*.example.com " + key.Type() + " " + blob + "\n"},
		{name: "negated", input: "!bad.example.com " + key.Type() + " " + blob + "\n"},
		{name: "empty host in list", input: "a.example.com, " + key.Type() + " " + blob + "\n"},
		{name: "invalid host", input: "bad host name " + key.Type() + " " + blob + "\n"},
		{name: "invalid port", input: "host:0 " + key.Type() + " " + blob + "\n"},
		{name: "long line", input: strings.Repeat("a", maxLineLen+1) + "\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store, _ := newTestStore(t)
			if _, err := store.Import(strings.NewReader(tt.input)); err == nil {
				t.Fatalf("Import() error = nil for %q", tt.input)
			}
			if len(store.Entries()) != 0 {
				t.Fatal("Import() partially committed entries")
			}
		})
	}
}

func TestStore_ImportTooManyKeysPerHost(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)

	// Repeating the same key is deduplicated, so generate distinct keys.
	var input strings.Builder
	for i := 0; i < maxKeysPerHost+1; i++ {
		distinct := newKey(t)
		input.WriteString(fmt.Sprintf("host %s %s\n", distinct.Type(), base64.StdEncoding.EncodeToString(distinct.Marshal()))) //nolint:staticcheck // Builder is clearer here.
	}

	if _, err := store.Import(strings.NewReader(input.String())); !errors.Is(err, ErrTooManyEntries) {
		t.Fatalf("Import() error = %v, want %v", err, ErrTooManyEntries)
	}
	if len(store.Entries()) != 0 {
		t.Fatal("Import() partially committed entries")
	}
}

func TestStore_ImportTooLarge(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	if _, err := store.Import(nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Import(nil) error = %v, want %v", err, ErrCorrupt)
	}

	large := bytes.Repeat([]byte{'a'}, maxFileSize+1)
	if _, err := store.Import(bytes.NewReader(large)); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("Import() error = %v, want %v", err, ErrFileTooLarge)
	}
}

func TestNormalizeHostPort(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "example.com", want: "example.com"},
		{in: "example.com:22", want: "example.com"},
		{in: "EXAMPLE.com:22", want: "example.com"},
		{in: "example.com:2222", want: "example.com:2222"},
		{in: "  example.com:2222  ", want: "example.com:2222"},
		{in: "[::1]:22", want: "[::1]:22"},
		{in: "[::1]:2222", want: "[::1]:2222"},
		{in: "::1", want: "[::1]:22"},
		{in: "2001:db8::1:22", want: "[2001:db8::1:22]:22"},
		{in: "", wantErr: true},
		{in: "   ", wantErr: true},
		{in: "host:bad", wantErr: true},
		{in: "host:0", wantErr: true},
		{in: "host:65536", wantErr: true},
		{in: "[::1", wantErr: true},
		{in: "bad host", wantErr: true},
		{in: strings.Repeat("h", maxHostLen+1), wantErr: true},
	}

	for _, tt := range tests {
		got, err := NormalizeHostPort(tt.in)
		if tt.wantErr {
			if !errors.Is(err, ErrInvalidHost) {
				t.Fatalf("NormalizeHostPort(%q) error = %v, want %v", tt.in, err, ErrInvalidHost)
			}
			continue
		}
		if err != nil {
			t.Fatalf("NormalizeHostPort(%q) error = %v", tt.in, err)
		}
		if got != tt.want {
			t.Fatalf("NormalizeHostPort(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestOpen_Errors(t *testing.T) {
	t.Parallel()

	if _, err := Open(""); !errors.Is(err, ErrInvalidHost) {
		t.Fatalf("Open(empty) error = %v", err)
	}

	t.Run("directory", func(t *testing.T) {
		t.Parallel()

		if _, err := Open(t.TempDir()); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("Open(dir) error = %v, want %v", err, ErrCorrupt)
		}
	})

	t.Run("too large", func(t *testing.T) {
		t.Parallel()

		path := filepath.Join(t.TempDir(), "known_hosts")
		if err := os.WriteFile(path, make([]byte, maxFileSize+1), 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		if _, err := Open(path); !errors.Is(err, ErrFileTooLarge) {
			t.Fatalf("Open() error = %v, want %v", err, ErrFileTooLarge)
		}
	})

	t.Run("corrupt", func(t *testing.T) {
		t.Parallel()

		path := filepath.Join(t.TempDir(), "known_hosts")
		if err := os.WriteFile(path, []byte("broken line\n"), 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		if _, err := Open(path); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("Open() error = %v, want %v", err, ErrCorrupt)
		}
	})
}

func TestStore_WriteFailure(t *testing.T) {
	t.Parallel()

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	store := &Store{
		path:    filepath.Join(blocker, "known_hosts"),
		entries: make(map[string][]ssh.PublicKey),
	}

	if err := store.Set("host:22", newKey(t)); err == nil {
		t.Fatal("Set() error = nil")
	}
	if len(store.Entries()) != 0 {
		t.Fatal("Set() left an entry after a write failure")
	}

	oldKey := newKey(t)
	store.entries["old.example.com"] = []ssh.PublicKey{oldKey}
	if err := store.Set("old.example.com", newKey(t)); err == nil {
		t.Fatal("Set(replace) error = nil")
	}
	if keys := store.Lookup("old.example.com"); len(keys) != 1 || !bytes.Equal(keys[0].Marshal(), oldKey.Marshal()) {
		t.Fatal("Set() did not restore the previous key after a write failure")
	}
	if err := store.Delete("old.example.com"); err == nil {
		t.Fatal("Delete() error = nil")
	}
	if len(store.Lookup("old.example.com")) != 1 {
		t.Fatal("Delete() removed an entry after a write failure")
	}

	if _, err := store.Import(strings.NewReader(lineFor("new.example.com", newKey(t)))); err == nil {
		t.Fatal("Import() error = nil")
	}
	if len(store.Lookup("old.example.com")) != 1 {
		t.Fatal("Import() rolled back existing entries")
	}
	if len(store.Lookup("new.example.com")) != 0 {
		t.Fatal("Import() kept an entry after a write failure")
	}
}

func TestStore_RenameFailure(t *testing.T) {
	t.Parallel()

	target := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}

	store := &Store{path: target, entries: make(map[string][]ssh.PublicKey)}
	if err := store.Set("host:22", newKey(t)); err == nil {
		t.Fatal("Set() error = nil when the target is a directory")
	}
}

func TestStore_EntryLimits(t *testing.T) {
	t.Parallel()

	full := make(map[string][]ssh.PublicKey, maxEntries)
	for i := 0; i < maxEntries; i++ {
		full[fmt.Sprintf("host-%d", i)] = nil
	}

	store := &Store{path: filepath.Join(t.TempDir(), "known_hosts"), entries: full}
	if err := store.Set("new.example.com", newKey(t)); !errors.Is(err, ErrTooManyEntries) {
		t.Fatalf("Set() error = %v, want %v", err, ErrTooManyEntries)
	}
	if _, ok := store.entries["new.example.com"]; ok {
		t.Fatal("Set() kept an entry after hitting the limit")
	}

	store.path = filepath.Join(t.TempDir(), "other_hosts")
	if _, err := store.Import(strings.NewReader(lineFor("new.example.com", newKey(t)))); !errors.Is(err, ErrTooManyEntries) {
		t.Fatalf("Import() error = %v, want %v", err, ErrTooManyEntries)
	}
}

func TestStore_LookupInvalidHost(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	if keys := store.Lookup(""); keys != nil {
		t.Fatalf("Lookup(empty) = %v", keys)
	}
}

func TestStore_ImportConcurrent(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	keys := make([]ssh.PublicKey, 4)
	inputs := make([]string, 4)
	for i := range keys {
		keys[i] = newKey(t)
		inputs[i] = lineFor(fmt.Sprintf("host-%d.example.com", i), keys[i])
	}

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			if _, err := store.Import(strings.NewReader(inputs[worker])); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Import() error = %v", err)
	}
	if len(store.Entries()) != 4 {
		t.Fatalf("Entries() = %d, want 4", len(store.Entries()))
	}
}

func TestStore_ConcurrentWrites(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)

	const workers = 8
	keys := make([]ssh.PublicKey, workers)
	for i := range keys {
		keys[i] = newKey(t)
	}

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			if err := store.Set(fmt.Sprintf("host-%d:22", worker), keys[worker]); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("Set() error = %v", err)
	}
	if len(store.Entries()) != workers {
		t.Fatalf("Entries() = %d, want %d", len(store.Entries()), workers)
	}
}
