//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMissingLibrariesLdd(t *testing.T) {
	text := "\tlinux-vdso.so.1 (0x00007ffd)\n" +
		"\tlibwebkitgtk-6.0.so.4 => /usr/lib/libwebkitgtk-6.0.so.4 (0x00007f)\n" +
		"\tlibgtk-4.so.1 => not found\n" +
		"\tlibsoup-3.0.so.0 => not found\n"

	got := parseMissingLibraries(text)
	want := []string{"libgtk-4.so.1", "libsoup-3.0.so.0"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("parseMissingLibraries() = %v, want %v", got, want)
	}
}

func TestParseMissingLibrariesLoaderError(t *testing.T) {
	cases := map[string]string{
		"glibc": "lalinterm.bin: error while loading shared libraries: " +
			"libwebkitgtk-6.0.so.4: cannot open shared object file: No such file or directory",
		"musl": "Error loading shared library libsoup-3.0.so.0: " +
			"No such file or directory (needed by lalinterm.bin)",
	}
	want := map[string]string{
		"glibc": "libwebkitgtk-6.0.so.4",
		"musl":  "libsoup-3.0.so.0",
	}
	for name, text := range cases {
		got := parseMissingLibraries(text)
		if len(got) != 1 || got[0] != want[name] {
			t.Fatalf("%s: parseMissingLibraries() = %v, want %q", name, got, want[name])
		}
	}
}

func TestParseMissingLibrariesHealthy(t *testing.T) {
	text := "\tlinux-vdso.so.1 (0x00007ffd)\n" +
		"\tlibc.so.6 => /usr/lib/libc.so.6 (0x00007f)\n"
	if got := parseMissingLibraries(text); len(got) != 0 {
		t.Fatalf("parseMissingLibraries() = %v, want none", got)
	}
}

func TestDistroHintFromOSRelease(t *testing.T) {
	cases := []struct {
		name       string
		osRelease  string
		wantPretty string
		wantFamily int
	}{
		{
			name:       "endeavouros",
			osRelease:  "NAME=\"EndeavourOS\"\nPRETTY_NAME=\"EndeavourOS\"\nID=endeavouros\nID_LIKE=arch\n",
			wantPretty: "EndeavourOS",
			wantFamily: 2,
		},
		{
			name:       "ubuntu",
			osRelease:  "NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.2 LTS\"\nID=ubuntu\nID_LIKE=debian\n",
			wantPretty: "Ubuntu 24.04.2 LTS",
			wantFamily: 0,
		},
		{
			name:       "fedora-like",
			osRelease:  "NAME=\"Rocky Linux\"\nID=rocky\nID_LIKE=\"rhel centos fedora\"\n",
			wantPretty: "Rocky Linux",
			wantFamily: 1,
		},
		{
			name:       "unknown",
			osRelease:  "NAME=\"SomeOS\"\nID=someos\n",
			wantPretty: "SomeOS",
			wantFamily: -1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pretty, family := distroHintFromOSRelease(tc.osRelease)
			if pretty != tc.wantPretty || family != tc.wantFamily {
				t.Fatalf("distroHintFromOSRelease() = (%q, %d), want (%q, %d)",
					pretty, family, tc.wantPretty, tc.wantFamily)
			}
		})
	}
}

func TestDependencyMessageUsesMatchedDistro(t *testing.T) {
	msg := dependencyMessage([]string{"libgtk-4.so.1"}, "EndeavourOS", 2)

	for _, want := range []string{
		"libgtk-4.so.1",
		"EndeavourOS",
		"sudo pacman -S gtk4 webkitgtk-6.0",
		"sudo apt install libgtk-4-1 libwebkitgtk-6.0-4",
		"sudo dnf install gtk4 webkitgtk6.0",
		"INSTALL.md",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("dependencyMessage() missing %q:\n%s", want, msg)
		}
	}
	if got := strings.Count(msg, "sudo pacman -S gtk4 webkitgtk-6.0"); got != 1 {
		t.Fatalf("pacman command repeated %d times, want 1:\n%s", got, msg)
	}
}

func TestDependencyMessageUnknownDistroListsAll(t *testing.T) {
	msg := dependencyMessage([]string{"libgtk-4.so.1"}, "", -1)
	for _, f := range distroFamilies {
		if !strings.Contains(msg, f.command) {
			t.Fatalf("dependencyMessage() missing %q:\n%s", f.command, msg)
		}
	}
	if strings.Contains(msg, "你的系统") {
		t.Fatalf("dependencyMessage() should not guess a distro:\n%s", msg)
	}
}

func TestFindRealBinaryPrefersSibling(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, realBinaryName)
	if err := os.WriteFile(real, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := findRealBinary(dir)
	if err != nil {
		t.Fatalf("findRealBinary() error = %v", err)
	}
	if got != real {
		t.Fatalf("findRealBinary() = %q, want %q", got, real)
	}
}

func TestFindRealBinaryMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := findRealBinary(t.TempDir()); err == nil {
		t.Fatal("findRealBinary() error = nil, want missing binary error")
	}
}
