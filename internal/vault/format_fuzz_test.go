package vault

import "testing"

// FuzzParseFile exercises the binary vault parser with arbitrary bytes.
func FuzzParseFile(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("LALVAULT"))
	f.Add(make([]byte, fileHeaderSize))
	f.Add(append([]byte{'L', 'A', 'L', 'V', 'A', 'U', 'L', 'T'}, make([]byte, 256)...))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _, err := parseFile(data)
		if err != nil {
			return
		}
		// A successful parse must produce a header that can be re-encoded and
		// parsed again without changing its fields.
		header, payload := mustParse(t, data)
		encoded := encodeFile(header, payload)
		again, _, err := parseFile(encoded)
		if err != nil {
			t.Fatalf("parseFile(encodeFile()) error = %v", err)
		}
		if again != header {
			t.Fatalf("header changed after round trip: %+v -> %+v", header, again)
		}
	})
}

func mustParse(t *testing.T, data []byte) (fileHeader, []byte) {
	t.Helper()

	header, payload, err := parseFile(data)
	if err != nil {
		t.Fatalf("parseFile() error = %v", err)
	}
	return header, payload
}
