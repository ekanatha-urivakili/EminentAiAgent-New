package mail

import (
	"fmt"
	"net"
	"net/smtp"
	"strings"
)

// Client sends local development and password-reset emails via Mailpit SMTP.
type Client struct {
	addr string
	from string
}

// NewClient constructs a local Mailpit SMTP client.
func NewClient(host, port, from string) *Client {
	return &Client{
		addr: net.JoinHostPort(host, port),
		from: from,
	}
}

// SendPasswordReset delivers a local password-reset link to Mailpit.
func (c *Client) SendPasswordReset(to, resetURL string) error {
	cleanTo := strings.ReplaceAll(strings.ReplaceAll(to, "\r", ""), "\n", "")
	msg := strings.Join([]string{
		"From: " + c.from,
		"To: " + cleanTo,
		"Subject: EminentAI Local Password Reset",
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Use this single-use link to reset your EminentAI Local password (expires in 1 hour):",
		resetURL,
	}, "\r\n")

	if err := smtp.SendMail(c.addr, nil, c.from, []string{cleanTo}, []byte(msg)); err != nil {
		return fmt.Errorf("smtp send reset mail: %w", err)
	}
	return nil
}
