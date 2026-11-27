// Package logging centralizes the application log level so the setting
// takes effect without restarting the desktop app.
package logging

import (
	"log/slog"
	"os"
)

// Level is shared by the slog handler and settings updates.
var Level = new(slog.LevelVar)

// Setup installs the default slog logger using Level.
func Setup() {
	Level.Set(slog.LevelWarn)
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: Level})))
}

// Set applies a validated settings log level name.
func Set(name string) {
	switch name {
	case "debug":
		Level.Set(slog.LevelDebug)
	case "info":
		Level.Set(slog.LevelInfo)
	case "error":
		Level.Set(slog.LevelError)
	default:
		Level.Set(slog.LevelWarn)
	}
}
