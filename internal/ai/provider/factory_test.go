package provider

import (
	"errors"
	"testing"

	"github.com/cooper/lalinterm/internal/ai"
)

func baseProfile() ai.Profile {
	return ai.Profile{
		ID:            "p1",
		Name:          "test",
		BaseURL:       "http://127.0.0.1:11434/v1",
		Model:         "test-model",
		TimeoutSec:    30,
		MaxTokens:     4096,
		ContextWindow: 32768,
		OutputReserve: 4096,
	}
}

func TestNew(t *testing.T) {
	t.Parallel()

	profile := baseProfile()
	profile.Kind = ai.ProviderOpenAI
	if got, err := New(profile); err != nil || got == nil {
		t.Fatalf("New(openai) = %v, %v", got, err)
	}

	profile = baseProfile()
	profile.Kind = ai.ProviderAnthropic
	profile.BaseURL = "https://api.anthropic.com"
	profile.Cloud = true
	if got, err := New(profile); err != nil || got == nil {
		t.Fatalf("New(anthropic) = %v, %v", got, err)
	}

	profile = baseProfile()
	profile.Kind = "unknown"
	if _, err := New(profile); !errors.Is(err, ai.ErrInvalidConfig) {
		t.Fatalf("New(unknown) error = %v", err)
	}

	profile = baseProfile()
	profile.Kind = ai.ProviderOpenAI
	profile.BaseURL = "ftp://127.0.0.1/v1"
	if _, err := New(profile); !errors.Is(err, ai.ErrInvalidConfig) {
		t.Fatalf("New(invalid url) error = %v", err)
	}
}
