package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Shared MCP servers, which every session of the daemon or of a project gets whatever its agent.
const (
	MsgMcpServerListReq    = "mcp_server.list.request"
	MsgMcpServerListResp   = "mcp_server.list.response"
	MsgMcpServerSetReq     = "mcp_server.set.request"
	MsgMcpServerSetResp    = "mcp_server.set.response"
	MsgMcpServerDeleteReq  = "mcp_server.delete.request"
	MsgMcpServerDeleteResp = "mcp_server.delete.response"
	MsgMcpServerTestReq    = "mcp_server.test.request"
	MsgMcpServerTestResp   = "mcp_server.test.response"
	MsgMcpSignInStartReq   = "mcp_server.sign_in.start.request"
	MsgMcpSignInStartResp  = "mcp_server.sign_in.start.response"
	MsgMcpSignInFinishReq  = "mcp_server.sign_in.finish.request"
	MsgMcpSignInFinishResp = "mcp_server.sign_in.finish.response"
	MsgMcpSignOutReq       = "mcp_server.sign_out.request"
	MsgMcpSignOutResp      = "mcp_server.sign_out.response"
)

// SharedMcpServer is an MCP server of the daemon or of one project (Scope and ScopeID as for a secret, without the workspace scope). A project's server replaces the daemon's of the same name, and one of a session or its profile replaces both. "${NAME}" in its command, arguments, environment, URL and headers stands for the value of the workspace's secret of that name.
type SharedMcpServer struct {
	Name      string          `json:"name"`
	Scope     SecretScope     `json:"scope"`
	ScopeID   string          `json:"scopeId,omitempty"`
	Disabled  bool            `json:"disabled,omitempty"`
	Config    McpServerConfig `json:"config"`
	UpdatedAt time.Time       `json:"updatedAt,omitzero"`
	// SignedIn means the daemon keeps a sign-in to it. Only the daemon sets it.
	SignedIn bool `json:"signedIn,omitempty"`
}

// ValidMcpServerName reports whether every agent takes name for an MCP server. "kaji" is the daemon's own.
func ValidMcpServerName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return !strings.EqualFold(name, "kaji")
}

// NormalizeMcpServer fills in the type of a server from its command or URL and checks that it can be started or reached.
func NormalizeMcpServer(c McpServerConfig) (McpServerConfig, error) {
	c.Command, c.URL = strings.TrimSpace(c.Command), strings.TrimSpace(c.URL)
	if (c.Command == "") == (c.URL == "") {
		return c, errors.New("an MCP server needs either a command or a URL")
	}
	if c.Command != "" {
		if c.Type != "" && c.Type != "stdio" {
			return c, fmt.Errorf("an MCP server of type %q needs a URL, not a command", c.Type)
		}
		c.Type = "stdio"
		return c, nil
	}
	switch c.Type {
	case "":
		c.Type = "http"
	case "http", "sse":
	default:
		return c, fmt.Errorf("an MCP server with a URL is of type http or sse, not %q", c.Type)
	}
	if u, err := url.Parse(mcpSecretPattern.ReplaceAllString(c.URL, "secret")); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return c, errors.New("the URL of an MCP server starts with http:// or https://")
	}
	return c, nil
}

var mcpSecretPattern = regexp.MustCompile(`\$\{([A-Z_][A-Z0-9_]*)\}`)

// ExpandMcpSecrets replaces every "${NAME}" in c by the secret of that name and returns the names that have none, which stay as written.
func ExpandMcpSecrets(c McpServerConfig, secrets map[string]string) (McpServerConfig, []string) {
	var missing []string
	expand := func(s string) string {
		if !strings.Contains(s, "${") {
			return s
		}
		return mcpSecretPattern.ReplaceAllStringFunc(s, func(ref string) string {
			name := ref[2 : len(ref)-1]
			if v, ok := secrets[name]; ok {
				return v
			}
			missing = append(missing, name)
			return ref
		})
	}
	expandMap := func(m map[string]string) map[string]string {
		if m == nil {
			return nil
		}
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[k] = expand(v)
		}
		return out
	}
	c.Command, c.URL = expand(c.Command), expand(c.URL)
	args := make([]string, len(c.Args))
	for i, a := range c.Args {
		args[i] = expand(a)
	}
	c.Args = args
	c.Env, c.Headers = expandMap(c.Env), expandMap(c.Headers)
	return c, missing
}

// McpServerListRequest lists the servers of one scope. A client that may not change them gets the names of their environment variables and headers without the values.
type McpServerListRequest struct {
	Scope   SecretScope `json:"scope"`
	ScopeID string      `json:"scopeId,omitempty"`
}

type McpServerListResponse struct {
	Servers []SharedMcpServer `json:"servers"`
}

// McpServerSetRequest adds a server or replaces the one of the same scope and name.
type McpServerSetRequest struct {
	Server SharedMcpServer `json:"server"`
}

type McpServerSetResponse struct {
	Server SharedMcpServer `json:"server"`
}

type McpServerDeleteRequest struct {
	Scope   SecretScope `json:"scope"`
	ScopeID string      `json:"scopeId,omitempty"`
	Name    string      `json:"name"`
}

type McpServerDeleteResponse struct {
	Deleted bool `json:"deleted"`
}

// McpServerTestRequest starts or reaches a server the way a session would and lists its tools. The server need not be saved.
type McpServerTestRequest struct {
	Server SharedMcpServer `json:"server"`
}

// McpServerTestResponse holds the names of the server's tools, or why it could not be used.
type McpServerTestResponse struct {
	Tools []string `json:"tools"`
	// Details are the same tools with what the server says about each. Older daemons send only the names.
	Details []McpTool `json:"details,omitempty"`
	Error   string    `json:"error,omitempty"`
	// NeedsSignIn means the server works once somebody signed in to it (McpSignInStartRequest).
	NeedsSignIn bool `json:"needsSignIn,omitempty"`
}

// McpTool is a tool of an MCP server. The description is the server's own text, cut to a readable length.
type McpTool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// WithTools are the tools a server turned out to have.
func (r McpServerTestResponse) WithTools(tools []McpTool) McpServerTestResponse {
	r.Tools, r.Details = make([]string, len(tools)), tools
	for i, t := range tools {
		r.Tools[i] = t.Name
	}
	return r
}

// ToolList are the tools with their descriptions, or with their names only from an older daemon.
func (r McpServerTestResponse) ToolList() []McpTool {
	if len(r.Details) > 0 {
		return r.Details
	}
	list := make([]McpTool, len(r.Tools))
	for i, name := range r.Tools {
		list[i].Name = name
	}
	return list
}

// McpSignInStartRequest begins to sign in to a saved server with OAuth. RedirectURL is where the user's browser returns to: an address the client serves on the computer the browser runs on, which need not be the daemon's.
type McpSignInStartRequest struct {
	Scope       SecretScope `json:"scope"`
	ScopeID     string      `json:"scopeId,omitempty"`
	Name        string      `json:"name"`
	RedirectURL string      `json:"redirectUrl"`
}

// McpSignInStartResponse holds the page to open in the browser.
type McpSignInStartResponse struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// McpSignInFinishRequest hands over what the browser brought to the redirect address. The daemon answers with a McpServerTestResponse.
type McpSignInFinishRequest struct {
	ID    string `json:"id"`
	Code  string `json:"code,omitempty"`
	State string `json:"state,omitempty"`
	Iss   string `json:"iss,omitempty"`
	Error string `json:"error,omitempty"`
}

// McpSignOutRequest drops the sign-in to a server.
type McpSignOutRequest struct {
	Scope   SecretScope `json:"scope"`
	ScopeID string      `json:"scopeId,omitempty"`
	Name    string      `json:"name"`
}
