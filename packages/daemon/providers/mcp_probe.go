//go:build !js

package providers

import (
	"cmp"
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProbeMCPServer starts or reaches an MCP server in cwd, as a session's agent would, and returns its tools. signIn, which may be nil, answers a server of type http that asks for a sign-in.
func ProbeMCPServer(ctx context.Context, cwd string, cfg protocol.McpServerConfig, signIn auth.OAuthHandler) ([]protocol.McpTool, error) {
	session, err := connectMCPServer(ctx, cwd, cfg, signIn)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	tools := []protocol.McpTool{}
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		tools = append(tools, protocol.McpTool{Name: t.Name, Description: describeTool(t)})
	}
	return tools, nil
}

// toolDescriptionLimit keeps the instructions some servers write for models from filling the screen of a person.
const toolDescriptionLimit = 1000

// describeTool is a tool's description on one line, or its title when it has none.
func describeTool(t *mcp.Tool) string {
	text := strings.Join(strings.Fields(cmp.Or(t.Description, t.Title)), " ")
	if short := []rune(text); len(short) > toolDescriptionLimit {
		return string(short[:toolDescriptionLimit]) + "…"
	}
	return text
}
