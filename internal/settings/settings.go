// Package settings defines the versioned user settings schema and defaults.
//
// Settings are stored as plain JSON and must never contain credentials,
// private keys, tokens, or terminal output.
package settings

import (
	"errors"
	"fmt"
	"unicode"
)

// CurrentVersion is the settings schema version written to settings.json.
const CurrentVersion = 1

var (
	// ErrUnsupportedVersion means the settings file uses an unknown schema version.
	ErrUnsupportedVersion = errors.New("settings: unsupported schema version")
	// ErrInvalidTheme means the UI theme name is empty.
	ErrInvalidTheme = errors.New("settings: theme must not be empty")
	// ErrInvalidLanguage means the UI language tag is empty.
	ErrInvalidLanguage = errors.New("settings: language must not be empty")
	// ErrInvalidFontFamily means the terminal font family is empty.
	ErrInvalidFontFamily = errors.New("settings: terminal font family must not be empty")
	// ErrInvalidFontSize means the terminal font size is outside the supported range.
	ErrInvalidFontSize = errors.New("settings: terminal font size out of range")
	// ErrInvalidScrollback means the terminal scrollback line count is outside the supported range.
	ErrInvalidScrollback = errors.New("settings: terminal scrollback out of range")
	// ErrInvalidAutoLock means the auto-lock duration is negative.
	ErrInvalidAutoLock = errors.New("settings: auto-lock minutes must not be negative")
)

// Settings is the root user settings document.
type Settings struct {
	Version     int               `json:"version"`
	UI          UI                `json:"ui"`
	Terminal    Terminal          `json:"terminal"`
	Behavior    Behavior          `json:"behavior"`
	Keybindings map[string]string `json:"keybindings"`
}

// UI contains appearance and localization settings.
type UI struct {
	Theme    string `json:"theme"`
	Language string `json:"language"`
}

// Terminal contains terminal rendering and interaction settings.
type Terminal struct {
	FontFamily   string `json:"font_family"`
	FontSize     int    `json:"font_size"`
	Scrollback   int    `json:"scrollback"`
	PasteConfirm bool   `json:"paste_confirm"`
}

// Behavior contains session and layout behavior settings.
type Behavior struct {
	AutoLockMinutes int  `json:"auto_lock_minutes"`
	Reconnect       bool `json:"reconnect"`
	RestoreLayout   bool `json:"restore_layout"`
}

// Default returns the built-in settings used when no valid file exists.
func Default() Settings {
	return Settings{
		Version: CurrentVersion,
		UI: UI{
			Theme:    "system",
			Language: "zh-CN",
		},
		Terminal: Terminal{
			FontFamily:   "JetBrains Mono, monospace",
			FontSize:     14,
			Scrollback:   10_000,
			PasteConfirm: true,
		},
		Behavior: Behavior{
			AutoLockMinutes: 15,
			Reconnect:       true,
			RestoreLayout:   true,
		},
		Keybindings: map[string]string{},
	}
}

// Validate checks the schema version and user-editable bounds.
func (s Settings) Validate() error {
	if s.Version != CurrentVersion {
		return fmt.Errorf("%w: got %d, want %d", ErrUnsupportedVersion, s.Version, CurrentVersion)
	}
	if s.UI.Theme == "" {
		return ErrInvalidTheme
	}
	if s.UI.Language == "" {
		return ErrInvalidLanguage
	}
	if s.Terminal.FontFamily == "" {
		return ErrInvalidFontFamily
	}
	if s.Terminal.FontSize < 8 || s.Terminal.FontSize > 72 {
		return fmt.Errorf("%w: got %d", ErrInvalidFontSize, s.Terminal.FontSize)
	}
	if s.Terminal.Scrollback < 100 || s.Terminal.Scrollback > 100_000 {
		return fmt.Errorf("%w: got %d", ErrInvalidScrollback, s.Terminal.Scrollback)
	}
	if s.Behavior.AutoLockMinutes < 0 {
		return fmt.Errorf("%w: got %d", ErrInvalidAutoLock, s.Behavior.AutoLockMinutes)
	}
	if len(s.Keybindings) > maxKeybindings {
		return fmt.Errorf("%w: too many entries", ErrInvalidBinding)
	}
	for key, binding := range s.Keybindings {
		if len(key) == 0 || len(key) > maxBindingKey || len(binding) > maxBindingVal {
			return fmt.Errorf("%w: invalid length", ErrInvalidBinding)
		}
		for _, r := range key + binding {
			if unicode.IsControl(r) {
				return fmt.Errorf("%w: control characters", ErrInvalidBinding)
			}
		}
	}
	return nil
}
