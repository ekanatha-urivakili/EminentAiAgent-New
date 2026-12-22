package auth

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// Vectors from RFC 6238, appendix B, cut to six digits.
func TestTOTP_RFCVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037"} {
		if got := TOTPNow(secret, time.Unix(unix, 0)); got != want {
			t.Errorf("at %d got %s want %s", unix, got, want)
		}
	}
}

func TestVerifyTOTP_WindowAndReplay(t *testing.T) {
	secret, now := NewTOTPSecret(), time.Unix(1_900_000_000, 0)
	code := TOTPNow(secret, now)
	step, ok := VerifyTOTP(secret, code, now, 0)
	if !ok {
		t.Fatal("the current code was refused")
	}
	if _, ok := VerifyTOTP(secret, code, now, step); ok {
		t.Error("a used code was accepted again")
	}
	if _, ok := VerifyTOTP(secret, code, now.Add(30*time.Second), 0); !ok {
		t.Error("a code one period old was refused")
	}
	if _, ok := VerifyTOTP(secret, code, now.Add(95*time.Second), 0); ok {
		t.Error("an old code was accepted")
	}
}

func TestParseCode(t *testing.T) {
	codes, hashes := NewRecoveryCodes()
	if _, h := ParseCode(" " + strings.ToUpper(codes[0])); !bytes.Equal(h, hashes[0]) {
		t.Error("a recovery code in capitals does not match")
	}
	if totp, h := ParseCode("123 456"); totp != "123456" || h != nil {
		t.Errorf("got %q", totp)
	}
	for _, bad := range []string{"", "12345", "abcdef", "1234567"} {
		if totp, h := ParseCode(bad); totp != "" || h != nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
