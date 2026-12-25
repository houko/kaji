package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListMcpServers returns the shared MCP servers of the daemon or of one project.
func (c *Client) ListMcpServers(ctx context.Context, scope protocol.SecretScope, scopeID string) ([]protocol.SharedMcpServer, error) {
	var out protocol.McpServerListResponse
	err := c.Call(ctx, protocol.MsgMcpServerListReq, protocol.McpServerListRequest{Scope: scope, ScopeID: scopeID}, &out)
	return out.Servers, err
}

// SaveMcpServer adds a shared MCP server or replaces the one of the same scope and name.
func (c *Client) SaveMcpServer(ctx context.Context, srv protocol.SharedMcpServer) (protocol.SharedMcpServer, error) {
	var out protocol.McpServerSetResponse
	err := c.Call(ctx, protocol.MsgMcpServerSetReq, protocol.McpServerSetRequest{Server: srv}, &out)
	return out.Server, err
}

// DeleteMcpServer removes a shared MCP server and reports whether it existed.
func (c *Client) DeleteMcpServer(ctx context.Context, scope protocol.SecretScope, scopeID, name string) (bool, error) {
	var out protocol.McpServerDeleteResponse
	err := c.Call(ctx, protocol.MsgMcpServerDeleteReq, protocol.McpServerDeleteRequest{Scope: scope, ScopeID: scopeID, Name: name}, &out)
	return out.Deleted, err
}

// TestMcpServer lets the daemon start or reach a server and list its tools. It may take a minute.
func (c *Client) TestMcpServer(ctx context.Context, srv protocol.SharedMcpServer) (protocol.McpServerTestResponse, error) {
	var out protocol.McpServerTestResponse
	err := c.Call(ctx, protocol.MsgMcpServerTestReq, protocol.McpServerTestRequest{Server: srv}, &out)
	return out, err
}
