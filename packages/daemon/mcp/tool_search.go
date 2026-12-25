//go:build !js

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Deferred tool exposure (T3 Code apps/server/src/mcp/McpToolExposure.ts): a session whose provider policy is in deferred mode starts with the orchestration group plus tool_search and tool_call. tool_search loads whole groups into the session, which makes the go-sdk server send notifications/tools/list_changed; tool_call reaches a deferred tool for clients that ignore that notification.

const toolSearchLimit = 10

// deferredTool is a tool withheld from a deferred-mode session until tool_search loads its group.
type deferredTool struct {
	group  string
	tool   *sdkmcp.Tool
	add    func(*sdkmcp.Server)
	call   func(ctx context.Context, req *sdkmcp.CallToolRequest, args json.RawMessage) *sdkmcp.CallToolResult
	schema func() any
}

func deferTool[In any](group string, t *sdkmcp.Tool, h sdkmcp.ToolHandlerFor[In, any]) deferredTool {
	return deferredTool{
		group: group,
		tool:  t,
		add:   func(srv *sdkmcp.Server) { sdkmcp.AddTool(srv, t, h) },
		call: func(ctx context.Context, req *sdkmcp.CallToolRequest, args json.RawMessage) *sdkmcp.CallToolResult {
			var in In
			if len(args) > 0 {
				if err := json.Unmarshal(args, &in); err != nil {
					return errorResult(fmt.Errorf("arguments for %s: %w", t.Name, err))
				}
			}
			res, _, err := h(ctx, req, in)
			if err != nil {
				return errorResult(err)
			}
			if res == nil {
				res = &sdkmcp.CallToolResult{Content: []sdkmcp.Content{}}
			}
			return res
		},
		schema: func() any {
			s, err := jsonschema.For[In](nil)
			if err != nil {
				return nil
			}
			return s
		},
	}
}

func errorResult(err error) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{IsError: true, Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: err.Error()}}}
}

// defers reports whether a group waits for tool_search in this session.
func (c *catalog) defers(group string) bool {
	return group != protocol.KajiToolGroupOrchestration && c.policy.Deferred()
}

// deferredGroups lists the groups not loaded yet, in KajiToolGroups order.
func (c *catalog) deferredGroups() []string {
	var out []string
	for _, g := range protocol.KajiToolGroups {
		if c.loaded[g] {
			continue
		}
		if slices.ContainsFunc(c.deferred, func(d deferredTool) bool { return d.group == g }) {
			out = append(out, g)
		}
	}
	return out
}

// loadGroups adds every tool of groups to the session server and returns the groups that were newly loaded.
func (c *catalog) loadGroups(groups []string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var added []string
	for _, g := range groups {
		if c.loaded[g] {
			continue
		}
		c.loaded[g] = true
		added = append(added, g)
		for _, d := range c.deferred {
			if d.group == g {
				d.add(c.srv)
			}
		}
	}
	return added
}

var toolSearchSplit = regexp.MustCompile(`[^a-z0-9_]+`)

// scoreTool ranks a tool against search terms: an exact name is decisive, a name or group hit outranks a description hit.
func scoreTool(d deferredTool, terms []string) int {
	name := strings.ToLower(d.tool.Name)
	desc := strings.ToLower(d.tool.Description)
	total := 0
	for _, term := range terms {
		switch {
		case term == name:
			total += 100
		case strings.Contains(name, term), term == d.group || strings.Contains(d.group, term):
			total += 3
		case strings.Contains(desc, term):
			total++
		}
	}
	return total
}

func searchTerms(query string) []string {
	var out []string
	for _, t := range toolSearchSplit.Split(strings.ToLower(query), -1) {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

type toolSearchInput struct {
	Query string `json:"query" jsonschema:"Words describing the tools you need, or exact tool names (for example: terminal, schedule cron, browser screenshot, pull request)"`
}

type toolCallInput struct {
	Name      string         `json:"name" jsonschema:"Name of a tool returned by tool_search"`
	Arguments map[string]any `json:"arguments,omitempty" jsonschema:"Arguments for that tool, matching the inputSchema tool_search returned"`
}

type toolMatch struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Group       string `json:"group"`
	InputSchema any    `json:"inputSchema,omitempty"`
}

// registerToolSearch adds tool_search and tool_call when the session deferred any group.
func registerToolSearch(c *catalog) {
	if len(c.deferred) == 0 {
		return
	}
	groups := strings.Join(c.deferredGroups(), ", ")
	sdkmcp.AddTool(c.srv, &sdkmcp.Tool{
		Name:        "tool_search",
		Description: "Find and load more Kaji tools by name or purpose. Not loaded yet: " + groups + ". Matching tools are added to your tool list; if your client does not refresh it, call them through tool_call.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in toolSearchInput) (*sdkmcp.CallToolResult, any, error) {
		terms := searchTerms(in.Query)
		if len(terms) == 0 {
			return nil, nil, errors.New("query is required")
		}
		type scored struct {
			d     deferredTool
			score int
		}
		var found []scored
		for _, d := range c.deferred {
			if s := scoreTool(d, terms); s > 0 {
				found = append(found, scored{d, s})
			}
		}
		slices.SortStableFunc(found, func(a, b scored) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.d.tool.Name, b.d.tool.Name))
		})
		// Whole groups load, so only matches close to the best one count; a stray description hit must not load an unrelated group.
		if len(found) > 0 {
			floor := (found[0].score + 1) / 2
			found = slices.DeleteFunc(found, func(f scored) bool { return f.score < floor })
		}
		if len(found) > toolSearchLimit {
			found = found[:toolSearchLimit]
		}
		matches := make([]toolMatch, 0, len(found))
		var groups []string
		for _, f := range found {
			matches = append(matches, toolMatch{Name: f.d.tool.Name, Description: f.d.tool.Description, Group: f.d.group, InputSchema: f.d.schema()})
			if !slices.Contains(groups, f.d.group) {
				groups = append(groups, f.d.group)
			}
		}
		loaded := c.loadGroups(groups)
		c.mu.Lock()
		remaining := c.deferredGroups()
		c.mu.Unlock()
		return jsonTextResult(map[string]any{
			"tools":          matches,
			"loadedGroups":   loaded,
			"deferredGroups": remaining,
		}), nil, nil
	})
	c.names = append(c.names, "tool_search")

	sdkmcp.AddTool(c.srv, &sdkmcp.Tool{
		Name:        "tool_call",
		Description: "Call a tool found with tool_search when it does not appear in your tool list.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in toolCallInput) (*sdkmcp.CallToolResult, any, error) {
		i := slices.IndexFunc(c.deferred, func(d deferredTool) bool { return d.tool.Name == in.Name })
		if i < 0 {
			return nil, nil, fmt.Errorf("%q is not a deferred Kaji tool; call listed tools directly and find others with tool_search", in.Name)
		}
		var args json.RawMessage
		if in.Arguments != nil {
			b, err := json.Marshal(in.Arguments)
			if err != nil {
				return nil, nil, err
			}
			args = b
		}
		return c.deferred[i].call(ctx, req, args), nil, nil
	})
	c.names = append(c.names, "tool_call")
}
