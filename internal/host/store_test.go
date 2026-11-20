package host

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

	s, err := New(v)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	t.Cleanup(v.Lock)

	return s, v
}

func TestNew_NilVault(t *testing.T) {
	t.Parallel()

	if _, err := New(nil); !errors.Is(err, ErrNilVault) {
		t.Fatalf("New(nil) error = %v, want %v", err, ErrNilVault)
	}
}

func TestStore_CreateAndGet(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	h := Host{
		Name:          "Production",
		Addr:          "prod.example.com",
		User:          "deploy",
		AuthID:        "cred-1",
		JumpIDs:       []string{"jump-1"},
		Tags:          []string{"web", "prod"},
		Group:         "Prod",
		Color:         "#ff0000",
		StartDir:      "/srv/app",
		KeepAlive:     45 * time.Second,
		DialTimeout:   15 * time.Second,
		AgentForward:  true,
		HostKeyPolicy: HostKeyStrict,
		AlgoOverrides: []string{"ssh-ed25519"},
		Protected:     true,
	}
	created, err := s.Create(ctx, h)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if len(created.ID) != 32 {
		t.Fatalf("Create() ID = %q, want generated 32-character ID", created.ID)
	}
	if created.Port != DefaultPort || created.HostKeyPolicy != HostKeyStrict {
		t.Fatalf("Create() defaults = %+v", created)
	}

	got, err := s.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.ID != created.ID || got.Name != h.Name || got.Addr != h.Addr || got.User != h.User {
		t.Fatalf("Get() = %+v, want %+v", got, created)
	}
	if got.KeepAlive != h.KeepAlive || got.DialTimeout != h.DialTimeout {
		t.Fatalf("Get() durations = %v/%v", got.KeepAlive, got.DialTimeout)
	}
	if !got.Protected || !got.AgentForward {
		t.Fatal("Get() lost boolean fields")
	}

	if _, err := s.Get(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(missing) error = %v, want %v", err, ErrNotFound)
	}
	if _, err := s.Get(ctx, " "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Get(empty) error = %v, want %v", err, ErrInvalid)
	}
}

func TestStore_CreateWithProvidedID(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	h := validHost()
	created, err := s.Create(ctx, h)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID != h.ID {
		t.Fatalf("Create() ID = %q, want %q", created.ID, h.ID)
	}
	if _, err := s.Create(ctx, h); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Create(duplicate) error = %v, want %v", err, ErrInvalid)
	}

	bad := validHost()
	bad.ID = "bad id"
	if _, err := s.Create(ctx, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Create(bad id) error = %v, want %v", err, ErrInvalid)
	}
}

func TestStore_ListSortsHosts(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	for i, name := range []string{"beta", "Alpha", "alpha", "Zulu"} {
		h := validHost()
		h.ID = ""
		h.Name = name
		h.Addr = fmt.Sprintf("%s-%d.example.com", strings.ToLower(name), i)
		if _, err := s.Create(ctx, h); err != nil {
			t.Fatalf("Create(%q) error = %v", name, err)
		}
	}

	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	names := make([]string, len(list))
	for i, h := range list {
		names[i] = h.Name
	}
	if strings.Join(names, ",") != "Alpha,alpha,beta,Zulu" {
		t.Fatalf("List() names = %v", names)
	}
}

func TestStore_Update(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	created, err := s.Create(ctx, validHost())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	created.Name = "Production DB"
	created.Addr = "db.example.com"
	created.Port = 2222
	created.Tags = []string{"db"}
	updated, err := s.Update(ctx, created)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Port != 2222 || updated.Name != "Production DB" {
		t.Fatalf("Update() = %+v", updated)
	}

	got, err := s.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Addr != "db.example.com" || len(got.Tags) != 1 {
		t.Fatalf("Get() after update = %+v", got)
	}

	missing := validHost()
	missing.ID = "missing"
	if _, err := s.Update(ctx, missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(missing) error = %v, want %v", err, ErrNotFound)
	}

	invalid := got
	invalid.Name = ""
	if _, err := s.Update(ctx, invalid); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Update(invalid) error = %v, want %v", err, ErrInvalid)
	}
	if unchanged, err := s.Get(ctx, created.ID); err != nil || unchanged.Name != "Production DB" {
		t.Fatalf("host changed after invalid update: %+v, %v", unchanged, err)
	}
}

func TestStore_Delete(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	created, err := s.Create(ctx, validHost())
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
	if err := s.Delete(ctx, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Delete(empty) error = %v, want %v", err, ErrInvalid)
	}
}

func TestStore_Search(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	hosts := []Host{
		{Name: "Web One", Addr: "web1.example.com", User: "alice", Group: "Prod", Tags: []string{"web", "edge"}},
		{Name: "Web Two", Addr: "web2.example.com", User: "bob", Group: "Staging", Tags: []string{"web"}},
		{Name: "Database", Addr: "db.example.com", Port: 5432, User: "carol", Group: "Prod", Tags: []string{"db", "edge"}},
	}
	for _, h := range hosts {
		h := h
		if _, err := s.Create(ctx, h); err != nil {
			t.Fatalf("Create(%q) error = %v", h.Name, err)
		}
	}

	tests := []struct {
		name   string
		filter Filter
		want   []string
	}{
		{name: "all", filter: Filter{}, want: []string{"Database", "Web One", "Web Two"}},
		{name: "query name", filter: Filter{Query: "web"}, want: []string{"Web One", "Web Two"}},
		{name: "query user", filter: Filter{Query: "CAROL"}, want: []string{"Database"}},
		{name: "query address", filter: Filter{Query: "db.example"}, want: []string{"Database"}},
		{name: "query address and port", filter: Filter{Query: "db.example.com:5432"}, want: []string{"Database"}},
		{name: "query tag", filter: Filter{Query: "edge"}, want: []string{"Database", "Web One"}},
		{name: "group", filter: Filter{Group: "prod"}, want: []string{"Database", "Web One"}},
		{name: "tags all", filter: Filter{Tags: []string{"web", "EDGE"}}, want: []string{"Web One"}},
		{name: "combined", filter: Filter{Query: "web", Group: "staging"}, want: []string{"Web Two"}},
		{name: "no match", filter: Filter{Query: "nothing"}, want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := s.Search(ctx, tt.filter)
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			names := make([]string, len(got))
			for i, h := range got {
				names[i] = h.Name
			}
			if strings.Join(names, ",") != strings.Join(tt.want, ",") {
				t.Fatalf("Search() = %v, want %v", names, tt.want)
			}
		})
	}
}

func TestStore_GroupsAndTags(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	hosts := []Host{
		{Name: "a", Addr: "a", Group: "Prod", Tags: []string{"Web", "db"}},
		{Name: "b", Addr: "b", Group: "prod", Tags: []string{"web", "Edge"}},
		{Name: "c", Addr: "c", Group: "", Tags: nil},
		{Name: "d", Addr: "d", Group: "Dev", Tags: []string{"db"}},
	}
	for _, h := range hosts {
		h := h
		if _, err := s.Create(ctx, h); err != nil {
			t.Fatalf("Create(%q) error = %v", h.Name, err)
		}
	}

	groups, err := s.Groups(ctx)
	if err != nil {
		t.Fatalf("Groups() error = %v", err)
	}
	if strings.Join(groups, ",") != "Dev,Prod" {
		t.Fatalf("Groups() = %v, want [Dev Prod]", groups)
	}

	tags, err := s.Tags(ctx)
	if err != nil {
		t.Fatalf("Tags() error = %v", err)
	}
	if strings.Join(tags, ",") != "db,Edge,Web" {
		t.Fatalf("Tags() = %v, want [db Edge Web]", tags)
	}
}

func TestStore_PersistenceAcrossLock(t *testing.T) {
	t.Parallel()

	s, v := newTestStore(t)
	ctx := context.Background()

	created, err := s.Create(ctx, validHost())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	v.Lock()
	if _, err := s.List(ctx); !errors.Is(err, vault.ErrLocked) {
		t.Fatalf("List(locked) error = %v, want %v", err, vault.ErrLocked)
	}
	if _, err := s.Create(ctx, validHost()); !errors.Is(err, vault.ErrLocked) {
		t.Fatalf("Create(locked) error = %v, want %v", err, vault.ErrLocked)
	}

	if err := v.Unlock(ctx, "password"); err != nil {
		t.Fatalf("Unlock() error = %v", err)
	}
	got, err := s.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get() after unlock error = %v", err)
	}
	if got.Name != created.Name {
		t.Fatalf("Get() = %+v, want %+v", got, created)
	}
}

func TestStore_ContextCancellation(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := s.Create(ctx, validHost()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := s.Update(ctx, validHost()); !errors.Is(err, context.Canceled) {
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
	if _, err := s.Search(ctx, Filter{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Search() error = %v", err)
	}
	if _, err := s.Groups(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Groups() error = %v", err)
	}
	if _, err := s.Tags(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Tags() error = %v", err)
	}
}

func TestStore_UnsupportedSchema(t *testing.T) {
	t.Parallel()

	s, v := newTestStore(t)
	ctx := context.Background()

	if err := v.Update(ctx, func(tx vault.Tx) error {
		return tx.Put(hostBucket, hostSet{Version: schemaVersion + 1})
	}); err != nil {
		t.Fatalf("write schema error = %v", err)
	}

	if _, err := s.List(ctx); !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("List() error = %v, want %v", err, ErrUnsupportedSchema)
	}
}

func TestStore_TooManyHostsOnRead(t *testing.T) {
	t.Parallel()

	s, v := newTestStore(t)
	ctx := context.Background()

	hosts := make([]Host, maxHosts+1)
	for i := range hosts {
		hosts[i] = Host{ID: fmt.Sprintf("h-%d", i), Name: "h", Addr: "a", Port: 22}
	}
	if err := v.Update(ctx, func(tx vault.Tx) error {
		return tx.Put(hostBucket, hostSet{Version: schemaVersion, Hosts: hosts})
	}); err != nil {
		t.Fatalf("write hosts error = %v", err)
	}

	if _, err := s.List(ctx); !errors.Is(err, ErrTooManyHosts) {
		t.Fatalf("List() error = %v, want %v", err, ErrTooManyHosts)
	}
}

func TestStore_ConcurrentCreates(t *testing.T) {
	t.Parallel()

	s, _ := newTestStore(t)
	ctx := context.Background()

	const workers = 8
	const perWorker = 5

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	ids := make(chan string, workers*perWorker)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				h := validHost()
				h.ID = ""
				h.Name = fmt.Sprintf("host-%d-%d", worker, j)
				created, err := s.Create(ctx, h)
				if err != nil {
					errs <- err
					return
				}
				ids <- created.ID
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	close(ids)

	for err := range errs {
		t.Fatalf("Create() error = %v", err)
	}

	seen := make(map[string]struct{}, workers*perWorker)
	for id := range ids {
		if _, ok := seen[id]; ok {
			t.Fatalf("duplicate ID %q", id)
		}
		seen[id] = struct{}{}
	}

	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(list) != workers*perWorker {
		t.Fatalf("List() = %d hosts, want %d", len(list), workers*perWorker)
	}
}
