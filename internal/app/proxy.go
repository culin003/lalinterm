package app

import (
	"context"
	"errors"
	"strings"

	"github.com/cooper/lalinterm/internal/host"
	"github.com/cooper/lalinterm/internal/tunnel"
)

// ProxyInfo describes one active SOCKS5 proxy opened through a saved host.
type ProxyInfo struct {
	ID          string        `json:"id"`
	HostID      string        `json:"host_id"`
	HostName    string        `json:"host_name"`
	Status      tunnel.Status `json:"status"`
	BindAddr    string        `json:"bind_addr"`
	SocksURL    string        `json:"socks_url"`
	Connections int           `json:"connections"`
	BytesIn     int64         `json:"bytes_in"`
	BytesOut    int64         `json:"bytes_out"`
	LastError   string        `json:"last_error,omitempty"`
}

func (s *Service) proxyRuntime() (*tunnel.Manager, *host.Store, error) {
	s.rt.mu.RLock()
	tunnels, hosts := s.rt.tunnels, s.rt.hosts
	s.rt.mu.RUnlock()
	if tunnels == nil || hosts == nil {
		return nil, nil, errors.New("app: vault is locked")
	}
	return tunnels, hosts, nil
}

func (s *Service) proxyInfo(ctx context.Context, hosts *host.Store, stat tunnel.Stats) ProxyInfo {
	name := ""
	if record, err := hosts.Get(ctx, stat.HostID); err == nil {
		name = record.Name
	}
	bind := stat.BoundAddr
	if bind == "" {
		bind = stat.BindAddr
	}
	return ProxyInfo{
		ID:          stat.ID,
		HostID:      stat.HostID,
		HostName:    name,
		Status:      stat.Status,
		BindAddr:    bind,
		SocksURL:    "socks5://" + bind,
		Connections: stat.Connections,
		BytesIn:     stat.BytesIn,
		BytesOut:    stat.BytesOut,
		LastError:   stat.LastError,
	}
}

// ProxyStart opens a SOCKS5 listener on a loopback address chosen by the OS.
// All traffic is forwarded through the given host (including its jump chain).
func (s *Service) ProxyStart(hostID string) (ProxyInfo, error) {
	tunnels, hosts, err := s.proxyRuntime()
	if err != nil {
		return ProxyInfo{}, err
	}
	if strings.TrimSpace(hostID) == "" {
		return ProxyInfo{}, errors.New("app: host is required")
	}
	ctx := context.Background()
	record, err := hosts.Get(ctx, hostID)
	if err != nil {
		return ProxyInfo{}, err
	}
	id, err := newID()
	if err != nil {
		return ProxyInfo{}, err
	}
	cfg := tunnel.Config{
		ID:       id,
		Name:     "proxy-" + record.Name,
		HostID:   record.ID,
		Type:     tunnel.TypeDynamic,
		BindAddr: "127.0.0.1:0",
	}
	if err := tunnels.Start(ctx, cfg); err != nil {
		return ProxyInfo{}, err
	}
	for _, stat := range tunnels.Stats() {
		if stat.ID == id {
			return s.proxyInfo(ctx, hosts, stat), nil
		}
	}
	return ProxyInfo{}, errors.New("app: proxy was not registered")
}

// ProxyList returns all active SOCKS5 proxies.
func (s *Service) ProxyList() ([]ProxyInfo, error) {
	tunnels, hosts, err := s.proxyRuntime()
	if err != nil {
		return nil, err
	}
	stats := tunnels.Stats()
	out := make([]ProxyInfo, 0, len(stats))
	ctx := context.Background()
	for _, stat := range stats {
		out = append(out, s.proxyInfo(ctx, hosts, stat))
	}
	return out, nil
}

// ProxyStop closes one SOCKS5 listener and its SSH connection.
func (s *Service) ProxyStop(id string) error {
	tunnels, _, err := s.proxyRuntime()
	if err != nil {
		return err
	}
	return tunnels.Stop(id)
}
