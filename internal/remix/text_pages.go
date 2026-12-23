package remix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

type TextPage struct {
	Title string   `json:"title"`
	Lines []string `json:"lines"`
}

var ErrNoTextPages = errors.New("the chat model could not prepare the requested image text")

// The local model may predate these editions. Supply their ordering when a prompt asks for an
// OWASP Top 10 without naming an edition.
// Web: https://top10.owasp.org/2025/
// API: https://api-security.owasp.org/editions/2023/en/0x11-t10/
const owaspEditions = `
For an OWASP Top 10 list with no edition requested, use the following reference data. Use only the list or lists requested. Identify each entry by its category ID and retain the edition in the headings.
Web 2025, in order: A01 access control, A02 configuration, A03 supply chain, A04 cryptography, A05 injection, A06 insecure design, A07 authentication, A08 integrity of software or data, A09 security logs and alerts, A10 exceptional conditions.
API 2023, in order: API1 object authorization, API2 authentication, API3 object property authorization, API4 resource consumption, API5 function authorization, API6 sensitive business flows, API7 server-side request forgery, API8 configuration, API9 API inventory, API10 third-party API consumption.
When both lists are requested, include all 20 entries, API1 through API10 and A01 through A10. A request for a different edition takes precedence over this reference.`

// MakeTextPages prepares copy for a renderer. Only strings, never markup or drawing instructions,
// may cross the boundary from the model into the renderer.
func MakeTextPages(ctx context.Context, m Model, ctrl *admission.Controller, model, wish string, count int) ([]TextPage, error) {
	lease, err := ctrl.Acquire(ctx, admission.PriorityAgent)
	if err != nil {
		return nil, fmt.Errorf("acquire gpu lane: %w", err)
	}
	defer lease.Release()

	format := fmt.Appendf(nil, `{"type":"object","additionalProperties":false,"required":["pages"],"properties":{"pages":{"type":"array","minItems":%d,"maxItems":%d,"items":{"type":"object","additionalProperties":false,"required":["title","lines"],"properties":{"title":{"type":"string"},"lines":{"type":"array","minItems":1,"maxItems":16,"items":{"type":"string"}}}}}}}`, count, count)
	think, temperature, tokens := false, 0.1, 3200
	instructions := fmt.Sprintf("Write the actual readable text for exactly %d separate images. Return a title (up to 100 characters) and 1 to 16 lines (up to 220 characters each) per image. Follow the requested subject, language and scope. Preserve quoted wording exactly. For a numbered list, include every requested item exactly once and keep its numbering. Divide the material across the images in order, with no repeated entries. If asked for fixes, give a concise concrete mitigation for each item using the relevant requested technologies. Keep distinct lists separate even when they share a page. Use plain text only. Never include layout instructions or invent facts you cannot supply.", count)
	lower := strings.ToLower(wish)
	if strings.Contains(lower, "owasp") && strings.Contains(lower, "top 10") {
		instructions += owaspEditions
	}
	req := ollama.ChatRequest{
		Model: model, Think: &think, Format: json.RawMessage(format),
		Options: &ollama.Options{Temperature: &temperature, NumPredict: &tokens},
		Messages: []ollama.Message{
			{Role: "system", Content: instructions},
			{Role: "user", Content: wish},
		},
	}
	for range attempts {
		reply, err := complete(ctx, m, req)
		if err != nil {
			return nil, err
		}
		var result struct {
			Pages []TextPage `json:"pages"`
		}
		if guardrails.DecodeStrictJSON([]byte(reply), &result) == nil && validTextPages(result.Pages, count) {
			return result.Pages, nil
		}
		prev := strings.TrimSpace(reply)
		if prev == "" {
			prev = "[empty reply]"
		}
		req.Messages = append(req.Messages[:2:2],
			ollama.Message{Role: "assistant", Content: clip(prev, 1000)},
			ollama.Message{Role: "user", Content: "The previous response was invalid. Send the full JSON with the exact number of pages, a nonempty title and 1 to 16 nonempty lines per page, within the character limits."})
	}
	return nil, ErrNoTextPages
}

func validTextPages(pages []TextPage, count int) bool {
	if len(pages) != count {
		return false
	}
	valid := func(s string, limit int) bool {
		return strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\r\n") && utf8.RuneCountInString(s) <= limit
	}
	for _, page := range pages {
		if !valid(page.Title, 100) || len(page.Lines) < 1 || len(page.Lines) > 16 {
			return false
		}
		for _, line := range page.Lines {
			if !valid(line, 220) {
				return false
			}
		}
	}
	return true
}
