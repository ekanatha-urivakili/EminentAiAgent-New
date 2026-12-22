package mail

import (
	"context"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"
)

const sendTimeout = 10 * time.Second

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
func (c *Client) SendPasswordReset(ctx context.Context, to, resetURL string) error {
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

	if err := c.send(ctx, cleanTo, []byte(msg)); err != nil {
		return fmt.Errorf("smtp send reset mail: %w", err)
	}
	return nil
}

// send is smtp.SendMail with a deadline. The standard helper can block forever on a hung server.
func (c *Client) send(ctx context.Context, to string, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	host, _, _ := net.SplitHostPort(c.addr)
	sc, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if err := sc.Mail(c.from); err != nil {
		return err
	}
	if err := sc.Rcpt(to); err != nil {
		return err
	}
	w, err := sc.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return sc.Quit()
}
