package terminal

import (
	"bytes"
	"testing"
)

func BenchmarkFlowWrite(b *testing.B) {
	flow, err := NewFlow(FlowOptions{ChunkSize: ChunkSize, Interval: -1, MaxPending: MaxPending})
	if err != nil {
		b.Fatalf("NewFlow() error = %v", err)
	}
	defer func() { _ = flow.Close() }()

	data := bytes.Repeat([]byte("x"), 4096)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := flow.Write(data); err != nil {
			b.Fatalf("Write() error = %v", err)
		}
	}
}
