// Package app exposes the Wails-bound application service.
package app

import (
	"path/filepath"
	"runtime"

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
}

// Service is the root Wails service exposed to the frontend.
type Service struct {
	version        string
	workspaceStore *workspace.Store
}

// NewService creates a Service with no config directory. It is retained for
// lightweight tests; desktop builds should use NewServiceWithOptions.
func NewService(version string) *Service {
	return NewServiceWithOptions(ServiceOptions{Version: version})
}

// NewServiceWithOptions creates a Service with a persistent workspace store.
func NewServiceWithOptions(opts ServiceOptions) *Service {
	service := &Service{version: opts.Version}
	if opts.ConfigDir != "" {
		if store, err := workspace.NewStore(filepath.Join(opts.ConfigDir, "workspace.json")); err == nil {
			service.workspaceStore = store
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
