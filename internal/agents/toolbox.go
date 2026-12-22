package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/eminentai/eminentai-local/internal/agent"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/prompt"
	"github.com/eminentai/eminentai-local/internal/redact"
)

// Tool names. These must match the names the policy engine evaluates.
const (
	ToolReadFile      = "read_file"
	ToolListDirectory = "list_directory"
	ToolSearchFiles   = "search_files"
	ToolSearchContent = "search_content"
	ToolWriteFile     = "write_file"
	ToolWebFetch      = "web.fetch"
)

// maxPageBytes is the size of one read_file page. Small local models have small contexts, so
// files are paged with start_line rather than returned whole.
const maxPageBytes = 5000

// Workspace is the file boundary that tools run against: the sandboxed runner, or a local sandbox.
type Workspace interface {
	ReadFile(ctx context.Context, path string) (content string, truncated bool, err error)
	ListDirectory(ctx context.Context, path string) ([]string, error)
	SearchFiles(ctx context.Context, path, query string) ([]string, error)
	SearchContent(ctx context.Context, path, query string) ([]string, error)
	WriteFile(ctx context.Context, path, content string) error
}

// FetchFunc retrieves a public web page as text.
type FetchFunc func(ctx context.Context, url string) (string, error)

type readArgs struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line,omitempty"`
}
type listArgs struct {
	Path string `json:"path"`
}
type searchArgs struct {
	Path  string `json:"path,omitempty"`
	Query string `json:"query"`
}
type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}
type fetchArgs struct {
	URL string `json:"url"`
}

var toolSpecs = map[string]prompt.ToolDef{
	ToolReadFile: {Name: ToolReadFile,
		Description: "Read a text file with line numbers. Long files are paged; pass start_line to continue.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"start_line":{"type":"integer"}},"required":["path"],"additionalProperties":false}`)},
	ToolListDirectory: {Name: ToolListDirectory,
		Description: "List a directory. Use \".\" for the workspace root.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)},
	ToolSearchFiles: {Name: ToolSearchFiles,
		Description: "Find files whose name contains query.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)},
	ToolSearchContent: {Name: ToolSearchContent,
		Description: "Find lines containing query as literal text, ignoring case. Returns path:line: text.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)},
	ToolWriteFile: {Name: ToolWriteFile,
		Description: "Create or fully replace a text file. Requires human approval.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"],"additionalProperties":false}`)},
	ToolWebFetch: {Name: ToolWebFetch,
		Description: "Fetch one public http(s) page as text. Requires human approval.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"url":{"type":"string"}},"required":["url"],"additionalProperties":false}`)},
}

// decodeArgs strictly validates args for a tool and returns the typed value.
func decodeArgs(tool string, raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%s: args are required", tool)
	}
	switch tool {
	case ToolReadFile:
		var a readArgs
		err := guardrails.DecodeStrictJSON(raw, &a)
		return a, requireArgs(tool, err, a.Path)
	case ToolListDirectory:
		var a listArgs
		err := guardrails.DecodeStrictJSON(raw, &a)
		return a, requireArgs(tool, err, a.Path)
	case ToolSearchFiles, ToolSearchContent:
		var a searchArgs
		err := guardrails.DecodeStrictJSON(raw, &a)
		return a, requireArgs(tool, err, a.Query)
	case ToolWriteFile:
		var a writeArgs
		err := guardrails.DecodeStrictJSON(raw, &a)
		return a, requireArgs(tool, err, a.Path)
	case ToolWebFetch:
		var a fetchArgs
		err := guardrails.DecodeStrictJSON(raw, &a)
		return a, requireArgs(tool, err, a.URL)
	default:
		return nil, fmt.Errorf("unknown tool %q", tool)
	}
}

func requireArgs(tool string, err error, required string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", tool, err)
	}
	if strings.TrimSpace(required) == "" {
		return fmt.Errorf("%s: a required argument is empty", tool)
	}
	return nil
}

// newToolExec builds the executor for one agent. The allow-list is enforced here as well as in the
// planner, so this boundary does not depend on model output having been validated upstream.
func newToolExec(def Definition, ws Workspace, fetch FetchFunc) agent.ToolExecFn {
	return func(ctx context.Context, tool string, raw json.RawMessage) (string, bool, error) {
		if !slices.Contains(def.Tools, tool) {
			return "", false, fmt.Errorf("tool %q is not available to this agent", tool)
		}
		args, err := decodeArgs(tool, raw)
		if err != nil {
			return "", false, err
		}
		switch a := args.(type) {
		case readArgs:
			content, truncated, err := ws.ReadFile(ctx, a.Path)
			if err != nil {
				return "", false, err
			}
			page, err := pageLines(content, a.StartLine, truncated)
			return page, false, err
		case listArgs:
			entries, err := ws.ListDirectory(ctx, a.Path)
			return joinOr(entries, "(empty directory)"), false, err
		case searchArgs:
			search := ws.SearchContent
			if tool == ToolSearchFiles {
				search = ws.SearchFiles
			}
			matches, err := search(ctx, a.Path, a.Query)
			return joinOr(matches, "(no matches)"), false, err
		case writeArgs:
			if err := ws.WriteFile(ctx, a.Path, a.Content); err != nil {
				return "", false, err
			}
			return fmt.Sprintf("wrote %d bytes to %s", len(a.Content), a.Path), false, nil
		case fetchArgs:
			if _, hits := redact.Text(a.URL); len(hits) > 0 {
				return "", false, fmt.Errorf("blocked: URL appears to contain sensitive data (%s)", strings.Join(hits, ", "))
			}
			// Everything the remote side controls is tainted, including its error text.
			page, err := fetch(ctx, a.URL)
			return page, true, err
		}
		return "", false, errors.New("unhandled tool arguments")
	}
}

func joinOr(lines []string, empty string) string {
	if len(lines) == 0 {
		return empty
	}
	return strings.Join(lines, "\n")
}

// pageLines renders one numbered page of content starting at a 1-based line.
func pageLines(content string, start int, truncated bool) (string, error) {
	if strings.IndexByte(content, 0) >= 0 {
		return "", errors.New("binary file")
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	start = max(start, 1)
	if start > len(lines) {
		return "", fmt.Errorf("start_line %d is past the end of the file (%d lines)", start, len(lines))
	}
	var b strings.Builder
	for i := start; i <= len(lines); i++ {
		line := lines[i-1]
		if len(line) > maxPageBytes/2 {
			line = strings.ToValidUTF8(line[:maxPageBytes/2], "") + " ...[line cut]"
		}
		if b.Len() > 0 && b.Len()+len(line) > maxPageBytes {
			fmt.Fprintf(&b, "[%d of %d lines shown up to line %d; continue with start_line=%d]", i-start, len(lines), i-1, i)
			return b.String(), nil
		}
		fmt.Fprintf(&b, "%d: %s\n", i, line)
	}
	if truncated {
		b.WriteString("[file exceeds the read limit; the rest is not available]")
	} else {
		b.WriteString("[end of file]")
	}
	return b.String(), nil
}
