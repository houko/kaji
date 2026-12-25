//go:build !js

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Deferred tool exposure (T3 Code apps/server/src/mcp/McpToolExposure.ts): a session whose provider policy is in deferred mode starts with the orchestration group plus tool_search and tool_call. tool_search loads whole groups into the session, which makes the go-sdk server send notifications/tools/list_changed; tool_call reaches a deferred tool for clients that ignore that notification.

const toolSearchLimit = 10

var deferredSchemaCache sync.Map // reflect.Type -> json.RawMessage (pre-marshaled JSON, or struct{} sentinel)

func cachedInputSchema[In any]() json.RawMessage {
	t := reflect.TypeFor[In]()
	if v, ok := deferredSchemaCache.Load(t); ok {
		if raw, ok := v.(json.RawMessage); ok {
			return raw
		}
		return nil
	}
	s, err := jsonschema.For[In](nil)
	if err != nil {
		deferredSchemaCache.Store(t, struct{}{})
		return nil
	}
	raw, err := json.Marshal(s)
	if err != nil {
		deferredSchemaCache.Store(t, struct{}{})
		return nil
	}
	rm := json.RawMessage(raw)
	deferredSchemaCache.Store(t, rm)
	return rm
}

// deferredTool is a tool withheld from a deferred-mode session until tool_search loads its group.
type deferredTool struct {
	group     string
	tool      *sdkmcp.Tool
	nameLower string
	descLower string
	add       func(*sdkmcp.Server)
	call      func(ctx context.Context, req *sdkmcp.CallToolRequest, args json.RawMessage) *sdkmcp.CallToolResult
	schema    func() json.RawMessage
}

func deferTool[In any](group string, t *sdkmcp.Tool, h sdkmcp.ToolHandlerFor[In, any]) deferredTool {
	return deferredTool{
		group:     group,
		tool:      t,
		nameLower: strings.ToLower(t.Name),
		descLower: strings.ToLower(t.Description),
		add:       func(srv *sdkmcp.Server) { sdkmcp.AddTool(srv, t, h) },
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
		schema: cachedInputSchema[In],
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
	if c.loadedCount >= c.totalGroups {
		return nil
	}
	out := make([]string, 0, c.totalGroups-c.loadedCount)
	for _, g := range protocol.KajiToolGroups {
		if c.loaded[g] {
			continue
		}
		if len(c.deferredByGrp[g]) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// loadGroups adds every tool of groups to the session server and returns the groups that were newly loaded.
func (c *catalog) loadGroups(groups []string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loadedCount >= c.totalGroups {
		return nil
	}
	var added []string
	for _, g := range groups {
		if c.loaded[g] {
			continue
		}
		c.loaded[g] = true
		if len(c.deferredByGrp[g]) > 0 {
			c.loadedCount++
		}
		added = append(added, g)
		for _, idx := range c.deferredByGrp[g] {
			c.deferred[idx].add(c.srv)
		}
	}
	return added
}

// scoreTool ranks a tool against search terms: an exact name is decisive, a name or group hit outranks a description hit.
func scoreTool(d deferredTool, terms []string) int {
	name := d.nameLower
	if name == "" && d.tool != nil && d.tool.Name != "" {
		name = strings.ToLower(d.tool.Name)
	}
	desc := d.descLower
	if desc == "" && d.tool != nil && d.tool.Description != "" {
		desc = strings.ToLower(d.tool.Description)
	}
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

func isSearchWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
}

func searchTerms(query string) []string {
	return searchTermsInto(make([]string, 0, 8), query)
}

func searchTermsInto(out []string, query string) []string {
	hasUpper := false
	for i := 0; i < len(query); i++ {
		if query[i] >= 'A' && query[i] <= 'Z' || query[i] >= 0x80 {
			hasUpper = true
			break
		}
	}
	s := query
	if hasUpper {
		s = strings.ToLower(query)
	}
	start := -1
	for i := 0; i < len(s); i++ {
		if isSearchWordByte(s[i]) {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			out = append(out, s[start:i])
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

func compactJSONTextResult(v any) *sdkmcp.CallToolResult {
	b, _ := json.Marshal(v)
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: string(b)},
		},
	}
}

type toolSearchInput struct {
	Query string `json:"query" jsonschema:"Words describing the tools you need, or exact tool names (for example: terminal, schedule cron, browser screenshot, pull request)"`
}

type toolCallInput struct {
	Name      string         `json:"name" jsonschema:"Name of a tool returned by tool_search"`
	Arguments map[string]any `json:"arguments,omitempty" jsonschema:"Arguments for that tool, matching the inputSchema tool_search returned"`
}

type toolMatch struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Group       string          `json:"group"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

type toolSearchResponse struct {
	Tools          []toolMatch `json:"tools"`
	LoadedGroups   []string    `json:"loadedGroups"`
	DeferredGroups []string    `json:"deferredGroups"`
}

// registerToolSearch adds tool_search and tool_call when the session deferred any group.
func registerToolSearch(c *catalog) {
	if !c.hasDeferred {
		return
	}
	if c.srv == nil {
		c.names = append(c.names, "tool_search", "tool_call")
		return
	}
	c.deferredByName = make(map[string]int, len(c.deferred))
	c.deferredByGrp = make(map[string][]int)
	for i, d := range c.deferred {
		c.deferredByName[d.tool.Name] = i
		c.deferredByGrp[d.group] = append(c.deferredByGrp[d.group], i)
	}
	c.totalGroups = len(c.deferredByGrp)
	groups := strings.Join(c.deferredGroups(), ", ")
	sdkmcp.AddTool(c.srv, &sdkmcp.Tool{
		Name:        "tool_search",
		Description: "Find and load more Kaji tools by name or purpose. Not loaded yet: " + groups + ". Matching tools are added to your tool list; if your client does not refresh it, call them through tool_call.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in toolSearchInput) (*sdkmcp.CallToolResult, any, error) {
		var termBuf [8]string
		terms := searchTermsInto(termBuf[:0], in.Query)
		if len(terms) == 0 {
			return nil, nil, errors.New("query is required")
		}
		type scored struct {
			idx   int
			score int
		}
		var foundBuf [64]scored
		found := foundBuf[:0]
		for i := range c.deferred {
			if s := scoreTool(c.deferred[i], terms); s > 0 {
				found = append(found, scored{i, s})
			}
		}
		slices.SortStableFunc(found, func(a, b scored) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(c.deferred[a.idx].tool.Name, c.deferred[b.idx].tool.Name))
		})
		// Whole groups load, so only matches close to the best one count; a stray description hit must not load an unrelated group.
		if len(found) > 0 {
			floor := (found[0].score + 1) / 2
			n := 0
			for _, f := range found {
				if f.score >= floor {
					found[n] = f
					n++
				}
			}
			found = found[:n]
		}
		if len(found) > toolSearchLimit {
			found = found[:toolSearchLimit]
		}
		var matchBuf [toolSearchLimit]toolMatch
		matches := matchBuf[:0]
		var groupBuf [8]string
		groups := groupBuf[:0]
		for _, f := range found {
			d := &c.deferred[f.idx]
			matches = append(matches, toolMatch{Name: d.tool.Name, Description: d.tool.Description, Group: d.group, InputSchema: d.schema()})
			if !slices.Contains(groups, d.group) {
				groups = append(groups, d.group)
			}
		}
		loaded := c.loadGroups(groups)
		c.mu.Lock()
		remaining := c.deferredGroups()
		c.mu.Unlock()
		return compactJSONTextResult(toolSearchResponse{
			Tools:          matches,
			LoadedGroups:   loaded,
			DeferredGroups: remaining,
		}), nil, nil
	})
	c.names = append(c.names, "tool_search")

	sdkmcp.AddTool(c.srv, &sdkmcp.Tool{
		Name:        "tool_call",
		Description: "Call a tool found with tool_search when it does not appear in your tool list.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in toolCallInput) (*sdkmcp.CallToolResult, any, error) {
		i, ok := c.deferredByName[in.Name]
		if !ok {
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
