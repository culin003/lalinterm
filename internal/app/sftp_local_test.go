package app

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSftpLocalOperationsStayInHome pins the local file manager to the user's
// home directory: browsing, creating and deleting must never reach the rest
// of the disk, while relative paths keep resolving against home.
func TestSftpLocalOperationsStayInHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(home, "docs"), 0o750); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	service := NewService("v1")

	entries, err := service.SftpLocalList("")
	if err != nil {
		t.Fatalf("SftpLocalList(home) error = %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "docs" {
		t.Fatalf("SftpLocalList(home) = %+v, want the docs entry", entries)
	}
	if want := filepath.Join(home, "docs"); entries[0].Path != want {
		t.Fatalf("entry path = %q, want %q", entries[0].Path, want)
	}

	if _, err := service.SftpLocalList("docs"); err != nil {
		t.Fatalf("SftpLocalList(relative) error = %v", err)
	}
	if _, err := service.SftpLocalList(filepath.Join(home, "docs")); err != nil {
		t.Fatalf("SftpLocalList(absolute) error = %v", err)
	}
	if _, err := service.SftpLocalList(string(filepath.Separator) + "etc"); err == nil {
		t.Fatal("SftpLocalList(/etc) error = nil, want a rejection outside home")
	}

	if err := service.SftpLocalMkdir("sub"); err != nil {
		t.Fatalf("SftpLocalMkdir() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "sub")); err != nil {
		t.Fatalf("Stat(created) error = %v", err)
	}

	outside := filepath.Join(filepath.Dir(home), "escape")
	if err := service.SftpLocalMkdir(outside); err == nil {
		t.Fatal("SftpLocalMkdir(outside home) error = nil")
	}
	if err := service.SftpLocalRemove(outside); err == nil {
		t.Fatal("SftpLocalRemove(outside home) error = nil")
	}
}
