package host

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func validHost() Host {
	return Host{
		ID:   "host-1",
		Name: "Production",
		Addr: "prod.example.com",
		User: "deploy",
	}
}

func TestNormalizeHost_Defaults(t *testing.T) {
	t.Parallel()

	got, err := normalizeHost(validHost())
	if err != nil {
		t.Fatalf("normalizeHost() error = %v", err)
	}
	if got.Port != DefaultPort {
		t.Fatalf("Port = %d, want %d", got.Port, DefaultPort)
	}
	if got.HostKeyPolicy != HostKeyTOFU {
		t.Fatalf("HostKeyPolicy = %q, want %q", got.HostKeyPolicy, HostKeyTOFU)
	}
	if got.KeepAlive != DefaultKeepAlive {
		t.Fatalf("KeepAlive = %v, want %v", got.KeepAlive, DefaultKeepAlive)
	}
	if got.DialTimeout != DefaultDialTimeout {
		t.Fatalf("DialTimeout = %v, want %v", got.DialTimeout, DefaultDialTimeout)
	}
}

func TestNormalizeHost_TrimsAndDeduplicates(t *testing.T) {
	t.Parallel()

	h := validHost()
	h.Name = "  Production  "
	h.Addr = " prod.example.com "
	h.User = " deploy "
	h.Group = " Prod "
	h.Tags = []string{"web", " Web ", "db", "DB"}
	h.JumpIDs = []string{"jump-a", "jump-b", "jump-a"}
	h.AlgoOverrides = []string{"ssh-rsa", "ssh-rsa"}

	got, err := normalizeHost(h)
	if err != nil {
		t.Fatalf("normalizeHost() error = %v", err)
	}
	if got.Name != "Production" || got.Addr != "prod.example.com" || got.User != "deploy" || got.Group != "Prod" {
		t.Fatalf("normalizeHost() did not trim: %+v", got)
	}
	if strings.Join(got.Tags, ",") != "web,db" {
		t.Fatalf("Tags = %v, want [web db]", got.Tags)
	}
	if strings.Join(got.AlgoOverrides, ",") != "ssh-rsa" {
		t.Fatalf("AlgoOverrides = %v, want [ssh-rsa]", got.AlgoOverrides)
	}
	if strings.Join(got.JumpIDs, ",") != "jump-a,jump-b" {
		t.Fatalf("JumpIDs = %v", got.JumpIDs)
	}
}

func TestNormalizeHost_Validation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(*Host)
	}{
		{name: "empty id", mutate: func(h *Host) { h.ID = "" }},
		{name: "id whitespace", mutate: func(h *Host) { h.ID = "a b" }},
		{name: "id control", mutate: func(h *Host) { h.ID = "a\x00b" }},
		{name: "id too long", mutate: func(h *Host) { h.ID = strings.Repeat("i", maxIDLen+1) }},
		{name: "empty name", mutate: func(h *Host) { h.Name = "   " }},
		{name: "name control", mutate: func(h *Host) { h.Name = "bad\x01name" }},
		{name: "name too long", mutate: func(h *Host) { h.Name = strings.Repeat("n", maxNameLen+1) }},
		{name: "empty address", mutate: func(h *Host) { h.Addr = "" }},
		{name: "address whitespace", mutate: func(h *Host) { h.Addr = "bad host" }},
		{name: "address too long", mutate: func(h *Host) { h.Addr = strings.Repeat("a", maxAddrLen+1) }},
		{name: "port too low", mutate: func(h *Host) { h.Port = -1 }},
		{name: "port too high", mutate: func(h *Host) { h.Port = 70000 }},
		{name: "user whitespace", mutate: func(h *Host) { h.User = "bad user" }},
		{name: "user too long", mutate: func(h *Host) { h.User = strings.Repeat("u", maxUserLen+1) }},
		{name: "auth id whitespace", mutate: func(h *Host) { h.AuthID = "bad auth" }},
		{name: "group control", mutate: func(h *Host) { h.Group = "bad\x02group" }},
		{name: "group too long", mutate: func(h *Host) { h.Group = strings.Repeat("g", maxGroupLen+1) }},
		{name: "color too long", mutate: func(h *Host) { h.Color = strings.Repeat("c", maxColorLen+1) }},
		{name: "start dir control", mutate: func(h *Host) { h.StartDir = "/tmp/\x03" }},
		{name: "keep alive negative", mutate: func(h *Host) { h.KeepAlive = -time.Second }},
		{name: "keep alive too long", mutate: func(h *Host) { h.KeepAlive = maxKeepAlive + time.Second }},
		{name: "dial timeout negative", mutate: func(h *Host) { h.DialTimeout = -time.Second }},
		{name: "dial timeout too long", mutate: func(h *Host) { h.DialTimeout = maxDialTimeout + time.Second }},
		{name: "unknown policy", mutate: func(h *Host) { h.HostKeyPolicy = "whatever" }},
		{name: "jump self", mutate: func(h *Host) { h.JumpIDs = []string{h.ID} }},
		{name: "jump empty", mutate: func(h *Host) { h.JumpIDs = []string{"a", " "} }},
		{name: "jump too many", mutate: func(h *Host) {
			h.JumpIDs = make([]string, maxJumpDepth+1)
			for i := range h.JumpIDs {
				h.JumpIDs[i] = "jump"
			}
		}},
		{name: "tag empty", mutate: func(h *Host) { h.Tags = []string{"ok", ""} }},
		{name: "tag too long", mutate: func(h *Host) { h.Tags = []string{strings.Repeat("t", maxTagLen+1)} }},
		{name: "tag too many", mutate: func(h *Host) {
			h.Tags = make([]string, maxTags+1)
			for i := range h.Tags {
				h.Tags[i] = strings.Repeat("t", i+1)
			}
		}},
		{name: "algorithm whitespace", mutate: func(h *Host) { h.AlgoOverrides = []string{"ssh rsa"} }},
		{name: "algorithm too long", mutate: func(h *Host) { h.AlgoOverrides = []string{strings.Repeat("a", maxAlgoLen+1)} }},
		{name: "algorithm too many", mutate: func(h *Host) {
			h.AlgoOverrides = make([]string, maxAlgoRules+1)
			for i := range h.AlgoOverrides {
				h.AlgoOverrides[i] = strings.Repeat("a", i+1)
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := validHost()
			tt.mutate(&h)
			if _, err := normalizeHost(h); !errors.Is(err, ErrInvalid) {
				t.Fatalf("normalizeHost() error = %v, want %v", err, ErrInvalid)
			}
		})
	}
}

func TestHostKeyPolicyValues(t *testing.T) {
	t.Parallel()

	if HostKeyStrict != "strict" || HostKeyTOFU != "tofu" {
		t.Fatalf("unexpected policy values: %q %q", HostKeyStrict, HostKeyTOFU)
	}
}

func TestNewHostID(t *testing.T) {
	t.Parallel()

	seen := make(map[string]struct{}, 128)
	for i := 0; i < 128; i++ {
		id, err := newHostID()
		if err != nil {
			t.Fatalf("newHostID() error = %v", err)
		}
		if len(id) != 32 {
			t.Fatalf("newHostID() = %q, want 32 hex characters", id)
		}
		for _, r := range id {
			if !strings.ContainsRune("0123456789abcdef", r) {
				t.Fatalf("newHostID() = %q, not lowercase hex", id)
			}
		}
		if _, ok := seen[id]; ok {
			t.Fatalf("newHostID() returned duplicate %q", id)
		}
		seen[id] = struct{}{}
	}
}
