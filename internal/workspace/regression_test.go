package workspace

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func newSandbox(t *testing.T) (*Sandbox, string) {
	t.Helper()
	dir := t.TempDir()
	sb, err := NewSandbox(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sb.Close() })
	return sb, dir
}

func TestWriteFile_DanglingSymlinkCannotEscape(t *testing.T) {
	sb, dir := newSandbox(t)
	target := filepath.Join(t.TempDir(), "pwned")
	if err := os.Symlink(target, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := sb.WriteFile("link", []byte("x")); err == nil {
		t.Error("write through a dangling symlink succeeded")
	}
	if _, err := os.Lstat(target); err == nil {
		t.Fatal("file was created outside the workspace")
	}
}

func TestSandbox_DeniesSensitiveAndOddPaths(t *testing.T) {
	sb, dir := newSandbox(t)
	for _, p := range []string{".git/hooks/pre-commit", ".npmrc", "deploy/.kube/config", "a/server.KEY", "new/secrets/x", "../x/y", "/etc/passwd"} {
		if err := sb.WriteFile(p, []byte("x")); err == nil {
			t.Errorf("write to %s was allowed", p)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, _, err := sb.ReadFile("fifo"); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("reading a FIFO should fail")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
	if err := sb.WriteFile("big", make([]byte, MaxWriteBytes+1)); err == nil {
		t.Error("oversized write was allowed")
	}
	if _, _, err := sb.ReadFile("nope/missing.txt"); err == nil || strings.Contains(err.Error(), dir) {
		t.Errorf("error should exist and not leak the host path: %v", err)
	}
}

// The client is exercised over a real Unix socket, as in production.
func TestClientHandler_RoundTrip(t *testing.T) {
	sb, dir := newSandbox(t)
	sockDir, err := os.MkdirTemp("/tmp", "eai")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	sock := filepath.Join(sockDir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewHandler(sb)}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	c, ctx := NewClient(sock), context.Background()

	// Quotes and control characters expand when escaped; the old client cut such files off mid-JSON.
	big := strings.Repeat("\"\x01", MaxReadBytes/2)
	if err := c.WriteFile(ctx, "sub/dir/big.txt", big); err != nil {
		t.Fatal(err)
	}
	if got, trunc, err := c.ReadFile(ctx, "sub/dir/big.txt"); err != nil || trunc || got != big {
		t.Fatalf("round trip failed: len=%d trunc=%v err=%v", len(got), trunc, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("NEEDLE"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteFile(ctx, "a.go", "one\nfind needle here\n"); err != nil {
		t.Fatal(err)
	}
	hits, err := c.SearchContent(ctx, "", "NEEDLE")
	if err != nil || !slices.Equal(hits, []string{"a.go:2: find needle here"}) {
		t.Fatalf("search = %q, %v", hits, err)
	}
	if files, err := c.SearchFiles(ctx, ".", "BIG"); err != nil || !slices.Equal(files, []string{"sub/dir/big.txt"}) {
		t.Fatalf("files = %q, %v", files, err)
	}
	if _, _, err := c.ReadFile(ctx, ".env"); err == nil || !strings.Contains(err.Error(), "hard-denied") {
		t.Fatalf("expected a denial, got %v", err)
	}
}
