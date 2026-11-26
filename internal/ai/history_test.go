package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHistoryStoreLifecycle(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, v := newTestProfileStore(t)
	store, err := NewHistoryStore(v)
	if err != nil {
		t.Fatalf("NewHistoryStore() error = %v", err)
	}
	if got, err := store.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("initial List() = %v, %v", got, err)
	}

	first := HistoryEntry{PaneID: "pane-1", HostID: "h1", Question: "token=abc question", Answer: "answer one"}
	if err := store.Append(ctx, first); err != nil {
		t.Fatalf("Append() error = %v", err)
	}
	second := HistoryEntry{PaneID: "pane-1", Question: "second question", Answer: "answer two"}
	if err := store.Append(ctx, second); err != nil {
		t.Fatalf("Append() error = %v", err)
	}

	entries, err := store.List(ctx)
	if err != nil || len(entries) != 2 {
		t.Fatalf("List() = %v, %v", entries, err)
	}
	if entries[0].Question != "second question" || !strings.Contains(entries[1].Question, "question") {
		t.Fatalf("not newest-first: %+v", entries)
	}
	if strings.Contains(entries[1].Question, "abc") {
		t.Fatalf("question was not sanitized: %q", entries[1].Question)
	}

	if err := store.UpdateSummary(ctx, entries[0].ID, "edited summary"); err != nil {
		t.Fatalf("UpdateSummary() error = %v", err)
	}
	entries, _ = store.List(ctx)
	if entries[0].Summary != "edited summary" {
		t.Fatalf("summary = %q", entries[0].Summary)
	}
	if err := store.UpdateSummary(ctx, "missing", "x"); !errors.Is(err, ErrHistoryNotFound) {
		t.Fatalf("UpdateSummary(missing) error = %v", err)
	}

	if err := store.Delete(ctx, entries[0].ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if err := store.Clear(ctx); err != nil {
		t.Fatalf("Clear() error = %v", err)
	}
	if got, err := store.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("after clear = %v, %v", got, err)
	}
	if _, err := NewHistoryStore(nil); !errors.Is(err, ErrNilVault) {
		t.Fatalf("NewHistoryStore(nil) error = %v", err)
	}
}
