//go:build !js

package plugins

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolsPathPrefix is where the daemon serves plugin session tools over MCP Streamable HTTP. Each attachment gets an unguessable token path, so sessions reach only the tools a hook attached to them.
const ToolsPathPrefix = "/mcp/plugin-tools/"

// toolSession is the session identity a tool call receives.
type toolSession struct {
	ID              string `json:"id"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	Provider        string `json:"provider"`
	Cwd             string `json:"cwd"`
	Title           string `json:"title,omitempty"`
}

type toolAttachment struct {
	pluginID string
	session  toolSession
	tools    []ToolContribution
	server   *sdkmcp.Server
}

// toolRegistry maps attachment tokens to per-session MCP servers whose tool handlers forward to the plugin process.
type toolRegistry struct {
	mu      sync.RWMutex
	baseURL string
	call    func(ctx context.Context, pluginID string, msg map[string]any) (json.RawMessage, error)
	byToken map[string]*toolAttachment
	byKey   map[string]string // sessionID + "\x00" + pluginID -> token
}

func newToolRegistry() *toolRegistry {
	return &toolRegistry{byToken: make(map[string]*toolAttachment), byKey: make(map[string]string)}
}

// SetToolsBaseURL sets the daemon's HTTP origin (e.g. http://127.0.0.1:6767) used in attached MCP server URLs.
func (m *Manager) SetToolsBaseURL(baseURL string) {
	m.tools.mu.Lock()
	m.tools.baseURL = strings.TrimRight(baseURL, "/")
	m.tools.call = func(ctx context.Context, pluginID string, msg map[string]any) (json.RawMessage, error) {
		proc := m.process(pluginID)
		if proc == nil {
			return nil, errors.New("plugin " + pluginID + " is not running")
		}
		return proc.call(ctx, msg)
	}
	m.tools.mu.Unlock()
}

// ToolsHandler serves every plugin tool attachment under ToolsPathPrefix.
func (m *Manager) ToolsHandler() http.Handler {
	return sdkmcp.NewStreamableHTTPHandler(func(r *http.Request) *sdkmcp.Server {
		token := strings.TrimPrefix(r.URL.Path, ToolsPathPrefix)
		m.tools.mu.RLock()
		a := m.tools.byToken[token]
		m.tools.mu.RUnlock()
		if a != nil {
			return a.server
		}
		return nil
	}, nil)
}

func newToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

var pluginToolsSchemaCache = sdkmcp.NewSchemaCache()

// attach replaces the session's attachment for pluginID and returns the MCP server config the session launches with.
func (r *toolRegistry) attach(pluginID string, session toolSession, tools []ToolContribution) (protocol.McpServerConfig, error) {
	r.mu.RLock()
	base := r.baseURL
	call := r.call
	r.mu.RUnlock()
	if base == "" || call == nil {
		return protocol.McpServerConfig{}, errors.New("plugin session tools are unavailable")
	}
	token, err := newToken()
	if err != nil {
		return protocol.McpServerConfig{}, err
	}
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "kaji-plugin-" + pluginID, Version: "1.0.0"}, &sdkmcp.ServerOptions{SchemaCache: pluginToolsSchemaCache})
	for _, def := range tools {
		var schema any = map[string]any{"type": "object"}
		if len(def.InputSchema) > 0 {
			var parsed map[string]any
			if err := json.Unmarshal(def.InputSchema, &parsed); err != nil {
				return protocol.McpServerConfig{}, errors.New("tool " + def.Name + " has an invalid input schema")
			}
			schema = parsed
		}
		name := def.Name
		srv.AddTool(&sdkmcp.Tool{Name: def.Name, Description: def.Description, InputSchema: schema}, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			var input any = map[string]any{}
			if req.Params != nil && len(req.Params.Arguments) > 0 {
				input = req.Params.Arguments
			}
			out, err := call(ctx, pluginID, map[string]any{"type": "tool.call", "session": session, "name": name, "input": input})
			if err != nil {
				return &sdkmcp.CallToolResult{IsError: true, Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: err.Error()}}}, nil
			}
			return toolResult(out), nil
		})
	}
	key := session.ID + "\x00" + pluginID
	r.mu.Lock()
	if old := r.byKey[key]; old != "" {
		delete(r.byToken, old)
	}
	r.byKey[key] = token
	r.byToken[token] = &toolAttachment{pluginID: pluginID, session: session, tools: tools, server: srv}
	r.mu.Unlock()
	return protocol.McpServerConfig{Type: "http", URL: base + ToolsPathPrefix + token}, nil
}

// toolResult converts a plugin tool output ({text, structuredContent, isError} or any JSON value) into an MCP result.
func toolResult(out json.RawMessage) *sdkmcp.CallToolResult {
	var res struct {
		Text              *string `json:"text"`
		StructuredContent any     `json:"structuredContent"`
		IsError           bool    `json:"isError"`
	}
	if err := json.Unmarshal(out, &res); err == nil && res.Text != nil {
		return &sdkmcp.CallToolResult{
			Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: *res.Text}},
			StructuredContent: res.StructuredContent,
			IsError:           res.IsError,
		}
	}
	text := strings.TrimSpace(string(out))
	var s string
	if json.Unmarshal(out, &s) == nil {
		text = s
	}
	return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: text}}}
}

// dropPlugin detaches every tool a stopped plugin contributed.
func (r *toolRegistry) dropPlugin(pluginID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, token := range r.byKey {
		if a := r.byToken[token]; a != nil && a.pluginID == pluginID {
			delete(r.byToken, token)
			delete(r.byKey, key)
		}
	}
}
