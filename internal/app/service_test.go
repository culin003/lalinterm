package app

import (
	"runtime"
	"testing"

	"go.uber.org/goleak"
)

// TestMain fails the package if a test leaves goroutines behind.
func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestService_Info_ReturnsBuildMetadata(t *testing.T) {
	t.Parallel()

	service := NewService("v1.2.3")

	got := service.Info()

	if got.Name != "lalinterm" {
		t.Fatalf("Info().Name = %q, want %q", got.Name, "lalinterm")
	}
	if got.Version != "v1.2.3" {
		t.Fatalf("Info().Version = %q, want %q", got.Version, "v1.2.3")
	}
	if got.Platform != runtime.GOOS {
		t.Fatalf("Info().Platform = %q, want %q", got.Platform, runtime.GOOS)
	}
}
