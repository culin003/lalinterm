package workspace

import "testing"

// FuzzDecodeDocument checks that arbitrary JSON never panics and that a
// successfully decoded document either validates or is rejected cleanly.
func FuzzDecodeDocument(f *testing.F) {
	f.Add([]byte(`{"version":1,"tabs":[]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`[]`))
	f.Add([]byte(`{"version":1,"tabs":[{"id":"a","title":"t","layout":{"id":"n","kind":"pane","pane":{"id":"p"}}}]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var value Workspace
		if err := decodeDocument(data, &value); err != nil {
			return
		}
		_ = value.Validate()
	})
}
