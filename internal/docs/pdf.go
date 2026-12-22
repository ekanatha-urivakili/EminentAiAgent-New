package docs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	parseTimeout = 20 * time.Second
	// Page breaks and blank space take room before clean removes them.
	maxRawPDFText = 2 * MaxTextBytes
)

// readPDF runs Poppler's pdftotext on a temporary copy of the file.
func readPDF(ctx context.Context, raw []byte) (Result, error) {
	f, err := os.CreateTemp("", "doc-*.pdf")
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return Result{}, errors.Join(err, closeErr)
	}

	ctx, cancel := context.WithTimeout(ctx, parseTimeout)
	defer cancel()
	out := &capped{max: maxRawPDFText, full: cancel}
	stderr := &capped{max: 64 << 10}
	cmd := exec.CommandContext(ctx, "pdftotext", "-enc", "UTF-8", f.Name(), "-")
	cmd.Env = []string{} // nothing to inherit
	cmd.Stdout, cmd.Stderr = out, stderr
	cmd.WaitDelay = time.Second
	err = cmd.Run()

	var exit *exec.ExitError
	switch {
	case out.overflow: // stopped on purpose
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return Result{}, ErrTooComplex
	case ctx.Err() != nil:
		return Result{}, ctx.Err()
	case errors.As(err, &exit):
		if !exit.Exited() { // killed, most likely for using too much memory
			return Result{}, ErrTooComplex
		}
		if strings.Contains(stderr.String(), "Incorrect password") { // the exit code is the same as for damage
			return Result{}, ErrEncrypted
		}
		return Result{}, ErrDamaged
	case err != nil:
		return Result{}, fmt.Errorf("run pdftotext: %w", err)
	}
	return clean(pageMarks(out.String()), out.overflow)
}

// pageMarks replaces page breaks with a visible mark, so the model can say where it read something.
// Documents of one page get none.
func pageMarks(text string) string {
	pages := strings.Split(strings.TrimSuffix(text, "\f"), "\f")
	if len(pages) == 1 {
		return pages[0]
	}
	var b strings.Builder
	for i, page := range pages {
		if strings.TrimSpace(page) != "" { // a scan must still count as "no text"
			fmt.Fprintf(&b, "\n[Page %d]\n%s\n", i+1, page)
		}
	}
	return b.String()
}

// capped keeps the first max bytes and calls full once more arrive.
type capped struct {
	bytes.Buffer
	max      int
	full     func()
	overflow bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.Len(); len(p) > room {
		c.Buffer.Write(p[:max(room, 0)])
		if !c.overflow && c.full != nil {
			c.full()
		}
		c.overflow = true
		return len(p), nil
	}
	return c.Buffer.Write(p)
}
