package app

import (
	"strings"
	"testing"
)

func TestAINotes(t *testing.T) {
	t.Parallel()

	service := newAITestService(t)
	if note, err := service.AINoteGet("host-1"); err != nil || note != "" {
		t.Fatalf("AINoteGet(empty) = %q, %v", note, err)
	}
	if err := service.AINoteSet("host-1", "nginx config in /etc/nginx"); err != nil {
		t.Fatalf("AINoteSet() error = %v", err)
	}
	note, err := service.AINoteGet("host-1")
	if err != nil || note != "nginx config in /etc/nginx" {
		t.Fatalf("AINoteGet() = %q, %v", note, err)
	}
	if err := service.AINoteSet("host-1", ""); err != nil {
		t.Fatalf("AINoteSet(empty) error = %v", err)
	}
	if note, err := service.AINoteGet("host-1"); err != nil || note != "" {
		t.Fatalf("after clear = %q, %v", note, err)
	}

	if err := service.AINoteSet("", "x"); err == nil {
		t.Fatal("AINoteSet(empty host) = nil, want error")
	}
	if err := service.AINoteSet("host-1", strings.Repeat("x", maxNoteBytes+1)); err == nil {
		t.Fatal("AINoteSet(long) = nil, want error")
	}
}
