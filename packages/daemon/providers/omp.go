//go:build !js

package providers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// piRPCSession lets a harness extension talk to the running Pi-family process during a turn.
type piRPCSession struct {
	ctx  context.Context
	req  TurnRequest
	sink EventSink
	call func(cmdType string, fields map[string]any) (piRPCResponse, error)
	send func(v any) error
	// base are the stats of the session before this turn. Its stats count every turn since the session began.
	base protocol.SessionUsage
}

// usage reads what the turn used so far; it reports false when the stats carry nothing.
func (s *piRPCSession) usage() (protocol.SessionUsage, bool) {
	resp, err := s.call("get_session_stats", nil)
	if err != nil {
		return protocol.SessionUsage{}, false
	}
	u, ok := piSessionStats(resp.Data)
	return tokensSince(s.base, u), ok
}

// piRPCExtension adds harness-specific behavior on top of the generic Pi JSONL-RPC provider (pi_rpc.go). One instance serves one turn.
type piRPCExtension interface {
	// start runs after the session state is known and before the prompt is sent.
	start(s *piRPCSession)
	// handleEvent consumes an event the generic loop does not know, or overrides one; it reports whether it handled it.
	handleEvent(s *piRPCSession, typ string, raw map[string]any) bool
	// toolDetail returns a harness-specific detail for a tool call, or nil for the generic one. result is nil while the tool runs.
	toolDetail(callID, name string, args map[string]any, result any) *protocol.ToolCallDetail
	// toolEnd observes a finished tool call.
	toolEnd(s *piRPCSession, callID, name string, args map[string]any, result any)
	// close releases what start acquired.
	close()
}

// ompExtension is Oh My Pi's layer on the Pi RPC protocol: native todo lists, sub-agent cards, MCP servers bridged as OMP host tools, HTML-form questions and usage polling during a turn. Ported from Paseo providers/omp (todo-mapper.ts, subagent-card-tracker.ts, mcp-bridge.ts, host-tools.ts, form-question.ts, usage-poller.ts).
type ompExtension struct {
	mu        sync.Mutex
	bridge    *ompMCPBridge
	hostCalls map[string]context.CancelFunc
	forms     map[string]context.CancelFunc
	tasks     map[string]*ompTaskCard
	lastUsage protocol.SessionUsage
	stopPoll  chan struct{}
	pollDone  chan struct{}
}

// ompTaskCard is a task tool call shown as a sub-agent card; its first child fills the description and session.
type ompTaskCard struct {
	detail     protocol.ToolCallDetail
	firstIndex int
	hasChild   bool
}

func newOMPExtension() piRPCExtension {
	return &ompExtension{
		hostCalls: make(map[string]context.CancelFunc),
		forms:     make(map[string]context.CancelFunc),
		tasks:     make(map[string]*ompTaskCard),
	}
}

func (e *ompExtension) start(s *piRPCSession) {
	// Progress events are enough to fill task cards; the children's own events belong to their timelines.
	_, _ = s.call("set_subagent_subscription", map[string]any{"level": "progress"})
	if len(s.req.McpServers) > 0 {
		bridge := connectOMPMCPBridge(s.ctx, s.req.Cwd, s.req.McpServers, func(server string, err error) {
			s.sink.OnNotice("warning", fmt.Sprintf("OMP: MCP server %s unavailable: %v", server, err))
		})
		e.mu.Lock()
		e.bridge = bridge
		e.mu.Unlock()
		if len(bridge.definitions) > 0 {
			if _, err := s.call("set_host_tools", map[string]any{"tools": bridge.definitions}); err != nil {
				s.sink.OnNotice("warning", "OMP rejected the bridged MCP tools: "+err.Error())
			}
		}
	}
	e.stopPoll = make(chan struct{})
	e.pollDone = make(chan struct{})
	go e.pollUsage(s)
}

// pollUsage reads session stats every three seconds while the turn runs and reports usage when it changes.
func (e *ompExtension) pollUsage(s *piRPCSession) {
	defer close(e.pollDone)
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopPoll:
			return
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			if u, ok := s.usage(); ok {
				e.mu.Lock()
				changed := u != e.lastUsage
				e.lastUsage = u
				e.mu.Unlock()
				if changed {
					s.sink.OnUsage(u)
				}
			}
		}
	}
}

func (e *ompExtension) handleEvent(s *piRPCSession, typ string, raw map[string]any) bool {
	switch typ {
	case "todo_reminder":
		if todos := ompTodos(raw["todos"]); todos != nil {
			s.sink.OnTodos(todos)
		}
		return true
	case "subagent_lifecycle", "subagent_progress":
		e.subagent(s, typ, raw)
		return true
	case "subagent_event":
		return true
	case "host_tool_call":
		go e.hostToolCall(s, raw)
		return true
	case "host_tool_cancel":
		target, _ := raw["targetId"].(string)
		e.mu.Lock()
		cancel := e.hostCalls[target]
		e.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return true
	case "host_tool_update":
		return true
	case "extension_ui_request":
		method, _ := raw["method"].(string)
		switch method {
		case "form":
			if html, _ := raw["html"].(string); html != "" {
				go e.form(s, raw, html)
				return true
			}
		case "cancel":
			target, _ := raw["targetId"].(string)
			e.mu.Lock()
			cancel := e.forms[target]
			e.mu.Unlock()
			if cancel != nil {
				cancel()
				return true
			}
		}
	}
	return false
}

// ompTodos maps OMP todo items: abandoned ones drop out, blocked ones keep their blocker in the text.
func ompTodos(v any) []protocol.TodoItem {
	items, ok := v.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	out := []protocol.TodoItem{}
	for i, raw := range items {
		m, ok := raw.(map[string]any)
		if !ok {
			return nil
		}
		content, _ := m["content"].(string)
		status, _ := m["status"].(string)
		switch status {
		case "abandoned":
			continue
		case "blocked":
			if blocker, _ := m["blocker"].(string); blocker != "" {
				content += " (blocked: " + blocker + ")"
			} else {
				content += " (blocked)"
			}
			status = "pending"
		case "completed", "in_progress":
		default:
			status = "pending"
		}
		out = append(out, protocol.TodoItem{ID: fmt.Sprintf("omp-todo-%d", i), Content: content, Status: status})
	}
	return out
}

// ompTodoPhases flattens the phases a todo tool result carries in details.phases.
func ompTodoPhases(result any) []protocol.TodoItem {
	r, ok := result.(map[string]any)
	if !ok {
		return nil
	}
	details, _ := r["details"].(map[string]any)
	phases, ok := details["phases"].([]any)
	if !ok {
		return nil
	}
	var tasks []any
	for _, p := range phases {
		pm, ok := p.(map[string]any)
		if !ok {
			return nil
		}
		ts, _ := pm["tasks"].([]any)
		tasks = append(tasks, ts...)
	}
	return ompTodos(tasks)
}

func (e *ompExtension) toolDetail(callID, name string, args map[string]any, result any) *protocol.ToolCallDetail {
	e.mu.Lock()
	bridged := e.bridge != nil && e.bridge.has(name)
	e.mu.Unlock()
	if bridged {
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: args, Output: stringifyToolContent(result)}
	}
	if name != "task" {
		return nil
	}
	d := ompTaskDetail(args, result)
	e.mu.Lock()
	defer e.mu.Unlock()
	card := e.tasks[callID]
	if card == nil {
		card = &ompTaskCard{}
		e.tasks[callID] = card
	}
	if d.Description == "" {
		d.Description = card.detail.Description
	}
	if d.SubAgentID == "" {
		d.SubAgentID = card.detail.SubAgentID
	}
	card.detail = d
	out := d
	return &out
}

var ompHeadingPrefix = regexp.MustCompile(`(?i)^#+\s*(?:Target|Goal|Task)\s*`)

// ompTaskDetail is the sub-agent card of a task call: its agent and a one-line summary of the first task.
func ompTaskDetail(args map[string]any, result any) protocol.ToolCallDetail {
	var first map[string]any
	if tasks, ok := args["tasks"].([]any); ok {
		for _, t := range tasks {
			if m, ok := t.(map[string]any); ok {
				first = m
				break
			}
		}
	}
	summary := ""
	if instr, _ := first["task"].(string); instr != "" {
		for _, line := range strings.Split(instr, "\n") {
			if l := strings.TrimSpace(ompHeadingPrefix.ReplaceAllString(line, "")); l != "" {
				summary = l
				break
			}
		}
	}
	d := protocol.ToolCallDetail{
		Type:        protocol.ToolDetailSubAgent,
		Description: firstNonEmpty(stringAt(args, "i"), summary, stringAt(args, "description"), stringAt(args, "task"), stringAt(args, "prompt"), stringAt(args, "assignment")),
		RawInput:    args,
	}
	if r, ok := result.(map[string]any); ok {
		if details, ok := r["details"].(map[string]any); ok {
			d.SubAgentID = firstNonEmpty(stringAt(details, "sessionFile"), stringAt(details, "childSessionId"))
		}
		d.Output = stringifyToolContent(result)
	}
	return d
}

func stringAt(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

// subagent fills a task card from its first child: the description and the child's session file. Later children belong to their own timelines.
func (e *ompExtension) subagent(s *piRPCSession, typ string, raw map[string]any) {
	payload, _ := raw["payload"].(map[string]any)
	parent := stringAt(payload, "parentToolCallId")
	if parent == "" {
		return
	}
	idx, _ := payload["index"].(float64)
	desc := stringAt(payload, "description")
	if typ == "subagent_progress" {
		progress, _ := payload["progress"].(map[string]any)
		desc = stringAt(progress, "description")
	}
	session := stringAt(payload, "sessionFile")

	e.mu.Lock()
	card := e.tasks[parent]
	if card == nil {
		card = &ompTaskCard{detail: protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent}}
		e.tasks[parent] = card
	}
	if card.hasChild && int(idx) > card.firstIndex {
		e.mu.Unlock()
		return
	}
	before := card.detail
	if !card.hasChild || int(idx) < card.firstIndex {
		card.hasChild = true
		card.firstIndex = int(idx)
	}
	if desc != "" {
		card.detail.Description = desc
	}
	if session != "" {
		card.detail.SubAgentID = session
	}
	changed := before.Description != card.detail.Description || before.SubAgentID != card.detail.SubAgentID
	detail := card.detail
	e.mu.Unlock()
	if changed {
		s.sink.OnToolCallUpdate(parent, protocol.ToolCallRunning, &detail)
	}
}

func (e *ompExtension) toolEnd(s *piRPCSession, callID, name string, _ map[string]any, result any) {
	switch name {
	case "todo":
		if todos := ompTodoPhases(result); todos != nil {
			s.sink.OnTodos(todos)
		}
	case "task":
		e.mu.Lock()
		delete(e.tasks, callID)
		e.mu.Unlock()
	}
}

// hostToolCall runs a bridged MCP tool OMP called and returns its result as a host_tool_result.
func (e *ompExtension) hostToolCall(s *piRPCSession, raw map[string]any) {
	id, _ := raw["id"].(string)
	name, _ := raw["toolName"].(string)
	args, _ := raw["arguments"].(map[string]any)
	if id == "" {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	e.mu.Lock()
	e.hostCalls[id] = cancel
	bridge := e.bridge
	e.mu.Unlock()
	defer func() {
		cancel()
		e.mu.Lock()
		delete(e.hostCalls, id)
		e.mu.Unlock()
	}()
	var result map[string]any
	if bridge == nil || !bridge.has(name) {
		result = ompHostToolError(fmt.Sprintf("Unknown host tool: %s", name))
	} else if r, err := bridge.call(ctx, name, args); err != nil {
		result = ompHostToolError(err.Error())
	} else {
		result = r
	}
	if ctx.Err() != nil {
		return
	}
	msg := map[string]any{"type": "host_tool_result", "id": id, "result": result}
	if isErr, _ := result["isError"].(bool); isErr {
		msg["isError"] = true
	}
	_ = s.send(msg)
}

func ompHostToolError(text string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "details": map[string]any{}, "isError": true}
}

// form shows an OMP HTML form as a question and replies with the form data OMP validates.
func (e *ompExtension) form(s *piRPCSession, raw map[string]any, html string) {
	id, _ := raw["id"].(string)
	if id == "" {
		return
	}
	reply := func(fields map[string]any) {
		msg := map[string]any{"type": "extension_ui_response", "id": id}
		for k, v := range fields {
			msg[k] = v
		}
		_ = s.send(msg)
	}
	fq, err := newOMPFormQuestion(html)
	if err != nil || s.req.AskQuestion == nil {
		reply(map[string]any{"cancelled": true})
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	e.mu.Lock()
	e.forms[id] = cancel
	e.mu.Unlock()
	defer func() {
		cancel()
		e.mu.Lock()
		delete(e.forms, id)
		e.mu.Unlock()
	}()
	questions := fq.questions()
	title := "OMP ask"
	if t, _ := raw["title"].(string); t != "" {
		title = t
	} else if len(questions) > 0 {
		title = strings.SplitN(questions[0].Question, "\n", 2)[0]
	}
	ans, err := s.req.AskQuestion(ctx, protocol.SessionQuestionRequest{
		ID:        "omp-form-" + id,
		SessionID: s.req.SessionID,
		Kind:      "question",
		Title:     title,
		Questions: questions,
		CreatedAt: time.Now().UTC(),
	})
	if ctx.Err() != nil && s.ctx.Err() == nil {
		// OMP settled the request itself (cancel): it expects no reply.
		return
	}
	if err != nil || !ans.Approved {
		reply(map[string]any{"cancelled": true})
		return
	}
	reply(map[string]any{"data": fq.data(ans.Answers)})
}

func (e *ompExtension) close() {
	if e.stopPoll != nil {
		close(e.stopPoll)
		<-e.pollDone
	}
	e.mu.Lock()
	for _, c := range e.hostCalls {
		c()
	}
	for _, c := range e.forms {
		c()
	}
	bridge := e.bridge
	e.bridge = nil
	e.mu.Unlock()
	if bridge != nil {
		bridge.close()
	}
}

// ompMCPBridge exposes the turn's MCP servers to OMP as host tools.
type ompMCPBridge struct {
	definitions []map[string]any
	tools       map[string]ompBridgedTool
	sessions    []*mcp.ClientSession
}

type ompBridgedTool struct {
	session *mcp.ClientSession
	server  string
	tool    string
}

// connectOMPMCPBridge connects every configured MCP server; one that fails is reported and skipped.
func connectOMPMCPBridge(ctx context.Context, cwd string, servers map[string]protocol.McpServerConfig, unavailable func(server string, err error)) *ompMCPBridge {
	b := &ompMCPBridge{tools: make(map[string]ompBridgedTool)}
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)
	type connected struct {
		name    string
		session *mcp.ClientSession
		tools   []*mcp.Tool
		err     error
	}
	results := make([]connected, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			session, err := connectMCPServer(cctx, cwd, servers[name], nil)
			if err != nil {
				results[i] = connected{name: name, err: err}
				return
			}
			var tools []*mcp.Tool
			for t, err := range session.Tools(cctx, nil) {
				if err != nil {
					_ = session.Close()
					results[i] = connected{name: name, err: err}
					return
				}
				tools = append(tools, t)
			}
			results[i] = connected{name: name, session: session, tools: tools}
		}(i, name)
	}
	wg.Wait()
	for _, r := range results {
		if r.err != nil {
			unavailable(r.name, r.err)
			continue
		}
		b.sessions = append(b.sessions, r.session)
		for _, t := range r.tools {
			bridged := ompBridgeName(r.name, t.Name)
			b.tools[bridged] = ompBridgedTool{session: r.session, server: r.name, tool: t.Name}
			desc := t.Description
			if desc == "" {
				desc = t.Name + " from " + r.name
			}
			params := t.InputSchema
			if params == nil {
				params = map[string]any{"type": "object"}
			}
			b.definitions = append(b.definitions, map[string]any{
				"name":        bridged,
				"label":       r.name + " / " + t.Name,
				"description": desc,
				"loadMode":    "essential",
				"parameters":  params,
			})
		}
	}
	return b
}

func connectMCPServer(ctx context.Context, cwd string, cfg protocol.McpServerConfig, signIn auth.OAuthHandler) (*mcp.ClientSession, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "kaji-omp-mcp", Version: "1"}, nil)
	var transport mcp.Transport
	switch {
	case cfg.Type == "stdio" || (cfg.Type == "" && cfg.Command != ""):
		cmd := exec.Command(cfg.Command, cfg.Args...)
		cmd.Dir = cwd
		cmd.Env = os.Environ()
		for k, v := range cfg.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		transport = stdioTransport{cmd}
	case cfg.Type == "sse":
		transport = &mcp.SSEClientTransport{Endpoint: cfg.URL, HTTPClient: headerClient(cfg.URL, cfg.Headers)}
	default:
		transport = &mcp.StreamableClientTransport{Endpoint: cfg.URL, HTTPClient: headerClient(cfg.URL, cfg.Headers), OAuthHandler: signIn}
	}
	return client.Connect(ctx, transport, nil)
}

// stdioTransport runs a server in its own process group and ends the group with the connection: a wrapper script or a package runner may leave the server it started behind.
type stdioTransport struct{ cmd *exec.Cmd }

func (t stdioTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	isolateProcessGroup(t.cmd)
	conn, err := (&mcp.CommandTransport{Command: t.cmd}).Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &stdioConnection{Connection: conn, end: sync.OnceValue(func() error {
		err := conn.Close()
		killProcessGroup(t.cmd)
		return err
	})}, nil
}

type stdioConnection struct {
	mcp.Connection
	end func() error
}

func (c *stdioConnection) Close() error { return c.end() }

// headerTransport adds the headers of a server to the requests to that server. They often hold a credential, so a redirect to another one does not get them.
type headerTransport struct {
	server  *url.URL
	headers map[string]string
	next    http.RoundTripper
}

func (t headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != t.server.Host || r.URL.Scheme != t.server.Scheme && r.URL.Scheme != "https" {
		return t.next.RoundTrip(r)
	}
	r = r.Clone(r.Context())
	for k, v := range t.headers {
		r.Header.Set(k, v)
	}
	return t.next.RoundTrip(r)
}

func headerClient(server string, headers map[string]string) *http.Client {
	u, err := url.Parse(server)
	if err != nil || len(headers) == 0 {
		return nil
	}
	return &http.Client{Transport: headerTransport{server: u, headers: headers, next: http.DefaultTransport}}
}

var ompUnsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// ompBridgeName names a bridged tool within 64 characters, which also fits the stricter tool-name limits OMP's models have: mcp_<server>__<tool>_<hash>.
func ompBridgeName(server, tool string) string {
	sum := sha256.Sum256([]byte(server + "\x00" + tool))
	clean := func(s string, n int) string {
		s = ompUnsafeName.ReplaceAllString(s, "_")
		if len(s) > n {
			s = s[:n]
		}
		return s
	}
	return "mcp_" + clean(server, 20) + "__" + clean(tool, 25) + "_" + hex.EncodeToString(sum[:])[:12]
}

func (b *ompMCPBridge) has(name string) bool {
	_, ok := b.tools[name]
	return ok
}

func (b *ompMCPBridge) call(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	t, ok := b.tools[name]
	if !ok {
		return nil, fmt.Errorf("MCP tool %s is unavailable", name)
	}
	res, err := t.session.CallTool(ctx, &mcp.CallToolParams{Name: t.tool, Arguments: args})
	if err != nil {
		return nil, err
	}
	content := make([]any, 0, len(res.Content))
	for _, c := range res.Content {
		b, err := json.Marshal(c)
		if err != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			content = append(content, m)
		}
	}
	out := map[string]any{"content": content}
	if res.StructuredContent != nil {
		out["details"] = res.StructuredContent
	}
	if res.IsError {
		out["isError"] = true
	}
	return out, nil
}

func (b *ompMCPBridge) close() {
	for _, s := range b.sessions {
		_ = s.Close()
	}
	b.sessions = nil
}
