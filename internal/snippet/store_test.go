package snippet

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config", "snippets.json")
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	return store, path
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil { //nolint:gosec // Test-controlled path.
		t.Fatalf("WriteFile() error = %v", err)
	}
}

func TestNewStore_InvalidPath(t *testing.T) {
	t.Parallel()

	if _, err := NewStore("  "); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("NewStore(empty) error = %v, want %v", err, ErrInvalidPath)
	}
}

func TestStore_CreateAssignsIDAndPersists(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)

	created, err := store.Create(Snippet{Name: "Disk usage", Body: "df -h"})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == "" {
		t.Fatal("Create() did not assign an ID")
	}
	if created.Scope != ScopeGlobal {
		t.Fatalf("Scope = %q, want %q", created.Scope, ScopeGlobal)
	}
	if created.CreatedAt == 0 || created.UpdatedAt == 0 {
		t.Fatalf("timestamps not set: %+v", created)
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

	reloaded, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	items, err := reloaded.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(items) != 1 || items[0].ID != created.ID || items[0].Body != "df -h" {
		t.Fatalf("List() = %+v, want the created snippet", items)
	}
}

func TestStore_ListSortedByOrderThenName(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	for _, name := range []string{"zeta", "alpha", "beta"} {
		if _, err := store.Create(Snippet{Name: name, Body: "true"}); err != nil {
			t.Fatalf("Create(%q) error = %v", name, err)
		}
	}

	items, err := store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	got := []string{items[0].Name, items[1].Name, items[2].Name}
	want := []string{"zeta", "alpha", "beta"} // creation order via Order field
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("List() order = %v, want %v", got, want)
		}
	}
}

func TestStore_GetNotFound(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	if _, err := store.Get("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get() error = %v, want %v", err, ErrNotFound)
	}
}

func TestStore_UpdatePreservesLifecycleFields(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	created, err := store.Create(Snippet{Name: "one", Body: "true"})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := store.RecordUse(created.ID); err != nil {
		t.Fatalf("RecordUse() error = %v", err)
	}

	created.Name = "two"
	created.UseCount = 99 // must be ignored by Update
	updated, err := store.Update(created)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Name != "two" {
		t.Fatalf("Name = %q, want %q", updated.Name, "two")
	}
	if updated.UseCount != 1 {
		t.Fatalf("UseCount = %d, want 1 (preserved)", updated.UseCount)
	}
	if updated.CreatedAt != created.CreatedAt {
		t.Fatalf("CreatedAt changed: %d -> %d", created.CreatedAt, updated.CreatedAt)
	}
	if updated.UpdatedAt < created.CreatedAt {
		t.Fatalf("UpdatedAt = %d, want >= CreatedAt %d", updated.UpdatedAt, created.CreatedAt)
	}
}

func TestStore_UpdateNotFound(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	if _, err := store.Update(Snippet{ID: "missing", Name: "x", Body: "y"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update() error = %v, want %v", err, ErrNotFound)
	}
}

func TestStore_Delete(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	created, err := store.Create(Snippet{Name: "one", Body: "true"})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := store.Delete(created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := store.Get(created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get() after Delete() error = %v, want %v", err, ErrNotFound)
	}
	if err := store.Delete(created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Delete() error = %v, want %v", err, ErrNotFound)
	}
}

func TestStore_RecordUse(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	created, _ := store.Create(Snippet{Name: "one", Body: "true"})
	for i := 0; i < 3; i++ {
		if err := store.RecordUse(created.ID); err != nil {
			t.Fatalf("RecordUse() error = %v", err)
		}
	}
	got, err := store.Get(created.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.UseCount != 3 {
		t.Fatalf("UseCount = %d, want 3", got.UseCount)
	}
}

func TestStore_Reorder(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	a, _ := store.Create(Snippet{Name: "a", Body: "true"})
	b, _ := store.Create(Snippet{Name: "b", Body: "true"})
	c, _ := store.Create(Snippet{Name: "c", Body: "true"})

	if err := store.Reorder([]string{c.ID, a.ID, b.ID}); err != nil {
		t.Fatalf("Reorder() error = %v", err)
	}
	items, err := store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	want := []string{"c", "a", "b"}
	for i, item := range items {
		if item.Name != want[i] {
			t.Fatalf("List()[%d] = %q, want %q", i, item.Name, want[i])
		}
	}
}

func TestStore_TooManySnippets(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	entries := make([]string, 0, MaxSnippets)
	for i := 0; i < MaxSnippets; i++ {
		entries = append(entries,
			`{"id":"id-`+strconv.Itoa(i)+`","name":"s","body":"true","scope":"global"}`)
	}
	doc := `{"version":1,"snippets":[` + strings.Join(entries, ",") + `]}`
	writeTestFile(t, path, []byte(doc))

	if _, err := store.Create(Snippet{Name: "overflow", Body: "true"}); !errors.Is(err, ErrTooManySnippets) {
		t.Fatalf("Create() error = %v, want %v", err, ErrTooManySnippets)
	}
}

func TestStore_ValidationRejectsBadInput(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	cases := []struct {
		name  string
		input Snippet
	}{
		{"empty name", Snippet{Body: "true"}},
		{"empty body", Snippet{Name: "x"}},
		{"blank body", Snippet{Name: "x", Body: "   "}},
		{"unknown scope", Snippet{Name: "x", Body: "true", Scope: "cluster"}},
		{"tag scope without ref", Snippet{Name: "x", Body: "true", Scope: ScopeTag}},
		{"host scope without ref", Snippet{Name: "x", Body: "true", Scope: ScopeHost}},
		{"sensitive", Snippet{Name: "x", Body: "true", Sensitive: true}},
		{"bad var name", Snippet{Name: "x", Body: "${1bad}", Variables: []Var{{Name: "1bad"}}}},
		{"duplicate var", Snippet{Name: "x", Body: "${a}", Variables: []Var{{Name: "a"}, {Name: "a"}}}},
		{"long name", Snippet{Name: strings.Repeat("n", MaxName+1), Body: "true"}},
		{"long body", Snippet{Name: "x", Body: strings.Repeat("b", MaxBody+1)}},
		{"too many vars", Snippet{Name: "x", Body: "true", Variables: manyVars(MaxVariables + 1)}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := store.Create(tc.input); !errors.Is(err, ErrInvalidSnippet) {
				t.Fatalf("Create(%s) error = %v, want %v", tc.name, err, ErrInvalidSnippet)
			}
		})
	}
}

func manyVars(n int) []Var {
	vars := make([]Var, 0, n)
	for i := 0; i < n; i++ {
		vars = append(vars, Var{Name: "v" + strconv.Itoa(i)})
	}
	return vars
}

func TestStore_Normalization(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	created, err := store.Create(Snippet{
		Name:      "  Trim me  ",
		Body:      "echo hi",
		Scope:     ScopeTag,
		ScopeRef:  "  prod  ",
		Tags:      []string{" prod ", "PROD", "web"},
		Variables: []Var{{Name: " host ", Default: "localhost"}},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.Name != "Trim me" {
		t.Fatalf("Name = %q, want trimmed", created.Name)
	}
	if created.ScopeRef != "prod" {
		t.Fatalf("ScopeRef = %q, want trimmed", created.ScopeRef)
	}
	if len(created.Tags) != 2 || created.Tags[0] != "prod" || created.Tags[1] != "web" {
		t.Fatalf("Tags = %v, want deduped [prod web]", created.Tags)
	}
	if created.Variables[0].Name != "host" {
		t.Fatalf("variable name = %q, want trimmed", created.Variables[0].Name)
	}
}

func TestStore_CorruptFileRecovered(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	writeTestFile(t, path, []byte(`{not json`))

	items, err := store.List()
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("List() error = %v, want %v", err, ErrCorrupt)
	}
	if len(items) != 0 {
		t.Fatalf("List() = %v, want empty after recovery", items)
	}
	if _, statErr := os.Stat(path + ".bak"); statErr != nil {
		t.Fatalf("backup file missing: %v", statErr)
	}

	// After recovery the store works again.
	if _, err := store.Create(Snippet{Name: "fresh", Body: "true"}); err != nil {
		t.Fatalf("Create() after recovery error = %v", err)
	}
}

func TestStore_UnsupportedSchema(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	writeTestFile(t, path, []byte(`{"version":999,"snippets":[]}`))

	if _, err := store.List(); !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("List() error = %v, want %v", err, ErrUnsupportedSchema)
	}
}

func TestStore_RoundTripKeepsVariables(t *testing.T) {
	t.Parallel()

	store, path := newTestStore(t)
	created, err := store.Create(Snippet{
		Name:        "deploy",
		Description: "deploy the app",
		Body:        "kubectl rollout restart deploy/${app:-web}",
		Variables:   []Var{{Name: "app", Default: "web", Options: []string{"web", "api"}, Required: true}},
		Group:       "k8s",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	reloaded, _ := NewStore(path)
	got, err := reloaded.Get(created.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Body != created.Body || got.Group != "k8s" || len(got.Variables) != 1 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	if got.Variables[0].Default != "web" || !got.Variables[0].Required || len(got.Variables[0].Options) != 2 {
		t.Fatalf("variable mismatch: %+v", got.Variables[0])
	}

	// #nosec G304 -- path is a t.TempDir() file owned by this test.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("stored document is not valid JSON: %v", err)
	}
	if raw["version"] == nil {
		t.Fatalf("stored document missing version: %s", data)
	}
}

func TestStore_ExportImportRoundTrip(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	created, err := store.Create(Snippet{
		Name:      "deploy",
		Body:      "kubectl rollout restart deploy/${app:-web}",
		Variables: []Var{{Name: "app", Default: "web"}},
		Group:     "k8s",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	data, err := store.Export()
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}

	target, _ := newTestStore(t)
	result, err := target.Import(data)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Added != 1 || result.Replaced != 0 {
		t.Fatalf("Import() result = %+v, want added 1 replaced 0", result)
	}

	got, err := target.Get(created.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Body != created.Body || got.Name != "deploy" || got.Group != "k8s" || len(got.Variables) != 1 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
}

func TestStore_ImportReplacesByIDAndAppends(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	existing, err := store.Create(Snippet{Name: "old", Body: "true"})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	doc := `{"version":1,"snippets":[` +
		`{"id":"` + existing.ID + `","name":"updated","body":"echo hi","scope":"global"},` +
		`{"id":"brand-new","name":"added","body":"true","scope":"global"}]}`
	result, err := store.Import([]byte(doc))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Replaced != 1 || result.Added != 1 {
		t.Fatalf("Import() result = %+v, want replaced 1 added 1", result)
	}

	items, err := store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("List() = %d items, want 2", len(items))
	}
	got, err := store.Get(existing.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Name != "updated" || got.Body != "echo hi" {
		t.Fatalf("replaced snippet = %+v, want updated body", got)
	}
}

func TestStore_ImportAssignsIDWhenMissing(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	doc := `{"version":1,"snippets":[{"name":"no-id","body":"true","scope":"global"}]}`
	result, err := store.Import([]byte(doc))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Added != 1 {
		t.Fatalf("Import() result = %+v, want added 1", result)
	}
	items, err := store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(items) != 1 || items[0].ID == "" {
		t.Fatalf("imported snippet missing id: %+v", items)
	}
}

func TestStore_ImportRejectsInvalidAndLeavesStoreUntouched(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	if _, err := store.Create(Snippet{Name: "keep", Body: "true"}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	cases := []struct {
		name string
		doc  string
		want error
	}{
		{"empty name", `{"version":1,"snippets":[{"id":"x","name":"","body":"true","scope":"global"}]}`, ErrInvalidSnippet},
		{"sensitive", `{"version":1,"snippets":[{"id":"x","name":"s","body":"true","scope":"global","sensitive":true}]}`, ErrInvalidSnippet},
		{"duplicate id", `{"version":1,"snippets":[{"id":"dup","name":"a","body":"true","scope":"global"},{"id":"dup","name":"b","body":"true","scope":"global"}]}`, ErrDuplicateID},
		{"unsupported schema", `{"version":99,"snippets":[]}`, ErrUnsupportedSchema},
		{"corrupt", `{not json`, ErrCorrupt},
		{"trailing data", `{"version":1,"snippets":[]} extra`, ErrCorrupt},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := store.Import([]byte(tc.doc)); !errors.Is(err, tc.want) {
				t.Fatalf("Import(%s) error = %v, want %v", tc.name, err, tc.want)
			}
		})
	}

	items, err := store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(items) != 1 || items[0].Name != "keep" {
		t.Fatalf("store mutated after failed import: %+v", items)
	}
}

func TestStore_ImportTooManySnippets(t *testing.T) {
	t.Parallel()

	store, _ := newTestStore(t)
	entries := make([]string, 0, MaxSnippets+1)
	for i := 0; i < MaxSnippets+1; i++ {
		entries = append(entries,
			`{"id":"id-`+strconv.Itoa(i)+`","name":"s","body":"true","scope":"global"}`)
	}
	doc := `{"version":1,"snippets":[` + strings.Join(entries, ",") + `]}`

	if _, err := store.Import([]byte(doc)); !errors.Is(err, ErrTooManySnippets) {
		t.Fatalf("Import() error = %v, want %v", err, ErrTooManySnippets)
	}
}
