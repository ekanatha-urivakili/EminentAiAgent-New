package workspace

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	MaxReadBytes   = 1 << 20 // 1 MiB cap per file read
	MaxWriteBytes  = 1 << 20 // 1 MiB cap per file write
	MaxListEntries = 256

	maxListFolders    = 1000
	maxSearchMatches  = 100
	maxSearchFiles    = 20000
	maxSearchLineSize = 240
)

var (
	ErrOutsideWorkspace = errors.New("path escapes authorized workspace")
	ErrSensitivePath    = errors.New("access to sensitive credential path is hard-denied")
	ErrTooLarge         = errors.New("content exceeds the workspace write limit")
	ErrNotRegular       = errors.New("not a regular file")

	errInCloud  = errors.New("this file is in iCloud and not on the Mac: in Finder, Control-click it and choose Keep Downloaded")
	errNoAccess = errors.New("access denied: on the Mac, allow Docker in System Settings, Privacy & Security, Files and Folders")
)

// skipDirs are dependency and build directories that searches never descend into.
var skipDirs = map[string]bool{"node_modules": true, "vendor": true, "dist": true, "bin": true, "target": true}

// Sandbox enforces containment and sensitive-file hard-denies inside a root directory.
// All I/O goes through os.Root, so a symlink swapped in after the path check (or a dangling
// symlink that points outside) still cannot escape the workspace.
type Sandbox struct {
	root string
	fsys *os.Root
}

// NewSandbox creates a workspace sandbox anchored at the canonical symlink-resolved root.
func NewSandbox(root string) (*Sandbox, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("abs workspace root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root symlinks: %w", err)
	}
	fsys, err := os.OpenRoot(resolved)
	if err != nil {
		return nil, fmt.Errorf("workspace root must be an existing directory: %w", err)
	}
	return &Sandbox{root: resolved, fsys: fsys}, nil
}

// Sub opens a folder of the workspace as a sandbox of its own, so that nothing outside that folder can be
// reached through it: not with "..", an absolute path or a symlink. The caller closes it.
func (s *Sandbox) Sub(dir string) (*Sandbox, error) {
	rel, err := s.resolve(dir)
	if err != nil {
		return nil, err
	}
	fsys, err := s.fsys.OpenRoot(rel)
	if err != nil {
		return nil, err
	}
	return &Sandbox{root: filepath.Join(s.root, rel), fsys: fsys}, nil
}

// ListFolders returns the clean path of dir and the folders in it, for a person who chooses one. Hidden
// and sensitive folders are left out. The last result reports that there are more than the limit.
func (s *Sandbox) ListFolders(dir string) (string, []string, bool, error) {
	rel, err := s.resolve(dir)
	if err != nil {
		return "", nil, false, err
	}
	clean := filepath.ToSlash(rel)
	entries, err := fs.ReadDir(s.fsys.FS(), clean)
	if err != nil {
		return "", nil, false, err
	}
	out := make([]string, 0)
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || name == "node_modules" || isSensitiveRelPath(name) {
			continue
		}
		if len(out) == maxListFolders {
			return clean, out, true, nil
		}
		out = append(out, name)
	}
	return clean, out, false, nil
}

// Close releases the workspace root handle.
func (s *Sandbox) Close() error { return s.fsys.Close() }

// resolve maps a raw relative or absolute path to a symlink-free path relative to the root,
// verifying containment and hard-denying sensitive credential paths.
func (s *Sandbox) resolve(raw string) (string, error) {
	candidate := filepath.Clean(raw)
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(s.root, candidate)
	}

	// Evaluate symlinks on the target if it exists, or on its parent directory for new files.
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%s: %w", raw, rootCause(err))
		}
		if info, lerr := os.Lstat(candidate); lerr == nil && info.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("dangling symlink: %w", ErrOutsideWorkspace)
		}
		if rel, rerr := filepath.Rel(s.root, candidate); rerr == nil && !filepath.IsLocal(rel) {
			return "", ErrOutsideWorkspace
		}
		parent, perr := filepath.EvalSymlinks(filepath.Dir(candidate))
		if perr != nil {
			return "", fmt.Errorf("%s: %w", raw, rootCause(perr))
		}
		resolved = filepath.Join(parent, filepath.Base(candidate))
	}

	rel, err := filepath.Rel(s.root, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return "", ErrOutsideWorkspace
	}
	if isSensitiveRelPath(rel) {
		return "", ErrSensitivePath
	}
	return rel, nil
}

// rootCause strips the absolute host path that os errors carry, since messages reach the model.
func rootCause(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// explain replaces two errors of the Mac's file system that say nothing about what to do.
func explain(err error) error {
	switch {
	case errors.Is(err, syscall.EDEADLK): // how a file that iCloud has moved off the disk looks from Docker
		return errInCloud
	case errors.Is(err, fs.ErrPermission):
		return errNoAccess
	default:
		return err
	}
}

// openRegular opens a file without blocking on FIFOs and rejects anything but regular files.
func (s *Sandbox) openRegular(rel string) (*os.File, error) {
	f, err := s.fsys.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, ErrNotRegular
	}
	return f, nil
}

// ReadFile reads up to MaxReadBytes from a verified workspace file.
func (s *Sandbox) ReadFile(path string) (string, bool, error) {
	rel, err := s.resolve(path)
	if err != nil {
		return "", false, err
	}
	f, err := s.openRegular(rel)
	if err != nil {
		return "", false, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, MaxReadBytes+1))
	if err != nil {
		return "", false, err
	}
	truncated := len(data) > MaxReadBytes
	if truncated {
		data = data[:MaxReadBytes]
	}
	return string(data), truncated, nil
}

// WriteFile creates or replaces a verified workspace file, creating missing parent directories.
func (s *Sandbox) WriteFile(path string, content []byte) error {
	if len(content) > MaxWriteBytes {
		return ErrTooLarge
	}
	rel, err := s.resolve(path)
	if errors.Is(err, fs.ErrNotExist) {
		// The parent does not exist yet: accept only a plain relative path, let os.Root create
		// the directories, then run the full check again.
		clean := filepath.Clean(path)
		if !filepath.IsLocal(clean) {
			return ErrOutsideWorkspace
		}
		if isSensitiveRelPath(clean) {
			return ErrSensitivePath
		}
		if err := s.fsys.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
			return err
		}
		rel, err = s.resolve(path)
	}
	if err != nil {
		return err
	}
	if info, serr := s.fsys.Stat(rel); serr == nil && !info.Mode().IsRegular() {
		return ErrNotRegular
	}
	f, err := s.fsys.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// ListDirectory lists up to MaxListEntries inside a verified workspace directory.
func (s *Sandbox) ListDirectory(path string) ([]string, error) {
	rel, err := s.resolve(path)
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(s.fsys.FS(), filepath.ToSlash(rel))
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, min(len(entries), MaxListEntries))
	for _, e := range entries {
		if len(out) >= MaxListEntries {
			break
		}
		if isSensitiveRelPath(e.Name()) {
			continue
		}
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		out = append(out, name)
	}
	return out, nil
}

// SearchFiles returns workspace-relative paths whose name contains query (case-insensitive).
func (s *Sandbox) SearchFiles(dir, query string) ([]string, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil, errors.New("query must not be empty")
	}
	out := make([]string, 0)
	err := s.walk(dir, func(p string) bool {
		if strings.Contains(strings.ToLower(path.Base(p)), query) {
			out = append(out, p)
		}
		return len(out) < maxSearchMatches
	})
	return out, err
}

// SearchContent returns "path:line: text" matches for a literal, case-insensitive query.
func (s *Sandbox) SearchContent(dir, query string) ([]string, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("query must not be empty")
	}
	needle := bytes.ToLower([]byte(query))
	out := make([]string, 0)
	err := s.walk(dir, func(p string) bool {
		f, err := s.openRegular(filepath.FromSlash(p))
		if err != nil {
			return true
		}
		defer f.Close()
		sc := bufio.NewScanner(io.LimitReader(f, MaxReadBytes))
		sc.Buffer(make([]byte, 0, 64<<10), MaxReadBytes)
		for n := 1; sc.Scan(); n++ {
			line := sc.Bytes()
			if bytes.IndexByte(line, 0) >= 0 {
				return true // binary file
			}
			if !bytes.Contains(bytes.ToLower(line), needle) {
				continue
			}
			text := bytes.TrimSpace(line)
			if len(text) > maxSearchLineSize {
				text = text[:maxSearchLineSize]
			}
			out = append(out, fmt.Sprintf("%s:%d: %s", p, n, strings.ToValidUTF8(string(text), "")))
			if len(out) >= maxSearchMatches {
				return false
			}
		}
		return true
	})
	return out, err
}

// walk visits non-sensitive regular files below dir until visit returns false or the cap is hit.
// Symlinks are not followed.
func (s *Sandbox) walk(dir string, visit func(p string) bool) error {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	rel, err := s.resolve(dir)
	if err != nil {
		return err
	}
	start, seen := filepath.ToSlash(rel), 0
	return fs.WalkDir(s.fsys.FS(), start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == start {
				return err
			}
			return nil // unreadable entries are skipped, not fatal
		}
		if d.IsDir() {
			if p != start && (skipDirs[d.Name()] || isSensitiveRelPath(d.Name())) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || isSensitiveRelPath(d.Name()) {
			return nil
		}
		if seen++; seen > maxSearchFiles || !visit(p) {
			return fs.SkipAll
		}
		return nil
	})
}

func isSensitiveRelPath(rel string) bool {
	for _, p := range strings.Split(filepath.ToSlash(rel), "/") {
		lower := strings.ToLower(p)
		switch lower {
		case ".ssh", ".aws", ".gnupg", ".kube", ".docker", "secrets",
			".git", // hooks and config are executable by the host's git
			".netrc", ".npmrc", ".pypirc", ".pgpass", ".git-credentials", ".envrc",
			"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519":
			return true
		}
		if lower == ".env" || strings.HasPrefix(lower, ".env.") {
			return true
		}
		switch filepath.Ext(lower) {
		case ".pem", ".key", ".p12", ".pfx", ".jks", ".keystore":
			return true
		}
	}
	return false
}
