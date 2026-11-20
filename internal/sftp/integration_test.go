package sftp

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pkgsftp "github.com/pkg/sftp"
)

func startSFTPTestServer(t *testing.T, root string) *pkgsftp.Client {
	t.Helper()

	serverConn, clientConn := net.Pipe()
	server, err := pkgsftp.NewServer(serverConn, pkgsftp.WithServerWorkingDirectory(root))
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve()
	}()

	client, err := pkgsftp.NewClientPipe(clientConn, clientConn)
	if err != nil {
		t.Fatalf("NewClientPipe() error = %v", err)
	}

	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
		_ = clientConn.Close()
		_ = serverConn.Close()
		<-done
	})

	return client
}

func TestRemoteFS_RealServer(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	remotePath := filepath.Join(root, "remote.txt")
	if err := os.WriteFile(remotePath, []byte("remote content"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	client := startSFTPTestServer(t, root)
	remote := NewRemoteFS(client)
	ctx := context.Background()

	entries, err := List(ctx, remote, root, ListOptions{Limit: 16})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	found := false
	for _, entry := range entries {
		if entry.Name == "remote.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("entries = %+v", entries)
	}

	localRoot := t.TempDir()
	local, err := NewLocalFS(localRoot)
	if err != nil {
		t.Fatalf("NewLocalFS() error = %v", err)
	}
	if err := Transfer(ctx, remote, remotePath, local, "downloaded.txt", TransferOptions{}); err != nil {
		t.Fatalf("download error = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(localRoot, "downloaded.txt")) //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(data) != "remote content" {
		t.Fatalf("downloaded content = %q", data)
	}

	source, err := NewLocalFS(localRoot)
	if err != nil {
		t.Fatalf("NewLocalFS() error = %v", err)
	}
	uploadPath := filepath.Join(root, "uploaded.txt")
	if err := Transfer(ctx, source, "downloaded.txt", remote, uploadPath, TransferOptions{}); err != nil {
		t.Fatalf("upload error = %v", err)
	}
	uploaded, err := os.ReadFile(uploadPath) //nolint:gosec // Test-controlled temporary path.
	if err != nil {
		t.Fatalf("ReadFile(upload) error = %v", err)
	}
	if string(uploaded) != "remote content" {
		t.Fatalf("uploaded content = %q", uploaded)
	}

	entry, err := remote.Stat(ctx, uploadPath)
	if err != nil || entry.Size != int64(len("remote content")) {
		t.Fatalf("Stat(upload) = %+v, %v", entry, err)
	}
	if got := remote.Join(root, "a", "b.txt"); !strings.HasSuffix(got, "a/b.txt") {
		t.Fatalf("Join() = %q", got)
	}

	dir := filepath.Join(root, "tree")
	if err := remote.MkdirAll(ctx, dir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	nested := filepath.Join(dir, "nested.txt")
	writer, err := remote.Create(ctx, nested, 0o640)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_, _ = writer.Write([]byte("nested"))
	_ = writer.Close()
	if err := remote.Chmod(ctx, nested, 0o600); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	stamp := time.Date(2024, 7, 1, 0, 0, 0, 0, time.UTC)
	if err := remote.Chtimes(ctx, nested, stamp, stamp); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := remote.Symlink(ctx, nested, link); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if target, err := remote.ReadLink(ctx, link); err != nil || target != nested {
		t.Fatalf("ReadLink() = %q, %v", target, err)
	}

	treeLocal := t.TempDir()
	treeFS, err := NewLocalFS(treeLocal)
	if err != nil {
		t.Fatalf("NewLocalFS() error = %v", err)
	}
	if err := Transfer(ctx, remote, dir, treeFS, "tree", TransferOptions{Recursive: true, PreserveMode: true, PreserveTimes: true}); err != nil {
		t.Fatalf("recursive download error = %v", err)
	}
	data, err = os.ReadFile(filepath.Join(treeLocal, "tree", "nested.txt")) //nolint:gosec // Test-controlled temporary path.
	if err != nil || string(data) != "nested" {
		t.Fatalf("recursive content = %q, %v", data, err)
	}
}
