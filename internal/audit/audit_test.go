package audit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func newTestStore(t *testing.T, mutate func(*Options)) (*Store, string) {
	t.Helper()

	opts := Options{Path: filepath.Join(t.TempDir(), "config", "audit.bin")}
	if mutate != nil {
		mutate(&opts)
	}
	store, err := NewStore(opts)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	return store, opts.Path
}

func TestNewStore_Validation(t *testing.T) {
	t.Parallel()

	if _, err := NewStore(Options{}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("NewStore(empty) error = %v", err)
	}
	if _, err := NewStore(Options{Path: "audit.bin", MaxBytes: 1}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("NewStore(small) error = %v", err)
	}
	if _, err := NewStore(Options{Path: "audit.bin", MaxFiles: 99}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("NewStore(many files) error = %v", err)
	}
	store, path := newTestStore(t, nil)
	if store.Path() != path {
		t.Fatalf("Path() = %q", store.Path())
	}
}

func TestStore_AppendAndQuery(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	store, path := newTestStore(t, func(opts *Options) {
		opts.Now = func() time.Time { return now }
	})

	events := []Event{
		{Actor: ActorUser, Action: "connect", Host: "prod.example.com", Session: "s1", Result: "ok"},
		{Actor: ActorAI, Action: "tool_call", Host: "staging", Result: "denied", Approval: "confirm"},
		{Actor: ActorMCP, Action: "export", Host: "prod.example.com", Result: "ok"},
	}
	for _, event := range events {
		if err := store.Append(event); err != nil {
			t.Fatalf("Append() error = %v", err)
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %o, want 600", mode)
	}

	all, err := store.Query(Query{})
	if err != nil || len(all) != 3 {
		t.Fatalf("Query() = %+v, %v", all, err)
	}
	if !all[0].Time.Equal(now) {
		t.Fatalf("timestamp = %v", all[0].Time)
	}

	filtered, err := store.Query(Query{Host: "PROD.EXAMPLE.COM", Action: "connect", Limit: 2})
	if err != nil || len(filtered) != 1 || filtered[0].Actor != ActorUser {
		t.Fatalf("filtered = %+v, %v", filtered, err)
	}
	if got, err := store.Query(Query{From: now.Add(time.Hour)}); err != nil || len(got) != 0 {
		t.Fatalf("time filter = %+v, %v", got, err)
	}
	if got, err := store.Query(Query{Limit: 1}); err != nil || len(got) != 1 {
		t.Fatalf("limit = %+v, %v", got, err)
	}
	if _, err := store.Query(Query{Limit: 200_000}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Query(large limit) error = %v", err)
	}
}

func TestStore_Rotation(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t, func(opts *Options) {
		opts.MaxBytes = 1024
		opts.MaxFiles = 2
	})

	for i := 0; i < 20; i++ {
		event := Event{Actor: ActorUser, Action: "connect", Host: "h", Result: strings.Repeat("x", 32)}
		if err := store.Append(event); err != nil {
			t.Fatalf("Append(%d) error = %v", i, err)
		}
	}

	for _, suffix := range []string{"", ".1", ".2"} {
		if _, err := os.Stat(path + suffix); err != nil {
			t.Fatalf("stat(%s) error = %v", suffix, err)
		}
	}
	if _, err := os.Stat(path + ".3"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rotation exceeded MaxFiles")
	}

	all, err := store.Query(Query{Limit: 100})
	if err != nil || len(all) == 0 {
		t.Fatalf("Query after rotation = %+v, %v", all, err)
	}
}

func TestStore_ValidationAndCorruption(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t, nil)

	invalid := []Event{
		{Action: "x"},
		{Actor: "other", Action: "x"},
		{Actor: ActorUser, Action: ""},
		{Actor: ActorUser, Action: "x", Result: strings.Repeat("x", MaxFieldBytes+1)},
		{Actor: ActorUser, Action: "x", Result: "bad\nline"},
	}
	for i, event := range invalid {
		if err := store.Append(event); !errors.Is(err, ErrInvalidEvent) {
			t.Fatalf("Append(invalid %d) error = %v", i, err)
		}
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}

	// A record that parses as JSON but decodes to nothing valid must not
	// hide the events recorded before it: one bad line used to make Query
	// fail forever, so the audit log became unreadable.
	if err := store.Append(Event{Actor: ActorUser, Action: "connect", Result: "ok"}); err != nil {
		t.Fatalf("Append() error = %v", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // Test-owned path.
	if err != nil {
		t.Fatalf("OpenFile() error = %v", err)
	}
	if _, err := f.WriteString(`{"actor":"user","action":"bad","time":"zzz"}` + "\n"); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	_ = f.Close()

	events, err := store.Query(Query{})
	if err != nil {
		t.Fatalf("Query(corrupt record) error = %v", err)
	}
	if len(events) != 1 || events[0].Action != "connect" {
		t.Fatalf("Query() = %+v, want the intact event", events)
	}

	// A file that is corrupt from the first byte yields no events but must
	// still not fail the whole query.
	corrupt := filepath.Join(t.TempDir(), "config", "audit.bin")
	if err := os.MkdirAll(filepath.Dir(corrupt), 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(corrupt, []byte("{broken\n"), 0o600); err != nil { //nolint:gosec // Test-owned path.
		t.Fatalf("WriteFile() error = %v", err)
	}
	other, err := NewStore(Options{Path: corrupt})
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	if events, err := other.Query(Query{}); err != nil || len(events) != 0 {
		t.Fatalf("Query(only corrupt) = %+v, %v; want no events and no error", events, err)
	}
}

func TestRedactAndHash(t *testing.T) {
	t.Parallel()

	input := "login failed password=supersecret token: abc123 api_key=xyz key-----BEGIN RSA PRIVATE KEY-----data-----END RSA PRIVATE KEY-----" //nolint:gosec // Test fixture for redaction.
	redacted := Redact(input)
	for _, secret := range []string{"supersecret", "abc123", "xyz"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("Redact() leaked %q: %q", secret, redacted)
		}
	}
	if !strings.Contains(redacted, "[redacted]") {
		t.Fatalf("Redact() = %q", redacted)
	}
	hashA := HashParams([]byte("a"))
	if hashA != HashParams([]byte("a")) || hashA == HashParams([]byte("b")) {
		t.Fatal("HashParams() is not stable and unique")
	}
}

func TestRedactPEMPrivateKey(t *testing.T) {
	t.Parallel()

	// Realistic PEM body: base64 lines, "=" padding at the very end, no ":"
	// anywhere — exactly the shape that defeated the old separator-based
	// redaction.
	input := "host key accepted\n" +
		"-----BEGIN RSA PRIVATE KEY-----\n" +
		"MIIEpAIBAAKCAQEAyFakeBase64BodyForRedactionTest000000000000000000\n" +
		"0000000000000000000000000000000000000000000000000000000000000000\n" +
		"00000000000000000000000000000000000000000000000000000000000000==\n" +
		"-----END RSA PRIVATE KEY-----\n" //nolint:gosec // Test fixture for redaction.

	redacted := Redact(input)
	for _, secret := range []string{"MIIEpAIBAAKCAQEAyFake", "00000000000000000000"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("Redact() leaked PEM body %q: %q", secret, redacted)
		}
	}
	if !strings.Contains(redacted, "host key accepted") {
		t.Fatalf("Redact() removed surrounding text: %q", redacted)
	}
	if !strings.Contains(redacted, "[redacted]") {
		t.Fatalf("Redact() = %q", redacted)
	}
}

func TestExport(t *testing.T) {
	t.Parallel()

	events := []Event{{Actor: ActorUser, Action: "connect", Result: "password=hunter2"}}
	jsonData, err := Export(events, "json")
	if err != nil {
		t.Fatalf("Export(json) error = %v", err)
	}
	if strings.Contains(string(jsonData), "hunter2") {
		t.Fatalf("json export leaked secret: %s", jsonData)
	}
	var decoded []Event
	if err := json.Unmarshal(jsonData, &decoded); err != nil || len(decoded) != 1 {
		t.Fatalf("json decode error = %v", err)
	}

	csvData, err := Export(events, "CSV")
	if err != nil || !strings.Contains(string(csvData), "connect") {
		t.Fatalf("csv export = %q, %v", csvData, err)
	}
	if _, err := Export(events, "xml"); err == nil {
		t.Fatal("Export(xml) error = nil")
	}
}
