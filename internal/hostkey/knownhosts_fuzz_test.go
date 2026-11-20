package hostkey

import "testing"

// FuzzParseKnownHosts exercises the known_hosts line parser with arbitrary
// input; malformed lines must be rejected without panics.
func FuzzParseKnownHosts(f *testing.F) {
	f.Add([]byte(""))
	f.Add([]byte("# comment\n"))
	f.Add([]byte("host ssh-ed25519 AAAA\n"))
	f.Add([]byte("|1|abc|def ssh-ed25519 AAAA\n"))
	f.Add([]byte("*.example.com ssh-rsa AAAA\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		entries, err := parseKnownHosts(data)
		if err == nil && len(entries) > maxEntries {
			t.Fatalf("too many entries: %d", len(entries))
		}
		for host, keys := range entries {
			if host == "" {
				t.Fatal("empty host key")
			}
			if len(keys) > maxKeysPerHost {
				t.Fatalf("too many keys for %s", host)
			}
		}
	})
}
