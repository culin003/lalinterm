package settings

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	// ErrInvalidThemeModel means a theme definition failed validation.
	ErrInvalidThemeModel = errors.New("settings: invalid theme model")
	// ErrUnknownTheme means the requested built-in theme does not exist.
	ErrUnknownTheme = errors.New("settings: unknown theme")
)

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

// Theme is a complete UI + terminal color definition.
type Theme struct {
	Name      string            `json:"name"`
	Mode      string            `json:"mode"` // dark | light
	Tokens    map[string]string `json:"tokens"`
	ANSI      [16]string        `json:"ansi"`
	Cursor    string            `json:"cursor"`
	Selection string            `json:"selection"`
}

// Validate checks colors and required fields.
func (t Theme) Validate() error {
	if strings.TrimSpace(t.Name) == "" || len(t.Name) > 128 {
		return fmt.Errorf("%w: invalid name", ErrInvalidThemeModel)
	}
	if t.Mode != "dark" && t.Mode != "light" {
		return fmt.Errorf("%w: invalid mode", ErrInvalidThemeModel)
	}
	if !colorPattern.MatchString(t.Cursor) || !colorPattern.MatchString(t.Selection) {
		return fmt.Errorf("%w: invalid cursor or selection color", ErrInvalidThemeModel)
	}
	for key, value := range t.Tokens {
		if len(key) > 64 || !colorPattern.MatchString(value) {
			return fmt.Errorf("%w: invalid token %q", ErrInvalidThemeModel, key)
		}
	}
	for i, color := range t.ANSI {
		if !colorPattern.MatchString(color) {
			return fmt.Errorf("%w: invalid ANSI color %d", ErrInvalidThemeModel, i)
		}
	}
	return nil
}

func makeTheme(name, mode string, ansi []string, tokens map[string]string) Theme {
	theme := Theme{
		Name:      name,
		Mode:      mode,
		Tokens:    tokens,
		Cursor:    "#5b8cff",
		Selection: "#5b8cff55",
	}
	copy(theme.ANSI[:], ansi)
	return theme
}

var builtinThemes = []Theme{
	makeTheme("one-dark", "dark", []string{
		"#282c34", "#e06c75", "#98c379", "#e5c07b", "#61afef", "#c678dd", "#56b6c2", "#abb2bf",
		"#5c6370", "#e06c75", "#98c379", "#e5c07b", "#61afef", "#c678dd", "#56b6c2", "#ffffff",
	}, map[string]string{"bg": "#282c34", "fg": "#abb2bf", "accent": "#61afef", "border": "#3c4048"}),
	makeTheme("dracula", "dark", []string{
		"#282a36", "#ff5555", "#50fa7b", "#f1fa8c", "#bd93f9", "#ff79c6", "#8be9fd", "#f8f8f2",
		"#6272a4", "#ff6e6e", "#69ff94", "#ffffa5", "#d6acff", "#ff92df", "#a4ffff", "#ffffff",
	}, map[string]string{"bg": "#282a36", "fg": "#f8f8f2", "accent": "#bd93f9", "border": "#44475a"}),
	makeTheme("nord", "dark", []string{
		"#2e3440", "#bf616a", "#a3be8c", "#ebcb8b", "#81a1c1", "#b48ead", "#88c0d0", "#eceff4",
		"#4c566a", "#bf616a", "#a3be8c", "#ebcb8b", "#81a1c1", "#b48ead", "#8fbcbb", "#ffffff",
	}, map[string]string{"bg": "#2e3440", "fg": "#d8dee9", "accent": "#88c0d0", "border": "#4c566a"}),
	makeTheme("solarized-dark", "dark", []string{
		"#002b36", "#dc322f", "#859900", "#b58900", "#268bd2", "#d33682", "#2aa198", "#eee8d5",
		"#073642", "#cb4b16", "#586e75", "#657b83", "#839496", "#6c71c4", "#93a1a1", "#fdf6e3",
	}, map[string]string{"bg": "#002b36", "fg": "#839496", "accent": "#268bd2", "border": "#073642"}),
	makeTheme("solarized-light", "light", []string{
		"#fdf6e3", "#dc322f", "#859900", "#b58900", "#268bd2", "#d33682", "#2aa198", "#073642",
		"#eee8d5", "#cb4b16", "#93a1a1", "#839496", "#657b83", "#6c71c4", "#586e75", "#002b36",
	}, map[string]string{"bg": "#fdf6e3", "fg": "#657b83", "accent": "#268bd2", "border": "#eee8d5"}),
	makeTheme("tokyo-night", "dark", []string{
		"#1a1b26", "#f7768e", "#9ece6a", "#e0af68", "#7aa2f7", "#bb9af7", "#7dcfff", "#a9b1d6",
		"#414868", "#f7768e", "#9ece6a", "#e0af68", "#7aa2f7", "#bb9af7", "#7dcfff", "#c0caf5",
	}, map[string]string{"bg": "#1a1b26", "fg": "#a9b1d6", "accent": "#7aa2f7", "border": "#414868"}),
	makeTheme("github-light", "light", []string{
		"#ffffff", "#cf222e", "#0a3069", "#9a6700", "#0969da", "#8250df", "#1b7c83", "#1f2328",
		"#6e7781", "#cf222e", "#0a3069", "#9a6700", "#0969da", "#8250df", "#1b7c83", "#24292f",
	}, map[string]string{"bg": "#ffffff", "fg": "#1f2328", "accent": "#0969da", "border": "#d0d7de"}),
	makeTheme("high-contrast", "dark", []string{
		"#000000", "#ff0000", "#00ff00", "#ffff00", "#0088ff", "#ff00ff", "#00ffff", "#ffffff",
		"#808080", "#ff5555", "#55ff55", "#ffff55", "#55aaff", "#ff55ff", "#55ffff", "#ffffff",
	}, map[string]string{"bg": "#000000", "fg": "#ffffff", "accent": "#ffff00", "border": "#ffffff"}),
}

func init() {
	for _, theme := range builtinThemes {
		if err := theme.Validate(); err != nil {
			panic(err)
		}
	}
}

// ListBuiltins returns sorted built-in theme names.
func ListBuiltins() []string {
	names := make([]string, 0, len(builtinThemes))
	for _, theme := range builtinThemes {
		names = append(names, theme.Name)
	}
	sort.Strings(names)
	return names
}

// AllBuiltins returns copies of every built-in theme, sorted by name.
// The copies are safe for callers to mutate (in particular the token map).
func AllBuiltins() []Theme {
	names := ListBuiltins()
	themes := make([]Theme, 0, len(names))
	for _, name := range names {
		theme, err := Builtin(name)
		if err != nil {
			// ListBuiltins only returns names of validated built-ins, so this
			// can only happen if the registry is changed incorrectly.
			continue
		}
		themes = append(themes, theme)
	}
	return themes
}

// Builtin returns a copy of a built-in theme.
func Builtin(name string) (Theme, error) {
	for _, builtin := range builtinThemes {
		if builtin.Name == name {
			tokens := make(map[string]string, len(builtin.Tokens))
			for key, value := range builtin.Tokens {
				tokens[key] = value
			}
			builtin.Tokens = tokens
			return builtin, nil
		}
	}
	return Theme{}, fmt.Errorf("%w: %s", ErrUnknownTheme, name)
}
