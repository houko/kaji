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
	toolSchemaCache     sync.Map // reflect.Type -> *cachedToolSchema
	deferredToolMetaMap sync.Map // deferredMatchKey -> *deferredToolMeta

	toolSearchBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 8192)
			return &b
		},
	}
)

type cachedToolSchema struct {
	raw         json.RawMessage
	resolved    *jsonschema.Resolved
	hasDefaults bool
	emptyValid  bool
}

func schemaHasDefaults(s *jsonschema.Schema) bool {
	if s == nil {
		return false
	}
	if s.Default != nil {
		return true
	}
	for _, prop := range s.Properties {
		if schemaHasDefaults(prop) {
			return true
		}
	}
	if schemaHasDefaults(s.Items) || schemaHasDefaults(s.AdditionalProperties) {
		return true
	}
	for _, sub := range s.AnyOf {
		if schemaHasDefaults(sub) {
			return true
		}
	}
	for _, sub := range s.OneOf {
		if schemaHasDefaults(sub) {
			return true
		}
	}
	for _, sub := range s.AllOf {
		if schemaHasDefaults(sub) {
			return true
		}
	}
	return false
}

func getCachedToolSchema[In any]() *cachedToolSchema {
	t := reflect.TypeFor[In]()
	if v, ok := toolSchemaCache.Load(t); ok {
		return v.(*cachedToolSchema)
	}
	var s *jsonschema.Schema
	if t == reflect.TypeFor[any]() {
		s = &jsonschema.Schema{Type: "object"}
	} else {
		var err error
		s, err = jsonschema.For[In](nil)
		if err != nil {
			panic(fmt.Sprintf("schema for %v: %v", t, err))
		}
	}
	resolved, err := s.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
	if err != nil {
		panic(fmt.Sprintf("resolve schema for %v: %v", t, err))
	}
	raw, err := json.Marshal(s)
	if err != nil {
		panic(fmt.Sprintf("marshal schema for %v: %v", t, err))
	}
	cs := &cachedToolSchema{
		raw:         json.RawMessage(raw),
		resolved:    resolved,
		hasDefaults: schemaHasDefaults(s),
		emptyValid:  resolved.Validate(map[string]any{}) == nil,
	}
	actual, _ := toolSchemaCache.LoadOrStore(t, cs)
	return actual.(*cachedToolSchema)
}

func addToolFast[In any](srv *sdkmcp.Server, t *sdkmcp.Tool, h sdkmcp.ToolHandlerFor[In, any]) {
	if t.InputSchema != nil || t.OutputSchema != nil {
		sdkmcp.AddTool(srv, t, h)
		return
	}
	cs := getCachedToolSchema[In]()
	tt := *t
	tt.InputSchema = cs.raw
	srv.AddTool(&tt, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		var rawArgs json.RawMessage
		if req != nil && req.Params != nil {
			rawArgs = req.Params.Arguments
		}
		var in In
		isEmpty := len(rawArgs) == 0 || (len(rawArgs) == 2 && rawArgs[0] == '{' && rawArgs[1] == '}') || (len(rawArgs) == 4 && string(rawArgs) == "null")
		if isEmpty && cs.emptyValid && !cs.hasDefaults {
			// Zero-value struct is valid and has no schema defaults; skip reflection-heavy generic map unmarshal.
		} else {
			input := rawArgs
			if len(input) == 0 {
				input = json.RawMessage(`{}`)
			}
			var v any
			if err := json.Unmarshal(input, &v); err != nil {
				return errorResult(fmt.Errorf(`validating "arguments": %v`, err)), nil
			}
			if v == nil {
				v = map[string]any{}
			}
			if cs.hasDefaults {
				if err := cs.resolved.ApplyDefaults(&v); err != nil {
					return errorResult(fmt.Errorf(`validating "arguments": %v`, err)), nil
				}
				var err error
				input, err = json.Marshal(v)
				if err != nil {
					return errorResult(fmt.Errorf(`validating "arguments": %v`, err)), nil
				}
			}
			if err := cs.resolved.Validate(v); err != nil {
				return errorResult(fmt.Errorf(`validating "arguments": %v`, err)), nil
			}
			if len(input) > 0 {
				if err := json.Unmarshal(input, &in); err != nil {
					return errorResult(err), nil
				}
			}
		}
		res, _, err := h(ctx, req, in)
		if err != nil {
			return errorResult(err), nil
		}
		if res == nil {
			res = &sdkmcp.CallToolResult{}
		}
		return res, nil
	})
}

type deferredMatchKey struct {
	name   string
	group  string
	inType reflect.Type
}

type deferredToolMeta struct {
	desc      string
	nameLower string
	descLower string
	matchOnce sync.Once
	matchJSON []byte
	buildJSON func() []byte
}

func (m *deferredToolMeta) getMatchJSON() []byte {
	m.matchOnce.Do(func() {
		m.matchJSON = m.buildJSON()
	})
	return m.matchJSON
}

// checkArguments holds args to the schema that tool_search shows for In, as the SDK does for a tool that is called directly.
func checkArguments[In any](args json.RawMessage) error {
	cs := getCachedToolSchema[In]()
	isEmpty := len(args) == 0 || (len(args) == 2 && args[0] == '{' && args[1] == '}')
	if isEmpty && cs.emptyValid && !cs.hasDefaults {
		return nil
	}
	given := map[string]any{}
	if err := json.Unmarshal(args, &given); err != nil {
		return err
	}
	return cs.resolved.Validate(given)
}

func getDeferredToolMeta[In any](group string, t *sdkmcp.Tool) *deferredToolMeta {
	key := deferredMatchKey{
		name:   t.Name,
		group:  group,
		inType: reflect.TypeFor[In](),
	}
	if v, ok := deferredToolMetaMap.Load(key); ok {
		m := v.(*deferredToolMeta)
		if m.desc == t.Description {
			return m
		}
	}
	name, desc := t.Name, t.Description
	meta := &deferredToolMeta{
		desc:      desc,
		nameLower: strings.ToLower(name),
		descLower: strings.ToLower(desc),
		buildJSON: func() []byte {
			b, _ := json.Marshal(toolMatch{
				Name:        name,
				Description: desc,
				Group:       group,
				InputSchema: getCachedToolSchema[In]().raw,
			})
			return b
		},
	}
	actual, _ := deferredToolMetaMap.LoadOrStore(key, meta)
	if m := actual.(*deferredToolMeta); m.desc == desc {
		return m
	}
	return meta
}

// deferredTool is a tool withheld from a deferred-mode session until tool_search loads its group.
type deferredTool struct {
	group     string
	tool      *sdkmcp.Tool
	meta      *deferredToolMeta
	nameLower string
	descLower string
	add       func(*sdkmcp.Server)
	call      func(ctx context.Context, req *sdkmcp.CallToolRequest, args json.RawMessage) *sdkmcp.CallToolResult
}

func deferTool[In any](group string, t *sdkmcp.Tool, h sdkmcp.ToolHandlerFor[In, any]) deferredTool {
	meta := getDeferredToolMeta[In](group, t)
	return deferredTool{
		group:     group,
		tool:      t,
		meta:      meta,
		nameLower: meta.nameLower,
		descLower: meta.descLower,
		add:       func(srv *sdkmcp.Server) { addToolFast(srv, t, h) },
		call: func(ctx context.Context, req *sdkmcp.CallToolRequest, args json.RawMessage) *sdkmcp.CallToolResult {
			cs := getCachedToolSchema[In]()
			var in In
			isEmpty := len(args) == 0 || (len(args) == 2 && args[0] == '{' && args[1] == '}') || (len(args) == 4 && string(args) == "null")
			if !(isEmpty && cs.emptyValid && !cs.hasDefaults) {
				if len(args) == 0 {
					args = json.RawMessage("{}")
				}
				given := map[string]any{}
				if err := json.Unmarshal(args, &given); err != nil {
					return errorResult(fmt.Errorf("arguments for %s: %w", t.Name, err))
				}
				if err := cs.resolved.Validate(given); err != nil {
					return errorResult(fmt.Errorf("arguments for %s: %w", t.Name, err))
				}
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
	}
}

func errorResult(err error) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{IsError: true, Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: err.Error()}}}
}

// defers reports whether a group waits for tool_search in this session.
func (c *catalog) defers(group string) bool {
	return c.policyDeferred && group != protocol.KajiToolGroupOrchestration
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

func scanPlainJSONWord(b []byte, i int) ([]byte, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return nil, i, false
	}
	i++
	start := i
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return b[start:i], i + 1, true
		}
		if c == '\\' || c < 0x20 {
			return nil, i, false
		}
		i++
	}
	return nil, i, false
}

func skipToolJSONValue(b []byte, i int) (int, bool) {
	i = skipJSONSpaceBytes(b, i)
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		i++
		for i < len(b) {
			c := b[i]
			if c == '"' {
				return i + 1, true
			}
			if c == '\\' {
				i += 2
				continue
			}
			if c < 0x20 {
				return i, false
			}
			i++
		}
		return i, false
	case '{', '[':
		depth := 0
		inStr := false
		for i < len(b) {
			c := b[i]
			if inStr {
				if c == '\\' {
					i += 2
					continue
				}
				if c == '"' {
					inStr = false
				}
				i++
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return i, false
	case 't':
		if i+4 <= len(b) && string(b[i:i+4]) == "true" {
			return i + 4, true
		}
		return i, false
	case 'f':
		if i+5 <= len(b) && string(b[i:i+5]) == "false" {
			return i + 5, true
		}
		return i, false
	case 'n':
		if i+4 <= len(b) && string(b[i:i+4]) == "null" {
			return i + 4, true
		}
		return i, false
	default:
		start := i
		for i < len(b) {
			c := b[i]
			if (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E' {
				i++
				continue
			}
			break
		}
		return i, i > start
	}
}

// parseFastToolCall extracts {"name":"...","arguments":<raw>} without reflection on plain tool names.
func parseFastToolCall(raw []byte) (name string, args json.RawMessage, ok bool) {
	i := skipJSONSpaceBytes(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return "", nil, false
	}
	i = skipJSONSpaceBytes(raw, i+1)
	if i < len(raw) && raw[i] == '}' {
		return "", nil, skipJSONSpaceBytes(raw, i+1) == len(raw)
	}
	for {
		key, next, kok := scanPlainJSONWord(raw, i)
		if !kok {
			return "", nil, false
		}
		i = skipJSONSpaceBytes(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return "", nil, false
		}
		i = skipJSONSpaceBytes(raw, i+1)
		switch string(key) {
		case "name":
			val, vnext, vok := scanPlainJSONWord(raw, i)
			if !vok {
				return "", nil, false
			}
			if len(val) > 0 {
				name = unsafe.String(unsafe.SliceData(val), len(val))
			} else {
				name = ""
			}
			i = vnext
		case "arguments":
			start := i
			end, vok := skipToolJSONValue(raw, i)
			if !vok {
				return "", nil, false
			}
			args = json.RawMessage(raw[start:end])
			i = end
		default:
			end, vok := skipToolJSONValue(raw, i)
			if !vok {
				return "", nil, false
			}
			i = end
		}
		i = skipJSONSpaceBytes(raw, i)
		if i >= len(raw) {
			return "", nil, false
		}
		if raw[i] == ',' {
			i = skipJSONSpaceBytes(raw, i+1)
			continue
		}
		if raw[i] == '}' {
			return name, args, skipJSONSpaceBytes(raw, i+1) == len(raw)
		}
		return "", nil, false
	}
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
	c.deferredByGrp = make(map[string][]int, len(protocol.KajiToolGroups))
	for i, d := range c.deferred {
		c.deferredByName[d.tool.Name] = i
		c.deferredByGrp[d.group] = append(c.deferredByGrp[d.group], i)
	}
	c.totalGroups = len(c.deferredByGrp)
	groups := strings.Join(c.deferredGroups(), ", ")
	c.srv.AddTool(&sdkmcp.Tool{
		Name:        "tool_search",
		Description: "Find and load more Kaji tools by name or purpose. Not loaded yet: " + groups + ". Matching tools are added to your tool list; if your client does not refresh it, call them through tool_call.",
		InputSchema: getCachedToolSchema[toolSearchInput]().raw,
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
			buf = append(buf, c.deferred[f.idx].meta.getMatchJSON()...)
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
		InputSchema: getCachedToolSchema[toolCallInput]().raw,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		var rawArgs []byte
		if req != nil && req.Params != nil {
			rawArgs = req.Params.Arguments
		}
		var (
			toolName string
			args     json.RawMessage
		)
		if len(rawArgs) > 0 {
			if n, a, ok := parseFastToolCall(rawArgs); ok {
				toolName, args = n, a
			} else {
				var in struct {
					Name      string          `json:"name"`
					Arguments json.RawMessage `json:"arguments,omitempty"`
				}
				if err := json.Unmarshal(rawArgs, &in); err != nil {
					return errorResult(fmt.Errorf("arguments for tool_call: %w", err)), nil
				}
				toolName, args = in.Name, in.Arguments
			}
		}
		i, ok := c.deferredByName[toolName]
		if !ok {
			return errorResult(fmt.Errorf("%q is not a deferred Kaji tool; call listed tools directly and find others with tool_search", toolName)), nil
		}
		if len(args) == 4 && string(args) == "null" {
			args = nil
		}
		return c.deferred[i].call(ctx, req, args), nil
	})
	c.names = append(c.names, "tool_call")
}
