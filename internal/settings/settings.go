// Package settings defines the versioned user settings schema and defaults.
//
// Settings are stored as plain JSON and must never contain credentials,
// private keys, tokens, or terminal output.
package settings

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// CurrentVersion is the settings schema version written to settings.json.
// AI settings were added without a version bump: Store.decode starts from
// Default(), so files written before the "ai" field existed inherit its
// defaults automatically.
const (
	CurrentVersion = 1

	maxAIIDBytes      = 128
	maxRedactionRules = 64
	maxRuleBytes      = 512
)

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
	// ErrInvalidHistoryMax means the command history record limit is outside the supported range.
	ErrInvalidHistoryMax = errors.New("settings: command history limit out of range")
	// ErrInvalidAutoLock means the auto-lock duration is negative.
	ErrInvalidAutoLock = errors.New("settings: auto-lock minutes must not be negative")
	// ErrInvalidColorScheme means the color scheme is not supported.
	ErrInvalidColorScheme = errors.New("settings: invalid color scheme")
	// ErrInvalidDensity means the UI density is not supported.
	ErrInvalidDensity = errors.New("settings: invalid density")
	// ErrInvalidCursor means the terminal cursor shape is not supported.
	ErrInvalidCursor = errors.New("settings: invalid cursor shape")
	// ErrInvalidConcurrency means a concurrency limit is out of range.
	ErrInvalidConcurrency = errors.New("settings: invalid concurrency limit")
	// ErrInvalidLogLevel means the log level is not supported.
	ErrInvalidLogLevel = errors.New("settings: invalid log level")
	// ErrInvalidAI means an AI preference failed validation.
	ErrInvalidAI = errors.New("settings: invalid AI settings")
)

// Settings is the root user settings document.
type Settings struct {
	Version     int               `json:"version"`
	UI          UI                `json:"ui"`
	Terminal    Terminal          `json:"terminal"`
	Behavior    Behavior          `json:"behavior"`
	Advanced    Advanced          `json:"advanced"`
	AI          AI                `json:"ai"`
	Keybindings map[string]string `json:"keybindings"`
}

// UI contains appearance and localization settings.
type UI struct {
	Theme         string `json:"theme"`
	ColorScheme   string `json:"color_scheme"` // dark | light | system
	Language      string `json:"language"`
	Accent        string `json:"accent,omitempty"`
	Density       string `json:"density,omitempty"` // compact | comfortable
	TerminalTheme string `json:"terminal_theme,omitempty"`
}

// Terminal contains terminal rendering and interaction settings.
type Terminal struct {
	FontFamily        string  `json:"font_family"`
	FontSize          int     `json:"font_size"`
	LineHeight        float64 `json:"line_height"`
	LetterSpacing     float64 `json:"letter_spacing"`
	FontWeight        string  `json:"font_weight"`
	Ligatures         bool    `json:"ligatures"`
	Cursor            string  `json:"cursor,omitempty"` // block | bar | underline
	Scrollback        int     `json:"scrollback"`
	HistoryMaxRecords int     `json:"history_max_records,omitempty"` // 1..10000，默认 1000
	PasteConfirm      bool    `json:"paste_confirm"`
	Bell              bool    `json:"bell"`
	CopyOnSelect      bool    `json:"copy_on_select"`
	MouseReporting    bool    `json:"mouse_reporting"`
}

// Behavior contains session and layout behavior settings.
type Behavior struct {
	AutoLockMinutes      int  `json:"auto_lock_minutes"`
	Reconnect            bool `json:"reconnect"`
	RestoreLayout        bool `json:"restore_layout"`
	CloseConfirm         bool `json:"close_confirm"`
	SFTPConcurrency      int  `json:"sftp_concurrency"`
	BroadcastConcurrency int  `json:"broadcast_concurrency"`
	CommandTimeoutSec    int  `json:"command_timeout_sec"`
}

// Advanced contains paths and logging controls.
type Advanced struct {
	ConfigDir string `json:"config_dir,omitempty"`
	LogLevel  string `json:"log_level"`
}

// AI contains non-secret AI preferences. Provider profiles and API keys live
// in the encrypted vault, never in this plain JSON document.
type AI struct {
	DefaultProfileID      string   `json:"default_profile_id,omitempty"`
	PreviewBeforeSend     bool     `json:"preview_before_send"`
	RedactionRules        []string `json:"redaction_rules,omitempty"`
	ContextLines          int      `json:"context_lines"`
	ApprovalMode          string   `json:"approval_mode"`
	AllowCommandExecution bool     `json:"allow_command_execution"`
}

// Default returns the built-in settings used when no valid file exists.
func Default() Settings {
	return Settings{
		Version: CurrentVersion,
		UI: UI{
			Theme:         "system",
			ColorScheme:   "system",
			Language:      "zh-CN",
			Density:       "comfortable",
			TerminalTheme: "one-dark",
		},
		Terminal: Terminal{
			FontFamily:        "JetBrains Mono, monospace",
			FontSize:          14,
			LineHeight:        1.35,
			LetterSpacing:     0.5,
			FontWeight:        "normal",
			Cursor:            "block",
			Scrollback:        10_000,
			HistoryMaxRecords: 1_000,
			PasteConfirm:      true,
			Bell:              false,
			CopyOnSelect:      false,
			MouseReporting:    true,
		},
		Behavior: Behavior{
			AutoLockMinutes:      15,
			Reconnect:            true,
			RestoreLayout:        true,
			CloseConfirm:         true,
			SFTPConcurrency:      3,
			BroadcastConcurrency: 5,
			CommandTimeoutSec:    30,
		},
		Advanced: Advanced{
			LogLevel: "warn",
		},
		AI: AI{
			PreviewBeforeSend: true,
			ContextLines:      50,
			ApprovalMode:      "once",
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
	if s.Terminal.HistoryMaxRecords < 1 || s.Terminal.HistoryMaxRecords > 10_000 {
		return fmt.Errorf("%w: got %d", ErrInvalidHistoryMax, s.Terminal.HistoryMaxRecords)
	}
	if s.Behavior.AutoLockMinutes < 0 {
		return fmt.Errorf("%w: got %d", ErrInvalidAutoLock, s.Behavior.AutoLockMinutes)
	}
	switch s.UI.ColorScheme {
	case "dark", "light", "system":
	default:
		return ErrInvalidColorScheme
	}
	switch s.UI.Density {
	case "", "compact", "comfortable":
	default:
		return ErrInvalidDensity
	}
	if len(s.UI.Accent) > 0 && !colorPattern.MatchString(s.UI.Accent) {
		return fmt.Errorf("%w: invalid accent", ErrInvalidThemeModel)
	}
	if len(s.UI.TerminalTheme) > 128 {
		return fmt.Errorf("%w: terminal theme is too long", ErrInvalidThemeModel)
	}
	if s.Terminal.LineHeight < 1 || s.Terminal.LineHeight > 3 {
		return fmt.Errorf("%w: invalid line height", ErrInvalidThemeModel)
	}
	if s.Terminal.LetterSpacing < -2 || s.Terminal.LetterSpacing > 4 {
		return fmt.Errorf("%w: invalid letter spacing", ErrInvalidThemeModel)
	}
	switch s.Terminal.FontWeight {
	case "", "normal", "bold", "100", "200", "300", "400", "500", "600", "700", "800", "900":
	default:
		return fmt.Errorf("%w: invalid font weight", ErrInvalidThemeModel)
	}
	switch s.Terminal.Cursor {
	case "", "block", "bar", "underline":
	default:
		return ErrInvalidCursor
	}
	if s.Behavior.SFTPConcurrency < 1 || s.Behavior.SFTPConcurrency > 32 ||
		s.Behavior.BroadcastConcurrency < 1 || s.Behavior.BroadcastConcurrency > 32 ||
		s.Behavior.CommandTimeoutSec < 1 || s.Behavior.CommandTimeoutSec > 3600 {
		return ErrInvalidConcurrency
	}
	switch s.Advanced.LogLevel {
	case "", "debug", "info", "warn", "error":
	default:
		return ErrInvalidLogLevel
	}
	if err := s.validateAI(); err != nil {
		return err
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

func (s Settings) validateAI() error {
	if len(s.AI.DefaultProfileID) > maxAIIDBytes || hasControlChars(s.AI.DefaultProfileID) {
		return fmt.Errorf("%w: invalid default profile id", ErrInvalidAI)
	}
	if len(s.AI.RedactionRules) > maxRedactionRules {
		return fmt.Errorf("%w: too many redaction rules", ErrInvalidAI)
	}
	for _, rule := range s.AI.RedactionRules {
		if strings.TrimSpace(rule) == "" || len(rule) > maxRuleBytes || hasControlChars(rule) {
			return fmt.Errorf("%w: invalid redaction rule", ErrInvalidAI)
		}
	}
	if s.AI.ContextLines < 0 || s.AI.ContextLines > 200 {
		return fmt.Errorf("%w: context lines out of range", ErrInvalidAI)
	}
	switch s.AI.ApprovalMode {
	case "", "once", "session", "always", "deny", "readonly":
	default:
		return fmt.Errorf("%w: unknown approval mode", ErrInvalidAI)
	}
	return nil
}

func hasControlChars(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f })
}
