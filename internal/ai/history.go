package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/cooper/lalinterm/internal/vault"
)

const (
	historyBucket       = "ai/history"
	historyDocVersion   = 1
	MaxHistoryEntries   = 200
	maxHistoryBytes     = 4 << 20
	maxHistoryTextBytes = 8 << 10
)

var (
	// ErrHistoryNotFound means the requested entry does not exist.
	ErrHistoryNotFound = errors.New("ai: history entry not found")
)

// HistoryEntry is one saved turn. Attachments are deliberately absent: only
// the user's question and the model answer are stored, encrypted in the vault.
type HistoryEntry struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	PaneID   string    `json:"pane_id,omitempty"`
	HostID   string    `json:"host_id,omitempty"`
	Question string    `json:"question"`
	Answer   string    `json:"answer"`
	Summary  string    `json:"summary,omitempty"`
}

type historyDocument struct {
	Version int            `json:"version"`
	Entries []HistoryEntry `json:"entries"`
}

// HistoryStore persists bounded conversations in the encrypted vault.
type HistoryStore struct {
	vault *vault.Vault
}

// NewHistoryStore creates a store backed by v.
func NewHistoryStore(v *vault.Vault) (*HistoryStore, error) {
	if v == nil {
		return nil, ErrNilVault
	}
	return &HistoryStore{vault: v}, nil
}

// List returns newest-first entries.
func (s *HistoryStore) List(ctx context.Context) ([]HistoryEntry, error) {
	var doc historyDocument
	if err := s.vault.Get(ctx, historyBucket, &doc); err != nil {
		if errors.Is(err, vault.ErrBucketNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if doc.Version != historyDocVersion {
		return nil, fmt.Errorf("%w: history schema %d", ErrInvalidConfig, doc.Version)
	}
	out := append([]HistoryEntry(nil), doc.Entries...)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// Append stores one turn, trimming oldest entries and text to hard limits.
func (s *HistoryStore) Append(ctx context.Context, entry HistoryEntry) error {
	if entry.Question == "" && entry.Answer == "" {
		return nil
	}
	entry.Question = truncateHead(sanitizeText(entry.Question), maxHistoryTextBytes)
	entry.Answer = truncateHead(sanitizeText(entry.Answer), maxHistoryTextBytes)
	entry.Summary = truncateHead(sanitizeText(entry.Summary), maxHistoryTextBytes)

	return s.vault.Update(ctx, func(tx vault.Tx) error {
		doc, err := loadHistory(tx)
		if err != nil {
			return err
		}
		id, err := newHistoryID()
		if err != nil {
			return err
		}
		entry.ID = id
		if entry.Time.IsZero() {
			entry.Time = time.Now().UTC()
		}
		doc.Entries = append(doc.Entries, entry)
		for len(doc.Entries) > MaxHistoryEntries || historyBytes(doc) > maxHistoryBytes {
			doc.Entries = doc.Entries[1:]
		}
		return tx.Put(historyBucket, doc)
	})
}

// Delete removes one entry.
func (s *HistoryStore) Delete(ctx context.Context, id string) error {
	return s.vault.Update(ctx, func(tx vault.Tx) error {
		doc, err := loadHistory(tx)
		if err != nil {
			return err
		}
		for i, entry := range doc.Entries {
			if entry.ID == id {
				doc.Entries = append(doc.Entries[:i], doc.Entries[i+1:]...)
				return tx.Put(historyBucket, doc)
			}
		}
		return ErrHistoryNotFound
	})
}

// Clear removes every entry.
func (s *HistoryStore) Clear(ctx context.Context) error {
	return s.vault.Delete(ctx, historyBucket)
}

// UpdateSummary edits the AI-generated summary of one entry.
func (s *HistoryStore) UpdateSummary(ctx context.Context, id, summary string) error {
	summary = truncateHead(sanitizeText(summary), maxHistoryTextBytes)
	return s.vault.Update(ctx, func(tx vault.Tx) error {
		doc, err := loadHistory(tx)
		if err != nil {
			return err
		}
		for i := range doc.Entries {
			if doc.Entries[i].ID == id {
				doc.Entries[i].Summary = summary
				return tx.Put(historyBucket, doc)
			}
		}
		return ErrHistoryNotFound
	})
}

func loadHistory(tx vault.Tx) (historyDocument, error) {
	var doc historyDocument
	if err := tx.Get(historyBucket, &doc); err != nil {
		if errors.Is(err, vault.ErrBucketNotFound) {
			return historyDocument{Version: historyDocVersion}, nil
		}
		return historyDocument{}, err
	}
	if doc.Version != historyDocVersion {
		return historyDocument{}, fmt.Errorf("%w: history schema %d", ErrInvalidConfig, doc.Version)
	}
	return doc, nil
}

func historyBytes(doc historyDocument) int {
	total := 0
	for _, entry := range doc.Entries {
		total += len(entry.Question) + len(entry.Answer) + len(entry.Summary)
	}
	return total
}

func newHistoryID() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("ai: generate history id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}
