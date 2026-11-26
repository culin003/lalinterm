// Package provider constructs the concrete Provider for a saved profile.
package provider

import (
	"fmt"

	"github.com/cooper/lalinterm/internal/ai"
	"github.com/cooper/lalinterm/internal/ai/anthropic"
	"github.com/cooper/lalinterm/internal/ai/openai"
	"github.com/cooper/lalinterm/internal/ai/openairesponses"
)

// New returns the provider matching profile.Kind. The concrete adapters live
// in subpackages to avoid an import cycle with the ai package.
func New(profile ai.Profile) (ai.Provider, error) {
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	switch profile.Kind {
	case ai.ProviderOpenAI:
		return openai.New(profile)
	case ai.ProviderOpenAIResponses:
		return openairesponses.New(profile)
	case ai.ProviderAnthropic:
		return anthropic.New(profile)
	default:
		return nil, fmt.Errorf("%w: unknown provider kind %q", ai.ErrInvalidConfig, profile.Kind)
	}
}
