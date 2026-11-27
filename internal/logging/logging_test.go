package logging

import (
	"log/slog"
	"testing"
)

func TestSetMapsLevelNames(t *testing.T) {
	t.Cleanup(func() { Level.Set(slog.LevelWarn) })
	cases := map[string]slog.Level{
		"debug": slog.LevelDebug,
		"info":  slog.LevelInfo,
		"warn":  slog.LevelWarn,
		"error": slog.LevelError,
		"":      slog.LevelWarn,
	}
	for name, want := range cases {
		Set(name)
		if got := Level.Level(); got != want {
			t.Fatalf("Set(%q) = %v, want %v", name, got, want)
		}
	}
}
