package app

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cooper/lalinterm/internal/auth"
)

// TestLiveSSH is opt-in because it needs a real SSH server.
//
//	LALINTERM_LIVE_SSH=1 LALINTERM_SSH_ADDR=host:port \
//	LALINTERM_SSH_USER=user LALINTERM_SSH_PASSWORD=pass go test -run TestLiveSSH ./internal/app
func TestLiveSSH(t *testing.T) {
	if os.Getenv("LALINTERM_LIVE_SSH") != "1" {
		t.Skip("set LALINTERM_LIVE_SSH=1 to run the live SSH test")
	}

	addr := os.Getenv("LALINTERM_SSH_ADDR")
	user := os.Getenv("LALINTERM_SSH_USER")
	password := os.Getenv("LALINTERM_SSH_PASSWORD")
	if addr == "" || user == "" || password == "" {
		t.Fatal("LALINTERM_SSH_ADDR, _USER and _PASSWORD are required")
	}

	var service *Service
	service = NewServiceWithOptions(ServiceOptions{
		Version:   "live-test",
		ConfigDir: t.TempDir(),
		Emit: func(name string, data any) {
			if name != "auth:prompt" {
				return
			}
			event, ok := data.(auth.Event)
			if !ok {
				t.Errorf("unexpected auth event data %T", data)
				return
			}
			t.Logf("auto-accepting prompt %s/%s", event.Request.ID, event.Request.Kind)
			if err := service.PromptRespond(event.Request.ID, true, nil); err != nil {
				t.Errorf("PromptRespond() error = %v", err)
			}
		},
	})
	t.Cleanup(service.VaultLock)

	state, err := service.VaultState()
	if err != nil || state.Initialized {
		t.Fatalf("VaultState() = %+v, %v", state, err)
	}
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}

	hostRecord, err := service.HostCreate(HostInput{
		Name:     "live",
		Addr:     strings.Split(addr, ":")[0],
		Port:     parsePort(t, addr),
		User:     user,
		Password: password,
	})
	if err != nil {
		t.Fatalf("HostCreate() error = %v", err)
	}
	t.Logf("saved host %s (%s)", hostRecord.ID, addr)

	chunks := make(chan string, 256)
	service.rt.emit = func(name string, data any) {
		if name == "auth:prompt" {
			event := data.(auth.Event)
			if event.Type != auth.EventRequest {
				return
			}
			if err := service.PromptRespond(event.Request.ID, true, nil); err != nil {
				t.Errorf("PromptRespond() error = %v", err)
			}
			return
		}
		if name == "terminal:event" {
			event := data.(TerminalEvent)
			if event.Type == "terminal.output" && event.Chunk != nil {
				chunks <- string(event.Chunk.Data)
				if err := service.TerminalAck(event.PaneID, event.Chunk.Seq); err != nil {
					t.Errorf("TerminalAck() error = %v", err)
				}
			}
		}
	}

	if err := service.TerminalConnect("pane-live", hostRecord.ID, 24, 80); err != nil {
		t.Fatalf("TerminalConnect() error = %v", err)
	}
	defer func() { _ = service.TerminalDisconnect("pane-live") }()

	if err := service.TerminalInput("pane-live", []byte("echo LAL_INTERIM_OK\n")); err != nil {
		t.Fatalf("TerminalInput() error = %v", err)
	}

	deadline := time.After(15 * time.Second)
	var output strings.Builder
	for strings.Count(output.String(), "LAL_INTERIM_OK") < 2 {
		select {
		case chunk := <-chunks:
			output.WriteString(chunk)
		case <-deadline:
			t.Fatalf("timed out waiting for command output; got %q", output.String())
		}
	}

	t.Logf("received output: %q", output.String())

	entries, err := service.SftpList(hostRecord.ID, "")
	if err != nil {
		t.Fatalf("SftpList() error = %v", err)
	}
	t.Logf("remote directory contains %d entries", len(entries))
}

func parsePort(t *testing.T, addr string) int {
	t.Helper()

	parts := strings.Split(addr, ":")
	if len(parts) != 2 {
		t.Fatalf("invalid address %q", addr)
	}
	var port int
	if _, err := fmt.Sscanf(parts[1], "%d", &port); err != nil {
		t.Fatalf("invalid port %q: %v", parts[1], err)
	}
	return port
}
