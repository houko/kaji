//go:build !js

package providers

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProbeMCPServer starts or reaches an MCP server in cwd, as a session's agent would, and returns the names of its tools. signIn, which may be nil, answers a server of type http that asks for a sign-in.
func ProbeMCPServer(ctx context.Context, cwd string, cfg protocol.McpServerConfig, signIn auth.OAuthHandler) ([]string, error) {
	session, err := connectMCPServer(ctx, cwd, cfg, signIn)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	tools := []string{}
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		tools = append(tools, t.Name)
	}
	return tools, nil
}
