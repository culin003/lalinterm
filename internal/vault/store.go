package vault

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

// Tx provides access to a consistent snapshot of the vault during an Update.
//
// Changes made through Tx are persisted only if the Update callback returns
// nil. A Tx is valid only for the duration of that callback.
type Tx interface {
	// Get decodes a bucket into dst. It returns ErrBucketNotFound when the
	// bucket does not exist.
	Get(key string, dst any) error
	// Put encodes value and stores it in the bucket.
	Put(key string, value any) error
	// Delete removes a bucket and reports whether it existed.
	Delete(key string) bool
	// Keys returns the bucket names in sorted order.
	Keys() []string
}

type document struct {
	Version int                        `json:"version"`
	Buckets map[string]json.RawMessage `json:"buckets"`
}

func newDocument() *document {
	return &document{
		Version: documentVersion,
		Buckets: make(map[string]json.RawMessage),
	}
}

func cloneDocument(src *document) *document {
	if src == nil {
		return newDocument()
	}

	dst := &document{
		Version: src.Version,
		Buckets: make(map[string]json.RawMessage, len(src.Buckets)),
	}
	for key, raw := range src.Buckets {
		dst.Buckets[key] = bytes.Clone(raw)
	}

	return dst
}

type transaction struct {
	doc     *document
	changed bool
}

func newTransaction(doc *document) *transaction {
	return &transaction{doc: cloneDocument(doc)}
}

func (t *transaction) Get(key string, dst any) error {
	if err := validateBucketKey(key); err != nil {
		return err
	}
	if dst == nil {
		return ErrNilDestination
	}

	raw, ok := t.doc.Buckets[key]
	if !ok {
		return ErrBucketNotFound
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("vault: decode bucket %q: %w", key, err)
	}

	return nil
}

func (t *transaction) Put(key string, value any) error {
	if err := validateBucketKey(key); err != nil {
		return err
	}

	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("vault: encode bucket %q: %w", key, err)
	}
	t.doc.Buckets[key] = raw
	t.changed = true

	return nil
}

func (t *transaction) Delete(key string) bool {
	if validateBucketKey(key) != nil {
		return false
	}
	if _, ok := t.doc.Buckets[key]; !ok {
		return false
	}

	delete(t.doc.Buckets, key)
	t.changed = true

	return true
}

func (t *transaction) Keys() []string {
	keys := make([]string, 0, len(t.doc.Buckets))
	for key := range t.doc.Buckets {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

func validateBucketKey(key string) error {
	if key == "" {
		return ErrInvalidBucketKey
	}
	if len(key) > 128 {
		return fmt.Errorf("%w: length %d exceeds 128", ErrInvalidBucketKey, len(key))
	}
	return nil
}
