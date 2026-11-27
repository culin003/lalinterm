package app

import (
	"path/filepath"
	"time"

	"github.com/cooper/lalinterm/internal/settings"
	remotesftp "github.com/cooper/lalinterm/internal/sftp"
)

// loadBehavior reads persisted behavior settings for consumers outside the
// settings API. Missing or invalid files fall back to defaults.
func loadBehavior(dir string) settings.Behavior {
	def := settings.Default().Behavior
	if dir == "" {
		return def
	}
	store, err := settings.NewStore(filepath.Join(dir, "settings.json"))
	if err != nil {
		return def
	}
	loaded, err := store.Load()
	if err != nil {
		return def
	}
	return loaded.Behavior
}

func (s *Service) behaviorSettings() settings.Behavior {
	return loadBehavior(s.configDir)
}

func (r *appRuntime) behaviorSettings() settings.Behavior {
	return loadBehavior(r.configDir)
}

func transferConcurrency(value int) int {
	if value < 1 {
		return 1
	}
	if value > remotesftp.MaxConcurrency {
		return remotesftp.MaxConcurrency
	}
	return value
}

func commandTimeout(value int) time.Duration {
	if value < 1 {
		value = 30
	}
	if value > 3600 {
		value = 3600
	}
	return time.Duration(value) * time.Second
}
