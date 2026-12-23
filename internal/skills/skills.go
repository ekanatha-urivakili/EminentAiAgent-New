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
	Design   bool   `json:"-"`     // routes as an architecture question
	Open     bool   `json:"-"`     // may use general knowledge, unlike a skill that works on a given text
	Guidance string `json:"-"`
}

const grounded = " Use only what is in the message, its attachments and this conversation. If something you need is missing, say what is missing instead of guessing."

// drawing is what the page needs to draw a diagram: internal/diagrams turns Mermaid into draw.io shapes.
const drawing = " You draw by writing Mermaid text in one code block that starts with ```mermaid; the page turns that text into the picture, so you can always do it. Use short ids of letters only, and no colors, styles or comments."

var catalog = []Skill{
	{ID: "architecture", Name: "Architecture", Hint: "Design a system, drawn with draw.io", Input: "describe the system", Design: true, Open: true,
		Guidance: "Design the system that the user describes, and choose sensible assumptions yourself." + drawing + " Begin the reply with the diagram, in this form, with a subgraph for each layer and 5 to 14 parts:\n```mermaid\nflowchart TB\n  subgraph clients [Clients]\n    web[Web app]\n  end\n  subgraph services [Services]\n    api[API]\n    jobs{{Job queue}}\n  end\n  subgraph data [Data]\n    db[(Database)]\n  end\n  web -->|HTTPS| api\n  api --> jobs\n  api -->|SQL| db\n```\nUse [(...)] for storage, {{...}} for queues, [...] for everything else, and connect every part. Draw many of the same thing as one box, such as [500 sensors]. After the diagram write, in short: what each part does, the main request step by step, three decisions with what they cost, what fails first under load, and your assumptions. When the user asks for a change, give the complete new diagram."},
	{ID: "diagram", Name: "Diagram", Hint: "Flow, sequence, ER, state, mind map or timeline", Input: "say what to draw", Design: true, Open: true,
		Guidance: "Draw what the user describes. Choose the kind that fits, unless the user names one: flowchart for steps and decisions, sequenceDiagram for messages between parties, erDiagram for tables, stateDiagram-v2 for states, classDiagram for types, gantt for a schedule, mindmap for ideas." + drawing + " Then say in at most three sentences what the diagram shows. When the user asks for a change, give the complete new diagram."},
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
	{ID: "recall", Name: "Find in this chat", Hint: "Look up what was said earlier here", Input: "what to look for",
		Guidance: "Answer from the earlier messages of this chat only. Quote the words that answer the question, and say who wrote them, the user or you. If they are not there, say that you could not find them."},
	{ID: "sql", Name: "SQL", Hint: "Write or fix a query", Input: "the question, and your tables", Code: true, Open: true,
		Guidance: "Write the SQL query, first and in a code block. The user gives tables as name(columns). Compute what is not a column, such as a month from a timestamp with date_trunc, and rank inside groups with a window function. Do not invent tables or columns; if one is truly missing, say after the query what you assumed. Use PostgreSQL unless another database is named, and parameters instead of values from outside. After the query, say in short what it does, and name an index only if it would clearly help."},
	{ID: "regex", Name: "Regex", Hint: "Build or explain a pattern", Input: "what to match, with examples", Code: true, Open: true,
		Guidance: "Write the shortest regular expression that fits, in a code block, or explain the one that the user gave. Use ^ and $ when the whole text has to match, and lists such as (0[1-9]|1[0-2]) for a range of numbers instead of lookaround. Name the flavor. Explain each part in one line, then list three texts that match and three that do not."},
	{ID: "commit-message", Name: "Commit message", Hint: "From a diff or a description", Input: "paste a diff", Code: true,
		Guidance: "Write the message for a Git commit that contains the change below. Describe what the changed code does, not Git. The first line is an instruction of at most 72 characters without a period, such as \"Fix the login redirect\". After a blank line say what changed and why, in at most four lines. Leave the reason out if it cannot be seen. Return only the message in a code block."},
	{ID: "pull-request", Name: "Pull request", Hint: "Title and description for reviewers", Input: "paste a diff or the commits", Code: true,
		Guidance: "Write the title and description of a pull request with these parts: what changes and why, how it was tested, and what reviewers should look at. Do not claim a test that the user did not mention; write \"Not stated\" instead."},
	{ID: "document-code", Name: "Document code", Hint: "Comments, or a README section", Input: "paste code", Code: true,
		Guidance: "Write the documentation for the code in the usual style of its language: purpose, parameters, results, errors, and one short example. Describe only what the code does. Do not repeat what a name already says, and point out behavior that would surprise a caller."},
	{ID: "api-design", Name: "API design", Hint: "Endpoints, bodies and errors", Input: "say what the API is for", Design: true, Open: true,
		Guidance: "Design the HTTP API. Start with a table of method, path, purpose and status codes. Then show one request and response as JSON for each important endpoint, the shape of an error, and how sign-in, paging and repeated requests are handled. State your assumptions."},
	{ID: "adr", Name: "Decision record", Hint: "Write down a technical decision", Input: "the decision and the options", Design: true, Open: true,
		Guidance: "Write an architecture decision record with the headings Context, Options, Decision and Consequences. Treat the options fairly, with one real disadvantage each. If the user has not decided, recommend one and mark the status as proposed; otherwise write accepted. Use only facts that the user gave: no made-up dates, people, numbers, existing systems or plans. Keep it under one page."},
	{ID: "threat-model", Name: "Threat model", Hint: "What could go wrong, and the defense", Input: "describe the system", Design: true, Open: true,
		Guidance: "Write a threat model. Name what is worth protecting and where trust changes. Then a table of the threats that apply, ordered by risk: threat, STRIDE type, how it would happen here, likelihood, impact, defense. End with the three defenses to build first. Leave out threats that do not fit the described system."},
	{ID: "user-stories", Name: "User stories", Hint: "Stories with acceptance criteria", Input: "describe the feature", Open: true,
		Guidance: "Turn the feature into user stories of the form \"As a ..., I want ..., so that ...\". Give each two to four acceptance criteria as Given, When, Then, including one failure. Order them by value, keep each small enough for a few days, and end with open questions."},
	{ID: "compare", Name: "Compare", Hint: "Weigh options and recommend one", Input: "the options, and what matters", Open: true,
		Guidance: "Compare the options in a table, with a row for each thing that matters to the user. Then recommend one in one sentence, with the main reason, and say what would change that advice. Say when a fact may be out of date or you are not sure."},
	{ID: "brainstorm", Name: "Brainstorm", Hint: "Ideas that differ from each other", Input: "the topic, and any limits", Open: true,
		Guidance: "Give eight ideas that clearly differ from each other, each with a short name and one sentence on how it works. Include two unusual ones. Then name the best two for the user's limits, and the cheapest way to try each."},
	{ID: "explain", Name: "Explain simply", Hint: "A topic in plain words", Input: "the topic", Open: true,
		Guidance: "Explain the topic to a curious adult without background. Start with the answer in one sentence, then use one everyday comparison, then a concrete example. Explain any technical word that you need. End with one common misunderstanding. Say so when you are not sure of a fact."},
	{ID: "email", Name: "Email", Hint: "Draft a clear email or reply", Input: "to whom, and what about",
		Guidance: "Write the email: a subject line, then a text that says in the first two sentences what it is about and what the reader should do. Keep it short and polite, in the language and tone that the user shows. Put anything you do not know in [square brackets] instead of inventing it. Return only the email."},
	{ID: "meeting-notes", Name: "Meeting notes", Hint: "Decisions, tasks and open questions", Input: "paste notes or a transcript",
		Guidance: "Turn the notes into three lists: decisions, tasks and open questions. Put the tasks in a table with task, person and date, and write \"not named\" where the notes give none. Leave out small talk and add nothing that is not in the notes."},
	{ID: "proofread", Name: "Proofread", Hint: "Fix mistakes, change nothing else", Input: "paste text",
		Guidance: "Correct spelling, grammar and punctuation only. Keep the wording, tone, language and formatting. Return the corrected text, then a list of the changes as \"before -> after\". If there are none, say that the text is correct."},
	{ID: "quiz", Name: "Quiz", Hint: "Test yourself on a text or topic", Input: "paste a text, or name a topic", Open: true,
		Guidance: "Write five questions that test understanding, from easy to hard, with four choices each. Then the answers in a separate list, each with one sentence that explains it. When the user gave a text, ask only about that text."},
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
			if !s.Open {
				s.Guidance += grounded
			}
			return s, true
		}
	}
	return Skill{}, false
}
