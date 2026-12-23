package buffer

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/eminentai/eminentai-local/internal/buffer/buffertest"
	"github.com/eminentai/eminentai-local/internal/mcp"
)

func TestPublish_UploadsThenPostsToTheChosenChannel(t *testing.T) {
	f := buffertest.Start(t)
	s := NewForTest(f.URL, http.DefaultClient)
	post := Post{ChannelID: "ig", Text: "Hello", Draft: true, AIMade: true, Pictures: []Picture{
		{MediaType: "image/png", Bytes: []byte("one"), Alt: "first"}, {MediaType: "image/gif", Bytes: []byte("two")},
	}}
	if err := s.Publish(t.Context(), "access-0", post); err != nil {
		t.Fatal(err)
	}
	if len(f.Uploads) != 2 || string(f.Uploads[1]) != "two" || len(f.Posts) != 1 || f.Sessions != 1 {
		t.Fatalf("got %d uploads, %d posts, %d sessions", len(f.Uploads), len(f.Posts), f.Sessions)
	}
	got := f.Posts[0]
	details := got["metadata"].(map[string]any)["instagram"].(map[string]any)
	first := got["assets"].([]any)[0].(map[string]any)["image"].(map[string]any)
	if got["saveToDraft"] != true || got["schedulingType"] != "automatic" || details["type"] != "post" || details["isAiGenerated"] != true || first["id"] != "asset-1" {
		t.Errorf("posted %v", got)
	}

	post.Draft, post.ChannelID, post.Pictures = false, "li", nil
	if err := s.Publish(t.Context(), "access-0", post); err != nil {
		t.Fatal(err)
	}
	if got := f.Posts[1]; got["saveToDraft"] != nil || got["mode"] != "addToQueue" || got["metadata"] != nil || got["assets"] != nil {
		t.Errorf("queued %v", got)
	}
}

func TestPublish_StopsBeforePosting(t *testing.T) {
	pic := []Picture{{MediaType: "image/png", Bytes: []byte("x")}}
	for name, tc := range map[string]struct {
		change func(*buffertest.Fake)
		post   Post
		token  string
		want   error
	}{
		"unknown channel":      {post: Post{ChannelID: "nope", Text: "x"}, want: ErrUnknownChannel},
		"disconnected channel": {post: Post{ChannelID: "old", Text: "x"}, want: ErrUnknownChannel},
		"no picture":           {post: Post{ChannelID: "ig", Text: "x"}, want: ErrNeedsPicture},
		"old token":            {post: Post{ChannelID: "li", Text: "x"}, token: "stale", want: mcp.ErrUnauthorized},
		"foreign upload host":  {change: func(f *buffertest.Fake) { f.UploadHost = "https://evil.example" }, post: Post{ChannelID: "ig", Pictures: pic}},
	} {
		f := buffertest.Start(t)
		if tc.change != nil {
			tc.change(f)
		}
		if tc.token == "" {
			tc.token = "access-0"
		}
		err := NewForTest(f.URL, http.DefaultClient).Publish(t.Context(), tc.token, tc.post)
		if err == nil || tc.want != nil && !errors.Is(err, tc.want) || len(f.Posts) != 0 || len(f.Uploads) != 0 {
			t.Errorf("%s: got %v, %d posts, %d uploads", name, err, len(f.Posts), len(f.Uploads))
		}
	}
}

// A personal Instagram account cannot be posted to by API, so Buffer reminds the user instead.
func TestPublish_PersonalInstagramUsesAReminder(t *testing.T) {
	f := buffertest.Start(t)
	f.Kind = "profile"
	if err := NewForTest(f.URL, http.DefaultClient).Publish(t.Context(), "access-0", Post{ChannelID: "ig", Pictures: []Picture{{MediaType: "image/png", Bytes: []byte("x")}}}); err != nil {
		t.Fatal(err)
	}
	if f.Posts[0]["schedulingType"] != "notification" {
		t.Errorf("posted %v", f.Posts[0])
	}
}

func TestPublish_RefusalKeepsItsTextOutOfTheError(t *testing.T) {
	f := buffertest.Start(t)
	f.Refuse = "Limit reached for jane@example.com"
	err := NewForTest(f.URL, http.DefaultClient).Publish(t.Context(), "access-0", Post{ChannelID: "li", Text: "x"})
	var refused mcp.ToolError
	if !errors.As(err, &refused) || refused.Text != f.Refuse || strings.Contains(err.Error(), "jane") {
		t.Errorf("got %v", err)
	}
}
