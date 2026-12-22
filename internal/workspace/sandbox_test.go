package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSandbox_BlocksTraversalSymlinkEscapeAndSensitiveFiles(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()

	secretOutside := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secretOutside, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretOutside, filepath.Join(ws, "escape_link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("API_KEY=123"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("safe-content"), 0o644); err != nil {
		t.Fatal(err)
	}

	sb, err := NewSandbox(ws)
	if err != nil {
		t.Fatalf("NewSandbox failed: %v", err)
	}

	// 1. Path traversal must fail closed.
	if _, _, err := sb.ReadFile("../secret.txt"); !errors.Is(err, ErrOutsideWorkspace) {
		t.Fatalf("expected ErrOutsideWorkspace on traversal, got %v", err)
	}

	// 2. Symlink pointing outside workspace must fail closed.
	if _, _, err := sb.ReadFile("escape_link.txt"); !errors.Is(err, ErrOutsideWorkspace) {
		t.Fatalf("expected ErrOutsideWorkspace on symlink escape, got %v", err)
	}

	// 3. .env must be hard-denied.
	if _, _, err := sb.ReadFile(".env"); !errors.Is(err, ErrSensitivePath) {
		t.Fatalf("expected ErrSensitivePath on .env, got %v", err)
	}

	// 4. Normal file inside workspace succeeds.
	got, truncated, err := sb.ReadFile("hello.txt")
	if err != nil || truncated || got != "safe-content" {
		t.Fatalf("expected safe-content, got (%q, %v, %v)", got, truncated, err)
	}
}
