package main

import (
	"os"
	"runtime"
	"testing"
)

func TestSetDefaultBackend(t *testing.T) {
	wantDefault := ""
	if runtime.GOOS == "linux" {
		wantDefault = "x11"
	}

	tests := []struct {
		name   string
		preset string
		want   string
	}{
		{name: "default", preset: "", want: wantDefault},
		{name: "user override preserved", preset: "wayland", want: "wayland"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GDK_BACKEND", tt.preset)

			setDefaultBackend()

			if got := os.Getenv("GDK_BACKEND"); got != tt.want {
				t.Fatalf("GDK_BACKEND = %q, want %q", got, tt.want)
			}
		})
	}
}
