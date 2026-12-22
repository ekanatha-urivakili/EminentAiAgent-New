// Package webauthn verifies passkeys (Touch ID, Face ID, security keys) for one relying party.
//
// It covers the part of W3C WebAuthn Level 3 that this app needs: ES256 keys and no attestation. The
// browser hands over the authenticator data and the public key in decoded form, so no CBOR parser is
// needed. Trusting that form is safe, because without attestation the key is self-declared anyway.
package webauthn

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
)

// ES256 is the COSE number of ECDSA with P-256 and SHA-256, the algorithm of every platform passkey.
const ES256 = -7

const (
	flagPresent  = 1 << 0
	flagVerified = 1 << 2 // a biometric or the device passcode was checked
	flagAttested = 1 << 6

	maxCredentialID = 1023
)

// ErrInvalid is returned for every response that does not verify. The detail is for the log.
var ErrInvalid = errors.New("passkey response is not valid")

// Expect is what the server knows about the ceremony.
type Expect struct {
	RPID      string
	Challenge []byte
	OriginOK  func(origin string) bool
}

// Credential is a new passkey.
type Credential struct {
	ID        []byte
	PublicKey []byte // SPKI, DER
	SignCount uint32
}

// Register checks the response to navigator.credentials.create.
func Register(ex Expect, clientData, authData, spki []byte) (Credential, error) {
	if err := ex.checkClient(clientData, "webauthn.create"); err != nil {
		return Credential{}, err
	}
	count, err := ex.checkAuth(authData)
	if err != nil {
		return Credential{}, err
	}
	if authData[32]&flagAttested == 0 || len(authData) < 55 {
		return Credential{}, invalid("no credential in the authenticator data")
	}
	n := int(binary.BigEndian.Uint16(authData[53:55]))
	if n == 0 || n > maxCredentialID || len(authData) < 55+n {
		return Credential{}, invalid("bad credential id")
	}
	key, err := parseKey(spki)
	if err != nil {
		return Credential{}, err
	}
	// The decoded key must be the one that the authenticator reported.
	point, err := key.Bytes()
	if err != nil {
		return Credential{}, invalid("bad public key")
	}
	cose := authData[55+n:]
	if !bytes.Contains(cose, point[1:33]) || !bytes.Contains(cose, point[33:65]) {
		return Credential{}, invalid("public key does not match the authenticator data")
	}
	return Credential{ID: bytes.Clone(authData[55 : 55+n]), PublicKey: spki, SignCount: count}, nil
}

// Verify checks the response to navigator.credentials.get and returns the new signature counter.
func Verify(ex Expect, spki []byte, stored uint32, clientData, authData, sig []byte) (uint32, error) {
	if err := ex.checkClient(clientData, "webauthn.get"); err != nil {
		return 0, err
	}
	count, err := ex.checkAuth(authData)
	if err != nil {
		return 0, err
	}
	key, err := parseKey(spki)
	if err != nil {
		return 0, err
	}
	clientHash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(bytes.Clone(authData), clientHash[:]...))
	if !ecdsa.VerifyASN1(key, digest[:], sig) {
		return 0, invalid("bad signature")
	}
	// Synced passkeys always report 0. For other keys a counter that does not grow means a copy.
	if (count != 0 || stored != 0) && count <= stored {
		return 0, invalid("signature counter did not increase")
	}
	return count, nil
}

func (ex Expect) checkClient(raw []byte, kind string) error {
	var c struct {
		Type        string `json:"type"`
		Challenge   string `json:"challenge"`
		Origin      string `json:"origin"`
		CrossOrigin bool   `json:"crossOrigin"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return invalid("unreadable client data")
	}
	got, err := base64.RawURLEncoding.DecodeString(c.Challenge)
	switch {
	case c.Type != kind:
		return invalid("wrong ceremony")
	case err != nil || len(ex.Challenge) < 16 || subtle.ConstantTimeCompare(got, ex.Challenge) != 1:
		return invalid("wrong challenge")
	case c.CrossOrigin || !ex.OriginOK(c.Origin):
		return invalid("wrong origin")
	}
	return nil
}

func (ex Expect) checkAuth(data []byte) (uint32, error) {
	if len(data) < 37 {
		return 0, invalid("authenticator data is too short")
	}
	want := sha256.Sum256([]byte(ex.RPID))
	if subtle.ConstantTimeCompare(data[:32], want[:]) != 1 {
		return 0, invalid("wrong relying party")
	}
	if data[32]&flagPresent == 0 || data[32]&flagVerified == 0 {
		return 0, invalid("the user was not verified")
	}
	return binary.BigEndian.Uint32(data[33:37]), nil
}

func parseKey(spki []byte) (*ecdsa.PublicKey, error) {
	parsed, err := x509.ParsePKIXPublicKey(spki)
	key, ok := parsed.(*ecdsa.PublicKey)
	if err != nil || !ok || key.Curve != elliptic.P256() {
		return nil, invalid("unsupported public key")
	}
	return key, nil
}

func invalid(detail string) error { return fmt.Errorf("%w: %s", ErrInvalid, detail) }
