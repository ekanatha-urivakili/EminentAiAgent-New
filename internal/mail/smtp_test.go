package mail

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// listen starts a loopback listener and returns a client pointed at it.
func listen(t *testing.T) (net.Listener, *Client) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	return ln, NewClient(host, port, "no-reply@eminentai.local")
}

func TestSendPasswordReset_DeliversLinkToOneRecipient(t *testing.T) {
	ln, c := listen(t)
	got := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var log strings.Builder
		defer func() { got <- log.String() }()
		reply := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		reply("220 test")
		inData := false
		for sc := bufio.NewScanner(conn); sc.Scan(); {
			line := sc.Text()
			log.WriteString(line + "\n")
			switch {
			case inData:
				if line == "." {
					inData = false
					reply("250 ok")
				}
			case line == "DATA":
				inData = true
				reply("354 go")
			case line == "QUIT":
				reply("221 bye")
				return
			default:
				reply("250 ok")
			}
		}
	}()
	if err := c.SendPasswordReset(context.Background(), "a@x.io", "http://127.0.0.1:5210/#reset=TOKEN"); err != nil {
		t.Fatal(err)
	}
	log := <-got
	if strings.Count(log, "RCPT TO:") != 1 || !strings.Contains(log, "RCPT TO:<a@x.io>") || !strings.Contains(log, "/#reset=TOKEN") {
		t.Fatalf("unexpected session:\n%s", log)
	}
}

func TestSendPasswordReset_DoesNotHangOnASilentServer(t *testing.T) {
	_, c := listen(t) // accepts at the TCP level but never speaks
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := c.SendPasswordReset(ctx, "a@x.io", "link"); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("err=%v after %s", err, time.Since(start))
	}
}
