// Package buffer posts pictures to social channels through Buffer's MCP server. The user picks the
// channel, the text and the pictures; no model decides any of them.
package buffer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/mcp"
	"github.com/eminentai/eminentai-local/internal/webtools"
)

const (
	serverURL  = "https://mcp.buffer.com/mcp"
	uploadHost = "uploads.buffer.com"
	// ClientName is what Buffer shows on its consent page and in its list of connected apps.
	ClientName = "EminentAI Local"
	// MaxPictures is what Instagram takes in one post.
	MaxPictures = 10
	MaxText     = 5000 // characters; each network has its own lower limit, which Buffer checks
)

// These errors are safe to show to the user.
var (
	ErrUnknownChannel = errors.New("that channel is not connected in Buffer anymore")
	ErrUnsupported    = errors.New("posts to this network need details that this app does not ask for: create the post in Buffer")
	ErrNeedsPicture   = errors.New("this network needs at least one picture")
	ErrNotReady       = errors.New("Buffer is still processing the pictures, try again in a minute")
)

// Channel is one connected social account.
type Channel struct {
	ID           string `json:"id"`
	Organization string `json:"organization_id"`
	Name         string `json:"name"`
	Service      string `json:"service"` // instagram, linkedin, ...
	Kind         string `json:"-"`       // profile, business, page, group
	Usable       bool   `json:"usable"`
}

// Picture is one file to attach.
type Picture struct {
	MediaType string
	Bytes     []byte
	Alt       string
}

// Post is what the user confirmed.
type Post struct {
	ChannelID string
	Text      string
	Draft     bool // otherwise it joins the queue, and Buffer publishes it at the next free time
	AIMade    bool // passed on to networks that label such pictures
	Pictures  []Picture
}

// Service reaches Buffer. The fields differ only in tests.
type Service struct {
	OAuth      mcp.OAuth
	server     string
	uploadBase string // scheme and host that uploads must go to
	http       *http.Client
	pollEvery  time.Duration
}

// New returns the service for the real Buffer.
func New() *Service {
	client := webtools.NewSafeHTTPClient(60 * time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Service{
		OAuth: mcp.OAuth{
			AuthURL: "https://auth.buffer.com/auth", TokenURL: "https://auth.buffer.com/token", RegisterURL: "https://auth.buffer.com/reg",
			Resource: serverURL, HTTP: client,
			Scopes: []string{"offline_access", "account:read", "posts:read", "posts:write", "assets:read", "assets:write"},
		},
		server: serverURL, uploadBase: "https://" + uploadHost, http: client, pollEvery: 2 * time.Second,
	}
}

// NewForTest points every address at one local server.
func NewForTest(base string, client *http.Client) *Service {
	return &Service{
		OAuth:  mcp.OAuth{AuthURL: base + "/auth", TokenURL: base + "/token", RegisterURL: base + "/reg", Resource: base + "/mcp", Scopes: []string{"posts:write"}, HTTP: client},
		server: base + "/mcp", uploadBase: base, http: client, pollEvery: time.Millisecond,
	}
}

// Channels lists the social accounts of every organization the user belongs to.
func (s *Service) Channels(ctx context.Context, token string) ([]Channel, error) {
	session, err := mcp.Connect(ctx, s.http, s.server, token)
	if err != nil {
		return nil, err
	}
	return channels(ctx, session)
}

func channels(ctx context.Context, session *mcp.Session) ([]Channel, error) {
	var account struct {
		Organizations []struct {
			ID   string `json:"organizationId"`
			Name string `json:"name"`
		} `json:"organizations"`
	}
	if err := session.Call(ctx, "get_account", map[string]any{}, &account); err != nil {
		return nil, err
	}
	out := []Channel{}
	for _, org := range account.Organizations {
		var found []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			DisplayName  string `json:"displayName"`
			Service      string `json:"service"`
			Type         string `json:"type"`
			Disconnected bool   `json:"isDisconnected"`
			Locked       bool   `json:"isLocked"`
		}
		if err := session.Call(ctx, "list_channels", map[string]any{"organizationId": org.ID}, &found); err != nil {
			return nil, err
		}
		for _, c := range found {
			name := c.DisplayName
			if name == "" {
				name = c.Name
			}
			if len(account.Organizations) > 1 {
				name += " (" + org.Name + ")"
			}
			out = append(out, Channel{ID: c.ID, Organization: org.ID, Name: name, Service: c.Service, Kind: c.Type, Usable: !c.Disconnected && !c.Locked})
		}
	}
	return out, nil
}

// Publish uploads the pictures and creates the post. The channel is looked up again, so that a post can
// only go to an account that this token really holds.
func (s *Service) Publish(ctx context.Context, token string, post Post) error {
	session, err := mcp.Connect(ctx, s.http, s.server, token)
	if err != nil {
		return err
	}
	all, err := channels(ctx, session)
	if err != nil {
		return err
	}
	var channel Channel
	for _, c := range all {
		if c.ID == post.ChannelID && c.Usable {
			channel = c
		}
	}
	if channel.ID == "" {
		return ErrUnknownChannel
	}
	args, err := postArgs(channel, post)
	if err != nil {
		return err
	}
	var ids []string
	assets := []any{}
	for i, pic := range post.Pictures {
		id, err := s.upload(ctx, session, channel.Organization, i, pic)
		if err != nil {
			return err
		}
		ids = append(ids, id)
		assets = append(assets, map[string]any{"image": map[string]any{"id": id, "metadata": map[string]any{"altText": pic.Alt}}})
	}
	if err := s.waitUntilReady(ctx, session, channel.Organization, ids); err != nil {
		return err
	}
	if len(assets) > 0 {
		args["assets"] = assets
	}
	return session.Call(ctx, "create_post", args, nil)
}

// postArgs holds what each network asks for besides the text and the pictures.
func postArgs(c Channel, post Post) (map[string]any, error) {
	args := map[string]any{"channelId": c.ID, "text": post.Text, "schedulingType": "automatic", "mode": "addToQueue"}
	if post.Draft {
		args["saveToDraft"] = true
	}
	var details map[string]any
	key := c.Service
	switch c.Service {
	case "instagram":
		details = map[string]any{"type": "post", "shouldShareToFeed": true, "isAiGenerated": post.AIMade}
		if c.Kind == "profile" {
			args["schedulingType"] = "notification" // Instagram lets only business accounts post by API
		}
	case "facebook":
		details = map[string]any{"type": "post"}
		if c.Kind == "group" {
			args["schedulingType"] = "notification"
		}
	case "tiktok", "twitter":
		details = map[string]any{"isAiGenerated": post.AIMade}
	case "googlebusiness":
		key, details = "google", map[string]any{"type": "whats_new"}
	case "youtube", "pinterest": // a video, a board
		return nil, ErrUnsupported
	}
	if (c.Service == "instagram" || c.Service == "tiktok") && len(post.Pictures) == 0 {
		return nil, ErrNeedsPicture
	}
	if details != nil {
		args["metadata"] = map[string]any{key: details}
	}
	return args, nil
}

func (s *Service) upload(ctx context.Context, session *mcp.Session, organization string, index int, pic Picture) (string, error) {
	name := fmt.Sprintf("picture-%d.%s", index+1, strings.TrimPrefix(pic.MediaType, "image/"))
	var slot struct {
		ID     string `json:"id"`
		Upload struct {
			URL string `json:"url"`
		} `json:"upload"`
	}
	err := session.Call(ctx, "upload_asset", map[string]any{
		"organizationId": organization, "file": map[string]any{"name": name, "size": len(pic.Bytes)},
	}, &slot)
	if err != nil {
		return "", err
	}
	target, err := url.Parse(slot.Upload.URL)
	if err != nil || slot.ID == "" || target.Scheme+"://"+target.Host != s.uploadBase {
		return "", errors.New("buffer: unexpected upload address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target.String(), bytes.NewReader(pic.Bytes))
	if err != nil {
		return "", errors.New("buffer: unexpected upload address")
	}
	req.Header.Set("Content-Type", pic.MediaType)
	resp, err := s.http.Do(req) // the address holds its own token, so ours is not sent
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // the address must not reach a log
		}
		return "", fmt.Errorf("buffer: upload: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("buffer: upload status %d", resp.StatusCode)
	}
	return slot.ID, nil
}

func (s *Service) waitUntilReady(ctx context.Context, session *mcp.Session, organization string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for range 15 {
		var reply struct {
			Assets []struct {
				Status string `json:"status"`
			} `json:"assets"`
		}
		if err := session.Call(ctx, "list_assets", map[string]any{"organizationId": organization, "ids": ids}, &reply); err != nil {
			return err
		}
		ready := 0
		for _, a := range reply.Assets {
			switch a.Status {
			case "ready":
				ready++
			case "failed":
				return errors.New("buffer: a picture was refused")
			}
		}
		if ready == len(ids) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.pollEvery):
		}
	}
	return ErrNotReady
}
