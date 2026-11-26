package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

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

// SnippetExportToFile writes every stored snippet to path as a JSON document.
// The file is plaintext and contains no credentials.
func (s *Service) SnippetExportToFile(path string) error {
	if s.snippetStore == nil {
		return errSnippetsUnavailable
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("app: export path is required")
	}
	data, err := s.snippetStore.Export()
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil { //nolint:gosec // Path is chosen by the user in a file dialog.
		return fmt.Errorf("app: write snippets file: %w", err)
	}
	return nil
}

// SnippetImportFromFile reads a snippets JSON file and merges it into the
// store. The document is validated in full before anything is written.
func (s *Service) SnippetImportFromFile(path string) (snippet.ImportResult, error) {
	if s.snippetStore == nil {
		return snippet.ImportResult{}, errSnippetsUnavailable
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return snippet.ImportResult{}, errors.New("app: import path is required")
	}
	file, err := os.Open(path) //nolint:gosec // Path is chosen by the user in a file dialog.
	if err != nil {
		return snippet.ImportResult{}, fmt.Errorf("app: open snippets file: %w", err)
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, snippet.MaxDocumentSize+1))
	if err != nil {
		return snippet.ImportResult{}, fmt.Errorf("app: read snippets file: %w", err)
	}
	return s.snippetStore.Import(data)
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
