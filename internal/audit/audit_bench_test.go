package audit

import (
	"path/filepath"
	"testing"
)

func BenchmarkStoreAppend(b *testing.B) {
	store, err := NewStore(Options{Path: filepath.Join(b.TempDir(), "audit.bin"), MaxBytes: 64 << 20})
	if err != nil {
		b.Fatalf("NewStore() error = %v", err)
	}

	event := Event{Actor: ActorUser, Action: "connect", Host: "host", Result: "ok"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := store.Append(event); err != nil {
			b.Fatalf("Append() error = %v", err)
		}
	}
}
