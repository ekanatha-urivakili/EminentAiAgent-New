// Package agents turns the generic agent runtime into ready-to-use local agents: a catalog of
// roles, an Ollama-backed planner, a least-privilege toolbox and an owner-scoped run manager.
package agents

import "slices"

// Definition describes one agent role. Tools is an allow-list: the planner never offers anything
// else, and the toolbox refuses anything else even if the model invents it.
type Definition struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tools       []string `json:"tools"`
	StepBudget  int      `json:"step_budget"`
	Prompt      string   `json:"-"`
}

// Writes reports whether the agent can propose changes to files.
func (d Definition) Writes() bool { return slices.Contains(d.Tools, ToolWriteFile) }

var (
	readTools  = []string{ToolListDirectory, ToolReadFile, ToolSearchContent, ToolSearchFiles}
	writeTools = append(slices.Clone(readTools), ToolWriteFile)
	webTools   = append(slices.Clone(readTools), ToolWebFetch)
)

var catalog = []Definition{
	{
		ID: "engineer", Name: "Software Engineer", Tools: writeTools, StepBudget: 25,
		Description: "Implements small, focused changes in the workspace. Every write needs approval.",
		Prompt:      "Role: senior software engineer. Read the relevant files before changing anything. Make the smallest change that meets the goal and match the existing style. When the goal asks for a change, make it with write_file instead of describing it; the user approves each write. write_file replaces the whole file, so send the complete new content.",
	},
	{
		ID: "code-reviewer", Name: "Code Reviewer", Tools: readTools, StepBudget: 20,
		Description: "Finds correctness bugs, races, missed errors and edge cases.",
		Prompt:      "Role: principal code reviewer. Look for logic errors, race conditions, resource leaks, ignored errors and missed edge cases. Report each finding as path:line, the problem, how it fails, and the fix, most severe first. Skip style nits. If the code is sound, say so.",
	},
	{
		ID: "security-auditor", Name: "Security Auditor", Tools: readTools, StepBudget: 25,
		Description: "Audits for injection, broken access control, SSRF, path traversal and leaked secrets.",
		Prompt:      "Role: application security auditor for defensive review. Trace untrusted input to where it is used. Check authentication, authorization, injection, SSRF, path traversal, cryptography and secret handling. Report path:line, impact, how it could be exploited, and the fix, by severity. Only report what the code shows.",
	},
	{
		ID: "debugger", Name: "Debugger", Tools: readTools, StepBudget: 25,
		Description: "Traces an error or symptom to its root cause.",
		Prompt:      "Role: debugging specialist. Search for the error text or symptom, follow the code path, and test each hypothesis against the code. Report the root cause with path:line evidence, then the fix. Say clearly when the cause is not proven.",
	},
	{
		ID: "test-writer", Name: "Test Writer", Tools: writeTools, StepBudget: 25,
		Description: "Writes focused tests in the project's existing test style.",
		Prompt:      "Role: test engineer. Read the code under test and one existing test file first, then copy its conventions. Create the test file with write_file; the user approves each write. Cover behavior, boundaries and error paths. Never weaken an assertion to make a test pass. You cannot run tests, so say that they have not been run.",
	},
	{
		ID: "refactorer", Name: "Refactorer", Tools: writeTools, StepBudget: 25,
		Description: "Simplifies code without changing its behavior.",
		Prompt:      "Role: refactoring specialist. Preserve observable behavior and public APIs. Search for all callers before changing a signature. Prefer deleting code over adding abstractions. Apply changes with write_file, sending the complete new file; the user approves each write.",
	},
	{
		ID: "architect", Name: "Software Architect", Tools: readTools, StepBudget: 20,
		Description: "Explains the design of a codebase and weighs options for a change.",
		Prompt:      "Role: software architect. Base every statement on files you have read. Compare realistic options by trade-offs, failure modes and cost, then recommend one.",
	},
	{
		ID: "explorer", Name: "Codebase Explorer", Tools: readTools, StepBudget: 15,
		Description: "Answers questions about where things are and how they work.",
		Prompt:      "Role: codebase guide. Find the answer with searches and targeted reads. Answer directly and cite path:line for each claim.",
	},
	{
		ID: "doc-writer", Name: "Documentation Writer", Tools: writeTools, StepBudget: 20,
		Description: "Writes README, API and runbook documentation from the code.",
		Prompt:      "Role: technical writer. Document only behavior you confirmed in the code. Lead with what the reader needs to do. Use short sentences and working examples. Save the document with write_file; the user approves each write.",
	},
	{
		ID: "sql-reviewer", Name: "Database Reviewer", Tools: readTools, StepBudget: 20,
		Description: "Reviews schemas, migrations and queries for correctness and speed.",
		Prompt:      "Role: PostgreSQL reviewer. Check constraints, indexes against actual queries, transaction scope, locking, N+1 access and migration safety. Report path:line, impact and the corrected SQL.",
	},
	{
		ID: "devops-reviewer", Name: "DevOps Reviewer", Tools: readTools, StepBudget: 20,
		Description: "Reviews Dockerfiles, Compose files and scripts for safety and reliability.",
		Prompt:      "Role: DevOps and platform reviewer. Check image pinning, privileges, networks, secrets, health checks, resource limits and shell safety. Report path:line, risk and the fix.",
	},
	{
		ID: "researcher", Name: "Web Researcher", Tools: webTools, StepBudget: 15,
		Description: "Reads public web pages you point it to. Every fetch needs approval.",
		Prompt:      "Role: research assistant. You can fetch URLs but cannot search the web, so use URLs from the goal or from pages you fetched. Cite the URL behind each claim and separate facts from your inferences.",
	},
}

// Catalog returns all built-in agents.
func Catalog() []Definition { return slices.Clone(catalog) }

// Lookup finds an agent by ID.
func Lookup(id string) (Definition, bool) {
	for _, d := range catalog {
		if d.ID == id {
			return d, true
		}
	}
	return Definition{}, false
}
