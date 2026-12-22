package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpPeriod        = 30
	totpDigits        = 6
	totpIssuer        = "EminentAI Local"
	recoveryCodeCount = 10
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random 160-bit secret, the size RFC 4226 recommends.
func NewTOTPSecret() []byte {
	secret := make([]byte, 20)
	_, _ = rand.Read(secret) // never fails since Go 1.24
	return secret
}

// TOTPKey is the secret in the form that people type into an authenticator app.
func TOTPKey(secret []byte) string { return b32.EncodeToString(secret) }

// TOTPURI is what the QR code holds.
func TOTPURI(secret []byte, account string) string {
	label := url.PathEscape(totpIssuer + ":" + account)
	return "otpauth://totp/" + label + "?secret=" + TOTPKey(secret) + "&issuer=" + url.PathEscape(totpIssuer)
}

// VerifyTOTP checks a code (RFC 6238), allowing one period of clock difference. It returns the time
// step of the match, which must be greater than after, so that a code works only once.
func VerifyTOTP(secret []byte, code string, now time.Time, after int64) (int64, bool) {
	current := now.Unix() / totpPeriod
	for step := current - 1; step <= current+1; step++ {
		if step > after && subtle.ConstantTimeCompare([]byte(totpCode(secret, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func totpCode(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret) // SHA-1 is what authenticator apps support
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[at:at+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, n%1_000_000)
}

// TOTPNow returns the current code. It is meant for tests.
func TOTPNow(secret []byte, now time.Time) string { return totpCode(secret, now.Unix()/totpPeriod) }

// NewRecoveryCodes returns single-use 80-bit codes and the hashes to store. At that length a plain hash
// is enough, unlike for a password.
func NewRecoveryCodes() (codes []string, hashes [][]byte) {
	for range recoveryCodeCount {
		raw := make([]byte, 10)
		_, _ = rand.Read(raw)
		s := strings.ToLower(b32.EncodeToString(raw))
		codes = append(codes, s[:4]+"-"+s[4:8]+"-"+s[8:12]+"-"+s[12:])
		hashes = append(hashes, HashToken(s))
	}
	return codes, hashes
}

// ParseCode tells a 6-digit code from a recovery code. Both may contain spaces and dashes.
func ParseCode(raw string) (totp string, recoveryHash []byte) {
	s := strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(raw)))
	switch {
	case len(s) == totpDigits && strings.Trim(s, "0123456789") == "":
		return s, nil
	case len(s) == 16:
		return "", HashToken(s)
	}
	return "", nil
}
