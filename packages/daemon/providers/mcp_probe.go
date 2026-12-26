//go:build !js

package providers

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProbeMCPServer starts or reaches an MCP server in cwd, as a session's agent would, and returns the names of its tools.
func ProbeMCPServer(ctx context.Context, cwd string, cfg protocol.McpServerConfig) ([]string, error) {
	session, err := connectMCPServer(ctx, cwd, cfg)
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
