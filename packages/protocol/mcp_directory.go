package protocol

// The MCP directory is the official registry of MCP servers (https://registry.modelcontextprotocol.io). The daemon asks it, with the search text and nothing else.
const (
	MsgMcpDirectorySearchReq  = "mcp_directory.search.request"
	MsgMcpDirectorySearchResp = "mcp_directory.search.response"
)

const (
	// MinMcpDirectoryQuery is the number of characters the directory needs to search.
	MinMcpDirectoryQuery = 3
	MaxMcpDirectoryQuery = 100
)

// McpDirectorySearchRequest looks for servers whose name in the directory contains Query. Daemons that answer it advertise ServerFeatures.McpDirectory.
type McpDirectorySearchRequest struct {
	Query string `json:"query"`
	// Cursor is NextCursor of the page before.
	Cursor string `json:"cursor,omitempty"`
}

type McpDirectorySearchResponse struct {
	Entries    []McpDirectoryEntry `json:"entries"`
	NextCursor string              `json:"nextCursor,omitempty"`
}

// McpDirectoryEntry is a server of the directory. Anybody can publish one and the texts are theirs: the daemon removes characters that do not show, and clients show them as plain text.
type McpDirectoryEntry struct {
	// Name is the publisher, whom the directory verified, and the publisher's name for the server: "io.github.someone/notes".
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	// Website is an https address with the source code or more about the server.
	Website    string `json:"website,omitempty"`
	Deprecated bool   `json:"deprecated,omitempty"`
	// Options are the ways to use the server, the simplest first; none when it needs something Kaji cannot do, or when its entry is not safe to use.
	Options []McpDirectoryOption `json:"options,omitempty"`
}

// McpDirectoryOption is one way to use a server of the directory. Config holds no "$" at all, so it cannot name a secret of the user; "{NAME}" in its arguments, environment, URL and headers stands for the input of that name.
type McpDirectoryOption struct {
	Config McpServerConfig     `json:"config"`
	Inputs []McpDirectoryInput `json:"inputs,omitempty"`
}

// McpDirectoryInput is a value the user has to give or may give.
type McpDirectoryInput struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Default is what a required value starts with, never that of a secret.
	Default string `json:"default,omitempty"`
	// Hint is an example, or what the server takes without a value.
	Hint     string   `json:"hint,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	Required bool     `json:"required,omitempty"`
	// Secret values belong into the secret store, not into the config.
	Secret bool `json:"secret,omitempty"`
}
