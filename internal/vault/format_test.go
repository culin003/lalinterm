package vault

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseFile_TableDriven(t *testing.T) {
	t.Parallel()

	params := KDFParams{Time: 1, Memory: 1024, Threads: 1}
	header := encodeHeader(fileHeader{
		Version: formatVersion,
		KDF:     kdfArgon2id,
		Params:  params,
	})
	valid := append(header, make([]byte, tagSize)...)

	tests := []struct {
		name    string
		mutate  func([]byte) []byte
		wantErr error
	}{
		{
			name:    "too short",
			mutate:  func([]byte) []byte { return valid[:10] },
			wantErr: ErrCorrupt,
		},
		{
			name: "bad magic",
			mutate: func(data []byte) []byte {
				data[0] = 'X'
				return data
			},
			wantErr: ErrCorrupt,
		},
		{
			name: "unsupported version",
			mutate: func(data []byte) []byte {
				binary.BigEndian.PutUint16(data[8:10], 99)
				return data
			},
			wantErr: ErrUnsupportedVersion,
		},
		{
			name: "unsupported kdf",
			mutate: func(data []byte) []byte {
				data[10] = 2
				return data
			},
			wantErr: ErrUnsupportedVersion,
		},
		{
			name: "invalid kdf params",
			mutate: func(data []byte) []byte {
				binary.BigEndian.PutUint32(data[11:15], 0)
				return data
			},
			wantErr: ErrCorrupt,
		},
		{
			name:   "valid",
			mutate: func(data []byte) []byte { return data },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data := tt.mutate(bytes.Clone(valid))
			h, payload, err := parseFile(data)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("parseFile() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseFile() error = %v", err)
			}
			if h.Version != formatVersion || len(payload) != tagSize {
				t.Fatalf("parseFile() = %+v, payload %d", h, len(payload))
			}
		})
	}
}

func TestHeaderRoundTrip(t *testing.T) {
	t.Parallel()

	want := fileHeader{
		Version: formatVersion,
		KDF:     kdfArgon2id,
		Params:  KDFParams{Time: 2, Memory: 32 * 1024, Threads: 3},
		Salt:    [saltSize]byte{1, 2, 3},
		ID:      [vaultIDSize]byte{4, 5, 6},
		WrapNonce: [nonceSize]byte{
			7, 8, 9,
		},
		WrappedDEK: [wrappedDEKSize]byte{10, 11, 12},
		PayloadNonce: [nonceSize]byte{
			13, 14, 15,
		},
	}

	got, payload, err := parseFile(encodeFile(want, []byte("payload-payload-payload")))
	if err != nil {
		t.Fatalf("parseFile() error = %v", err)
	}
	if got != want {
		t.Fatalf("parseFile() = %+v, want %+v", got, want)
	}
	if string(payload) != "payload-payload-payload" {
		t.Fatalf("payload = %q", payload)
	}
}

func TestSealAndOpenDocumentErrors(t *testing.T) {
	t.Parallel()

	dek := bytes.Repeat([]byte{1}, keySize)
	var nonce [nonceSize]byte //nolint:gosec // Deterministic nonce is intentional in this negative test.

	if _, err := sealWithKey(nil, nonce, []byte("data"), payloadAD); err == nil { //nolint:gosec // Negative test for an invalid key.
		t.Fatal("sealWithKey() with bad key error = nil")
	}
	if _, err := openWithKey(nil, nonce, []byte("data"), payloadAD); err == nil {
		t.Fatal("openWithKey() with bad key error = nil")
	}

	badDoc := &document{
		Version: documentVersion,
		Buckets: map[string]json.RawMessage{"bad": json.RawMessage("{")},
	}
	if _, _, err := sealDocument(dek, badDoc); err == nil {
		t.Fatal("sealDocument() with invalid raw JSON error = nil")
	}

	encrypted, err := sealWithKey(dek, nonce, []byte("{"), payloadAD)
	if err != nil {
		t.Fatalf("sealWithKey() error = %v", err)
	}
	if _, err := openDocument(dek, nonce, encrypted); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("openDocument(invalid json) error = %v, want %v", err, ErrCorrupt)
	}

	encrypted, err = sealWithKey(dek, nonce, []byte(`{"version":99}`), payloadAD)
	if err != nil {
		t.Fatalf("sealWithKey() error = %v", err)
	}
	if _, err := openDocument(dek, nonce, encrypted); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("openDocument(version) error = %v, want %v", err, ErrUnsupportedVersion)
	}

	encrypted, err = sealWithKey(dek, nonce, []byte(`{"version":1}`), payloadAD)
	if err != nil {
		t.Fatalf("sealWithKey() error = %v", err)
	}
	doc, err := openDocument(dek, nonce, encrypted)
	if err != nil {
		t.Fatalf("openDocument() error = %v", err)
	}
	if doc.Buckets == nil {
		t.Fatal("openDocument() left Buckets nil")
	}
}

func TestReadFileLimited(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "data")
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	got, err := readFileLimited(path, 10)
	if err != nil {
		t.Fatalf("readFileLimited() error = %v", err)
	}
	if string(got) != "0123456789" {
		t.Fatalf("readFileLimited() = %q", got)
	}

	if _, err := readFileLimited(path, 5); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("readFileLimited(limit 5) error = %v, want %v", err, ErrFileTooLarge)
	}
	if _, err := readFileLimited(dir, 1024); err == nil {
		t.Fatal("readFileLimited(directory) error = nil")
	}
	if _, err := readFileLimited(filepath.Join(dir, "missing"), 1024); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("readFileLimited(missing) error = %v", err)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "vault.bin")

	if err := writeFileAtomic(path, []byte("one"), false); err != nil {
		t.Fatalf("writeFileAtomic() error = %v", err)
	}
	if err := writeFileAtomic(path, []byte("two"), true); err != nil {
		t.Fatalf("writeFileAtomic(backup) error = %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "two" { //nolint:gosec // Test-controlled temporary path.
		t.Fatalf("main = %q, err = %v", got, err)
	}
	if got, err := os.ReadFile(path + ".bak"); err != nil || string(got) != "one" { //nolint:gosec // Test-controlled temporary path.
		t.Fatalf("backup = %q, err = %v", got, err)
	}

	notDir := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := writeFileAtomic(filepath.Join(notDir, "vault.bin"), []byte("x"), false); err == nil {
		t.Fatal("writeFileAtomic(under file) error = nil")
	}

	// A non-empty backup directory cannot be removed, so rotation must fail.
	if err := os.Remove(path + ".bak"); err != nil {
		t.Fatalf("Remove(backup) error = %v", err)
	}
	if err := os.MkdirAll(path+".bak", 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(path+".bak", "child"), []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := writeFileAtomic(path, []byte("three"), true); err == nil {
		t.Fatal("writeFileAtomic(non-empty backup) error = nil")
	}
}

func TestWriteFileAtomicRenameFailure(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "target")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "child"), []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := writeFileAtomic(path, []byte("data"), false); err == nil {
		t.Fatal("writeFileAtomic(non-empty dir target) error = nil")
	}
}

func TestCloneDocumentNil(t *testing.T) {
	t.Parallel()

	doc := cloneDocument(nil)
	if doc == nil || doc.Buckets == nil || doc.Version != documentVersion {
		t.Fatalf("cloneDocument(nil) = %+v", doc)
	}
}

func TestTransactionJSONErrors(t *testing.T) {
	t.Parallel()

	tx := newTransaction(newDocument())
	if err := tx.Put("bad", func() {}); err == nil {
		t.Fatal("Put(func) error = nil")
	}

	tx.doc.Buckets["bad"] = json.RawMessage("{")
	var value string
	if err := tx.Get("bad", &value); err == nil {
		t.Fatal("Get(invalid json) error = nil")
	}
}

func TestNormalizeLoadError(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("boom")
	tests := []struct {
		name string
		err  error
		want error
	}{
		{name: "nil", err: nil, want: ErrCorrupt},
		{name: "not exist", err: os.ErrNotExist, want: ErrNotInitialized},
		{name: "other", err: sentinel, want: sentinel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := normalizeLoadError(tt.err)
			if !errors.Is(got, tt.want) && got.Error() != tt.want.Error() {
				t.Fatalf("normalizeLoadError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSleepContext(t *testing.T) {
	t.Parallel()

	if err := sleepContext(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("sleepContext() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepContext(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("sleepContext(canceled) error = %v", err)
	}
}
