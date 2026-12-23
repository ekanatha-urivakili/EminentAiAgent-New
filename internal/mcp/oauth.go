package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrGrantRejected means that the user has to connect again.
var ErrGrantRejected = errors.New("oauth: the authorization is no longer valid")

// OAuth signs a user in to an MCP server as a public client: dynamic registration, then the authorization
// code flow with PKCE. There is no client secret to protect.
type OAuth struct {
	AuthURL, TokenURL, RegisterURL string
	Resource                       string // the MCP server that the tokens are for
	Scopes                         []string
	HTTP                           *http.Client
}

// Grant is what a user's connection consists of. Store it only encrypted.
type Grant struct {
	ClientID     string    `json:"client_id"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Expires      time.Time `json:"expires"`
}

// Stale reports whether the access token is about to run out.
func (g Grant) Stale(now time.Time) bool {
	return !g.Expires.IsZero() && now.Add(time.Minute).After(g.Expires)
}

// NewVerifier returns a PKCE verifier and its challenge.
func NewVerifier() (verifier, challenge string) {
	verifier = rand.Text() + rand.Text() // 43 characters is the least that is allowed
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

// Register creates a client for one redirect address and returns its ID.
func (o OAuth) Register(ctx context.Context, name, redirect string) (string, error) {
	raw, err := json.Marshal(map[string]any{
		"client_name": name, "redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"scope": strings.Join(o.Scopes, " "),
	})
	if err != nil {
		return "", err
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	if err := o.post(ctx, o.RegisterURL, "application/json", raw, &out); err != nil {
		return "", err
	}
	if out.ClientID == "" {
		return "", errors.New("oauth: registration returned no client id")
	}
	return out.ClientID, nil
}

// AuthorizeURL is the page where the user signs in and agrees.
func (o OAuth) AuthorizeURL(clientID, redirect, state, challenge string) string {
	return o.AuthURL + "?" + url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "state": {state},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"scope": {strings.Join(o.Scopes, " ")}, "resource": {o.Resource}, "prompt": {"consent"},
	}.Encode()
}

// Exchange turns the code from the redirect into a grant.
func (o OAuth) Exchange(ctx context.Context, clientID, code, verifier, redirect string) (Grant, error) {
	return o.token(ctx, Grant{ClientID: clientID}, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect},
	})
}

// Refresh returns a grant with a new access token. The server may replace the refresh token as well, so
// the result must be stored and two refreshes must not run at once.
func (o OAuth) Refresh(ctx context.Context, g Grant) (Grant, error) {
	if g.RefreshToken == "" {
		return Grant{}, ErrGrantRejected
	}
	return o.token(ctx, g, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {g.RefreshToken}})
}

func (o OAuth) token(ctx context.Context, g Grant, form url.Values) (Grant, error) {
	form.Set("client_id", g.ClientID)
	form.Set("resource", o.Resource)
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := o.post(ctx, o.TokenURL, "application/x-www-form-urlencoded", []byte(form.Encode()), &out); err != nil {
		return Grant{}, err
	}
	if out.AccessToken == "" || !strings.EqualFold(out.TokenType, "bearer") {
		return Grant{}, errors.New("oauth: the server returned no bearer token")
	}
	g.AccessToken, g.Expires = out.AccessToken, time.Time{}
	if out.RefreshToken != "" {
		g.RefreshToken = out.RefreshToken
	}
	if out.ExpiresIn > 0 {
		g.Expires = time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
	}
	return g, nil
}

func (o OAuth) post(ctx context.Context, target, contentType string, body []byte, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("oauth: %w", withoutURL(err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return fmt.Errorf("oauth: read reply: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &failure)
		if failure.Error == "invalid_grant" || failure.Error == "invalid_client" {
			return ErrGrantRejected
		}
		return fmt.Errorf("oauth: status %d", resp.StatusCode)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return errors.New("oauth: the reply could not be read")
	}
	return nil
}
