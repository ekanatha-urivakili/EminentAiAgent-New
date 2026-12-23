package llm

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/eminentai/eminentai-local/internal/ollama"
)

// anthropicMaxTokens is required on every request and includes the thinking.
const anthropicMaxTokens = 64_000

type object = map[string]any

// anthropicChat uses POST /v1/messages. Options.Temperature is not sent, because this API version refuses
// it, and neither is Options.NumPredict: it is sized for small local models, and here thinking counts too.
func (p *provider) anthropicChat(ctx context.Context, req ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	info := p.info(ctx, req.Model)
	system, msgs := splitSystem(req.Messages)
	body := object{
		"model": req.Model, "stream": true, "max_tokens": anthropicMaxTokens,
		"messages":      anthropicMessages(msgs),
		"cache_control": object{"type": "ephemeral"}, // the start of a chat is the same on every turn
	}
	if info.maxOutput > 0 {
		body["max_tokens"] = min(info.maxOutput, anthropicMaxTokens)
	}
	if system != "" {
		body["system"] = system
	}
	output := object{}
	if req.Think != nil && *req.Think && (len(info.capabilities) == 0 || slices.Contains(info.capabilities, "thinking")) {
		body["thinking"] = object{"type": "adaptive", "display": "summarized"}
		output["effort"] = "high"
	}
	if len(req.Format) > 0 {
		output["format"] = object{"type": "json_schema", "schema": anthropicSchema(req.Format)}
	}
	if len(output) > 0 {
		body["output_config"] = output
	}
	if len(req.Tools) > 0 {
		tools := make([]object, len(req.Tools))
		for i, t := range req.Tools {
			tools[i] = object{"name": t.Function.Name, "description": t.Function.Description, "input_schema": t.Function.Parameters}
		}
		body["tools"] = tools
		body["tool_choice"] = object{"type": "auto", "disable_parallel_tool_use": true} // agents take one step at a time
	}

	var final ollama.ChatChunk
	var calls []ollama.ToolCall
	var toolName string
	var toolArgs strings.Builder
	return p.stream(ctx, "/messages", body, func(data []byte) (bool, error) {
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Usage anthropicUsage `json:"usage"`
			} `json:"message"`
			Block struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage anthropicUsage `json:"usage"`
			Error apiError       `json:"error"`
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			return false, p.failure("invalid_event", "sent a reply that could not be read.")
		}
		switch ev.Type {
		case "message_start":
			final.PromptEvalCount = ev.Message.Usage.input()
		case "content_block_start":
			toolName = ""
			if ev.Block.Type == "tool_use" {
				toolName = ev.Block.Name
				toolArgs.Reset()
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "text_delta":
				return false, emit(ollama.ChatChunk{Message: ollama.Message{Role: "assistant", Content: ev.Delta.Text}})
			case "thinking_delta":
				return false, emit(ollama.ChatChunk{Message: ollama.Message{Role: "assistant", Thinking: ev.Delta.Thinking}})
			case "input_json_delta":
				toolArgs.WriteString(ev.Delta.PartialJSON)
			}
		case "content_block_stop":
			if toolName != "" {
				calls = append(calls, toolCall(toolName, toolArgs.String()))
				toolName = ""
			}
		case "message_delta":
			final.EvalCount = ev.Usage.Output
			final.DoneReason = ev.Delta.StopReason
		case "message_stop":
			switch final.DoneReason {
			case "refusal":
				return false, p.failure("refusal", "declined to answer this. Rephrase it, or choose another model.")
			case "max_tokens", "model_context_window_exceeded":
				final.DoneReason = "length"
			case "tool_use":
				final.Message.ToolCalls = calls // only now are they known to be complete
			}
			final.Done = true
			return true, emit(final)
		case "error":
			return false, p.reported(0, ev.Error)
		}
		return false, nil
	})
}

type anthropicUsage struct {
	Input      int `json:"input_tokens"`
	CacheWrite int `json:"cache_creation_input_tokens"`
	CacheRead  int `json:"cache_read_input_tokens"`
	Output     int `json:"output_tokens"`
}

func (u anthropicUsage) input() int { return u.Input + u.CacheWrite + u.CacheRead }

func anthropicMessages(msgs []ollama.Message) []object {
	out := make([]object, 0, len(msgs)+1)
	var ids callIDs
	for _, m := range msgs {
		role := m.Role
		var blocks []object
		for _, img := range m.Images {
			blocks = append(blocks, object{"type": "image", "source": object{"type": "base64", "media_type": mediaType(img), "data": img}})
		}
		if m.Role == "tool" {
			role = "user"
			blocks = append(blocks, object{"type": "tool_result", "tool_use_id": ids.result(), "content": m.Content})
		} else if strings.TrimSpace(m.Content) != "" { // an empty text block is refused
			blocks = append(blocks, object{"type": "text", "text": m.Content})
		}
		for _, c := range m.ToolCalls {
			blocks = append(blocks, object{"type": "tool_use", "id": ids.next(), "name": c.Function.Name, "input": arguments(c.Function.Arguments)})
		}
		if len(blocks) == 0 { // a reply that was stopped before its first word
			continue
		}
		if len(out) == 0 && role != "user" { // happens when older messages did not fit
			out = append(out, object{"role": "user", "content": []object{{"type": "text", "text": "[Earlier messages were left out.]"}}})
		}
		// Anthropic rejects consecutive messages of the same role (e.g. after deleting a single message or on a retry).
		if n := len(out); n > 0 && out[n-1]["role"] == role {
			out[n-1]["content"] = append(out[n-1]["content"].([]object), blocks...)
			continue
		}
		out = append(out, object{"role": role, "content": blocks})
	}
	return out
}

// anthropicSchema drops the limits on list lengths, which this API refuses. The prompts state them and
// the callers check them.
func anthropicSchema(raw json.RawMessage) any {
	var schema any
	if json.Unmarshal(raw, &schema) != nil {
		return raw
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case object:
			if v["type"] == "array" {
				delete(v, "minItems")
				delete(v, "maxItems")
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(schema)
	return schema
}
