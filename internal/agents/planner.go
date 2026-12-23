package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/eminentai/eminentai-local/internal/agent"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/prompt"
)

// Model is the part of the Ollama client the planner needs.
type Model interface {
	ChatStream(ctx context.Context, req ollama.ChatRequest, onChunk func(ollama.ChatChunk) error) error
	ContextLength(ctx context.Context, model string) (int, error)
}

const (
	defaultContextTokens = 4096 // Ollama's default on 16 GiB machines, used until the model is loaded
	maxContextTokens     = 16384
	bytesPerToken        = 3 // conservative for source code, so prompts stay inside the context
	minElidedBytes       = 240
)

const protocolPrompt = `You are working in a local workspace. Paths are relative to the workspace root.
Gather evidence with tools before you answer, and keep going until the goal is met: read the rest of a paged file, and search when you do not know where something is. Searches match literal text, not regular expressions, so use one short keyword or identifier.
Use the result of a call instead of repeating it. If a call fails, try another way. When you are done, answer in plain text without calling a tool. If the evidence is missing after searching, say so.`

// newModelStep adapts Ollama's native tool calling to the runtime's reasoning step. Every proposed
// call is validated in Go, with at most one repair attempt before failing closed.
func newModelStep(m Model, model string, def Definition, ws Workspace) agent.ModelStepFn {
	names := slices.Sorted(slices.Values(def.Tools)) // a fixed order keeps Ollama's prefix cache warm
	tools := make([]ollama.Tool, 0, len(names))
	toolBytes := 0
	for _, name := range names {
		spec := toolSpecs[name]
		tools = append(tools, ollama.Tool{Type: "function", Function: ollama.ToolFunction{
			Name: wireName(name), Description: spec.Description, Parameters: spec.Parameters,
		}})
		toolBytes += len(spec.Name) + len(spec.Description) + len(spec.Parameters) + 60
	}
	overview := ""

	return func(ctx context.Context, run *agent.RunSnapshot, history []agent.StepRecord) (agent.StepProposal, error) {
		if overview == "" {
			overview = "Workspace root: (listing unavailable)"
			if entries, err := ws.ListDirectory(ctx, "."); err == nil {
				overview = clip("Workspace root: "+strings.Join(entries, " "), 800)
			}
		}
		ctxTokens, err := m.ContextLength(ctx, model)
		if err != nil || ctxTokens <= 0 {
			ctxTokens = defaultContextTokens
		}
		ctxTokens = min(ctxTokens, maxContextTokens)
		outputTokens := ctxTokens / 4

		msgs, _ := prompt.Assemble(nil, nil, "", "")
		msgs[0].Content += "\n\n" + def.Prompt + "\n\n" + protocolPrompt + "\n" + overview
		budget := (ctxTokens-outputTokens)*bytesPerToken - len(msgs[0].Content) - toolBytes
		msgs = append(msgs, historyMessages(run.Goal, history, budget)...)

		temperature := 0.1
		req := ollama.ChatRequest{
			Model: model, Messages: msgs, Tools: tools,
			Options: &ollama.Options{Temperature: &temperature, NumPredict: &outputTokens},
		}

		tokens := 0
		var lastErr error
		for range 2 {
			reply, used, err := complete(ctx, m, req)
			tokens += used
			if err != nil {
				return agent.StepProposal{}, err
			}
			proposal, err := parseReply(reply, def, len(history) > 0)
			if err == nil {
				proposal.TokensUsed = tokens
				return proposal, nil
			}
			lastErr = err
			req.Messages = append(slices.Clone(msgs),
				ollama.Message{Role: "assistant", Content: rejectedSummary(reply)},
				ollama.Message{Role: "user", Content: "That reply was rejected: " + clip(err.Error(), 300) + "."})
		}
		return agent.StepProposal{}, fmt.Errorf("model output failed validation: %w", lastErr)
	}
}

// rejectedSummary turns a failed turn into a non-empty assistant message so every provider sees alternating roles.
func rejectedSummary(reply ollama.Message) string {
	if s := strings.TrimSpace(reply.Content); s != "" {
		return clip(s, 1000)
	}
	if len(reply.ToolCalls) > 0 {
		return "[attempted tool call: " + clip(reply.ToolCalls[0].Function.Name, 80) + "]"
	}
	return "[empty reply]"
}

// wireName maps a policy tool name to one that function-calling templates accept.
func wireName(tool string) string { return strings.ReplaceAll(tool, ".", "_") }

func complete(ctx context.Context, m Model, req ollama.ChatRequest) (ollama.Message, int, error) {
	var text strings.Builder
	var reply ollama.Message
	used := 0
	err := m.ChatStream(ctx, req, func(c ollama.ChatChunk) error {
		if text.Len() > 1<<20 || len(reply.ToolCalls) > 64 {
			return errors.New("model output too large")
		}
		text.WriteString(c.Message.Content)
		reply.ToolCalls = append(reply.ToolCalls, c.Message.ToolCalls...)
		if c.Done {
			used = c.PromptEvalCount + c.EvalCount
			if c.DoneReason == "length" {
				text.WriteString("\n[answer cut off at the output limit]")
			}
		}
		return nil
	})
	reply.Content = text.String()
	return reply, used, err
}

// parseReply validates a model turn. Only the first of several parallel calls is used, so that each
// action gets its own policy decision and the model sees its result before choosing the next one.
func parseReply(reply ollama.Message, def Definition, allowAnswer bool) (agent.StepProposal, error) {
	if len(reply.ToolCalls) == 0 {
		answer := strings.TrimSpace(reply.Content)
		if answer == "" {
			return agent.StepProposal{}, errors.New("the reply was empty; call a tool or answer in text")
		}
		// Small models will answer from thin air and claim to have searched, so an answer is only
		// accepted once at least one tool has run.
		if !allowAnswer {
			return agent.StepProposal{}, errors.New("no tool has been used yet; call a tool to gather evidence first")
		}
		return agent.StepProposal{FinalAnswer: answer}, nil
	}
	call := reply.ToolCalls[0].Function
	i := slices.IndexFunc(def.Tools, func(t string) bool { return wireName(t) == call.Name })
	if i < 0 {
		return agent.StepProposal{}, fmt.Errorf("unknown tool %q", call.Name)
	}
	if _, err := decodeArgs(def.Tools[i], call.Arguments); err != nil {
		return agent.StepProposal{}, err
	}
	return agent.StepProposal{Tool: def.Tools[i], Args: call.Arguments}, nil
}

// historyMessages renders the goal and past steps within budget bytes. Recent results are kept
// whole and older ones are shortened first: without this Ollama silently drops the oldest
// messages, which would include the goal.
func historyMessages(goal string, history []agent.StepRecord, budget int) []ollama.Message {
	goal = "Goal: " + clip(goal, max(budget/3, minElidedBytes))
	remaining := budget - len(goal)

	type turn struct {
		call   ollama.Message
		result string
	}
	turns := make([]turn, len(history))
	for i, st := range history {
		args := st.Args
		if len(args) > 600 { // for example the content of a past write_file
			args, _ = json.Marshal(map[string]string{"summary": clip(string(args), 500)})
		}
		turns[i].call = ollama.Message{Role: "assistant", ToolCalls: []ollama.ToolCall{{
			Function: ollama.ToolCallFunction{Name: wireName(st.Tool), Arguments: args},
		}}}
		remaining -= len(st.Tool) + len(args) + 80
	}
	first := 0
	for i := len(history) - 1; i >= 0; i-- {
		// Reserve a short excerpt for each older step before spending on this one.
		allowed := max(remaining-i*minElidedBytes, minElidedBytes)
		turns[i].result = clip(history[i].Result, allowed)
		remaining -= len(turns[i].result)
		if remaining < 0 && i < len(history)-1 {
			first = i + 1 // even excerpts no longer fit, so drop the oldest steps
			break
		}
	}

	msgs := []ollama.Message{{Role: "user", Content: goal}}
	if first > 0 {
		msgs[0].Content += fmt.Sprintf("\n(%d earlier steps omitted)", first)
	}
	for i := first; i < len(turns); i++ {
		msgs = append(msgs, turns[i].call,
			ollama.Message{Role: "tool", ToolName: wireName(history[i].Tool), Content: turns[i].result})
	}
	return msgs
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + " ...[cut]"
}
