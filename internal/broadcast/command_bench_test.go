package broadcast

import (
	"testing"
)

func BenchmarkExportJSON(b *testing.B) {
	results := make([]Result, 100)
	for i := range results {
		results[i] = Result{TargetID: "target", HostID: "host", Stdout: "output", ExitCode: i % 2}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Export(results, "json"); err != nil {
			b.Fatalf("Export() error = %v", err)
		}
	}
}
