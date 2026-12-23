package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// serve puts a sandbox behind a real socket, as in the workspace-runner container.
func serve(t *testing.T, sb *Sandbox) *Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "ws") // t.TempDir can be too long for a socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewHandler(sb)}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return NewClient(ln.Addr().String())
}

func put(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIn_KeepsEveryPathInsideTheFolder(t *testing.T) {
	sb, dir := newSandbox(t)
	put(t, dir, "one/main.go", "package one")
	put(t, dir, "two/secret-plan.txt", "do not read")
	if err := os.Symlink(filepath.Join(dir, "two"), filepath.Join(dir, "one", "link")); err != nil {
		t.Fatal(err)
	}
	ctx, whole := context.Background(), serve(t, sb)
	one := whole.In("one")

	if got, _, err := one.ReadFile(ctx, "main.go"); err != nil || got != "package one" {
		t.Fatalf("read in the folder: %q %v", got, err)
	}
	for _, p := range []string{"../two/secret-plan.txt", "link/secret-plan.txt", filepath.Join(dir, "two/secret-plan.txt")} {
		if got, _, err := one.ReadFile(ctx, p); err == nil {
			t.Errorf("%s was readable from the other folder: %q", p, got)
		}
		if err := one.WriteFile(ctx, p, "changed"); err == nil {
			t.Errorf("%s was writable from the other folder", p)
		}
	}
	if found, err := one.SearchContent(ctx, "", "do not read"); err != nil || len(found) != 0 {
		t.Errorf("the search left the folder: %v %v", found, err)
	}
	for _, root := range []string{"../", "/etc", "missing", "one/main.go", "one/../.ssh"} {
		if _, err := whole.In(root).ListDirectory(ctx, "."); err == nil {
			t.Errorf("%q was opened as a folder", root)
		}
	}
	if err := one.WriteFile(ctx, "new/file.go", "package new"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "one/new/file.go")); err != nil || string(got) != "package new" {
		t.Errorf("written to the wrong place: %q %v", got, err)
	}
}

func TestListFolders_ShowsOnlyFoldersAPersonWouldChoose(t *testing.T) {
	sb, dir := newSandbox(t)
	for _, d := range []string{"App’s 1", "app/src", ".git", ".ssh", "secrets", "node_modules"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, dir, "readme.md", "x")
	c := serve(t, sb)
	got, err := c.ListFolders(context.Background(), ".")
	if err != nil || got.Path != "." || !slices.Equal(got.Folders, []string{"App’s 1", "app"}) || got.Truncated {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = c.ListFolders(context.Background(), "app/src/../src/")
	if err != nil || got.Path != "app/src" || got.Folders == nil {
		t.Fatalf("%+v %v", got, err)
	}
	var refused *Error
	if _, err = c.ListFolders(context.Background(), "nope"); !errors.As(err, &refused) || refused.Status != http.StatusNotFound {
		t.Fatalf("missing folder: %v", err)
	}
}

func TestClient_SaysWhenTheRunnerIsOff(t *testing.T) {
	_, err := NewClient(filepath.Join(t.TempDir(), "none")).ListFolders(context.Background(), ".")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestExplain_SaysWhatToDoOnTheMac(t *testing.T) {
	wrap := func(err error) error {
		return fmt.Errorf("x: %w", &fs.PathError{Op: "open", Path: "a", Err: err})
	}
	for err, want := range map[error]string{syscall.EDEADLK: "iCloud", syscall.EPERM: "Files and Folders", syscall.EACCES: "Files and Folders"} {
		if got := explain(wrap(err)).Error(); !strings.Contains(got, want) {
			t.Errorf("%v: %q", err, got)
		}
	}
	if got := explain(ErrSensitivePath); got != ErrSensitivePath {
		t.Errorf("a denied path got another reason: %v", got)
	}
}
