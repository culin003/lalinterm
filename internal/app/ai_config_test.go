package app

import (
	"context"
	"strings"
	"testing"

	"github.com/cooper/lalinterm/internal/ai"
)

func validAIProfileInput() AIProfileInput {
	return AIProfileInput{
		Name:          "local",
		Kind:          string(ai.ProviderOpenAI),
		BaseURL:       "http://127.0.0.1:11434/v1",
		APIKey:        "sk-secret-1234",
		Model:         "qwen2.5",
		TimeoutSec:    30,
		MaxTokens:     4096,
		ContextWindow: 32768,
		OutputReserve: 4096,
	}
}

func newAITestService(t *testing.T) *Service {
	t.Helper()

	service := NewServiceWithOptions(ServiceOptions{
		Version:   "test",
		ConfigDir: t.TempDir(),
	})
	if err := service.VaultCreate("master-password"); err != nil {
		t.Fatalf("VaultCreate() error = %v", err)
	}
	return service
}

func aiProfileStore(t *testing.T, service *Service) *ai.ProfileStore {
	t.Helper()

	service.rt.mu.RLock()
	v := service.rt.vault
	service.rt.mu.RUnlock()
	store, err := ai.NewProfileStore(v)
	if err != nil {
		t.Fatalf("NewProfileStore() error = %v", err)
	}
	return store
}

func TestAIProfileLockedVault(t *testing.T) {
	t.Parallel()

	service := NewServiceWithOptions(ServiceOptions{Version: "test"})
	if _, err := service.AIProfileList(); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("AIProfileList(locked) error = %v", err)
	}
}

func TestAIProfileCRUDAndMasking(t *testing.T) {
	t.Parallel()

	service := newAITestService(t)

	view, err := service.AIProfileCreate(validAIProfileInput())
	if err != nil {
		t.Fatalf("AIProfileCreate() error = %v", err)
	}
	if !view.HasKey || strings.Contains(view.MaskedKey, "secret") {
		t.Fatalf("create view leaked key: %+v", view)
	}
	if !strings.HasSuffix(view.MaskedKey, "1234") {
		t.Fatalf("MaskedKey = %q", view.MaskedKey)
	}

	views, err := service.AIProfileList()
	if err != nil || len(views) != 1 {
		t.Fatalf("AIProfileList() = %v, %v", views, err)
	}
	if strings.Contains(views[0].MaskedKey, "secret") {
		t.Fatalf("list leaked key: %+v", views[0])
	}

	input := validAIProfileInput()
	input.ID = view.ID
	input.APIKey = ""
	input.Model = "updated-model"
	if _, err := service.AIProfileUpdate(input); err != nil {
		t.Fatalf("AIProfileUpdate() error = %v", err)
	}
	stored, err := aiProfileStore(t, service).Get(context.Background(), view.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.APIKey != "sk-secret-1234" || stored.Model != "updated-model" {
		t.Fatalf("after update: %+v", stored)
	}

	if err := service.AIProfileDelete(view.ID); err != nil {
		t.Fatalf("AIProfileDelete() error = %v", err)
	}
	views, err = service.AIProfileList()
	if err != nil || len(views) != 0 {
		t.Fatalf("after delete: %v, %v", views, err)
	}
}

func TestAIHistoryService(t *testing.T) {
	t.Parallel()

	service := newAITestService(t)
	if _, err := service.AIHistoryList(); err != nil {
		t.Fatalf("AIHistoryList() error = %v", err)
	}

	service.rt.mu.RLock()
	store := service.rt.aiHistory
	service.rt.mu.RUnlock()
	if err := store.Append(context.Background(), ai.HistoryEntry{
		PaneID: "pane-1", Question: "question", Answer: "answer",
	}); err != nil {
		t.Fatalf("Append() error = %v", err)
	}

	entries, err := service.AIHistoryList()
	if err != nil || len(entries) != 1 || entries[0].Question != "question" {
		t.Fatalf("AIHistoryList() = %v, %v", entries, err)
	}
	id := entries[0].ID
	if err := service.AIHistoryUpdateSummary(id, "edited"); err != nil {
		t.Fatalf("AIHistoryUpdateSummary() error = %v", err)
	}
	entries, _ = service.AIHistoryList()
	if entries[0].Summary != "edited" {
		t.Fatalf("summary = %q", entries[0].Summary)
	}
	if err := service.AIHistoryDelete(id); err != nil {
		t.Fatalf("AIHistoryDelete() error = %v", err)
	}
	if err := service.AIHistoryClear(); err != nil {
		t.Fatalf("AIHistoryClear() error = %v", err)
	}
}

func TestAIProfileInvalidInput(t *testing.T) {
	t.Parallel()

	service := newAITestService(t)

	input := validAIProfileInput()
	input.BaseURL = "https://api.openai.com/v1"
	if _, err := service.AIProfileCreate(input); err == nil {
		t.Fatal("AIProfileCreate(remote without cloud) = nil, want error")
	}

	input = validAIProfileInput()
	input.Kind = "unknown"
	if _, err := service.AIProfileCreate(input); err == nil {
		t.Fatal("AIProfileCreate(unknown kind) = nil, want error")
	}
}
