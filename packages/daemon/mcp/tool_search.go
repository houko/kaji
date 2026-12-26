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
	"unsafe"

	"github.com/google/jsonschema-go/jsonschema"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Deferred tool exposure (T3 Code apps/server/src/mcp/McpToolExposure.ts): a session whose provider policy is in deferred mode starts with the orchestration group plus tool_search and tool_call. tool_search loads whole groups into the session, which makes the go-sdk server send notifications/tools/list_changed; tool_call reaches a deferred tool for clients that ignore that notification.

const toolSearchLimit = 10

var (
	deferredSchemaCache    sync.Map // reflect.Type -> json.RawMessage (pre-marshaled JSON, or struct{} sentinel)
	deferredArgsCache      sync.Map // reflect.Type -> *jsonschema.Resolved
	deferredMatchJSONCache sync.Map // deferredMatchKey -> []byte (pre-marshaled toolMatch JSON)

	toolSearchSchemaOnce sync.Once
	toolSearchSchema     *jsonschema.Schema
	toolCallSchemaOnce   sync.Once
	toolCallSchema       *jsonschema.Schema

	toolSearchBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 8192)
			return &b
		},
	}
)

type deferredMatchKey struct {
	name        string
	description string
	group       string
	inType      reflect.Type
}

func getToolSearchSchema() *jsonschema.Schema {
	toolSearchSchemaOnce.Do(func() {
		s, err := jsonschema.For[toolSearchInput](nil)
		if err != nil {
			panic(err)
		}
		toolSearchSchema = s
	})
	return toolSearchSchema
}

func getToolCallSchema() *jsonschema.Schema {
	toolCallSchemaOnce.Do(func() {
		s, err := jsonschema.For[toolCallInput](nil)
		if err != nil {
			panic(err)
		}
		toolCallSchema = s
	})
	return toolCallSchema
}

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

// checkArguments holds args to the schema that tool_search shows for In, as the SDK does for a tool that is called directly.
func checkArguments[In any](args json.RawMessage) error {
	t := reflect.TypeFor[In]()
	v, ok := deferredArgsCache.Load(t)
	if !ok {
		s, err := jsonschema.For[In](nil)
		if err != nil {
			return err
		}
		resolved, err := s.Resolve(nil)
		if err != nil {
			return err
		}
		v, _ = deferredArgsCache.LoadOrStore(t, resolved)
	}
	given := map[string]any{}
	if err := json.Unmarshal(args, &given); err != nil {
		return err
	}
	return v.(*jsonschema.Resolved).Validate(given)
}

func cachedMatchJSON[In any](group string, t *sdkmcp.Tool) []byte {
	key := deferredMatchKey{
		name:        t.Name,
		description: t.Description,
		group:       group,
		inType:      reflect.TypeFor[In](),
	}
	if v, ok := deferredMatchJSONCache.Load(key); ok {
		return v.([]byte)
	}
	b, _ := json.Marshal(toolMatch{
		Name:        t.Name,
		Description: t.Description,
		Group:       group,
		InputSchema: cachedInputSchema[In](),
	})
	deferredMatchJSONCache.Store(key, b)
	return b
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
	matchJSON func() []byte
}

func deferTool[In any](group string, t *sdkmcp.Tool, h sdkmcp.ToolHandlerFor[In, any]) deferredTool {
	return deferredTool{
		group:     group,
		tool:      t,
		nameLower: strings.ToLower(t.Name),
		descLower: strings.ToLower(t.Description),
		add:       func(srv *sdkmcp.Server) { sdkmcp.AddTool(srv, t, h) },
		call: func(ctx context.Context, req *sdkmcp.CallToolRequest, args json.RawMessage) *sdkmcp.CallToolResult {
			if len(args) == 0 {
				args = json.RawMessage("{}")
			}
			if err := checkArguments[In](args); err != nil {
				return errorResult(fmt.Errorf("arguments for %s: %w", t.Name, err))
			}
			var in In
			if err := json.Unmarshal(args, &in); err != nil {
				return errorResult(fmt.Errorf("arguments for %s: %w", t.Name, err))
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
		schema:    cachedInputSchema[In],
		matchJSON: func() []byte { return cachedMatchJSON[In](group, t) },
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

func skipJSONSpaceBytes(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	return i
}

// parseFastToolSearchQuery extracts {"query":"..."} with zero allocations on plain ASCII strings.
// Returns (query, fastOK). On any escape sequence, extra field, or syntax anomaly, returns ("", false) for json.Unmarshal fallback.
func parseFastToolSearchQuery(raw []byte) (string, bool) {
	i := skipJSONSpaceBytes(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return "", false
	}
	i = skipJSONSpaceBytes(raw, i+1)
	if i < len(raw) && raw[i] == '}' {
		return "", skipJSONSpaceBytes(raw, i+1) == len(raw)
	}
	// Expect "query"
	if i+7 > len(raw) || string(raw[i:i+7]) != `"query"` {
		return "", false
	}
	i = skipJSONSpaceBytes(raw, i+7)
	if i >= len(raw) || raw[i] != ':' {
		return "", false
	}
	i = skipJSONSpaceBytes(raw, i+1)
	if i >= len(raw) || raw[i] != '"' {
		return "", false
	}
	i++
	start := i
	for i < len(raw) {
		c := raw[i]
		if c == '"' {
			end := i
			i = skipJSONSpaceBytes(raw, i+1)
			if i >= len(raw) || raw[i] != '}' {
				return "", false
			}
			if skipJSONSpaceBytes(raw, i+1) != len(raw) {
				return "", false
			}
			if end == start {
				return "", true
			}
			return unsafe.String(unsafe.SliceData(raw[start:end]), end-start), true
		}
		if c == '\\' || c < 0x20 {
			return "", false
		}
		i++
	}
	return "", false
}

func appendJSONStringSlice(dst []byte, items []string) []byte {
	if items == nil {
		return append(dst, "null"...)
	}
	dst = append(dst, '[')
	for i, s := range items {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, '"')
		dst = append(dst, s...)
		dst = append(dst, '"')
	}
	return append(dst, ']')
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
	c.srv.AddTool(&sdkmcp.Tool{
		Name:        "tool_search",
		Description: "Find and load more Kaji tools by name or purpose. Not loaded yet: " + groups + ". Matching tools are added to your tool list; if your client does not refresh it, call them through tool_call.",
		InputSchema: getToolSearchSchema(),
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		var rawArgs []byte
		if req != nil && req.Params != nil {
			rawArgs = req.Params.Arguments
		}
		var query string
		if q, ok := parseFastToolSearchQuery(rawArgs); ok {
			query = q
		} else if len(rawArgs) > 0 {
			var in toolSearchInput
			if err := json.Unmarshal(rawArgs, &in); err != nil {
				return errorResult(fmt.Errorf("arguments for tool_search: %w", err)), nil
			}
			query = in.Query
		}
		var termBuf [8]string
		terms := searchTermsInto(termBuf[:0], query)
		if len(terms) == 0 {
			return errorResult(errors.New("query is required")), nil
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
		if len(found) > 1 {
			slices.SortStableFunc(found, func(a, b scored) int {
				return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(c.deferred[a.idx].tool.Name, c.deferred[b.idx].tool.Name))
			})
		}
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
		var groupBuf [8]string
		groups := groupBuf[:0]
		for _, f := range found {
			g := c.deferred[f.idx].group
			if !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
		loaded := c.loadGroups(groups)
		c.mu.Lock()
		remaining := c.deferredGroups()
		c.mu.Unlock()

		bp := toolSearchBufPool.Get().(*[]byte)
		buf := (*bp)[:0]
		buf = append(buf, `{"tools":[`...)
		for i, f := range found {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = append(buf, c.deferred[f.idx].matchJSON()...)
		}
		buf = append(buf, `],"loadedGroups":`...)
		buf = appendJSONStringSlice(buf, loaded)
		buf = append(buf, `,"deferredGroups":`...)
		buf = appendJSONStringSlice(buf, remaining)
		buf = append(buf, '}')
		text := string(buf)
		if cap(buf) <= 64*1024 {
			*bp = buf[:0]
			toolSearchBufPool.Put(bp)
		}
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: text},
			},
		}, nil
	})
	c.names = append(c.names, "tool_search")

	c.srv.AddTool(&sdkmcp.Tool{
		Name:        "tool_call",
		Description: "Call a tool found with tool_search when it does not appear in your tool list.",
		InputSchema: getToolCallSchema(),
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		var rawArgs []byte
		if req != nil && req.Params != nil {
			rawArgs = req.Params.Arguments
		}
		var in struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments,omitempty"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &in); err != nil {
				return errorResult(fmt.Errorf("arguments for tool_call: %w", err)), nil
			}
		}
		i, ok := c.deferredByName[in.Name]
		if !ok {
			return errorResult(fmt.Errorf("%q is not a deferred Kaji tool; call listed tools directly and find others with tool_search", in.Name)), nil
		}
		args := in.Arguments
		if len(args) == 4 && string(args) == "null" {
			args = nil
		}
		return c.deferred[i].call(ctx, req, args), nil
	})
	c.names = append(c.names, "tool_call")
}
