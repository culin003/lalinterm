// Package app exposes the Wails-bound application service.
package app

import (
	"path/filepath"
	"runtime"

	"github.com/cooper/lalinterm/internal/logging"
	"github.com/cooper/lalinterm/internal/settings"
	"github.com/cooper/lalinterm/internal/snippet"
	"github.com/cooper/lalinterm/internal/workspace"
)

// Info describes the running application.
type Info struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Platform string `json:"platform"`
}

// ServiceOptions configures the application service.
type ServiceOptions struct {
	Version   string
	ConfigDir string
	// Emit optionally overrides Wails event emission (used in tests).
	Emit func(name string, data any)
	// EnableMCP starts the unix-socket MCP server on unlock. Only the
	// desktop entrypoint enables it; tests stay isolated.
	EnableMCP bool
}

// Service is the root Wails service exposed to the frontend.
type Service struct {
	version        string
	configDir      string
	workspaceStore *workspace.Store
	settingsStore  *settings.Store
	snippetStore   *snippet.Store
	rt             *appRuntime
}

// NewService creates a Service with no config directory. It is retained for
// lightweight tests; desktop builds should use NewServiceWithOptions.
func NewService(version string) *Service {
	return NewServiceWithOptions(ServiceOptions{Version: version})
}

// NewServiceWithOptions creates a Service with a persistent workspace store.
func NewServiceWithOptions(opts ServiceOptions) *Service {
	service := &Service{version: opts.Version, configDir: opts.ConfigDir}
	service.rt = newRuntime(opts.ConfigDir, opts.Emit)
	service.rt.enableMCP = opts.EnableMCP
	if opts.ConfigDir != "" {
		if store, err := workspace.NewStore(filepath.Join(opts.ConfigDir, "workspace.json")); err == nil {
			service.workspaceStore = store
		}
		if store, err := settings.NewStore(filepath.Join(opts.ConfigDir, "settings.json")); err == nil {
			service.settingsStore = store
			// 启动时先应用日志级别，避免早期日志被默认级别过滤。
			if loaded, loadErr := store.Load(); loadErr == nil {
				logging.Set(loaded.Advanced.LogLevel)
			}
		}
		if store, err := snippet.NewStore(filepath.Join(opts.ConfigDir, "snippets.json")); err == nil {
			service.snippetStore = store
			service.rt.snippetStore = store
		}
	}
	return service
}

// Info returns static application metadata.
func (s *Service) Info() Info {
	return Info{
		Name:     "lalinterm",
		Version:  s.version,
		Platform: runtime.GOOS,
	}
}

// WorkspaceLoad restores the saved layout. Panes are marked disconnected
// because no SSH session survives an application restart.
func (s *Service) WorkspaceLoad() (workspace.Workspace, error) {
	if s.workspaceStore == nil {
		return workspace.New(), nil
	}
	value, err := s.workspaceStore.Load()
	if err != nil {
		return value, err
	}
	value.MarkAllDisconnected()
	return value, nil
}

// WorkspaceSave persists a layout snapshot.
func (s *Service) WorkspaceSave(value workspace.Workspace) error {
	if s.workspaceStore == nil {
		return nil
	}
	return s.workspaceStore.Save(value)
}

// SettingsLoad returns saved settings or defaults.
func (s *Service) SettingsLoad() (settings.Settings, error) {
	if s.settingsStore == nil {
		return settings.Default(), nil
	}
	loaded, err := s.settingsStore.Load()
	if err == nil {
		logging.Set(loaded.Advanced.LogLevel)
		s.rt.mu.Lock()
		s.rt.aiAllowExec = loaded.AI.AllowCommandExecution
		s.rt.mu.Unlock()
	}
	return loaded, err
}

// SettingsSave validates and persists settings.
func (s *Service) SettingsSave(value settings.Settings) error {
	if s.settingsStore == nil {
		return nil
	}
	if err := s.settingsStore.Save(value); err != nil {
		return err
	}
	logging.Set(value.Advanced.LogLevel)
	s.rt.mu.Lock()
	s.rt.aiAllowExec = value.AI.AllowCommandExecution
	s.rt.mu.Unlock()
	return nil
}

// SettingsThemes lists the built-in theme names.
func (s *Service) SettingsThemes() []string {
	return settings.ListBuiltins()
}

// SettingsThemeDetails returns the full built-in theme definitions so the
// frontend can apply their color tokens and ANSI palette without duplicating
// them. Returned values are copies and safe for the frontend to mutate.
func (s *Service) SettingsThemeDetails() []settings.Theme {
	return settings.AllBuiltins()
}
