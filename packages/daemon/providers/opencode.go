//go:build !js

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// OpenCodeProvider runs OpenCode 2 or later through `opencode acp`, which takes the MCP servers of each session and runs one process per turn.
type OpenCodeProvider struct {
	*ACPProvider
	mu sync.Mutex
	// majors caches the major version of each launched binary.
	majors map[string]int
}

func NewOpenCodeProvider(conf protocol.ProviderUserConf) *OpenCodeProvider {
	return &OpenCodeProvider{
		ACPProvider: NewACPProvider(ACPProviderSpec{
			ID:             "opencode",
			Label:          "OpenCode",
			Description:    "OpenCode 2 coding agent (ACP)",
			Command:        "opencode",
			Args:           []string{"acp"},
			DocsURL:        "https://opencode.ai",
			InstallCommand: "curl -fsSL https://opencode.ai/install | bash",
		}, conf),
		majors: make(map[string]int),
	}
}

func (o *OpenCodeProvider) Capabilities() protocol.AgentCapabilityFlags {
	caps := o.ACPProvider.Capabilities()
	caps.SupportsSessionListing = true
	caps.SupportsCompaction = true
	return caps
}

var openCodeModes = []protocol.SessionMode{
	{ID: "build", Label: "Build", Description: "Full coding and editing access"},
	{ID: "plan", Label: "Plan", Description: "Read-only exploration and planning"},
	autoMode,
}

func (o *OpenCodeProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	snap := o.ACPProvider.Snapshot(ctx)
	snap.DefaultModeID = "build"
	snap.Modes = openCodeModes
	if major, ok := openCodeMajor(snap.Version); ok && major < 2 {
		snap.Status = protocol.ProviderStatusUnavailable
		snap.Error = openCodeOutdated(snap.Version).Error()
	}
	return snap
}

// openCodeMajor extracts the major version from the first `(?:^|\s)v?(\d+)\.\d+\.\d+` token without regex allocations.
func openCodeMajor(version string) (int, bool) {
	n := len(version)
	for i := 0; i < n; i++ {
		if i > 0 {
			prev := version[i-1]
			if prev != ' ' && prev != '\t' && prev != '\n' && prev != '\r' && prev != '\v' && prev != '\f' {
				continue
			}
		}
		j := i
		if j < n && version[j] == 'v' {
			j++
		}
		d1Start := j
		for j < n && version[j] >= '0' && version[j] <= '9' {
			j++
		}
		if j == d1Start || j >= n || version[j] != '.' {
			continue
		}
		d1End := j
		j++
		d2Start := j
		for j < n && version[j] >= '0' && version[j] <= '9' {
			j++
		}
		if j == d2Start || j >= n || version[j] != '.' {
			continue
		}
		j++
		d3Start := j
		for j < n && version[j] >= '0' && version[j] <= '9' {
			j++
		}
		if j == d3Start {
			continue
		}
		major, err := strconv.Atoi(version[d1Start:d1End])
		return major, err == nil
	}
	return 0, false
}

func openCodeOutdated(version string) error {
	return fmt.Errorf("OpenCode %s is not supported; Kaji needs OpenCode 2 or later (curl -fsSL https://opencode.ai/install | bash)", strings.TrimPrefix(strings.TrimSpace(version), "opencode "))
}

// prepare refuses an OpenCode older than version 2 and adds the acp subcommand to a profile command, which replaces the ACP client's own arguments. A version that cannot be read is let through. The version is cached per binary and modification time, so an upgrade while the daemon runs is noticed.
func (o *OpenCodeProvider) prepare(ctx context.Context, launch LaunchOverride) (LaunchOverride, error) {
	bin, prefix, ok := launch.resolve(o.conf.BinaryPath, "opencode")
	if !ok {
		return launch, errors.New("opencode CLI not found on PATH; install OpenCode or choose another provider")
	}
	if len(launch.Command) > 0 {
		launch.Command = append(append([]string(nil), launch.Command...), "acp")
	}
	key := strings.Join(append([]string{binaryStamp(bin)}, prefix...), "\x00")
	o.mu.Lock()
	major, known := o.majors[key]
	o.mu.Unlock()
	if known && major >= 2 {
		return launch, nil
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(vctx, bin, append(prefix, "--version")...)
	cmd.WaitDelay = time.Second
	launch.apply(cmd)
	out, err := cmd.Output()
	if err != nil {
		return launch, nil
	}
	major, ok = openCodeMajor(string(out))
	if !ok {
		return launch, nil
	}
	if major < 2 {
		return launch, openCodeOutdated(string(out))
	}
	o.mu.Lock()
	o.majors[key] = major
	o.mu.Unlock()
	return launch, nil
}

func (o *OpenCodeProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	launch, err := o.prepare(ctx, req.Launch)
	if err != nil {
		return TurnResult{}, err
	}
	req.Launch = launch
	return o.ACPProvider.RunTurn(ctx, req, sink)
}

func (o *OpenCodeProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	return o.FetchCatalogIn(ctx, launch, probeDir())
}

func (o *OpenCodeProvider) FetchCatalogIn(ctx context.Context, launch LaunchOverride, dir string) (ProviderCatalog, error) {
	launch, err := o.prepare(ctx, launch)
	if err != nil {
		return ProviderCatalog{}, err
	}
	return o.ACPProvider.FetchCatalogIn(ctx, launch, dir)
}

// Compact runs OpenCode's /compact command, which answers the prompt once the summary is stored.
func (o *OpenCodeProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	if req.Resume == nil || req.Resume.ProviderSessionID == "" {
		return TurnResult{}, errors.New("this session has no OpenCode session to compact yet")
	}
	turn := req.TurnRequest
	turn.Prompt = compactCommand(req.Instructions)
	turn.SystemPrompt = ""
	return o.RunTurn(ctx, turn, sink)
}

// openSession starts an ACP process outside a turn and initializes it.
func (o *OpenCodeProvider) openSession(ctx context.Context, cwd string, onNotify func(string, json.RawMessage)) (*stdioRPC, error) {
	if _, err := o.prepare(ctx, LaunchOverride{}); err != nil {
		return nil, err
	}
	bin, args, env, ok := o.launch(LaunchOverride{})
	if !ok {
		return nil, errNotInstalled
	}
	if cwd == "" {
		cwd = probeDir()
	}
	if onNotify == nil {
		onNotify = func(string, json.RawMessage) {}
	}
	rpc, err := startStdioRPC(ctx, bin, args, cwd, env, onNotify)
	if err != nil {
		return nil, err
	}
	if _, err := rpc.Call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "kaji", "version": "0.1.0"},
	}); err != nil {
		rpc.Close()
		return nil, err
	}
	return rpc, nil
}

// ListSessions lists the latest OpenCode sessions, those of cwd when it is set, without the child sessions its subagents ran in.
func (o *OpenCodeProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	if _, ok := lookupBinary(o.conf.BinaryPath, "opencode"); !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	rpc, err := o.openSession(ctx, cwd, nil)
	if err != nil {
		return nil, err
	}
	defer rpc.Close()
	params := map[string]any{}
	if cwd != "" {
		params["cwd"] = cwd
	}
	raw, err := rpc.Call(ctx, "session/list", params)
	if err != nil {
		return nil, err
	}
	var list struct {
		Sessions []struct {
			SessionID string                     `json:"sessionId"`
			Cwd       string                     `json:"cwd"`
			Title     string                     `json:"title"`
			UpdatedAt time.Time                  `json:"updatedAt"`
			Meta      map[string]json.RawMessage `json:"_meta"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("opencode session/list: %w", err)
	}
	var out []protocol.ProviderSessionSummary
	for _, s := range list.Sessions {
		if _, child := s.Meta["opencode/child-session"]; child || s.SessionID == "" {
			continue
		}
		out = append(out, protocol.ProviderSessionSummary{Provider: "opencode", ProviderSessionID: s.SessionID, Cwd: s.Cwd, Title: s.Title, UpdatedAt: s.UpdatedAt})
		if len(out) == 25 {
			break
		}
	}
	return out, nil
}

// ReadSessionHistory rebuilds a session's timeline from the conversation session/load streams.
func (o *OpenCodeProvider) ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(providerSessionID) == "" {
		return nil, nil
	}
	var mu sync.Mutex
	h := acpHistory{tools: make(map[string]int)}
	rpc, err := o.openSession(ctx, cwd, func(method string, params json.RawMessage) {
		if method == "session/update" {
			mu.Lock()
			h.add(params)
			mu.Unlock()
		}
	})
	if err != nil {
		return nil, err
	}
	defer rpc.Close()
	if cwd == "" {
		cwd = probeDir()
	}
	if _, err := rpc.Call(ctx, "session/load", map[string]any{"sessionId": providerSessionID, "cwd": cwd, "mcpServers": []any{}}); err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	return h.finish(), nil
}

// acpHistory collects replayed session updates as timeline items, joining the chunks of one message in O(N) time.
type acpHistory struct {
	items []protocol.TimelineItem
	// lastType / lastMsgID identify the message the latest item belongs to; zero when it is not text.
	lastType  protocol.TimelineItemType
	lastMsgID string
	lastBuf   strings.Builder
	scratch   []byte
	tools     map[string]int
}

var sysInstructionsPrefixBytes = []byte("<system-instructions>")

func (h *acpHistory) flush() {
	if h.lastType != "" && h.lastBuf.Len() > 0 && len(h.items) > 0 {
		h.items[len(h.items)-1].Text = h.lastBuf.String()
	}
	h.lastBuf.Reset()
}

func (h *acpHistory) finish() []protocol.TimelineItem {
	h.flush()
	return h.items
}

// fastExtractACPHistoryChunk parses replayed text/thought/user message chunks without reflection,
// returning zero-copy byte slices into raw (or *scratch when escaped) so replayed chunks avoid
// per-chunk string allocations.
func fastExtractACPHistoryChunk(raw []byte, scratch *[]byte) (typ protocol.TimelineItemType, midBytes []byte, midAllocated string, textBytes []byte, ok bool) {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return "", nil, "", nil, false
	}
	i = skipJSONWS(raw, i+1)
	var seenUpd, hasText bool
	for i < len(raw) && raw[i] != '}' {
		kStart, kEnd, next, kok := scanSimpleJSONString(raw, i)
		if !kok {
			return "", nil, "", nil, false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return "", nil, "", nil, false
		}
		i = skipJSONWS(raw, i+1)
		if string(raw[kStart:kEnd]) == "update" {
			if seenUpd || i >= len(raw) || raw[i] != '{' {
				return "", nil, "", nil, false
			}
			seenUpd = true
			i = skipJSONWS(raw, i+1)
			for i < len(raw) && raw[i] != '}' {
				ukStart, ukEnd, unext, uok := scanSimpleJSONString(raw, i)
				if !uok {
					return "", nil, "", nil, false
				}
				i = skipJSONWS(raw, unext)
				if i >= len(raw) || raw[i] != ':' {
					return "", nil, "", nil, false
				}
				i = skipJSONWS(raw, i+1)
				switch string(raw[ukStart:ukEnd]) {
				case "sessionUpdate":
					vStart, vEnd, vnext, vok := scanSimpleJSONString(raw, i)
					if !vok {
						return "", nil, "", nil, false
					}
					switch string(raw[vStart:vEnd]) {
					case "user_message_chunk":
						typ = protocol.TimelineUserMessage
					case "agent_message_chunk":
						typ = protocol.TimelineAssistantMessage
					case "agent_thought_chunk":
						typ = protocol.TimelineReasoning
					default:
						return "", nil, "", nil, false
					}
					i = vnext
				case "messageId":
					if ms, me, vnext, vok := scanSimpleJSONString(raw, i); vok {
						midBytes = raw[ms:me]
						midAllocated = ""
						i = vnext
					} else {
						s, vnext, vok := readFastJSONString(raw, i)
						if !vok {
							return "", nil, "", nil, false
						}
						midBytes = nil
						midAllocated = s
						i = vnext
					}
				case "content":
					if i >= len(raw) || raw[i] != '{' {
						return "", nil, "", nil, false
					}
					i = skipJSONWS(raw, i+1)
					for i < len(raw) && raw[i] != '}' {
						ckStart, ckEnd, cnext, cok := scanSimpleJSONString(raw, i)
						if !cok {
							return "", nil, "", nil, false
						}
						i = skipJSONWS(raw, cnext)
						if i >= len(raw) || raw[i] != ':' {
							return "", nil, "", nil, false
						}
						i = skipJSONWS(raw, i+1)
						if string(raw[ckStart:ckEnd]) == "text" {
							tb, tnext, tok := readFastJSONBytes(raw, i, scratch)
							if !tok {
								return "", nil, "", nil, false
							}
							textBytes = tb
							hasText = true
							i = tnext
						} else {
							var sok bool
							i, sok = skipJSONValue(raw, i, 0)
							if !sok {
								return "", nil, "", nil, false
							}
						}
						i = skipJSONWS(raw, i)
						if i < len(raw) && raw[i] == ',' {
							i = skipJSONWS(raw, i+1)
							if i >= len(raw) || raw[i] == '}' {
								return "", nil, "", nil, false
							}
						} else if i >= len(raw) || raw[i] != '}' {
							return "", nil, "", nil, false
						}
					}
					if i >= len(raw) || raw[i] != '}' {
						return "", nil, "", nil, false
					}
					i++
				default:
					var sok bool
					i, sok = skipJSONValue(raw, i, 0)
					if !sok {
						return "", nil, "", nil, false
					}
				}
				i = skipJSONWS(raw, i)
				if i < len(raw) && raw[i] == ',' {
					i = skipJSONWS(raw, i+1)
					if i >= len(raw) || raw[i] == '}' {
						return "", nil, "", nil, false
					}
				} else if i >= len(raw) || raw[i] != '}' {
					return "", nil, "", nil, false
				}
			}
			if i >= len(raw) || raw[i] != '}' {
				return "", nil, "", nil, false
			}
			i++
		} else {
			var sok bool
			i, sok = skipJSONValue(raw, i, 0)
			if !sok {
				return "", nil, "", nil, false
			}
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return "", nil, "", nil, false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return "", nil, "", nil, false
		}
	}
	if i >= len(raw) || raw[i] != '}' || skipJSONWS(raw, i+1) != len(raw) || typ == "" || !hasText {
		return "", nil, "", nil, false
	}
	return typ, midBytes, midAllocated, textBytes, true
}

func (h *acpHistory) appendChunk(typ protocol.TimelineItemType, msgID, text string) {
	// Kaji's own instructions went out as a separate block of the prompt.
	if text == "" || (typ == protocol.TimelineUserMessage && strings.HasPrefix(text, "<system-instructions>")) {
		return
	}
	if h.lastType == typ && h.lastMsgID == msgID {
		writeBuilderString2x(&h.lastBuf, text)
		return
	}
	h.flush()
	h.lastType = typ
	h.lastMsgID = msgID
	writeBuilderString2x(&h.lastBuf, text)
	h.items = append(h.items, protocol.TimelineItem{Type: typ})
}

func (h *acpHistory) add(raw json.RawMessage) {
	if typ, midBytes, midAlloc, textBytes, ok := fastExtractACPHistoryChunk(raw, &h.scratch); ok {
		if len(textBytes) == 0 || (typ == protocol.TimelineUserMessage && bytes.HasPrefix(textBytes, sysInstructionsPrefixBytes)) {
			return
		}
		if midBytes != nil {
			if h.lastType == typ && string(midBytes) == h.lastMsgID {
				writeBuilderBytes2x(&h.lastBuf, textBytes)
				return
			}
			midAlloc = string(midBytes)
		} else if h.lastType == typ && midAlloc == h.lastMsgID {
			writeBuilderBytes2x(&h.lastBuf, textBytes)
			return
		}
		h.flush()
		h.lastType = typ
		h.lastMsgID = midAlloc
		writeBuilderBytes2x(&h.lastBuf, textBytes)
		h.items = append(h.items, protocol.TimelineItem{Type: typ})
		return
	}
	var p struct {
		Update struct {
			Kind      string          `json:"sessionUpdate"`
			MessageID string          `json:"messageId"`
			CallID    string          `json:"toolCallId"`
			Title     string          `json:"title"`
			Status    string          `json:"status"`
			Content   json.RawMessage `json:"content"`
			RawInput  map[string]any  `json:"rawInput"`
			RawOutput json.RawMessage `json:"rawOutput"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	u := p.Update
	var typ protocol.TimelineItemType
	isChunk := true
	switch u.Kind {
	case "user_message_chunk":
		typ = protocol.TimelineUserMessage
	case "agent_message_chunk":
		typ = protocol.TimelineAssistantMessage
	case "agent_thought_chunk":
		typ = protocol.TimelineReasoning
	default:
		isChunk = false
	}
	if isChunk {
		var content struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(u.Content, &content)
		h.appendChunk(typ, u.MessageID, content.Text)
		return
	}
	if u.Kind != "tool_call" && u.Kind != "tool_call_update" || u.CallID == "" {
		return
	}
	i, seen := h.tools[u.CallID]
	if !seen {
		h.flush()
		i = len(h.items)
		h.tools[u.CallID] = i
		h.lastType = ""
		h.lastMsgID = ""
		h.items = append(h.items, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: u.CallID, ToolName: u.Title, ToolStatus: protocol.ToolCallCompleted})
	}
	it := &h.items[i]
	if u.RawInput != nil || it.Detail == nil {
		output := ""
		if it.Detail != nil {
			output = it.Detail.Output
		}
		it.Detail = normalizeToolDetail(it.ToolName, u.RawInput)
		it.Detail.Output = output
	}
	if out := acpOutputText(u.RawOutput); out != "" {
		it.Detail.Output = out
	}
	if u.Status == "failed" {
		it.ToolStatus = protocol.ToolCallFailed
	}
}

// acpOutputText reads a tool's raw output, which is either text or an object with an output field.
func acpOutputText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var obj struct {
		Output string `json:"output"`
	}
	_ = json.Unmarshal(raw, &obj)
	return obj.Output
}
