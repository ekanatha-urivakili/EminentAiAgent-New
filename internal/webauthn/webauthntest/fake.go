// Package webauthntest is a software authenticator for tests.
package webauthntest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
)

// Authenticator flags.
const (
	Present  = 1 << 0
	Verified = 1 << 2
	attested = 1 << 6
)

// Key is one passkey.
type Key struct {
	ID    []byte
	RPID  string
	Flags byte // defaults to user present and verified
	Count uint32
	key   *ecdsa.PrivateKey
}

// New creates a key pair for a relying party.
func New(rpID string) *Key {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &Key{ID: id, RPID: rpID, Flags: Present | Verified, key: key}
}

func (f *Key) client(kind, origin string, challenge []byte) []byte {
	raw, _ := json.Marshal(map[string]any{"type": kind, "origin": origin, "challenge": base64.RawURLEncoding.EncodeToString(challenge)})
	return raw
}

func (f *Key) auth(flags byte) []byte {
	rp := sha256.Sum256([]byte(f.RPID))
	return binary.BigEndian.AppendUint32(append(rp[:], flags), f.Count)
}

// Create answers a registration.
func (f *Key) Create(origin string, challenge []byte) (clientData, authData, spki []byte) {
	spki, _ = x509.MarshalPKIXPublicKey(&f.key.PublicKey)
	point, _ := f.key.PublicKey.Bytes()
	authData = append(f.auth(f.Flags|attested), make([]byte, 16)...)
	authData = append(binary.BigEndian.AppendUint16(authData, uint16(len(f.ID))), f.ID...)
	authData = append(authData, 0xa5, 1, 2, 3, 0x26, 0x20, 1, 0x21, 0x58, 32)
	authData = append(append(authData, point[1:33]...), 0x22, 0x58, 32)
	return f.client("webauthn.create", origin, challenge), append(authData, point[33:]...), spki
}

// Get answers a sign-in.
func (f *Key) Get(origin string, challenge []byte) (clientData, authData, sig []byte) {
	clientData, authData = f.client("webauthn.get", origin, challenge), f.auth(f.Flags)
	hash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(append([]byte(nil), authData...), hash[:]...))
	sig, _ = ecdsa.SignASN1(rand.Reader, f.key, digest[:])
	return clientData, authData, sig
}
