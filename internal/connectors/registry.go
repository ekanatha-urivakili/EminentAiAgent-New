package connectors

// PolicyProfile constrains what tool operations an MCP connector may execute.
type PolicyProfile string

const (
	ProfileReadOnly PolicyProfile = "read_only"
	ProfileAsk      PolicyProfile = "ask"
	ProfileBlocked  PolicyProfile = "blocked"
)

// SuggestedConnector is one card of the connector catalog.
type SuggestedConnector struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Roles          []string      `json:"roles"`
	Transport      string        `json:"transport"` // builtin | stdio | streamable_http
	DefaultProfile PolicyProfile `json:"default_profile"`
	Description    string        `json:"description"`
}

// BufferID names the one connector that the gateway can really sign in to. The others are cards only.
const BufferID = "buffer"

// SuggestedCatalog returns the curated connectors of Section 6.2 of ARCHITECTURE.md, and Buffer.
func SuggestedCatalog() []SuggestedConnector {
	return []SuggestedConnector{
		{ID: BufferID, Name: "Buffer", Roles: []string{"product_manager"}, Transport: "streamable_http", DefaultProfile: ProfileAsk, Description: "Post pictures and GIFs to your social channels. Nothing is sent until you confirm it."},
		{ID: "filesystem", Name: "Filesystem", Roles: []string{"developer"}, Transport: "builtin", DefaultProfile: ProfileAsk, Description: "Scoped read/write inside WORKSPACE_ROOT via sandboxed workspace-runner."},
		{ID: "git", Name: "Git", Roles: []string{"developer"}, Transport: "stdio", DefaultProfile: ProfileReadOnly, Description: "Inspect diffs, branches, and commit history."},
		{ID: "github", Name: "GitHub", Roles: []string{"developer", "engineering_manager"}, Transport: "streamable_http", DefaultProfile: ProfileAsk, Description: "Issues, pull requests, and repository search via Official MCP SDK."},
		{ID: "fetch", Name: "Fetch / HTTP", Roles: []string{"developer", "product_manager"}, Transport: "builtin", DefaultProfile: ProfileReadOnly, Description: "SSRF-pinned web fetch (marks agent run tainted)."},
		{ID: "postgresql", Name: "PostgreSQL", Roles: []string{"developer"}, Transport: "stdio", DefaultProfile: ProfileReadOnly, Description: "Read-only queries against a user-authorized external database."},
		{ID: "brave-search", Name: "Brave Search", Roles: []string{"developer", "product_manager"}, Transport: "stdio", DefaultProfile: ProfileReadOnly, Description: "Opt-in web search connector."},
		{ID: "slack", Name: "Slack", Roles: []string{"engineering_manager", "product_manager"}, Transport: "streamable_http", DefaultProfile: ProfileAsk, Description: "Channel search and user-approved digest posts."},
		{ID: "linear", Name: "Linear", Roles: []string{"developer", "engineering_manager", "product_manager"}, Transport: "streamable_http", DefaultProfile: ProfileAsk, Description: "Issue tracking and roadmap triage."},
		{ID: "notion", Name: "Notion", Roles: []string{"engineering_manager", "product_manager"}, Transport: "streamable_http", DefaultProfile: ProfileAsk, Description: "Specs, meeting notes, and documentation lookup."},
		{ID: "google-drive", Name: "Google Drive", Roles: []string{"product_manager"}, Transport: "streamable_http", DefaultProfile: ProfileReadOnly, Description: "Read-only document search and retrieval."},
		{ID: "memory", Name: "Memory", Roles: []string{"developer"}, Transport: "stdio", DefaultProfile: ProfileAsk, Description: "Local structured knowledge graph."},
		{ID: "sequential-thinking", Name: "Sequential Thinking", Roles: []string{"developer", "engineering_manager"}, Transport: "stdio", DefaultProfile: ProfileReadOnly, Description: "Structured step-by-step reasoning scratchpad."},
		{ID: "jira", Name: "Jira", Roles: []string{"engineering_manager", "product_manager"}, Transport: "streamable_http", DefaultProfile: ProfileAsk, Description: "Sprint tracking and ticket workflows."},
		{ID: "figma", Name: "Figma", Roles: []string{"developer", "product_manager"}, Transport: "streamable_http", DefaultProfile: ProfileReadOnly, Description: "Design inspection and component metadata."},
	}
}
