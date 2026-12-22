package webauthn_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/eminentai/eminentai-local/internal/webauthn"
	"github.com/eminentai/eminentai-local/internal/webauthn/webauthntest"
)

const origin = "http://localhost:5210"

func expect(ch []byte) webauthn.Expect {
	return webauthn.Expect{RPID: "localhost", Challenge: ch, OriginOK: func(o string) bool { return o == origin }}
}

func TestRegisterAndVerify(t *testing.T) {
	ch := bytes.Repeat([]byte{7}, 32)
	f := webauthntest.New("localhost")
	client, auth, spki := f.Create(origin, ch)
	cred, err := webauthn.Register(expect(ch), client, auth, spki)
	if err != nil || !bytes.Equal(cred.ID, f.ID) {
		t.Fatalf("register: %v", err)
	}
	client, auth, sig := f.Get(origin, ch)
	if _, err := webauthn.Verify(expect(ch), cred.PublicKey, 0, client, auth, sig); err != nil {
		t.Fatalf("verify: %v", err)
	}
	f.Count = 5
	client, auth, sig = f.Get(origin, ch)
	if n, err := webauthn.Verify(expect(ch), cred.PublicKey, 4, client, auth, sig); err != nil || n != 5 {
		t.Fatalf("counter: %d %v", n, err)
	}
	if _, err := webauthn.Verify(expect(ch), cred.PublicKey, 5, client, auth, sig); !errors.Is(err, webauthn.ErrInvalid) {
		t.Error("a repeated counter was accepted")
	}
}

func TestVerify_RejectsForgedResponses(t *testing.T) {
	ch, other := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{8}, 32)
	f, stranger := webauthntest.New("localhost"), webauthntest.New("localhost")
	_, _, spki := f.Create(origin, ch)
	try := func(name string, k *webauthntest.Key, org string, c []byte, tamper func(client, auth, sig []byte)) {
		client, auth, sig := k.Get(org, c)
		if tamper != nil {
			tamper(client, auth, sig)
		}
		if _, err := webauthn.Verify(expect(ch), spki, 0, client, auth, sig); !errors.Is(err, webauthn.ErrInvalid) {
			t.Errorf("%s was accepted: %v", name, err)
		}
	}
	try("another key", stranger, origin, ch, nil)
	try("another origin", f, "http://evil.example", ch, nil)
	try("an old challenge", f, origin, other, nil)
	try("changed authenticator data", f, origin, ch, func(_, auth, _ []byte) { auth[36]++ })
	unverified := *f
	unverified.Flags = webauthntest.Present
	try("a touch without verification", &unverified, origin, ch, nil)
	foreign := *f
	foreign.RPID = "evil.example"
	try("another relying party", &foreign, origin, ch, nil)

	client, auth, _ := f.Create(origin, ch)
	if _, err := webauthn.Verify(expect(ch), spki, 0, client, auth, nil); !errors.Is(err, webauthn.ErrInvalid) {
		t.Error("a registration was accepted as a sign-in")
	}
	_, _, wrongKey := stranger.Create(origin, ch)
	if _, err := webauthn.Register(expect(ch), client, auth, wrongKey); !errors.Is(err, webauthn.ErrInvalid) {
		t.Error("a swapped public key was accepted")
	}
	for n := range len(auth) - 65 { // every truncation is an error, never a panic
		if _, err := webauthn.Register(expect(ch), client, auth[:n], spki); err == nil {
			t.Fatalf("truncated to %d bytes was accepted", n)
		}
	}
}
