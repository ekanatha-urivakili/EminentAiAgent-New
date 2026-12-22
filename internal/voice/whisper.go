package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
)

// WhisperClient sends bounded audio recordings to native whisper.cpp (whisper-server).
type WhisperClient struct {
	baseURL string
	client  *http.Client
}

// NewWhisperClient creates a client for native whisper-server. The HTTP client may add authentication.
func NewWhisperClient(baseURL string, client *http.Client) *WhisperClient {
	return &WhisperClient{baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

// Transcribe uploads audio bytes to whisper-server /inference and returns the plain transcript.
func (c *WhisperClient) Transcribe(ctx context.Context, filename string, audio []byte) (string, error) {
	if len(audio) == 0 || len(audio) > 25<<20 {
		return "", fmt.Errorf("audio size out of bounds (max 25 MiB)")
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(audio); err != nil {
		return "", err
	}
	_ = mw.WriteField("response_format", "json")
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/inference", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("whisper-server unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("whisper status %d", resp.StatusCode)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("decode whisper transcript: %w", err)
	}
	return cleanTranscript(out.Text), nil
}

// soundTag matches what Whisper writes for audio without speech, such as [BLANK_AUDIO] or (music).
var soundTag = regexp.MustCompile(`[\[(*][A-Za-z_ ]+[\])*]`)

// cleanTranscript joins the lines, and returns nothing when only sound tags were heard.
func cleanTranscript(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if strings.Trim(soundTag.ReplaceAllString(text, ""), " .") == "" {
		return ""
	}
	return text
}

// ExtractCompleteSentences splits accumulated streamed text into speakable sentences
// and returns (completeSentences, remainingTail) for low-latency incremental TTS.
func ExtractCompleteSentences(buffer string) ([]string, string) {
	var sentences []string
	start := 0
	for i := 0; i < len(buffer); i++ {
		ch := buffer[i]
		atEnd := i+1 == len(buffer)
		// A trailing "3." may still become "3.14" once the next token arrives, so leave it in the tail.
		if atEnd && ch == '.' && i > 0 && buffer[i-1] >= '0' && buffer[i-1] <= '9' {
			break
		}
		if ch == '\n' || (ch == '.' || ch == '!' || ch == '?') && (atEnd || buffer[i+1] == ' ' || buffer[i+1] == '\n') {
			s := strings.TrimSpace(buffer[start : i+1])
			if s != "" {
				sentences = append(sentences, s)
			}
			start = i + 1
		}
	}
	return sentences, buffer[start:]
}
