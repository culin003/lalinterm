package ai

import (
	"errors"
	"strings"
	"testing"
)

func TestToolResultStore(t *testing.T) {
	t.Parallel()

	store := NewToolResultStore()
	id := store.Put("df", []byte("password=secret\nFilesystem 92%\nERROR: disk full"))
	if id == "" || store.Len() != 1 {
		t.Fatalf("Put() id=%q len=%d", id, store.Len())
	}

	data, err := store.Get(id, 0, 1024)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if strings.Contains(string(data), "secret") || !strings.Contains(string(data), "92%") {
		t.Fatalf("Get() = %q", data)
	}

	partial, err := store.Get(id, 21, 30)
	if err != nil || !strings.Contains(string(partial), "Filesystem") || !strings.Contains(string(partial), "92%") {
		t.Fatalf("Get(range) = %q, %v", partial, err)
	}
	if _, err := store.Get(id, -1, 1); !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("Get(negative) error = %v", err)
	}
	if _, err := store.Get("missing", 0, 1); !errors.Is(err, ErrToolResultNotFound) {
		t.Fatalf("Get(missing) error = %v", err)
	}

	found, err := store.Search(id, "error")
	if err != nil || !strings.Contains(string(found), "ERROR") || strings.Contains(string(found), "secret") {
		t.Fatalf("Search() = %q, %v", found, err)
	}
	if _, err := store.Search(id, " "); !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("Search(blank) error = %v", err)
	}

	list := store.List()
	if len(list) != 1 || list[0].ID != id || list[0].Tool != "df" {
		t.Fatalf("List() = %+v", list)
	}

	store.Clear()
	if store.Len() != 0 || len(store.List()) != 0 {
		t.Fatal("Clear() did not empty store")
	}
}

func TestToolResultStoreEviction(t *testing.T) {
	t.Parallel()

	store := NewToolResultStore()
	for i := 0; i < MaxToolResults+5; i++ {
		store.Put("tool", []byte(strings.Repeat("x", 100)))
	}
	if store.Len() != MaxToolResults {
		t.Fatalf("Len() = %d, want %d", store.Len(), MaxToolResults)
	}
}

func TestMaskObservation(t *testing.T) {
	t.Parallel()

	messages := []Message{
		{Role: "user", Content: "q"},
		{Role: "tool", Name: "df", ToolCallID: "tc1", Content: "first output"},
		{Role: "assistant", Content: "thinking"},
		{Role: "tool", Name: "ss", ToolCallID: "tc2", Content: "second output"},
	}
	messages[1].ResultID = "res-abc"
	masked := MaskObservation(messages, 1)
	if !strings.Contains(masked[1].Content, "elided") || masked[3].Content != "second output" {
		t.Fatalf("newest tool result should be kept: %+v", masked)
	}
	if !strings.Contains(masked[1].Content, "id=res-abc") || strings.Contains(masked[1].Content, "id=tc1") {
		t.Fatalf("placeholder must use stored result handle: %q", masked[1].Content)
	}
	masked = MaskObservation(messages, 0)
	if !strings.Contains(masked[1].Content, "elided") || !strings.Contains(masked[3].Content, "elided") {
		t.Fatalf("old tool results not masked: %+v", masked)
	}
	if got := ExtractToolResultID(masked[1].Content); got != "res-abc" {
		t.Fatalf("ExtractToolResultID() = %q", got)
	}
	if messages[1].Content != "first output" {
		t.Fatal("MaskObservation mutated input")
	}
}
