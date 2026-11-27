package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cooper/lalinterm/internal/settings"
)

func TestLoadBehaviorFallsBackToDefaults(t *testing.T) {
	t.Parallel()

	def := settings.Default().Behavior
	if got := loadBehavior(""); got != def {
		t.Fatalf("loadBehavior(\"\") = %+v, want defaults %+v", got, def)
	}

	dir := t.TempDir()
	if got := loadBehavior(dir); got != def {
		t.Fatalf("loadBehavior(empty dir) = %+v, want defaults %+v", got, def)
	}

	corrupt := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(corrupt, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write corrupt settings: %v", err)
	}
	if got := loadBehavior(filepath.Dir(corrupt)); got != def {
		t.Fatalf("loadBehavior(corrupt) = %+v, want defaults %+v", got, def)
	}
}

func TestLoadBehaviorReadsPersistedValues(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store, err := settings.NewStore(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	want := settings.Default()
	want.Behavior.SFTPConcurrency = 6
	want.Behavior.CommandTimeoutSec = 120
	want.Behavior.BroadcastConcurrency = 7
	if err := store.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got := loadBehavior(dir)
	if got.SFTPConcurrency != 6 || got.CommandTimeoutSec != 120 || got.BroadcastConcurrency != 7 {
		t.Fatalf("loadBehavior() = %+v, want persisted values", got)
	}

	service := NewServiceWithOptions(ServiceOptions{Version: "v1", ConfigDir: dir})
	if got := service.behaviorSettings(); got.SFTPConcurrency != 6 {
		t.Fatalf("Service.behaviorSettings() = %+v", got)
	}
	rt := &appRuntime{configDir: dir}
	if got := rt.behaviorSettings(); got.CommandTimeoutSec != 120 {
		t.Fatalf("appRuntime.behaviorSettings() = %+v", got)
	}
}

func TestTransferConcurrencyClamps(t *testing.T) {
	t.Parallel()

	cases := []struct{ in, want int }{
		{-5, 1},
		{0, 1},
		{1, 1},
		{4, 4},
		{8, 8},
		{9, 8},
		{100, 8},
	}
	for _, c := range cases {
		if got := transferConcurrency(c.in); got != c.want {
			t.Fatalf("transferConcurrency(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestCommandTimeoutClamps(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in   int
		want time.Duration
	}{
		{-1, 30 * time.Second},
		{0, 30 * time.Second},
		{1, time.Second},
		{45, 45 * time.Second},
		{3600, 3600 * time.Second},
		{9999, 3600 * time.Second},
	}
	for _, c := range cases {
		if got := commandTimeout(c.in); got != c.want {
			t.Fatalf("commandTimeout(%d) = %v, want %v", c.in, got, c.want)
		}
	}
}
