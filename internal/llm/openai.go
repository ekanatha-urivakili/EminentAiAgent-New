package llm

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/eminentai/eminentai-local/internal/ollama"
)

func thinks(req ollama.ChatRequest) bool { return req.Think != nil && *req.Think }

// responsesChat uses OpenAI's POST /v1/responses, because its newer models take tools only there. As with
// Anthropic, the sampling options for local models are not sent.
func (p *provider) responsesChat(ctx context.Context, req ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	system, msgs := splitSystem(req.Messages)
	body := object{"model": req.Model, "stream": true, "store": false, "input": responsesInput(msgs)}
	if system != "" {
		body["instructions"] = system
	}
	if len(req.Format) > 0 {
		body["text"] = object{"format": object{"type": "json_schema", "name": "reply", "strict": true, "schema": req.Format}}
	}
	if len(req.Tools) > 0 {
		tools := make([]object, len(req.Tools))
		for i, t := range req.Tools {
			tools[i] = object{"type": "function", "name": t.Function.Name, "description": t.Function.Description, "parameters": t.Function.Parameters, "strict": false}
		}
		body["tools"], body["parallel_tool_calls"] = tools, false
	}

	var final ollama.ChatChunk
	var calls []ollama.ToolCall
	onEvent := func(data []byte) (bool, error) {
		var ev struct {
			Type         string `json:"type"`
			Delta        string `json:"delta"`
			SummaryIndex int    `json:"summary_index"`
			Item         struct {
				Type      string `json:"type"`
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"item"`
			Response struct {
				Usage struct {
					Input  int `json:"input_tokens"`
					Output int `json:"output_tokens"`
				} `json:"usage"`
				Incomplete struct {
					Reason string `json:"reason"`
				} `json:"incomplete_details"`
				Error apiError `json:"error"`
			} `json:"response"`
			Code    json.RawMessage `json:"code"`
			Message string          `json:"message"`
		}
		// Only these events are read, and others may use the same fields for something else.
		var kind struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(data, &kind); err != nil {
			return false, p.failure("invalid_event", "sent a reply that could not be read.")
		}
		switch kind.Type {
		case "response.output_text.delta", "response.refusal.delta", "response.reasoning_summary_text.delta", "response.reasoning_summary_part.added",
			"response.output_item.done", "response.completed", "response.incomplete", "response.failed", "error":
		default:
			return false, nil
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			return false, p.failure("invalid_event", "sent a reply that could not be read.")
		}
		switch ev.Type {
		case "response.output_text.delta", "response.refusal.delta":
			return false, emit(ollama.ChatChunk{Message: ollama.Message{Role: "assistant", Content: ev.Delta}})
		case "response.reasoning_summary_text.delta":
			return false, emit(ollama.ChatChunk{Message: ollama.Message{Role: "assistant", Thinking: ev.Delta}})
		case "response.reasoning_summary_part.added":
			if ev.SummaryIndex > 0 {
				return false, emit(ollama.ChatChunk{Message: ollama.Message{Role: "assistant", Thinking: "\n\n"}})
			}
		case "response.output_item.done":
			if ev.Item.Type == "function_call" {
				calls = append(calls, toolCall(ev.Item.Name, ev.Item.Arguments))
			}
		case "response.completed", "response.incomplete":
			final.PromptEvalCount, final.EvalCount = ev.Response.Usage.Input, ev.Response.Usage.Output
			final.Done, final.DoneReason = true, "stop"
			if ev.Type == "response.completed" {
				final.Message.ToolCalls = calls
			} else if final.DoneReason = "length"; ev.Response.Incomplete.Reason == "content_filter" {
				return false, p.failure("content_filter", "stopped this reply because of its content rules.")
			}
			return true, emit(final)
		case "response.failed":
			return false, p.reported(0, ev.Response.Error)
		case "error":
			return false, p.reported(0, apiError{Code: ev.Code, Message: ev.Message})
		}
		return false, nil
	}
	if thinks(req) {
		body["reasoning"] = object{"effort": "high", "summary": "auto"}
		if err := p.stream(ctx, "/responses", body, onEvent); !unsupportedOption(err) {
			return err
		}
		delete(body, "reasoning")
	}
	return p.stream(ctx, "/responses", body, onEvent)
}

func responsesInput(msgs []ollama.Message) []object {
	out := make([]object, 0, len(msgs))
	var ids callIDs
	for _, m := range msgs {
		switch {
		case m.Role == "tool":
			out = append(out, object{"type": "function_call_output", "call_id": ids.result(), "output": m.Content})
			continue
		case len(m.Images) > 0:
			parts := []object{{"type": "input_text", "text": m.Content}}
			for _, img := range m.Images {
				parts = append(parts, object{"type": "input_image", "image_url": dataURL(img)})
			}
			out = append(out, object{"role": m.Role, "content": parts})
		case strings.TrimSpace(m.Content) != "":
			out = append(out, object{"role": m.Role, "content": m.Content})
		}
		for _, c := range m.ToolCalls {
			out = append(out, object{"type": "function_call", "call_id": ids.next(), "name": c.Function.Name, "arguments": string(arguments(c.Function.Arguments))})
		}
	}
	return out
}

// compatChat uses POST /chat/completions, which most other providers and model servers understand.
func (p *provider) compatChat(ctx context.Context, req ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	body := object{"model": req.Model, "stream": true, "stream_options": object{"include_usage": true}, "messages": compatMessages(req.Messages)}
	if len(req.Format) > 0 {
		body["response_format"] = object{"type": "json_schema", "json_schema": object{"name": "reply", "strict": true, "schema": req.Format}}
	}
	if len(req.Tools) > 0 {
		body["tools"] = req.Tools // Ollama took over this format
	}

	type partialCall struct {
		id, name string
		index    int
		args     strings.Builder
	}
	var final ollama.ChatChunk
	var calls []*partialCall
	finish := func() (bool, error) {
		switch final.DoneReason {
		case "content_filter":
			return false, p.failure("content_filter", "stopped this reply because of its content rules.")
		case "length":
		default:
			for _, c := range calls {
				final.Message.ToolCalls = append(final.Message.ToolCalls, toolCall(c.name, c.args.String()))
			}
		}
		final.Done = true
		return true, emit(final)
	}
	onEvent := func(data []byte) (bool, error) {
		if string(data) == "[DONE]" {
			return finish()
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					Reasoning        string `json:"reasoning"`         // OpenRouter, Groq
					ReasoningContent string `json:"reasoning_content"` // DeepSeek, vLLM
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				Prompt     int `json:"prompt_tokens"`
				Completion int `json:"completion_tokens"`
			} `json:"usage"`
			Error *apiError `json:"error"`
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			return false, p.failure("invalid_event", "sent a reply that could not be read.")
		}
		if ev.Error != nil {
			return false, p.reported(0, *ev.Error)
		}
		if ev.Usage != nil {
			final.PromptEvalCount, final.EvalCount = ev.Usage.Prompt, ev.Usage.Completion
		}
		if len(ev.Choices) == 0 {
			return false, nil
		}
		choice := ev.Choices[0]
		for _, c := range choice.Delta.ToolCalls {
			var call *partialCall
			for _, known := range calls {
				if known.index == c.Index && (c.ID == "" || c.ID == known.id) {
					call = known
				}
			}
			if call == nil {
				call = &partialCall{id: c.ID, index: c.Index}
				calls = append(calls, call)
			}
			call.name += c.Function.Name
			call.args.WriteString(c.Function.Arguments)
		}
		if choice.FinishReason != "" {
			final.DoneReason = choice.FinishReason
		}
		thinking := choice.Delta.ReasoningContent
		if thinking == "" {
			thinking = choice.Delta.Reasoning
		}
		if choice.Delta.Content == "" && thinking == "" {
			return false, nil
		}
		return false, emit(ollama.ChatChunk{Message: ollama.Message{Role: "assistant", Content: choice.Delta.Content, Thinking: thinking}})
	}
	if thinks(req) {
		body["reasoning_effort"] = "high"
		if err := p.stream(ctx, "/chat/completions", body, onEvent); !unsupportedOption(err) {
			return err
		}
		delete(body, "reasoning_effort")
	}
	return p.stream(ctx, "/chat/completions", body, onEvent)
}

func compatMessages(msgs []ollama.Message) []object {
	out := make([]object, 0, len(msgs))
	var ids callIDs
	for _, m := range msgs {
		switch {
		case m.Role == "tool":
			out = append(out, object{"role": "tool", "tool_call_id": ids.result(), "content": m.Content})
		case len(m.ToolCalls) > 0:
			calls := make([]object, len(m.ToolCalls))
			for i, c := range m.ToolCalls {
				calls[i] = object{"id": ids.next(), "type": "function", "function": object{"name": c.Function.Name, "arguments": string(arguments(c.Function.Arguments))}}
			}
			out = append(out, object{"role": m.Role, "content": m.Content, "tool_calls": calls})
		case len(m.Images) > 0:
			parts := []object{{"type": "text", "text": m.Content}}
			for _, img := range m.Images {
				parts = append(parts, object{"type": "image_url", "image_url": object{"url": dataURL(img)}})
			}
			out = append(out, object{"role": m.Role, "content": parts})
		case strings.TrimSpace(m.Content) != "":
			out = append(out, object{"role": m.Role, "content": m.Content})
		}
	}
	return out
}
