package docs

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"strings"
)

// maxPartBytes bounds one decompressed XML part, so a zip bomb cannot fill memory.
const maxPartBytes = 32 << 20

var errEnough = errors.New("enough text")

// readDOCX returns the text of a Word document: headings as "#", lists as "-", table rows as
// "a | b", and footnotes at the end. Deleted text, field codes, headers and footers are left out.
func readDOCX(raw []byte) (Result, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return Result{}, ErrDamaged
	}
	parts := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		parts[strings.TrimPrefix(f.Name, "/")] = f
	}
	main := mainPart(parts)
	if parts[main] == nil {
		return Result{}, ErrUnsupported
	}

	var out strings.Builder
	truncated := false
	if err := readPart(parts[main], &out); errors.Is(err, errEnough) {
		truncated = true
	} else if err != nil {
		return Result{}, ErrDamaged
	}
	for _, name := range []string{"footnotes.xml", "endnotes.xml"} {
		f := parts[path.Join(path.Dir(main), name)]
		if f == nil || truncated {
			continue
		}
		var notes strings.Builder
		err := readPart(f, &notes)
		if strings.TrimSpace(notes.String()) != "" {
			out.WriteString("\nNotes:\n" + notes.String())
		}
		truncated = err != nil // the main text is fine, so only report that something is missing
	}
	return clean(out.String(), truncated)
}

// mainPart finds the document body. It is usually word/document.xml, but some programs rename it.
func mainPart(parts map[string]*zip.File) string {
	const usual = "word/document.xml"
	f := parts["_rels/.rels"]
	if f == nil {
		return usual
	}
	rc, err := f.Open()
	if err != nil {
		return usual
	}
	defer rc.Close()
	var rels struct {
		Relationship []struct {
			Type   string `xml:",attr"`
			Target string `xml:",attr"`
		}
	}
	if xml.NewDecoder(io.LimitReader(rc, 1<<20)).Decode(&rels) != nil {
		return usual
	}
	for _, r := range rels.Relationship {
		if strings.HasSuffix(r.Type, "/officeDocument") {
			return strings.TrimPrefix(path.Clean("/"+r.Target), "/")
		}
	}
	return usual
}

// readPart appends the text of one WordprocessingML part. It reads tokens, so nesting depth and
// document size do not grow the stack.
func readPart(f *zip.File, out *strings.Builder) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	limited := &io.LimitedReader{R: rc, N: maxPartBytes}
	dec := xml.NewDecoder(limited)

	inText, inProps, cells := 0, 0, 0 // cells counts open table cells
	for {
		if out.Len() > MaxTextBytes {
			return errEnough
		}
		tok, err := dec.RawToken()
		switch {
		case err != nil && limited.N <= 0:
			return errEnough
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "Fallback": // repeats the text of its sibling "Choice" for old programs
				if err := skip(dec); err != nil {
					return err
				}
			case "t":
				inText++
			case "pPr":
				inProps++
			case "pStyle":
				if level := headingLevel(attr(t, "val")); level > 0 && inProps > 0 && cells == 0 {
					out.WriteString(strings.Repeat("#", level) + " ")
				}
			case "numPr":
				if inProps > 0 && cells == 0 {
					out.WriteString("- ")
				}
			case "tab", "ptab":
				if inProps == 0 {
					out.WriteByte('\t')
				}
			case "br", "cr":
				if inProps == 0 {
					breakLine(out, cells)
				}
			case "noBreakHyphen":
				out.WriteByte('-')
			case "tr":
				if cells == 0 {
					out.WriteString("| ")
				}
			case "tc":
				cells++
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText--
			case "pPr":
				inProps--
			case "p":
				breakLine(out, cells)
			case "tc":
				if cells--; cells >= 0 {
					out.WriteString("| ")
				}
			case "tr":
				out.WriteByte('\n')
			}
		case xml.CharData:
			if inText > 0 {
				out.Write(t)
			}
		}
	}
}

// breakLine ends a line. Inside a table cell it writes a space, so that a row stays on one line.
func breakLine(out *strings.Builder, cells int) {
	if cells > 0 {
		out.WriteByte(' ')
	} else {
		out.WriteByte('\n')
	}
}

// skip reads past the element that was just opened.
func skip(dec *xml.Decoder) error {
	for depth := 1; depth > 0; {
		tok, err := dec.RawToken()
		if err != nil {
			return err
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
	}
	return nil
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func headingLevel(style string) int {
	if style == "Title" {
		return 1
	}
	if n, ok := strings.CutPrefix(style, "Heading"); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '6' {
		return int(n[0] - '0')
	}
	return 0
}
