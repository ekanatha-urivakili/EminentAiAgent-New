package docs

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const wordNS = `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`

func zipOf(t testing.TB, parts map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, body)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func word(t testing.TB, body string) []byte {
	return zipOf(t, map[string]string{"word/document.xml": wordNS + body + `</w:body></w:document>`})
}

// makePDF builds a PDF from the text of its pages.
func makePDF(pages ...string) []byte {
	var b bytes.Buffer
	var offsets []int
	object := func(body string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj%s endobj\n", len(offsets), body)
	}
	b.WriteString("%PDF-1.4\n%\xe2\xe3\n")
	var kids []string
	for i := range pages {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+2*i))
	}
	object("<</Type/Catalog/Pages 2 0 R>>")
	object(fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", strings.Join(kids, " "), len(pages)))
	object("<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>")
	for i, text := range pages {
		object(fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 300]/Resources<</Font<</F1 3 0 R>>>>/Contents %d 0 R>>", 5+2*i))
		stream := ""
		if text != "" {
			stream = "BT /F1 12 Tf 20 200 Td (" + strings.ReplaceAll(text, "\n", ") Tj 0 -12 Td (") + ") Tj ET"
		}
		object(fmt.Sprintf("<</Length %d>>stream\n%s\nendstream", len(stream), stream))
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return b.Bytes()
}

func TestDOCX_Text(t *testing.T) {
	p := func(s string) string { return `<w:p><w:r><w:t>` + s + `</w:t></w:r></w:p>` }
	raw := zipOf(t, map[string]string{
		// The body has an unusual name, as Word sometimes writes it.
		"_rels/.rels": `<Relationships><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="/word/document2.xml"/></Relationships>`,
		"word/document2.xml": wordNS +
			`<w:p><w:pPr><w:pStyle w:val="Heading2"/><w:tabs><w:tab w:val="left"/></w:tabs></w:pPr><w:r><w:t>Plan &amp; cost</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:numPr/></w:pPr><w:r><w:t xml:space="preserve">first </w:t></w:r><w:r><w:t>item</w:t><w:tab/><w:t>x</w:t><w:br/><w:t>y</w:t></w:r></w:p>` +
			`<w:p><w:del><w:r><w:delText>removed</w:delText></w:r></w:del><w:r><w:instrText>PAGE</w:instrText></w:r><w:ins><w:r><w:t>added</w:t></w:r></w:ins></w:p>` +
			`<w:tbl><w:tr><w:tc>` + p("a") + p("b") + `</w:tc><w:tc>` + p("c") + `</w:tc></w:tr></w:tbl>` +
			`<mc:AlternateContent><mc:Choice>` + p("box") + `</mc:Choice><mc:Fallback>` + p("box") + `</mc:Fallback></mc:AlternateContent>` +
			`</w:body></w:document>`,
		"word/footnotes.xml": `<w:footnotes>` + p("see page 9") + `</w:footnotes>`,
	})
	res, err := extract(t.Context(), raw)
	want := "## Plan & cost\n- first item\tx\ny\nadded\n| a b | c |\nbox\n\nNotes:\nsee page 9"
	if err != nil || res.Truncated || res.Text != want {
		t.Fatalf("got %v %v\n%q\nwant\n%q", res.Truncated, err, res.Text, want)
	}
}

func TestDOCX_HostileFiles(t *testing.T) {
	bomb := word(t, strings.Repeat(" ", maxPartBytes)+`<w:p><w:r><w:t>end</w:t></w:r></w:p>`)
	long := word(t, `<w:p><w:r><w:t>`+strings.Repeat("é ", MaxTextBytes)+`</w:t></w:r></w:p>`)
	good := word(t, `<w:p><w:r><w:t>hello</w:t></w:r></w:p>`)
	for name, tc := range map[string]struct {
		raw  []byte
		want error
	}{
		"bomb with nothing in reach": {bomb, ErrNoText},
		"cut short":                  {good[:len(good)-30], ErrDamaged},
		"broken xml":                 {word(t, `<w:p><<`), ErrDamaged},
		"no text":                    {word(t, `<w:p/>`), ErrNoText},
		"deep nesting":               {word(t, strings.Repeat("<w:p>", 500_000)), ErrNoText},
		"spreadsheet":                {zipOf(t, map[string]string{"xl/workbook.xml": "<x/>"}), ErrUnsupported},
		"old word":                   {[]byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1rest"), ErrOldWord},
		"password":                   {append([]byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"), utf16le("EncryptedPackage")...), ErrEncrypted},
		"plain text":                 {[]byte("hello"), ErrUnsupported},
	} {
		if _, err := extract(t.Context(), tc.raw); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
	res, err := extract(t.Context(), long)
	if err != nil || !res.Truncated || len(res.Text) > MaxTextBytes || strings.Contains(res.Text, "\ufffd") {
		t.Errorf("long text: %d bytes, truncated %v, %v", len(res.Text), res.Truncated, err)
	}
}

func needPoppler(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext is not installed")
	}
}

func TestPDF_Text(t *testing.T) {
	needPoppler(t)
	for name, tc := range map[string]struct {
		raw  []byte
		want string
		err  error
	}{
		"one page":     {makePDF("heron one"), "heron one", nil},
		"pages":        {makePDF("heron one", "", "heron three"), "[Page 1]\nheron one\n\n[Page 3]\nheron three", nil},
		"scan":         {makePDF("", ""), "", ErrNoText},
		"damaged":      {[]byte("%PDF-1.7\nnothing here"), "", ErrDamaged},
		"leading junk": {append([]byte("\x00junk\n"), makePDF("heron")...), "heron", nil},
	} {
		res, err := extract(t.Context(), tc.raw)
		if !errors.Is(err, tc.err) || res.Text != tc.want {
			t.Errorf("%s: %q %v", name, res.Text, err)
		}
	}
	many := make([]string, 3000)
	for i := range many {
		many[i] = strings.Repeat("the heron stands in the shallow water\n", 15)
	}
	if res, err := extract(t.Context(), makePDF(many...)); err != nil || !res.Truncated || len(res.Text) > MaxTextBytes {
		t.Errorf("long PDF: %d bytes, truncated %v, %v", len(res.Text), res.Truncated, err)
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "doc-*.pdf")); len(left) > 0 {
		t.Errorf("temporary files were left behind: %v", left)
	}
}

func TestPDF_Password(t *testing.T) {
	needPoppler(t)
	if _, err := exec.LookPath("qpdf"); err != nil {
		t.Skip("qpdf is not installed")
	}
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.pdf"), filepath.Join(dir, "out.pdf")
	if err := os.WriteFile(in, makePDF("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command("qpdf", "--encrypt", "user", "owner", "256", "--", in, out).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, msg)
	}
	raw, _ := os.ReadFile(out)
	if _, err := extract(t.Context(), raw); !errors.Is(err, ErrEncrypted) {
		t.Errorf("got %v", err)
	}
}

func TestClient_OverSocket(t *testing.T) {
	serve := func(h http.Handler) *Client {
		dir, err := os.MkdirTemp("", "d") // t.TempDir can exceed the socket path limit
		if err != nil {
			t.Fatal(err)
		}
		sock := filepath.Join(dir, "s")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: h}
		go func() { _ = srv.Serve(ln) }()
		t.Cleanup(func() { _ = srv.Close(); _ = os.RemoveAll(dir) })
		return NewClient(sock)
	}
	c := serve(NewHandler(slog.New(slog.NewTextHandler(io.Discard, nil))))
	if err := c.Healthy(t.Context()); err != nil {
		t.Fatal(err)
	}
	if res, err := c.Extract(t.Context(), word(t, `<w:p><w:r><w:t>hi</w:t></w:r></w:p>`)); err != nil || res.Text != "hi" {
		t.Errorf("%q %v", res.Text, err)
	}
	if _, err := c.Extract(t.Context(), word(t, "")); !errors.Is(err, ErrNoText) {
		t.Errorf("reason was lost: %v", err)
	}
	// A runner taken over by a hostile file still cannot send control characters or unknown errors.
	for body, want := range map[string]error{`{"text":"a\u0000\u001bb"}`: nil, `{"error":"<b>pay me</b>"}`: ErrUnavailable, `nonsense`: ErrUnavailable} {
		evil := serve(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }))
		res, err := evil.Extract(t.Context(), nil)
		if !errors.Is(err, want) || (want == nil && res.Text != "ab") {
			t.Errorf("%s: %q %v", body, res.Text, err)
		}
	}
	if _, err := NewClient("/nowhere").Extract(context.Background(), nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("missing runner: %v", err)
	}
}

func FuzzReadPart(f *testing.F) {
	f.Add(`<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>a</w:t></w:r></w:p>`)
	f.Add(`</w:tc></w:t><w:tr><w:tc><mc:Fallback>`)
	f.Fuzz(func(t *testing.T, body string) {
		res, err := readDOCX(word(t, body))
		if err == nil && (res.Text == "" || len(res.Text) > MaxTextBytes) {
			t.Errorf("empty or oversized text without an error: %d", len(res.Text))
		}
	})
}
