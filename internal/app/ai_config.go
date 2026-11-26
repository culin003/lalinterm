package app

import (
	"context"
	"errors"
	"time"

	"github.com/cooper/lalinterm/internal/ai"
)

// AIProfileInput is the editable form of a provider profile sent from the UI.
// An empty API key on update keeps the previously stored key.
type AIProfileInput struct {
	ID            string            `json:"id,omitempty"`
	Name          string            `json:"name"`
	Kind          string            `json:"kind"`
	BaseURL       string            `json:"base_url"`
	APIKey        string            `json:"api_key,omitempty"`
	Model         string            `json:"model"`
	TimeoutSec    int               `json:"timeout_sec"`
	MaxTokens     int               `json:"max_tokens"`
	ContextWindow int               `json:"context_window"`
	OutputReserve int               `json:"output_reserve"`
	Headers       map[string]string `json:"headers,omitempty"`
	Proxy         string            `json:"proxy,omitempty"`
	Cloud         bool              `json:"cloud"`
}

// AIProfileView is the public form of a profile. The API key is never
// returned in plaintext.
type AIProfileView struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Kind          string            `json:"kind"`
	BaseURL       string            `json:"base_url"`
	Model         string            `json:"model"`
	TimeoutSec    int               `json:"timeout_sec"`
	MaxTokens     int               `json:"max_tokens"`
	ContextWindow int               `json:"context_window"`
	OutputReserve int               `json:"output_reserve"`
	Headers       map[string]string `json:"headers,omitempty"`
	Proxy         string            `json:"proxy,omitempty"`
	Cloud         bool              `json:"cloud"`
	HasKey        bool              `json:"has_key"`
	MaskedKey     string            `json:"masked_key,omitempty"`
}

// AIProfileList returns saved profiles with masked API keys.
func (s *Service) AIProfileList() ([]AIProfileView, error) {
	store, err := s.aiProfileStore()
	if err != nil {
		return nil, err
	}
	profiles, err := store.List(context.Background())
	if err != nil {
		return nil, err
	}
	out := make([]AIProfileView, 0, len(profiles))
	for _, profile := range profiles {
		out = append(out, profileView(profile))
	}
	return out, nil
}

// AIProfileCreate saves a new profile and returns its masked view.
func (s *Service) AIProfileCreate(input AIProfileInput) (AIProfileView, error) {
	store, err := s.aiProfileStore()
	if err != nil {
		return AIProfileView{}, err
	}
	profile, err := store.Create(context.Background(), profileFromInput(input))
	if err != nil {
		return AIProfileView{}, err
	}
	return profileView(profile), nil
}

// AIProfileUpdate replaces a profile. Blank credential fields keep the
// previously stored API key.
func (s *Service) AIProfileUpdate(input AIProfileInput) (AIProfileView, error) {
	store, err := s.aiProfileStore()
	if err != nil {
		return AIProfileView{}, err
	}
	existing, err := store.Get(context.Background(), input.ID)
	if err != nil {
		return AIProfileView{}, err
	}
	next := profileFromInput(input)
	if next.APIKey == "" {
		next.APIKey = existing.APIKey
	}
	profile, err := store.Update(context.Background(), next)
	if err != nil {
		return AIProfileView{}, err
	}
	return profileView(profile), nil
}

// AIProfileDelete removes a profile by ID.
func (s *Service) AIProfileDelete(id string) error {
	store, err := s.aiProfileStore()
	if err != nil {
		return err
	}
	return store.Delete(context.Background(), id)
}

// AIHistoryView is one saved turn. Attachments are never stored or returned.
type AIHistoryView struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	PaneID   string    `json:"pane_id,omitempty"`
	HostID   string    `json:"host_id,omitempty"`
	Question string    `json:"question"`
	Answer   string    `json:"answer"`
	Summary  string    `json:"summary,omitempty"`
}

// AIHistoryList returns saved turns, newest first.
func (s *Service) AIHistoryList() ([]AIHistoryView, error) {
	s.rt.mu.RLock()
	store := s.rt.aiHistory
	s.rt.mu.RUnlock()
	if store == nil {
		return nil, errors.New("app: vault is locked")
	}
	entries, err := store.List(context.Background())
	if err != nil {
		return nil, err
	}
	out := make([]AIHistoryView, 0, len(entries))
	for _, entry := range entries {
		out = append(out, AIHistoryView{
			ID: entry.ID, Time: entry.Time, PaneID: entry.PaneID, HostID: entry.HostID,
			Question: entry.Question, Answer: entry.Answer, Summary: entry.Summary,
		})
	}
	return out, nil
}

// AIHistoryDelete removes one saved turn.
func (s *Service) AIHistoryDelete(id string) error {
	s.rt.mu.RLock()
	store := s.rt.aiHistory
	s.rt.mu.RUnlock()
	if store == nil {
		return errors.New("app: vault is locked")
	}
	return store.Delete(context.Background(), id)
}

// AIHistoryClear removes every saved turn.
func (s *Service) AIHistoryClear() error {
	s.rt.mu.RLock()
	store := s.rt.aiHistory
	s.rt.mu.RUnlock()
	if store == nil {
		return errors.New("app: vault is locked")
	}
	return store.Clear(context.Background())
}

// AIHistoryUpdateSummary edits the summary of one saved turn.
func (s *Service) AIHistoryUpdateSummary(id, summary string) error {
	s.rt.mu.RLock()
	store := s.rt.aiHistory
	s.rt.mu.RUnlock()
	if store == nil {
		return errors.New("app: vault is locked")
	}
	return store.UpdateSummary(context.Background(), id, summary)
}

func (s *Service) aiProfileStore() (*ai.ProfileStore, error) {
	s.rt.mu.RLock()
	v := s.rt.vault
	s.rt.mu.RUnlock()
	if v == nil {
		return nil, errors.New("app: vault is locked")
	}
	return ai.NewProfileStore(v)
}

func profileFromInput(input AIProfileInput) ai.Profile {
	headers := make(map[string]string, len(input.Headers))
	for key, value := range input.Headers {
		headers[key] = value
	}
	return ai.Profile{
		ID:            input.ID,
		Name:          input.Name,
		Kind:          ai.ProviderKind(input.Kind),
		BaseURL:       input.BaseURL,
		APIKey:        input.APIKey,
		Model:         input.Model,
		TimeoutSec:    input.TimeoutSec,
		MaxTokens:     input.MaxTokens,
		ContextWindow: input.ContextWindow,
		OutputReserve: input.OutputReserve,
		Headers:       headers,
		Proxy:         input.Proxy,
		Cloud:         input.Cloud,
	}
}

func profileView(profile ai.Profile) AIProfileView {
	redacted := profile.Redacted()
	view := AIProfileView{
		ID:            profile.ID,
		Name:          profile.Name,
		Kind:          string(profile.Kind),
		BaseURL:       profile.BaseURL,
		Model:         profile.Model,
		TimeoutSec:    profile.TimeoutSec,
		MaxTokens:     profile.MaxTokens,
		ContextWindow: profile.ContextWindow,
		OutputReserve: profile.OutputReserve,
		Headers:       redacted.Headers,
		Proxy:         profile.Proxy,
		HasKey:        profile.APIKey != "",
		MaskedKey:     redacted.APIKey,
	}
	return view
}
