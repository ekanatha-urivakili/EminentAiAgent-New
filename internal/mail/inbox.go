package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	inboxMost     = 100
	maxInboxReply = 4 << 20
	maxMailText   = 100_000
)

// ErrNoMail means that there is no such mail for this address.
var ErrNoMail = errors.New("mail not found")

// Header is a mail without what it says. Reset links stand in the text, so a list must not show any of it.
type Header struct {
	ID      string    `json:"id"`
	From    string    `json:"from"`
	Subject string    `json:"subject"`
	Date    time.Time `json:"date"`
}

// Message is a whole mail as plain text.
type Message struct {
	Header
	Text string `json:"text"`
}

// Inbox reads what the local Mailpit received. Mailpit knows no accounts, so this checks the address of every mail.
type Inbox struct {
	base string
	http *http.Client
}

// NewInbox returns the inbox at the address of Mailpit, or nil without one.
func NewInbox(base string) *Inbox {
	if base == "" {
		return nil
	}
	return &Inbox{base: base, http: &http.Client{
		Timeout:       sendTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type mailpitAddress struct{ Name, Address string }

type mailpitMail struct {
	ID      string
	From    mailpitAddress
	To, Cc  []mailpitAddress
	Subject string
	Created time.Time
	Date    time.Time
	Text    string
	HTML    string
}

func (m mailpitMail) isFor(address string) bool {
	return address != "" && slices.ContainsFunc(append(m.To, m.Cc...), func(a mailpitAddress) bool { return strings.EqualFold(a.Address, address) })
}

func (m mailpitMail) header() Header {
	h := Header{ID: m.ID, From: m.From.Address, Subject: m.Subject, Date: m.Created}
	if m.From.Name != "" {
		h.From = m.From.Name + " <" + m.From.Address + ">"
	}
	if h.Date.IsZero() {
		h.Date = m.Date
	}
	return h
}

func (in *Inbox) call(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, in.base+path, bytes.NewReader(body))
	if err != nil {
		return errors.New("the address of the mail server is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := in.http.Do(req)
	if err != nil {
		return errors.New("the mail server could not be reached") // the error itself names the address of the person
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNoMail
	case resp.StatusCode != http.StatusOK:
		return errors.New("the mail server answered with " + resp.Status)
	case out == nil:
		return nil
	}
	if json.NewDecoder(io.LimitReader(resp.Body, maxInboxReply)).Decode(out) != nil {
		return errors.New("the answer of the mail server could not be read")
	}
	return nil
}

// List returns the newest mails for exactly this address.
func (in *Inbox) List(ctx context.Context, address string) ([]Header, error) {
	out := []Header{}
	if strings.ContainsAny(address, `"\`) {
		return out, nil // it cannot be searched for, and no usual address has these
	}
	var reply struct{ Messages []mailpitMail }
	query := url.Values{"query": {`to:"` + address + `"`}, "limit": {"200"}}
	if err := in.call(ctx, http.MethodGet, "/api/v1/search?"+query.Encode(), nil, &reply); err != nil {
		return nil, err
	}
	for _, m := range reply.Messages { // the search also finds longer addresses that contain this one
		if m.isFor(address) && len(out) < inboxMost {
			out = append(out, m.header())
		}
	}
	return out, nil
}

var mailID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

func (in *Inbox) get(ctx context.Context, address, id string) (mailpitMail, error) {
	var m mailpitMail
	if !mailID.MatchString(id) {
		return m, ErrNoMail
	}
	if err := in.call(ctx, http.MethodGet, "/api/v1/message/"+id, nil, &m); err != nil {
		return m, err
	}
	if m.ID != id || !m.isFor(address) {
		return mailpitMail{}, ErrNoMail
	}
	return m, nil
}

// Read returns one mail for this address.
func (in *Inbox) Read(ctx context.Context, address, id string) (Message, error) {
	m, err := in.get(ctx, address, id)
	if err != nil {
		return Message{}, err
	}
	text := strings.ReplaceAll(m.Text, "\r\n", "\n")
	if strings.TrimSpace(text) == "" && m.HTML != "" {
		text = "This mail has no plain text, and the app does not show mails with formatting."
	}
	if r := []rune(text); len(r) > maxMailText {
		text = string(r[:maxMailText]) + "\n\n[The mail continues.]"
	}
	return Message{Header: m.header(), Text: text}, nil
}

// Delete removes one mail for this address.
func (in *Inbox) Delete(ctx context.Context, address, id string) error {
	if _, err := in.get(ctx, address, id); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string][]string{"IDs": {id}})
	return in.call(ctx, http.MethodDelete, "/api/v1/messages", body, nil)
}
