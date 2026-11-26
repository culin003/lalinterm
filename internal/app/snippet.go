package app

import (
	"errors"

	"github.com/cooper/lalinterm/internal/snippet"
)

// errSnippetsUnavailable means the service has no config directory, so no
// snippets file can be read or written.
var errSnippetsUnavailable = errors.New("app: snippet store is not configured")

// SnippetList returns every stored command snippet in display order.
func (s *Service) SnippetList() ([]snippet.Snippet, error) {
	if s.snippetStore == nil {
		return nil, errSnippetsUnavailable
	}
	items, err := s.snippetStore.List()
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []snippet.Snippet{}
	}
	return items, nil
}

// SnippetCreate stores a new snippet. An ID is generated when the input leaves
// it blank.
func (s *Service) SnippetCreate(input snippet.Snippet) (snippet.Snippet, error) {
	if s.snippetStore == nil {
		return snippet.Snippet{}, errSnippetsUnavailable
	}
	return s.snippetStore.Create(input)
}

// SnippetUpdate replaces the snippet with a matching ID.
func (s *Service) SnippetUpdate(input snippet.Snippet) (snippet.Snippet, error) {
	if s.snippetStore == nil {
		return snippet.Snippet{}, errSnippetsUnavailable
	}
	return s.snippetStore.Update(input)
}

// SnippetDelete removes a snippet by ID.
func (s *Service) SnippetDelete(id string) error {
	if s.snippetStore == nil {
		return errSnippetsUnavailable
	}
	return s.snippetStore.Delete(id)
}

// SnippetRecordUse increments a snippet's use count after it is inserted.
func (s *Service) SnippetRecordUse(id string) error {
	if s.snippetStore == nil {
		return errSnippetsUnavailable
	}
	return s.snippetStore.RecordUse(id)
}

// SnippetReorder assigns display order from an ordered list of snippet IDs.
func (s *Service) SnippetReorder(ids []string) error {
	if s.snippetStore == nil {
		return errSnippetsUnavailable
	}
	return s.snippetStore.Reorder(ids)
}

// SnippetCheckCommand classifies a fully rendered snippet body using the same
// policy engine AI tool calls use. It returns policy.Decision as a string
// ("allow", "confirm", or "deny"); the frontend must not insert without
// honoring a "confirm" decision. Nothing is executed here.
func (s *Service) SnippetCheckCommand(body string) (string, error) {
	s.rt.mu.RLock()
	policy := s.rt.aiPolicy
	s.rt.mu.RUnlock()
	if policy == nil {
		return "", errors.New("app: vault is locked")
	}
	return string(policy.CheckCommand(body)), nil
}
