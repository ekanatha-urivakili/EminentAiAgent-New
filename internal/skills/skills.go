// Package skills defines the slash commands that shape a single reply. A skill adds guidance to the
// newest message only, so the cached beginning of the prompt stays the same.
package skills

import "strings"

// Skill is one slash command, typed at the start of a message.
type Skill struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hint     string `json:"hint"`
	Input    string `json:"input"` // what to write after the command
	Code     bool   `json:"-"`     // routes as a code question
	Guidance string `json:"-"`
}

const grounded = " Use only what is in the message, its attachments and this conversation. If something you need is missing, say what is missing instead of guessing."

var catalog = []Skill{
	{ID: "code-review", Name: "Code review", Hint: "Find bugs, risks and unclear code", Input: "paste code or a diff", Code: true,
		Guidance: "Review the code. List real problems first, most serious first. For each one quote the line, say what goes wrong and with which input, and give the smallest fix. Cover correctness, error handling, security and concurrency. Leave out praise, style preferences and problems you cannot point to in the code. If you find no problem, say so."},
	{ID: "security-review", Name: "Security review", Hint: "Look for exploitable weaknesses", Input: "paste code or a config", Code: true,
		Guidance: "Review the code for security only: injection, missing access checks, leaked secrets, unsafe parsing, path traversal, SSRF and weak cryptography. For each finding quote the line, describe how it can be attacked, rate it high, medium or low, and give the fix. Do not list a weakness that you cannot point to in the code. If there is none, say so."},
	{ID: "debug", Name: "Debug", Hint: "Find the cause of an error", Input: "paste the error and the code", Code: true,
		Guidance: "Find the cause of the error. State the most likely cause and the evidence for it, then the fix as code, then one quick check that confirms it. If several causes are possible, order them by likelihood and say how to tell them apart."},
	{ID: "write-tests", Name: "Write tests", Hint: "Tests for the code you paste", Input: "paste a function", Code: true,
		Guidance: "Write tests for the code in its own language with that language's usual test framework. Cover the normal case, the edges and the failures. Check behavior and not internals. Return code that runs as it is, then one line on what is not covered."},
	{ID: "explain-code", Name: "Explain code", Hint: "What it does, step by step", Input: "paste code", Code: true,
		Guidance: "Explain the code to a developer who has not seen it. Start with its purpose in one sentence, then follow the main path step by step, then point out anything surprising."},
	{ID: "refactor", Name: "Refactor", Hint: "Simpler code, same behavior", Input: "paste code", Code: true,
		Guidance: "Refactor the code to be simpler and easier to read while its behavior stays exactly the same. Return the complete new code, then a short list of what changed and why. Point out any existing bug separately instead of fixing it silently."},
	{ID: "summarize", Name: "Summarize", Hint: "The key points of a text or file", Input: "paste text or attach a file",
		Guidance: "Summarize the text. Give the main point in one sentence, then up to five short bullets with the facts, numbers and names that matter, then any decision or open question. Add nothing that is not in the text."},
	{ID: "rewrite", Name: "Improve writing", Hint: "Clearer and shorter, same meaning", Input: "paste text",
		Guidance: "Rewrite the text to be clear, correct and shorter, with the same meaning, language and tone. Return the new text first, then one line on the main changes."},
	{ID: "translate", Name: "Translate", Hint: "Into the language you name", Input: "language: text",
		Guidance: "Translate the text into the language that the user names, or into English when none is named. Keep the meaning, tone, names, numbers and formatting. Return only the translation, and add a short note only when a phrase is ambiguous."},
	{ID: "plan", Name: "Plan", Hint: "Break a goal into steps", Input: "describe the goal",
		Guidance: "Turn the goal into a plan. State your assumptions, then give numbered steps in order, each with a clear result, then the main risks and the first thing to do today."},
}

// All lists the skills in display order.
func All() []Skill { return catalog }

// Match returns the skill that a message starts with.
func Match(text string) (Skill, bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return Skill{}, false
	}
	name := strings.ToLower(strings.Fields(text)[0][1:])
	for _, s := range catalog {
		if s.ID == name {
			s.Guidance += grounded
			return s, true
		}
	}
	return Skill{}, false
}
