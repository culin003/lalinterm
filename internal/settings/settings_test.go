package settings

import (
	"errors"
	"testing"

	"go.uber.org/goleak"
)

// TestMain fails the package if a test leaves goroutines behind.
func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestDefault_ValidWithExpectedValues(t *testing.T) {
	t.Parallel()

	got := Default()

	if got.Version != CurrentVersion {
		t.Fatalf("Default().Version = %d, want %d", got.Version, CurrentVersion)
	}
	if got.UI.Theme != "system" {
		t.Fatalf("Default().UI.Theme = %q, want %q", got.UI.Theme, "system")
	}
	if got.Terminal.FontSize != 14 {
		t.Fatalf("Default().Terminal.FontSize = %d, want 14", got.Terminal.FontSize)
	}
	if got.Terminal.HistoryMaxRecords != 1_000 {
		t.Fatalf("Default().Terminal.HistoryMaxRecords = %d, want 1000", got.Terminal.HistoryMaxRecords)
	}
	if got.Behavior.AutoLockMinutes != 15 {
		t.Fatalf("Default().Behavior.AutoLockMinutes = %d, want 15", got.Behavior.AutoLockMinutes)
	}
	if !got.AI.PreviewBeforeSend || got.AI.ContextLines != 50 || got.AI.ApprovalMode != "once" {
		t.Fatalf("Default().AI = %+v", got.AI)
	}
	if got.AI.AllowCommandExecution {
		t.Fatal("Default().AI.AllowCommandExecution must be false")
	}
	if got.Keybindings == nil {
		t.Fatal("Default().Keybindings = nil, want non-nil map")
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("Default().Validate() error = %v, want nil", err)
	}
}

func TestSettings_Validate_TableDriven(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*Settings)
		wantErr error
	}{
		{
			name:    "default settings are valid",
			mutate:  func(*Settings) {},
			wantErr: nil,
		},
		{
			name:    "zero auto-lock disables locking",
			mutate:  func(s *Settings) { s.Behavior.AutoLockMinutes = 0 },
			wantErr: nil,
		},
		{
			name:    "unsupported schema version",
			mutate:  func(s *Settings) { s.Version = CurrentVersion + 1 },
			wantErr: ErrUnsupportedVersion,
		},
		{
			name:    "empty theme",
			mutate:  func(s *Settings) { s.UI.Theme = "" },
			wantErr: ErrInvalidTheme,
		},
		{
			name:    "empty language",
			mutate:  func(s *Settings) { s.UI.Language = "" },
			wantErr: ErrInvalidLanguage,
		},
		{
			name:    "empty font family",
			mutate:  func(s *Settings) { s.Terminal.FontFamily = "" },
			wantErr: ErrInvalidFontFamily,
		},
		{
			name:    "font size below minimum",
			mutate:  func(s *Settings) { s.Terminal.FontSize = 7 },
			wantErr: ErrInvalidFontSize,
		},
		{
			name:    "font size above maximum",
			mutate:  func(s *Settings) { s.Terminal.FontSize = 73 },
			wantErr: ErrInvalidFontSize,
		},
		{
			name:    "scrollback below minimum",
			mutate:  func(s *Settings) { s.Terminal.Scrollback = 99 },
			wantErr: ErrInvalidScrollback,
		},
		{
			name:    "scrollback above maximum",
			mutate:  func(s *Settings) { s.Terminal.Scrollback = 100_001 },
			wantErr: ErrInvalidScrollback,
		},
		{
			name:    "history limit at minimum",
			mutate:  func(s *Settings) { s.Terminal.HistoryMaxRecords = 1 },
			wantErr: nil,
		},
		{
			name:    "history limit at maximum",
			mutate:  func(s *Settings) { s.Terminal.HistoryMaxRecords = 10_000 },
			wantErr: nil,
		},
		{
			name:    "history limit below minimum",
			mutate:  func(s *Settings) { s.Terminal.HistoryMaxRecords = 0 },
			wantErr: ErrInvalidHistoryMax,
		},
		{
			name:    "history limit above maximum",
			mutate:  func(s *Settings) { s.Terminal.HistoryMaxRecords = 10_001 },
			wantErr: ErrInvalidHistoryMax,
		},
		{
			name:    "negative auto-lock",
			mutate:  func(s *Settings) { s.Behavior.AutoLockMinutes = -1 },
			wantErr: ErrInvalidAutoLock,
		},
		{
			name:    "invalid AI context lines",
			mutate:  func(s *Settings) { s.AI.ContextLines = 201 },
			wantErr: ErrInvalidAI,
		},
		{
			name:    "invalid AI approval mode",
			mutate:  func(s *Settings) { s.AI.ApprovalMode = "sometimes" },
			wantErr: ErrInvalidAI,
		},
		{
			name:    "invalid AI redaction rule",
			mutate:  func(s *Settings) { s.AI.RedactionRules = []string{" "} },
			wantErr: ErrInvalidAI,
		},
		{
			name:    "control char in AI profile id",
			mutate:  func(s *Settings) { s.AI.DefaultProfileID = "a\nb" },
			wantErr: ErrInvalidAI,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			settings := Default()
			tt.mutate(&settings)

			err := settings.Validate()
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
