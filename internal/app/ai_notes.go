package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cooper/lalinterm/internal/vault"
)

const (
	notesBucket    = "ai/notes"
	maxNoteBytes   = 8 << 10
	maxNoteHostLen = 128
)

var errInvalidNote = errors.New("app: invalid host note")

// AINoteGet returns the user-editable note for hostID, if any.
func (s *Service) AINoteGet(hostID string) (string, error) {
	if err := validateNoteHost(hostID); err != nil {
		return "", err
	}
	s.rt.mu.RLock()
	v := s.rt.vault
	s.rt.mu.RUnlock()
	if v == nil {
		return "", errors.New("app: vault is locked")
	}
	var notes map[string]string
	if err := v.Get(context.Background(), notesBucket, &notes); err != nil {
		if errors.Is(err, vault.ErrBucketNotFound) {
			return "", nil
		}
		return "", err
	}
	return notes[hostID], nil
}

// AINoteSet saves the note for hostID. An empty note removes it.
func (s *Service) AINoteSet(hostID, note string) error {
	if err := validateNoteHost(hostID); err != nil {
		return err
	}
	if len(note) > maxNoteBytes || strings.ContainsFunc(note, func(r rune) bool { return r < 0x20 && r != '\n' }) {
		return fmt.Errorf("%w: note too long or contains control characters", errInvalidNote)
	}
	s.rt.mu.RLock()
	v := s.rt.vault
	s.rt.mu.RUnlock()
	if v == nil {
		return errors.New("app: vault is locked")
	}
	return v.Update(context.Background(), func(tx vault.Tx) error {
		notes := make(map[string]string)
		if err := tx.Get(notesBucket, &notes); err != nil && !errors.Is(err, vault.ErrBucketNotFound) {
			return err
		}
		if strings.TrimSpace(note) == "" {
			delete(notes, hostID)
		} else {
			notes[hostID] = note
		}
		return tx.Put(notesBucket, notes)
	})
}

func validateNoteHost(hostID string) error {
	if strings.TrimSpace(hostID) == "" || len(hostID) > maxNoteHostLen ||
		strings.ContainsFunc(hostID, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("%w: invalid host id", errInvalidNote)
	}
	return nil
}
