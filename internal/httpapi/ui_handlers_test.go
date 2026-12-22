package httpapi

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/eminentai/eminentai-local/internal/store"
)

var pngHeader = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13}

func TestDetectImageType_AcceptsOnlyImageSignatures(t *testing.T) {
	if mt, ok := detectImageType(pngHeader); !ok || mt != "image/png" {
		t.Fatalf("png: got %q %v", mt, ok)
	}
	if mt, ok := detectImageType([]byte("GIF89a....")); !ok || mt != "image/gif" {
		t.Fatalf("gif: got %q %v", mt, ok)
	}
	// Text renamed to .png, HTML and SVG must not be stored as images.
	for name, raw := range map[string][]byte{
		"text":   []byte("hello world"),
		"html":   []byte("<!doctype html><script>alert(1)</script>"),
		"svg":    []byte("<svg xmlns='http://www.w3.org/2000/svg'><script>x</script></svg>"),
		"binary": bytes.Repeat([]byte{0x00, 0x01}, 64),
	} {
		if mt, ok := detectImageType(raw); ok {
			t.Errorf("%s accepted as %q", name, mt)
		}
	}
}

func TestDetectImageType_EmptyInputIsRejected(t *testing.T) {
	if _, ok := detectImageType(nil); ok {
		t.Error("empty input accepted")
	}
}

func TestUploadIDsIn_DedupesAndLowercases(t *testing.T) {
	const a = "0196F3E2-0000-7000-8000-00000000000A"
	msgs := []store.Message{
		{Content: "look ![x](/api/uploads/" + a + ") and ![y](/api/uploads/" + a + ")"},
		{Content: "no images here"},
		{Content: "![z](/api/uploads/0196f3e2-0000-7000-8000-00000000000b)"},
	}
	got := uploadIDsIn(msgs)
	want := []string{"0196f3e2-0000-7000-8000-00000000000a", "0196f3e2-0000-7000-8000-00000000000b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if uploadIDsIn(nil) != nil {
		t.Error("no messages should yield no ids")
	}
}

func TestShareContent_RewritesOnlyUploadRoutes(t *testing.T) {
	in := "![a](/api/uploads/abc) and https://example.com/api/uploads-guide and /api/conversations"
	got := shareContent(in, "TOKEN")
	want := "![a](/api/shared/TOKEN/uploads/abc) and https://example.com/api/uploads-guide and /api/conversations"
	if got != want {
		t.Fatalf("got %q", got)
	}
}
