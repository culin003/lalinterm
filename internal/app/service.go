// Package app exposes the Wails-bound application service.
package app

import "runtime"

// Info describes the running application.
type Info struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Platform string `json:"platform"`
}

// Service is the root Wails service exposed to the frontend.
type Service struct {
	version string
}

// NewService creates a Service that reports the supplied build version.
func NewService(version string) *Service {
	return &Service{version: version}
}

// Info returns static application metadata.
func (s *Service) Info() Info {
	return Info{
		Name:     "lalinterm",
		Version:  s.version,
		Platform: runtime.GOOS,
	}
}
