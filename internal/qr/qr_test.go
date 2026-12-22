package qr

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Set QR_DUMP to a folder to write the codes out for a check with a real scanner.
func TestEncode_EverySize(t *testing.T) {
	sizes := map[int]bool{}
	for n := 1; ; n += 7 {
		text := strings.Repeat("otpauth/", n/8+1)[:n]
		rows, err := Encode(text)
		if errors.Is(err, ErrTooLong) {
			break
		}
		if err != nil || (len(rows)-17)%4 != 0 || len(rows[0]) != len(rows) {
			t.Fatalf("%d bytes: %d rows, %v", n, len(rows), err)
		}
		if !sizes[len(rows)] {
			sizes[len(rows)] = true
			if dir := os.Getenv("QR_DUMP"); dir != "" {
				_ = os.WriteFile(fmt.Sprintf("%s/%02d.qr", dir, len(sizes)), []byte(text+"\n"+strings.Join(rows, "\n")), 0o600)
			}
		}
	}
	if len(sizes) != maxVersion {
		t.Errorf("covered %d of %d versions", len(sizes), maxVersion)
	}
}
