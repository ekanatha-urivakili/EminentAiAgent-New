package voice

import (
	"encoding/binary"
	"errors"
	"time"
)

const (
	sampleRate = 16000
	// MaxDuration bounds one dictation.
	MaxDuration = 5 * time.Minute
	// MaxWAVBytes is the size of the longest dictation, with room for the header.
	MaxWAVBytes = int64(MaxDuration/time.Second)*sampleRate*2 + 4096
)

// ErrBadAudio is safe to show to the user.
var ErrBadAudio = errors.New("audio must be a 16 kHz mono 16-bit WAV recording of up to 5 minutes")

// CheckWAV accepts only the plain format the page records, so that no other decoder of the native
// engine is ever reachable. It returns the length of the recording.
func CheckWAV(b []byte) (time.Duration, error) {
	if len(b) < 12 || int64(len(b)) > MaxWAVBytes || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return 0, ErrBadAudio
	}
	formatOK := false
	for rest := b[12:]; len(rest) >= 8; {
		id, size := string(rest[:4]), int64(binary.LittleEndian.Uint32(rest[4:8]))
		if size > int64(len(rest)-8) {
			return 0, ErrBadAudio
		}
		body := rest[8 : 8+size]
		switch id {
		case "fmt ":
			le := binary.LittleEndian
			formatOK = len(body) >= 16 && le.Uint16(body) == 1 && le.Uint16(body[2:]) == 1 && le.Uint32(body[4:]) == sampleRate && le.Uint16(body[14:]) == 16
		case "data":
			if !formatOK || size == 0 {
				return 0, ErrBadAudio
			}
			return time.Duration(size/2) * time.Second / sampleRate, nil
		}
		rest = rest[min(int64(len(rest)), 8+size+size%2):]
	}
	return 0, ErrBadAudio
}
