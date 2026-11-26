package settings

import (
	"errors"
	"strings"
	"testing"
)

func TestBuiltinThemes(t *testing.T) {
	t.Parallel()

	names := ListBuiltins()
	if len(names) != len(builtinThemes) {
		t.Fatalf("ListBuiltins() = %v", names)
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] >= names[i] {
			t.Fatalf("themes not sorted: %v", names)
		}
	}

	for _, name := range names {
		theme, err := Builtin(name)
		if err != nil {
			t.Fatalf("Builtin(%s) error = %v", name, err)
		}
		if err := theme.Validate(); err != nil {
			t.Fatalf("theme %s invalid: %v", name, err)
		}
	}

	theme, err := Builtin("nord")
	if err != nil {
		t.Fatalf("Builtin(nord) error = %v", err)
	}
	theme.Tokens["bg"] = "mutated"
	again, err := Builtin("nord")
	if err != nil || again.Tokens["bg"] == "mutated" {
		t.Fatal("Builtin() exposed the shared token map")
	}

	if _, err := Builtin("missing"); !errors.Is(err, ErrUnknownTheme) {
		t.Fatalf("Builtin(missing) error = %v", err)
	}
}

func TestAllBuiltins(t *testing.T) {
	t.Parallel()

	all := AllBuiltins()
	if len(all) != len(ListBuiltins()) {
		t.Fatalf("AllBuiltins() returned %d themes", len(all))
	}
	for i, theme := range all {
		if i > 0 && all[i-1].Name >= theme.Name {
			t.Fatalf("AllBuiltins() not sorted: %v", all)
		}
		if err := theme.Validate(); err != nil {
			t.Fatalf("theme %s invalid: %v", theme.Name, err)
		}
	}
	all[0].Tokens["bg"] = "#000000"
	if AllBuiltins()[0].Tokens["bg"] == "#000000" {
		t.Fatal("AllBuiltins() exposed a shared token map")
	}
}

func TestThemeValidation(t *testing.T) {
	t.Parallel()

	valid, err := Builtin("dracula")
	if err != nil {
		t.Fatalf("Builtin() error = %v", err)
	}
	tests := []struct {
		name   string
		mutate func(*Theme)
	}{
		{name: "empty name", mutate: func(t *Theme) { t.Name = "" }},
		{name: "long name", mutate: func(t *Theme) { t.Name = strings.Repeat("x", 200) }},
		{name: "bad mode", mutate: func(t *Theme) { t.Mode = "other" }},
		{name: "bad cursor", mutate: func(t *Theme) { t.Cursor = "red" }},
		{name: "bad selection", mutate: func(t *Theme) { t.Selection = "#zzzzzz" }},
		{name: "bad token", mutate: func(t *Theme) { t.Tokens["bg"] = "not-a-color" }},
		{name: "long token key", mutate: func(t *Theme) { t.Tokens[strings.Repeat("k", 100)] = "#ffffff" }},
		{name: "bad ansi", mutate: func(t *Theme) { t.ANSI[0] = "bad" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			theme := valid
			theme.Tokens = make(map[string]string, len(valid.Tokens))
			for key, value := range valid.Tokens {
				theme.Tokens[key] = value
			}
			tt.mutate(&theme)
			if err := theme.Validate(); !errors.Is(err, ErrInvalidThemeModel) {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestSettings_ValidateExtended(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*Settings)
		wantErr error
	}{
		{name: "color scheme", mutate: func(s *Settings) { s.UI.ColorScheme = "auto" }, wantErr: ErrInvalidColorScheme},
		{name: "density", mutate: func(s *Settings) { s.UI.Density = "huge" }, wantErr: ErrInvalidDensity},
		{name: "accent", mutate: func(s *Settings) { s.UI.Accent = "red" }, wantErr: ErrInvalidThemeModel},
		{name: "line height", mutate: func(s *Settings) { s.Terminal.LineHeight = 0 }, wantErr: ErrInvalidThemeModel},
		{name: "letter spacing", mutate: func(s *Settings) { s.Terminal.LetterSpacing = 99 }, wantErr: ErrInvalidThemeModel},
		{name: "font weight", mutate: func(s *Settings) { s.Terminal.FontWeight = "ultra" }, wantErr: ErrInvalidThemeModel},
		{name: "cursor", mutate: func(s *Settings) { s.Terminal.Cursor = "circle" }, wantErr: ErrInvalidCursor},
		{name: "sftp concurrency", mutate: func(s *Settings) { s.Behavior.SFTPConcurrency = 0 }, wantErr: ErrInvalidConcurrency},
		{name: "command timeout", mutate: func(s *Settings) { s.Behavior.CommandTimeoutSec = 5000 }, wantErr: ErrInvalidConcurrency},
		{name: "log level", mutate: func(s *Settings) { s.Advanced.LogLevel = "verbose" }, wantErr: ErrInvalidLogLevel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			settings := Default()
			tt.mutate(&settings)
			err := settings.Validate()
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Validate() error = %v", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
