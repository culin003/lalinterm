package sftp

import (
	"context"
	"strings"
	"testing"
)

func BenchmarkTransferFile(b *testing.B) {
	data := strings.Repeat("x", 1<<20)
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		source := newMemFS()
		writeBenchFile(source, "/src", data)
		destination := newMemFS()
		if err := Transfer(context.Background(), source, "/src", destination, "/dst", TransferOptions{}); err != nil {
			b.Fatalf("Transfer() error = %v", err)
		}
	}
}

func writeBenchFile(fs *memFS, name, data string) {
	writer, _ := fs.Create(context.Background(), name, 0o600)
	_, _ = writer.Write([]byte(data))
	_ = writer.Close()
}
