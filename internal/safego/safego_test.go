package safego

import (
	"io"
	"log/slog"
	"os"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// The panic under test is logged on purpose; keep test output readable.
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// TestGoRecoversPanic fails the whole test binary if a panic escapes Go,
// which is exactly the process-wide crash the package exists to prevent.
func TestGoRecoversPanic(t *testing.T) {
	panicking := make(chan struct{})
	Go("test.panic", func() {
		defer close(panicking)
		panic("boom")
	})

	select {
	case <-panicking:
	case <-time.After(2 * time.Second):
		t.Fatal("panicking goroutine never ran")
	}

	// Give the recover a chance to run before starting the next goroutine.
	healthy := make(chan struct{})
	Go("test.ok", func() { close(healthy) })
	select {
	case <-healthy:
	case <-time.After(2 * time.Second):
		t.Fatal("goroutine after a recovered panic never ran")
	}
}
