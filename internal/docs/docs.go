// Package docs turns PDF and Word files into plain text. The parsers run in the doc-runner container,
// which has no network, no mounts and no secrets. The gateway only uses Kind and Client.
package docs

import (
	"bytes"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	// MaxFileBytes is the largest document accepted.
	MaxFileBytes = 10 << 20
	// MaxTextBytes is the most text kept from one document.
	MaxTextBytes = 1 << 20
)

// Media types of the supported documents.
const (
	PDF  = "application/pdf"
	DOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
)

// Reasons a document cannot be read. Their texts are shown to the user.
var (
	ErrUnsupported = errors.New("this file type can't be read; use PDF, .docx or a text file")
	ErrOldWord     = errors.New("old .doc files can't be read; save it as .docx or PDF first")
	ErrEncrypted   = errors.New("this file is password protected; remove the password and try again")
	ErrNoText      = errors.New("no text was found; if this is a scan, attach the pages as images")
	ErrDamaged     = errors.New("the file is damaged or not a valid document")
	ErrTooComplex  = errors.New("the document took too long to read; try a smaller one")
	ErrUnavailable = errors.New("PDF and Word reading is not available right now")
)

// codes carry the reasons over the runner's socket.
var codes = map[string]error{
	"unsupported": ErrUnsupported, "old_word": ErrOldWord, "encrypted": ErrEncrypted,
	"no_text": ErrNoText, "damaged": ErrDamaged, "too_complex": ErrTooComplex,
}

// Result is the text of a document. Truncated reports that the document had more.
type Result struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

// Kind recognises a document by its content, never by its name. It returns "" for files that are not
// PDF or Office documents, such as plain text.
func Kind(raw []byte) (mediaType string, err error) {
	head := raw[:min(len(raw), 1024)] // PDF readers accept leading junk
	switch {
	case bytes.HasPrefix(raw, []byte("PK\x03\x04")):
		if bytes.Contains(raw, []byte("word/")) {
			return DOCX, nil
		}
		return "", ErrUnsupported // spreadsheets, slides and other zip files
	case bytes.HasPrefix(raw, []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")):
		// Old Office files and password-protected new ones share this container format.
		if bytes.Contains(raw, utf16le("EncryptedPackage")) {
			return "", ErrEncrypted
		}
		return "", ErrOldWord
	case bytes.HasPrefix(raw, []byte("%PDF-")), bytes.Contains(head, []byte("%PDF-")) && !isText(raw):
		return PDF, nil
	}
	return "", nil
}

func isText(raw []byte) bool { return utf8.Valid(raw) && bytes.IndexByte(raw, 0) < 0 }

func utf16le(s string) []byte {
	out := make([]byte, 0, 2*len(s))
	for i := range len(s) {
		out = append(out, s[i], 0)
	}
	return out
}

// clean makes extracted text safe to store and show, and bounds its size.
func clean(text string, truncated bool) (Result, error) {
	text = strings.ToValidUTF8(text, "\ufffd")
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || (r >= ' ' && r != 0x7f && r != '\ufeff' && r != '\u00ad') {
			return r
		}
		return -1
	}, text)
	var b strings.Builder
	blank := 0
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, " \t\n")
		if line == "" {
			if blank++; blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	text = strings.TrimSpace(b.String())
	if len(text) > MaxTextBytes {
		cut := MaxTextBytes
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		text, truncated = text[:cut], true
	}
	if text == "" {
		return Result{}, ErrNoText
	}
	return Result{Text: text, Truncated: truncated}, nil
}
