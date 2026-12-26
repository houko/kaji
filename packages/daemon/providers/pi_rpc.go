//go:build !js

package providers

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PiRPCProviderSpec configures a Pi or OMP JSONL-RPC (`--mode rpc`) coding agent.
type PiRPCProviderSpec struct {
	ID             string
	Label          string
	Description    string
	Command        string
	Args           []string
	DocsURL        string
	InstallCommand string
	SessionDirName string // e.g. ".pi" or ".omp"
	Models         []protocol.AgentModelDefinition
	// Extension adds a harness's own events and tools on top of the Pi protocol, one instance per turn (OMP: omp.go).
	Extension func() piRPCExtension
}

var defaultPiThinkingOptions = []protocol.AgentSelectOption{
	{ID: "off", Label: "Off"},
	{ID: "low", Label: "Low"},
	{ID: "medium", Label: "Medium", IsDefault: true},
	{ID: "high", Label: "High"},
	{ID: "max", Label: "Max"},
}

// piReadTools are the built-in tools of a turn held to reading. OMP ends at once over a name it does not know, so it gets the two that every version has.
func piReadTools(id string) string {
	if id == "omp" {
		return "read,grep"
	}
	return "read,grep,find,ls"
}

// PiRPCProvider speaks Pi / OMP's native JSONL-RPC protocol over stdio (`--mode rpc`).
type PiRPCProvider struct {
	spec          PiRPCProviderSpec
	conf          protocol.ProviderUserConf
	defaultModels []protocol.AgentModelDefinition
	// sessionDir overrides where sessions started outside Kaji are imported from (providers.<id>.options.sessionDir).
	sessionDir string
}

func NewPiRPCProvider(spec PiRPCProviderSpec, conf protocol.ProviderUserConf) *PiRPCProvider {
	if len(spec.Args) == 0 {
		spec.Args = []string{"--mode", "rpc"}
	}
	if spec.SessionDirName == "" {
		spec.SessionDirName = "." + spec.ID
	}
	defaultModels := spec.Models
	if len(defaultModels) == 0 {
		defaultModels = []protocol.AgentModelDefinition{
			{Provider: spec.ID, ID: "default", Label: spec.Label + " Default", IsDefault: true, IsSelectable: true, ThinkingOptions: defaultPiThinkingOptions, DefaultThinkingOptionID: "medium"},
		}
	}
	return &PiRPCProvider{spec: spec, conf: conf, defaultModels: defaultModels}
}

func (p *PiRPCProvider) ID() string { return p.spec.ID }

func (p *PiRPCProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         p.spec.ID == "omp",
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
		SupportsRewindConversation: true,
		SupportsCompaction:         true,
	}
}

// KeepsSessionCost implements SessionCostKeeper: get_session_stats adds up the saved session.
func (p *PiRPCProvider) KeepsSessionCost() bool { return true }

func (p *PiRPCProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(p.conf.BinaryPath, p.spec.Command)
	status := protocol.ProviderStatusUnavailable
	if ok {
		status = protocol.ProviderStatusReady
	}
	models := p.spec.Models
	if len(models) == 0 {
		models = p.defaultModels
	}
	return protocol.ProviderSnapshotEntry{
		Provider:       p.spec.ID,
		Label:          p.spec.Label,
		Description:    p.spec.Description,
		DocsURL:        p.spec.DocsURL,
		InstallCommand: p.spec.InstallCommand,
		Source:         "builtin",
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        probeBinaryVersion(ctx, bin),
		FetchedAt:      nowISO(),
		DefaultModeID:  "default",
		Modes:          defaultModes(),
		Models:         models,
	}
}

type piRPCResponse struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Command string          `json:"command,omitempty"`
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data,omitempty"`
	Error   string          `json:"error,omitempty"`
}

func (p *PiRPCProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	return p.run(ctx, req, sink, nil)
}

// run drives one RPC session: a prompt turn, or with a non-nil compact the session's compaction (see pi_compact.go).
func (p *PiRPCProvider) run(ctx context.Context, req TurnRequest, sink EventSink, compact *CompactRequest) (TurnResult, error) {
	bin, prefix, ok := req.Launch.resolve(p.conf.BinaryPath, p.spec.Command)
	if !ok {
		return TurnResult{}, fmt.Errorf("%s CLI (%s) not found on PATH", p.spec.Label, p.spec.Command)
	}

	args := append(prefix, p.spec.Args...)
	args = append(args, piModelRoleArgs(req.Options)...)
	rpcTimeout := time.Duration(optionInt(req.Options, "rpcTimeoutMs")) * time.Millisecond
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		if err := piLostSession(req); err != nil {
			return TurnResult{}, err
		}
		args = append(args, "--session", req.Resume.ProviderSessionID)
	}
	if req.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}
	if req.Model != "" && req.Model != "default" {
		args = append(args, "--model", req.Model)
	}

	if req.ReadOnly {
		args = append(args, "--tools", piReadTools(p.spec.ID))
	}

	cmd, end := harnessCommand(ctx, bin, args...)
	defer end()
	cmd.Dir = req.Cwd
	req.Launch.apply(cmd)
	applyTurnEnv(cmd, req.Env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return TurnResult{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf lockedBuffer
	cmd.Stderr = &stderrBuf
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, fmt.Errorf("start %s: %w", p.spec.ID, err)
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var (
		writeMu   sync.Mutex
		nextID    atomic.Int64
		pendingMu sync.Mutex
		pending   = make(map[string]chan piRPCResponse)
		result    TurnResult
		lastText  strings.Builder
		resMu     sync.Mutex
		turnDone  = make(chan error, 1)
		seenTools = make(map[string]bool)
		toolArgs  = make(map[string]map[string]any)
		ext       piRPCExtension
	)
	if p.spec.Extension != nil {
		ext = p.spec.Extension()
		defer ext.close()
	}

	sendJSON := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, err = stdin.Write(append(b, '\n'))
		return err
	}

	readDone := make(chan struct{})
	callWith := func(ctx context.Context, cmdType string, fields map[string]any) (piRPCResponse, error) {
		id := fmt.Sprintf("kaji-%d", nextID.Add(1))
		ch := make(chan piRPCResponse, 1)
		pendingMu.Lock()
		pending[id] = ch
		pendingMu.Unlock()
		defer func() {
			pendingMu.Lock()
			delete(pending, id)
			pendingMu.Unlock()
		}()
		payload := map[string]any{"id": id, "type": cmdType}
		for k, v := range fields {
			payload[k] = v
		}
		if err := sendJSON(payload); err != nil {
			// Pi no longer reads: it is gone, whether or not the end of its output was seen yet.
			return piRPCResponse{}, fmt.Errorf("%w: %w", io.EOF, err)
		}
		callCtx := ctx
		// Pi answers prompt and compact only once the work is done, so the RPC timeout bounds neither.
		if rpcTimeout > 0 && cmdType != "prompt" && cmdType != "compact" {
			var cancel context.CancelFunc
			callCtx, cancel = context.WithTimeout(ctx, rpcTimeout)
			defer cancel()
		}
		answer := func(resp piRPCResponse, ok bool) (piRPCResponse, error) {
			if !ok {
				return piRPCResponse{}, io.EOF
			}
			if !resp.Success && resp.Error != "" {
				return resp, fmt.Errorf("%s %s: %s", p.spec.ID, cmdType, resp.Error)
			}
			return resp, nil
		}
		select {
		case resp, ok := <-ch:
			return answer(resp, ok)
		case <-callCtx.Done():
			return piRPCResponse{}, callCtx.Err()
		case <-readDone:
			// The answer may have been the last thing Pi wrote. A call registered after the output ended has a channel nobody closes.
			select {
			case resp, ok := <-ch:
				return answer(resp, ok)
			default:
				return piRPCResponse{}, io.EOF
			}
		}
	}
	call := func(cmdType string, fields map[string]any) (piRPCResponse, error) {
		return callWith(ctx, cmdType, fields)
	}
	// abort lets Pi end what a stopped turn runs; it returns once Pi has, or was killed.
	abort := func() { _, _ = callWith(context.WithoutCancel(ctx), "abort", nil) }

	extSession := &piRPCSession{ctx: ctx, req: req, sink: sink, call: call, send: sendJSON}

	go func() {
		defer close(readDone)
		defer func() {
			pendingMu.Lock()
			for k, ch := range pending {
				close(ch)
				delete(pending, k)
			}
			pendingMu.Unlock()
			select {
			case turnDone <- io.EOF:
			default:
			}
		}()

		lines := stdiorpc.NewLineReader(stdout)
		for rawLine := range lines.Lines() {
			line := bytes.TrimSpace(rawLine)
			if len(line) == 0 {
				continue
			}
			// Fast zero-reflection path for high-frequency streaming deltas and response frames.
			if kind, delta, ok := fastParsePiRPCFrame(line); ok {
				switch kind {
				case piFrameTextDelta:
					if delta != "" {
						sink.OnAssistantDelta(delta)
						resMu.Lock()
						lastText.WriteString(delta)
						resMu.Unlock()
					}
					continue
				case piFrameThinkingDelta:
					if delta != "" {
						sink.OnReasoningDelta(delta)
					}
					continue
				case piFrameOtherMessageUpdate:
					continue
				case piFrameResponse:
					var resp piRPCResponse
					if json.Unmarshal(line, &resp) == nil && resp.ID != "" {
						pendingMu.Lock()
						ch := pending[resp.ID]
						pendingMu.Unlock()
						if ch != nil {
							ch <- resp
						}
					}
					continue
				}
			}
			var raw map[string]any
			if err := json.Unmarshal(line, &raw); err != nil {
				continue
			}
			typ, _ := raw["type"].(string)
			if typ == "response" {
				var resp piRPCResponse
				if json.Unmarshal(line, &resp) == nil && resp.ID != "" {
					pendingMu.Lock()
					ch := pending[resp.ID]
					pendingMu.Unlock()
					if ch != nil {
						ch <- resp
					}
				}
				continue
			}

			if ext != nil && ext.handleEvent(extSession, typ, raw) {
				continue
			}
			switch typ {
			case "message_update":
				ev, _ := raw["assistantMessageEvent"].(map[string]any)
				if ev == nil {
					continue
				}
				evType, _ := ev["type"].(string)
				delta, _ := ev["delta"].(string)
				switch evType {
				case "text_delta":
					if delta != "" {
						sink.OnAssistantDelta(delta)
						resMu.Lock()
						lastText.WriteString(delta)
						resMu.Unlock()
					}
				case "thinking_delta":
					if delta != "" {
						sink.OnReasoningDelta(delta)
					}
				}
			case "message_end":
				// Fallback if provider emitted final assistant content without text_delta chunks.
				if msg, ok := raw["message"].(map[string]any); ok {
					if role, _ := msg["role"].(string); role == "assistant" {
						// A request that failed ends the turn or is tried again, which agent_end says.
						if errMsg, _ := msg["errorMessage"].(string); errMsg != "" && msg["stopReason"] != "error" {
							sink.OnNotice("error", errMsg)
						}
						resMu.Lock()
						empty := lastText.Len() == 0
						resMu.Unlock()
						if empty {
							if blocks, ok := msg["content"].([]any); ok {
								for _, b := range blocks {
									m, _ := b.(map[string]any)
									if m["type"] == "text" {
										if txt, _ := m["text"].(string); txt != "" {
											sink.OnAssistantDelta(txt)
											resMu.Lock()
											lastText.WriteString(txt)
											resMu.Unlock()
										}
									}
								}
							}
						}
					}
				}
			case "tool_execution_start":
				callID, _ := raw["toolCallId"].(string)
				toolName, _ := raw["toolName"].(string)
				argsMap, _ := raw["args"].(map[string]any)
				if callID == "" {
					callID = toolName
				}
				detail := normalizeToolDetail(toolName, argsMap)
				if ext != nil {
					if d := ext.toolDetail(callID, toolName, argsMap, nil); d != nil {
						detail = d
					}
				}
				toolArgs[callID] = argsMap
				seenTools[callID] = true
				sink.OnToolCallStart(callID, toolName, detail)
			case "tool_execution_update":
				callID, _ := raw["toolCallId"].(string)
				toolName, _ := raw["toolName"].(string)
				argsMap, _ := raw["args"].(map[string]any)
				detail := normalizeToolDetail(toolName, argsMap)
				detail.Output = stringifyToolContent(raw["partialResult"])
				if !seenTools[callID] {
					seenTools[callID] = true
					sink.OnToolCallStart(callID, toolName, detail)
				}
				sink.OnToolCallUpdate(callID, protocol.ToolCallRunning, detail)
			case "tool_execution_end":
				callID, _ := raw["toolCallId"].(string)
				toolName, _ := raw["toolName"].(string)
				isErr, _ := raw["isError"].(bool)
				detail := &protocol.ToolCallDetail{
					Type:   protocol.ToolDetailPlainText,
					Output: stringifyToolContent(raw["result"]),
				}
				if ext != nil {
					if d := ext.toolDetail(callID, toolName, toolArgs[callID], raw["result"]); d != nil {
						detail = d
					}
					ext.toolEnd(extSession, callID, toolName, toolArgs[callID], raw["result"])
				}
				if !seenTools[callID] {
					seenTools[callID] = true
					sink.OnToolCallStart(callID, toolName, detail)
				}
				st := protocol.ToolCallCompleted
				if isErr {
					st = protocol.ToolCallFailed
				}
				sink.OnToolCallUpdate(callID, st, detail)
			case "extension_ui_request":
				go p.handleExtensionUIRequest(ctx, raw, req, sendJSON)
			case "compaction_start":
				// A requested compaction shows as its own timeline row; only Pi's automatic ones are noted.
				if compact == nil {
					sink.OnNotice("info", p.spec.Label+": compacting context…")
				}
			case "compaction_end":
				if errMsg, _ := raw["errorMessage"].(string); errMsg != "" && compact == nil {
					sink.OnNotice("warning", p.spec.Label+": compaction failed: "+errMsg)
				}
			case "agent_end":
				if willRetry, _ := raw["willRetry"].(bool); willRetry {
					continue
				}
				select {
				case turnDone <- piRunError(raw):
				default:
				}
			case "process_exit":
				errStr, _ := raw["error"].(string)
				select {
				case turnDone <- errors.New(errStr):
				default:
				}
			}
		}
		if err := lines.Err(); err != nil {
			select {
			case turnDone <- fmt.Errorf("reading %s output: %w", p.spec.Label, err):
			default:
			}
		}
	}()

	exitError := func(err error) error {
		if err = harnessExitError(ctx, p.spec.Label, err, cmd, readDone, &stderrBuf); err != nil && strings.Contains(err.Error(), piSessionMissing) {
			return &SessionLostError{Message: err.Error()}
		}
		return err
	}

	// 1. Query session state so we record sessionId / sessionFile immediately.
	if stResp, err := call("get_state", nil); err == nil && len(stResp.Data) > 0 {
		var st struct {
			SessionID   string `json:"sessionId"`
			SessionFile string `json:"sessionFile"`
		}
		if json.Unmarshal(stResp.Data, &st) == nil {
			sid := st.SessionFile
			if sid == "" {
				sid = st.SessionID
			}
			if sid != "" {
				resMu.Lock()
				result.Persistence = &protocol.SessionPersistenceHandle{
					Provider:          p.spec.ID,
					ProviderSessionID: sid,
					Metadata:          map[string]any{"sessionId": st.SessionID, "sessionFile": st.SessionFile},
				}
				resMu.Unlock()
			}
		}
	}

	if resp, err := call("get_session_stats", nil); err == nil {
		extSession.base, _ = piSessionStats(resp.Data)
	}
	if ext != nil {
		ext.start(extSession)
	}

	// 2. Apply explicit model / thinking level if requested.
	if req.Model != "" && req.Model != "default" && strings.Contains(req.Model, "/") {
		parts := strings.SplitN(req.Model, "/", 2)
		_, _ = call("set_model", map[string]any{
			"provider": parts[0],
			"modelId":  parts[1],
		})
	}
	if req.ThinkingOption != "" {
		_, _ = call("set_thinking_level", map[string]any{
			"level": req.ThinkingOption,
		})
	}

	var runErr error
	if compact != nil {
		// 3-4. Compact the session; Pi answers once the compaction is saved.
		resp, err := call("compact", piCompactFields(compact.Instructions))
		if err != nil {
			err = exitError(err)
			_ = stdin.Close()
			_ = cmd.Process.Kill()
			<-readDone
			_ = cmd.Wait()
			return result, piCompactError(err)
		}
		resMu.Lock()
		result.Compaction = readPiCompactResult(resp.Data)
		resMu.Unlock()
	} else {
		// 3. Build prompt message and optional base64 images.
		promptText, images := buildPiPromptAndImages(req.Cwd, req.Prompt, req.Attachments)
		promptFields := map[string]any{"message": promptText}
		if len(images) > 0 {
			promptFields["images"] = images
		}

		if _, err := call("prompt", promptFields); err != nil {
			if ctx.Err() != nil {
				abort()
				err = ctx.Err()
			}
			err = exitError(err)
			_ = stdin.Close()
			_ = cmd.Process.Kill()
			<-readDone
			_ = cmd.Wait()
			resMu.Lock()
			result.LastText = lastText.String()
			resMu.Unlock()
			return result, err
		}

		// 4. Wait for agent_end or context cancellation.
		select {
		case runErr = <-turnDone:
		case <-ctx.Done():
			abort()
			runErr = ctx.Err()
		}
	}

	// 5. Fetch session stats (tokens & cost), which a failed request has used up too.
	if ctx.Err() == nil {
		if u, ok := extSession.usage(); ok {
			resMu.Lock()
			result.Usage = &u
			resMu.Unlock()
			sink.OnUsage(u)
		}
	}

	runErr = exitError(runErr)
	_ = stdin.Close()
	// The turn is over: an agent or a command it left behind that keeps the output open must not hold it up.
	lingered := time.AfterFunc(harnessExitGrace, end)
	<-readDone
	resMu.Lock()
	result.LastText = lastText.String()
	resMu.Unlock()
	waitErr := waitHarness(cmd)
	if runErr != nil {
		return result, runErr
	}
	if lingered.Stop() && waitErr != nil && ctx.Err() == nil {
		if msg := strings.TrimSpace(stderrBuf.String()); msg != "" {
			return result, errors.New(msg)
		}
		return result, waitErr
	}
	return result, nil
}

// piRunError is why the run that an agent_end event ended failed, nil when it did not: Pi answers the prompt itself with success before it asks the model.
func piRunError(ev map[string]any) error {
	messages, _ := ev["messages"].([]any)
	if len(messages) == 0 {
		return nil
	}
	last, _ := messages[len(messages)-1].(map[string]any)
	if firstString(last, "role") != "assistant" || firstString(last, "stopReason") != "error" {
		return nil
	}
	return errors.New(cmp.Or(firstString(last, "errorMessage"), "the model request failed"))
}

func (p *PiRPCProvider) handleExtensionUIRequest(ctx context.Context, raw map[string]any, req TurnRequest, sendJSON func(any) error) {
	id, _ := raw["id"].(string)
	method, _ := raw["method"].(string)
	title, _ := raw["title"].(string)
	message, _ := raw["message"].(string)
	if id == "" {
		return
	}
	desc := message
	if desc == "" {
		desc = title
	}
	if desc == "" {
		desc = method
	}

	decision := protocol.PermissionAllowOnce
	if req.AskPermission != nil && (method == "confirm" || method == "select" || strings.Contains(strings.ToLower(method), "permission")) {
		d, err := req.AskPermission(ctx, protocol.SessionPermissionRequest{
			ToolName:    title,
			Description: desc,
			Input:       raw,
		})
		if err == nil {
			decision = d
		} else {
			decision = protocol.PermissionDeny
		}
	}

	confirmed := decision != protocol.PermissionDeny
	resp := map[string]any{
		"type":      "extension_ui_response",
		"id":        id,
		"confirmed": confirmed,
	}
	if !confirmed {
		resp["cancelled"] = true
	}
	if options, ok := raw["options"].([]any); ok && len(options) > 0 && confirmed {
		resp["value"] = options[0]
	}
	_ = sendJSON(resp)
}

func buildPiPromptAndImages(cwd, prompt string, attachments []protocol.SessionAttachment) (string, []map[string]any) {
	var images []map[string]any
	var textAttachments []protocol.SessionAttachment
	for _, a := range attachments {
		if pic, ok := openPicture(cwd, a); ok {
			images = append(images, map[string]any{"type": "image", "mimeType": pic.MimeType, "data": pic.base64()})
			continue
		}
		textAttachments = append(textAttachments, a)
	}
	text := appendAttachmentsToPrompt(prompt, textAttachments)
	if text == "" {
		// Pi always sends its message as text, so pictures sent alone are named in it.
		text = appendAttachmentsToPrompt("", attachments)
	}
	return text, images
}

func (p *PiRPCProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil
	}
	root := filepath.Join(home, p.spec.SessionDirName, "agent", "sessions")
	if envDir := os.Getenv("PI_CODING_AGENT_SESSION_DIR"); envDir != "" && p.spec.ID == "pi" {
		root = envDir
	}
	if p.sessionDir != "" {
		root = expandHome(p.sessionDir)
	}
	var out []protocol.ProviderSessionSummary
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		sessCwd, title := readPiSessionMeta(path)
		if cwd != "" && sessCwd != "" && filepath.Clean(sessCwd) != filepath.Clean(cwd) {
			return nil
		}
		if title == "" {
			title = p.spec.Label + " " + strings.TrimSuffix(d.Name(), ".jsonl")
		}
		out = append(out, protocol.ProviderSessionSummary{
			Provider:          p.spec.ID,
			ProviderSessionID: path,
			Cwd:               sessCwd,
			Title:             title,
			UpdatedAt:         info.ModTime().UTC(),
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if len(out) > 25 {
		out = out[:25]
	}
	return out, nil
}

func readPiSessionMeta(path string) (cwd string, title string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 32*1024), 512*1024)
	for lines := 0; lines < 20 && sc.Scan(); lines++ {
		var row map[string]any
		if json.Unmarshal(sc.Bytes(), &row) != nil {
			continue
		}
		if cwd == "" {
			if c, _ := row["cwd"].(string); c != "" {
				cwd = c
			}
		}
		if title == "" {
			if name, _ := row["name"].(string); name != "" {
				title = name
			} else if msg, ok := row["message"].(map[string]any); ok {
				if role, _ := msg["role"].(string); role == "user" {
					title = sessionTitle(strings.TrimSpace(stringifyToolContent(msg["content"])))
				}
			}
		}
		if cwd != "" && title != "" {
			break
		}
	}
	_ = time.Now // keep time import clean if needed
	return cwd, title
}

const (
	piFrameUnknown uint8 = iota
	piFrameTextDelta
	piFrameThinkingDelta
	piFrameOtherMessageUpdate
	piFrameResponse
)

// fastParsePiRPCFrame parses high-frequency Pi/OMP JSONL-RPC `message_update` deltas
// and identifies `response` frames without allocating intermediate map[string]any trees.
func fastParsePiRPCFrame(raw []byte) (kind uint8, delta string, ok bool) {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return piFrameUnknown, "", false
	}
	i = skipJSONWS(raw, i+1)
	var (
		isMessageUpdate bool
		evKind          uint8
		hasEv           bool
	)
	for i < len(raw) && raw[i] != '}' {
		kStart, kEnd, next, kok := scanSimpleJSONString(raw, i)
		if !kok {
			return piFrameUnknown, "", false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return piFrameUnknown, "", false
		}
		i = skipJSONWS(raw, i+1)
		switch string(raw[kStart:kEnd]) {
		case "type":
			vStart, vEnd, vnext, vok := scanSimpleJSONString(raw, i)
			if !vok {
				return piFrameUnknown, "", false
			}
			switch string(raw[vStart:vEnd]) {
			case "response":
				return piFrameResponse, "", true
			case "message_update":
				isMessageUpdate = true
			default:
				return piFrameUnknown, "", false
			}
			i = vnext
		case "assistantMessageEvent":
			if hasEv || i >= len(raw) || raw[i] != '{' {
				return piFrameUnknown, "", false
			}
			hasEv = true
			i = skipJSONWS(raw, i+1)
			for i < len(raw) && raw[i] != '}' {
				ekStart, ekEnd, enext, eok := scanSimpleJSONString(raw, i)
				if !eok {
					return piFrameUnknown, "", false
				}
				i = skipJSONWS(raw, enext)
				if i >= len(raw) || raw[i] != ':' {
					return piFrameUnknown, "", false
				}
				i = skipJSONWS(raw, i+1)
				switch string(raw[ekStart:ekEnd]) {
				case "type":
					vStart, vEnd, vnext, vok := scanSimpleJSONString(raw, i)
					if !vok {
						return piFrameUnknown, "", false
					}
					switch string(raw[vStart:vEnd]) {
					case "text_delta":
						evKind = piFrameTextDelta
					case "thinking_delta":
						evKind = piFrameThinkingDelta
					default:
						evKind = piFrameOtherMessageUpdate
					}
					i = vnext
				case "delta":
					if i < len(raw) && raw[i] == '"' {
						s, vnext, vok := readFastJSONString(raw, i)
						if !vok {
							return piFrameUnknown, "", false
						}
						delta = s
						i = vnext
					} else {
						var sok bool
						i, sok = skipJSONValue(raw, i, 0)
						if !sok {
							return piFrameUnknown, "", false
						}
					}
				default:
					var sok bool
					i, sok = skipJSONValue(raw, i, 0)
					if !sok {
						return piFrameUnknown, "", false
					}
				}
				i = skipJSONWS(raw, i)
				if i < len(raw) && raw[i] == ',' {
					i = skipJSONWS(raw, i+1)
					if i >= len(raw) || raw[i] == '}' {
						return piFrameUnknown, "", false
					}
				} else if i >= len(raw) || raw[i] != '}' {
					return piFrameUnknown, "", false
				}
			}
			if i >= len(raw) || raw[i] != '}' {
				return piFrameUnknown, "", false
			}
			i++
		default:
			var sok bool
			i, sok = skipJSONValue(raw, i, 0)
			if !sok {
				return piFrameUnknown, "", false
			}
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return piFrameUnknown, "", false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return piFrameUnknown, "", false
		}
	}
	if i >= len(raw) || raw[i] != '}' || skipJSONWS(raw, i+1) != len(raw) || !isMessageUpdate {
		return piFrameUnknown, "", false
	}
	if !hasEv || evKind == piFrameUnknown {
		return piFrameOtherMessageUpdate, "", true
	}
	return evKind, delta, true
}
