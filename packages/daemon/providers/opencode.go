//go:build !js

package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// OpenCodeProvider runs OpenCode 2 through `opencode acp`, and OpenCode 1 through a persistent `opencode serve` HTTP+SSE runtime (or an external OPENCODE_SERVER_URL) with live permission/question handling, falling back to `opencode run --format json` when serve is unavailable. An OpenCode 1 turn with MCP servers gets a server of its own, because the shared one would expose one agent's servers and credentials to every other agent.
type OpenCodeProvider struct {
	conf    protocol.ProviderUserConf
	mu      sync.Mutex
	srvCmd  *exec.Cmd
	srvURL  string
	httpCli *http.Client
	// serves holds every running `opencode serve` this provider started (the shared server and temporary probe servers), each with a channel closed once it was reaped.
	serves map[*exec.Cmd]chan struct{}
	// srvUsers counts the turns, rewinds, compactions, and probes currently using the shared server.
	srvUsers int
	// closed is set once the owning registry was closed or retired; no new server starts afterwards.
	closed bool
	// acp runs OpenCode 2.
	acp *ACPProvider
	// majors caches the major version of each launched binary.
	majors map[string]int
}

func NewOpenCodeProvider(conf protocol.ProviderUserConf) *OpenCodeProvider {
	return &OpenCodeProvider{
		conf:    conf,
		httpCli: &http.Client{Timeout: 30 * time.Second},
		serves:  make(map[*exec.Cmd]chan struct{}),
		acp:     newOpenCodeACP(conf),
		majors:  make(map[string]int),
	}
}

// errOpenCodeClosed reports a server request after the provider's registry stopped its helpers.
var errOpenCodeClosed = errors.New("opencode provider is shut down")

// openCodeServeStopTimeout bounds how long stopping waits for a killed `opencode serve` to be reaped.
const openCodeServeStopTimeout = 5 * time.Second

// stopHelpers stops the `opencode serve` processes this provider started. With force (daemon shutdown) every server is killed now; otherwise (registry replaced) the shared server stops once no turn uses it, and temporary probe servers stop when their probe releases them. Either way no new server starts afterwards.
func (o *OpenCodeProvider) stopHelpers(force bool) {
	o.mu.Lock()
	o.closed = true
	var stop []chan struct{}
	for cmd, done := range o.serves {
		if force || (cmd == o.srvCmd && o.srvUsers == 0) {
			killProcessGroup(cmd)
			stop = append(stop, done)
		}
	}
	o.mu.Unlock()
	waitServes(stop)
}

func waitServes(done []chan struct{}) {
	deadline := time.After(openCodeServeStopTimeout)
	for _, d := range done {
		select {
		case <-d:
		case <-deadline:
			return
		}
	}
}

// releaseShared ends one use of the shared server and stops it when the provider was retired and this was the last use.
func (o *OpenCodeProvider) releaseShared() {
	o.mu.Lock()
	o.srvUsers--
	var done chan struct{}
	if o.closed && o.srvUsers == 0 && o.srvCmd != nil {
		killProcessGroup(o.srvCmd)
		done = o.serves[o.srvCmd]
	}
	o.mu.Unlock()
	if done != nil {
		waitServes([]chan struct{}{done})
	}
}

// sharedRunningLocked reports whether the shared server is up; o.mu must be held.
func (o *OpenCodeProvider) sharedRunningLocked() bool {
	if o.srvURL == "" || o.srvCmd == nil {
		return false
	}
	_, running := o.serves[o.srvCmd]
	return running
}

func (o *OpenCodeProvider) ID() string { return "opencode" }

func (o *OpenCodeProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
		SupportsRewindConversation: true,
		SupportsRewindBoth:         true,
		SupportsCompaction:         true,
	}
}

func (o *OpenCodeProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(o.conf.BinaryPath, "opencode")
	status := protocol.ProviderStatusUnavailable
	if ok || strings.TrimSpace(os.Getenv("OPENCODE_SERVER_URL")) != "" {
		status = protocol.ProviderStatusReady
	}
	return protocol.ProviderSnapshotEntry{
		Provider:       "opencode",
		Label:          "OpenCode",
		Description:    "OpenCode coding agent (persistent serve HTTP/SSE + CLI fallback)",
		DocsURL:        "https://opencode.ai",
		InstallCommand: "curl -fsSL https://opencode.ai/install | bash",
		Source:         "builtin",
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        probeBinaryVersion(ctx, bin),
		FetchedAt:      nowISO(),
		DefaultModeID:  "build",
		Modes: []protocol.AgentMode{
			{ID: "build", Label: "Build", Description: "Full coding and editing access"},
			{ID: "plan", Label: "Plan", Description: "Read-only exploration and planning"},
			autoMode,
		},
		Models: []protocol.AgentModelDefinition{
			{Provider: "opencode", ID: "default", Label: "Configured Default", IsDefault: true, IsSelectable: true},
			{Provider: "opencode", ID: "anthropic/claude-sonnet-4-6", Label: "Claude Sonnet 4.6", IsSelectable: true},
			{Provider: "opencode", ID: "openai/gpt-5", Label: "GPT-5", IsSelectable: true},
		},
	}
}

func (o *OpenCodeProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	v2 := o.isV2(ctx, req.Launch)
	if v2 && !openCodeForcedCLI() {
		req.Launch = openCodeACPLaunch(req.Launch)
		return o.acp.RunTurn(ctx, req, sink)
	}
	launch, own, err := openCodeTurnLaunch(req)
	if err != nil {
		sink.OnNotice("warning", "OpenCode runs without this agent's MCP servers: "+err.Error())
	}
	// 1. Prefer external OPENCODE_SERVER_URL or managed `opencode serve` persistent server. A turn with plugin launch env or wrap gets its own CLI process instead of the shared server.
	if !openCodeForcedCLI() && !usesPluginLaunch(req) {
		acquire := o.ensureServer
		if own && externalOpenCodeURL(req.Launch) == "" {
			acquire = o.startOwnServer
		} else if own && req.Resume == nil {
			sink.OnNotice("warning", "OpenCode runs on the external server in OPENCODE_SERVER_URL, so this agent's MCP servers are not available to it")
		}
		if baseURL, release, err := acquire(ctx, launch); err == nil && baseURL != "" {
			res, fallback, err := o.runServeTurn(ctx, baseURL, req, sink)
			release()
			if !fallback {
				return res, err
			}
		}
	}

	bin, prefix, ok := req.Launch.resolve(o.conf.BinaryPath, "opencode")
	if !ok {
		return TurnResult{}, errors.New("opencode CLI not found on PATH; install OpenCode or choose another provider")
	}
	req.Launch = launch
	return o.runCLITurn(ctx, bin, prefix, v2, req, sink)
}

// ensureServer returns the shared `opencode serve` (starting it when needed) or an external server, with a release the caller runs once it no longer uses the server.
func (o *OpenCodeProvider) ensureServer(ctx context.Context, launch LaunchOverride) (string, func(), error) {
	if ext := externalOpenCodeURL(launch); ext != "" {
		return ext, func() {}, nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return "", nil, errOpenCodeClosed
	}
	if !o.sharedRunningLocked() {
		cmd, baseURL, err := o.spawnServe(ctx, launch)
		if err != nil {
			return "", nil, err
		}
		o.trackServeLocked(cmd)
		o.srvCmd = cmd
		o.srvURL = baseURL
	}
	o.srvUsers++
	return o.srvURL, o.releaseShared, nil
}

func externalOpenCodeURL(launch LaunchOverride) string {
	if ext := strings.TrimSpace(launch.Env["OPENCODE_SERVER_URL"]); ext != "" {
		return strings.TrimRight(ext, "/")
	}
	if ext := strings.TrimSpace(os.Getenv("OPENCODE_SERVER_URL")); ext != "" {
		return strings.TrimRight(ext, "/")
	}
	return ""
}

// probeServer returns a server for a catalog or command query: an external or already running server when there is one, otherwise a temporary `opencode serve` that release stops.
func (o *OpenCodeProvider) probeServer(ctx context.Context, launch LaunchOverride) (baseURL string, release func(), err error) {
	if ext := externalOpenCodeURL(launch); ext != "" {
		return ext, func() {}, nil
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return "", nil, errOpenCodeClosed
	}
	if o.sharedRunningLocked() {
		o.srvUsers++
		u := o.srvURL
		o.mu.Unlock()
		return u, o.releaseShared, nil
	}
	o.mu.Unlock()
	return o.startOwnServer(ctx, launch)
}

// startOwnServer starts an `opencode serve` for a single caller, which release stops.
func (o *OpenCodeProvider) startOwnServer(ctx context.Context, launch LaunchOverride) (baseURL string, release func(), err error) {
	cmd, u, err := o.spawnServe(ctx, launch)
	if err != nil {
		return "", nil, err
	}
	o.mu.Lock()
	done := o.trackServeLocked(cmd)
	closed := o.closed
	o.mu.Unlock()
	stop := func() {
		killProcessGroup(cmd)
		waitServes([]chan struct{}{done})
	}
	if closed {
		stop()
		return "", nil, errOpenCodeClosed
	}
	return u, stop, nil
}

// trackServeLocked records a started `opencode serve` and reaps it in the background, forgetting it (and the shared server slot it held) once it exited; o.mu must be held.
func (o *OpenCodeProvider) trackServeLocked(cmd *exec.Cmd) chan struct{} {
	done := make(chan struct{})
	o.serves[cmd] = done
	go func() {
		_ = cmd.Wait()
		o.mu.Lock()
		delete(o.serves, cmd)
		if o.srvCmd == cmd {
			o.srvCmd = nil
			o.srvURL = ""
		}
		o.mu.Unlock()
		close(done)
	}()
	return done
}

// spawnServe starts `opencode serve` on a free loopback port and waits until it listens.
func (o *OpenCodeProvider) spawnServe(ctx context.Context, launch LaunchOverride) (*exec.Cmd, string, error) {
	bin, prefix, ok := launch.resolve(o.conf.BinaryPath, "opencode")
	if !ok {
		return nil, "", errors.New("opencode binary not found")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	cmd := exec.Command(bin, append(prefix, "serve", "--port", fmt.Sprintf("%d", port))...)
	launch.apply(cmd)
	// The server runs in its own process group so stopping it also stops whatever it spawned (language servers, MCP servers, a package runner's child); WaitDelay keeps reaping from blocking on a descendant that still holds the output pipe.
	isolateProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", err
	}
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}

	readyCh := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := strings.ToLower(sc.Text())
			if strings.Contains(line, "listening on") || strings.Contains(line, fmt.Sprintf(":%d", port)) {
				select {
				case readyCh <- true:
				default:
				}
			}
		}
		select {
		case readyCh <- false:
		default:
		}
	}()

	waitCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	select {
	case ok := <-readyCh:
		if !ok {
			killProcessGroup(cmd)
			_ = cmd.Wait()
			return nil, "", errors.New("opencode serve exited during startup")
		}
	case <-waitCtx.Done():
		killProcessGroup(cmd)
		_ = cmd.Wait()
		return nil, "", errors.New("opencode serve startup timeout")
	}
	return cmd, baseURL, nil
}

// runServeTurn runs a turn against an OpenCode HTTP+SSE server, handling real-time
// deltas, tool invocations, interactive permissions, and question replies.
func (o *OpenCodeProvider) runServeTurn(ctx context.Context, baseURL string, req TurnRequest, sink EventSink) (TurnResult, bool, error) {
	dirQuery := ""
	if req.Cwd != "" {
		dirQuery = "?directory=" + url.QueryEscape(req.Cwd)
	}

	// 1. Acquire or create session.
	sessionID := ""
	if req.Resume != nil && req.Resume.SessionID != "" {
		sessionID = req.Resume.SessionID
	} else {
		body, _ := json.Marshal(map[string]any{"title": "Kaji session"})
		httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/session"+dirQuery, bytes.NewReader(body))
		httpReq.Header.Set("Content-Type", "application/json")
		resp, err := o.httpCli.Do(httpReq)
		if err != nil {
			return TurnResult{}, true, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return TurnResult{}, true, fmt.Errorf("opencode create session HTTP %d", resp.StatusCode)
		}
		var created struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || created.ID == "" {
			return TurnResult{}, true, errors.New("opencode create session missing id")
		}
		sessionID = created.ID
	}

	result := TurnResult{
		Persistence: &protocol.AgentPersistenceHandle{Provider: "opencode", SessionID: sessionID},
	}

	// 2. Open SSE event stream before sending the prompt so zero events are missed.
	sseCtx, cancelSSE := context.WithCancel(ctx)
	defer cancelSSE()

	sseClient := &http.Client{Timeout: 0}
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, baseURL+"/event"+dirQuery, nil)
	sseReq.Header.Set("Accept", "text/event-stream")
	sseResp, err := sseClient.Do(sseReq)
	if err != nil {
		return result, true, err
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode < 200 || sseResp.StatusCode >= 300 {
		return result, true, fmt.Errorf("opencode SSE HTTP %d", sseResp.StatusCode)
	}

	// 3. Submit prompt asynchronously.
	promptText := appendAttachmentsToPrompt(req.Prompt, req.Attachments)
	promptBody := map[string]any{
		"parts": []map[string]any{{"type": "text", "text": promptText}},
	}
	if req.SystemPrompt != "" {
		promptBody["system"] = req.SystemPrompt
	}
	// Auto runs on OpenCode's default agent; its permission prompts are what auto review decides.
	if req.Mode != "" && req.Mode != "default" && req.Mode != protocol.AgentModeAuto {
		promptBody["agent"] = req.Mode
	}
	if req.Model != "" && req.Model != "default" {
		if parts := strings.SplitN(req.Model, "/", 2); len(parts) == 2 {
			promptBody["model"] = map[string]any{"providerID": parts[0], "modelID": parts[1]}
		}
	}
	if req.ThinkingOption != "" && req.ThinkingOption != opencodeDefaultVariant {
		promptBody["variant"] = req.ThinkingOption
	}
	pb, _ := json.Marshal(promptBody)
	pReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/session/"+url.PathEscape(sessionID)+"/prompt_async"+dirQuery, bytes.NewReader(pb))
	pReq.Header.Set("Content-Type", "application/json")
	pResp, err := o.httpCli.Do(pReq)
	if err != nil {
		return result, false, err
	}
	_, _ = io.Copy(io.Discard, pResp.Body)
	_ = pResp.Body.Close()
	if pResp.StatusCode < 200 || pResp.StatusCode >= 300 {
		return result, false, fmt.Errorf("opencode prompt_async HTTP %d", pResp.StatusCode)
	}

	// 4. Consume SSE events until session becomes idle or errors out.
	seenTextLen := make(map[string]int)
	seenReasonLen := make(map[string]int)
	seenTools := make(map[string]bool)
	// userMessages are the prompts OpenCode reports back in the same stream; their text is not part of the reply.
	userMessages := make(map[string]bool)
	children := newOpenCodeChildTracker(sessionID, req.Cwd, req.Background)

	sc := bufio.NewScanner(sseResp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		rawData := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if rawData == "" || rawData == "[DONE]" {
			continue
		}
		var ev map[string]any
		if json.Unmarshal([]byte(rawData), &ev) != nil {
			continue
		}
		// GlobalEvent wrapper may nest the event under "payload"
		if payload, ok := ev["payload"].(map[string]any); ok {
			ev = payload
		}
		evType := firstString(ev, "type")
		props, _ := ev["properties"].(map[string]any)
		if props == nil {
			props = ev
		}
		if children.handle(evType, props) {
			continue
		}
		// Filter by sessionID when present
		if evSID := firstString(props, "sessionID", "sessionId"); evSID != "" && evSID != sessionID {
			continue
		}

		switch evType {
		case "message.part.updated":
			part, _ := props["part"].(map[string]any)
			if part == nil {
				continue
			}
			if psid := firstString(part, "sessionID"); psid != "" && psid != sessionID {
				continue
			}
			if userMessages[firstString(part, "messageID")] {
				continue
			}
			partID := firstString(part, "id")
			ptype := firstString(part, "type")
			switch ptype {
			case "text":
				if delta := firstString(props, "delta"); delta != "" {
					sink.OnAssistantDelta(delta)
					result.LastText += delta
				} else if full := firstString(part, "text"); len(full) > seenTextLen[partID] {
					delta := full[seenTextLen[partID]:]
					seenTextLen[partID] = len(full)
					sink.OnAssistantDelta(delta)
					result.LastText += delta
				}
			case "reasoning":
				if delta := firstString(props, "delta"); delta != "" {
					sink.OnReasoningDelta(delta)
				} else if full := firstString(part, "text"); len(full) > seenReasonLen[partID] {
					delta := full[seenReasonLen[partID]:]
					seenReasonLen[partID] = len(full)
					sink.OnReasoningDelta(delta)
				}
			case "tool":
				callID := firstString(part, "callID", "id")
				toolName := firstString(part, "tool")
				state, _ := part["state"].(map[string]any)
				var rawInput map[string]any
				var outText, stStr string
				if state != nil {
					rawInput, _ = state["input"].(map[string]any)
					outText, _ = state["output"].(string)
					stStr, _ = state["status"].(string)
				}
				detail := normalizeToolDetail(toolName, rawInput)
				if outText != "" {
					detail.Output = outText
				}
				if detail.Type == protocol.ToolDetailSubAgent && state != nil {
					children.linkTaskTool(callID, state, detail)
				}
				if !seenTools[callID] {
					seenTools[callID] = true
					sink.OnToolCallStart(callID, toolName, detail)
				}
				switch stStr {
				case "completed":
					sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, detail)
				case "error", "failed":
					sink.OnToolCallUpdate(callID, protocol.ToolCallFailed, detail)
				}
			}

		case "message.updated":
			info, _ := props["info"].(map[string]any)
			if info != nil {
				if firstString(info, "role") == "user" {
					userMessages[firstString(info, "id")] = true
				}
				if tokens, ok := info["tokens"].(map[string]any); ok {
					u := protocol.AgentUsage{}
					if v, ok := tokens["input"].(float64); ok {
						u.InputTokens = int(v)
					}
					if v, ok := tokens["output"].(float64); ok {
						u.OutputTokens = int(v)
					}
					if cost, ok := info["cost"].(float64); ok {
						u.TotalCostUSD = cost
					}
					if u.InputTokens > 0 || u.OutputTokens > 0 {
						result.Usage = &u
						sink.OnUsage(u)
					}
				}
			}

		case "permission.asked", "permission.updated":
			permID := firstString(props, "id", "permissionID")
			if permID == "" {
				continue
			}
			permReq := protocol.AgentPermissionRequest{
				ID:          permID,
				AgentID:     req.AgentID,
				ToolName:    firstString(props, "permission", "type", "title"),
				Title:       firstString(props, "title", "permission"),
				Description: firstString(props, "pattern", "description"),
				Input:       props,
				CreatedAt:   time.Now().UTC(),
			}
			go func(pid string, pr protocol.AgentPermissionRequest) {
				var decision protocol.PermissionDecision = protocol.PermissionAllowOnce
				if req.AskPermission != nil {
					if d, err := req.AskPermission(ctx, pr); err == nil {
						decision = d
					} else {
						decision = protocol.PermissionDeny
					}
				}
				replyVal := "reject"
				switch decision {
				case protocol.PermissionAllowAlways:
					replyVal = "always"
				case protocol.PermissionAllowOnce:
					replyVal = "once"
				}
				rb, _ := json.Marshal(map[string]any{"response": replyVal})
				rReq, _ := http.NewRequestWithContext(ctx, http.MethodPost,
					baseURL+"/session/"+url.PathEscape(sessionID)+"/permissions/"+url.PathEscape(pid)+dirQuery,
					bytes.NewReader(rb))
				rReq.Header.Set("Content-Type", "application/json")
				if rResp, err := o.httpCli.Do(rReq); err == nil {
					_, _ = io.Copy(io.Discard, rResp.Body)
					_ = rResp.Body.Close()
				}
			}(permID, permReq)

		case "question.asked":
			qid := firstString(props, "id", "requestID")
			if qid == "" {
				continue
			}
			qReq := protocol.AgentQuestionRequest{
				ID:        qid,
				AgentID:   req.AgentID,
				Kind:      "question",
				Title:     "Question from OpenCode",
				CreatedAt: time.Now().UTC(),
			}
			if rawQs, ok := props["questions"].([]any); ok {
				for _, rawQ := range rawQs {
					qm, ok := rawQ.(map[string]any)
					if !ok {
						continue
					}
					field := protocol.AgentQuestionItem{
						Header:   firstString(qm, "header"),
						Question: firstString(qm, "question"),
					}
					if opts, ok := qm["options"].([]any); ok {
						for _, rawOpt := range opts {
							if om, ok := rawOpt.(map[string]any); ok {
								field.Options = append(field.Options, protocol.AgentQuestionOption{
									Label:       firstString(om, "label"),
									Description: firstString(om, "description"),
								})
							}
						}
					}
					qReq.Questions = append(qReq.Questions, field)
				}
			}
			go func(id string, qr protocol.AgentQuestionRequest) {
				var answers [][]string
				if req.AskQuestion != nil {
					if ans, err := req.AskQuestion(ctx, qr); err == nil && ans.Approved {
						for idx, f := range qr.Questions {
							val := ans.Answers[f.Header]
							if val == "" {
								val = ans.Answers[f.Question]
							}
							if val == "" {
								val = ans.Answers[fmt.Sprintf("q-%d", idx+1)]
							}
							if val == "" {
								val = ans.Feedback
							}
							if val != "" {
								answers = append(answers, []string{val})
							} else {
								answers = append(answers, []string{})
							}
						}
					}
				}
				rb, _ := json.Marshal(map[string]any{"answers": answers})
				rReq, _ := http.NewRequestWithContext(ctx, http.MethodPost,
					baseURL+"/question/"+url.PathEscape(id)+"/reply"+dirQuery,
					bytes.NewReader(rb))
				rReq.Header.Set("Content-Type", "application/json")
				if rResp, err := o.httpCli.Do(rReq); err == nil {
					_, _ = io.Copy(io.Discard, rResp.Body)
					_ = rResp.Body.Close()
				}
			}(qid, qReq)

		case "session.idle":
			children.settleRunning(protocol.ProviderSubagentCompleted)
			return result, false, nil

		case "session.status":
			if st, ok := props["status"].(map[string]any); ok {
				if firstString(st, "type") == "idle" {
					children.settleRunning(protocol.ProviderSubagentCompleted)
					return result, false, nil
				}
			}

		case "session.error":
			msg := firstString(props, "error", "message")
			if errObj, ok := props["error"].(map[string]any); ok {
				msg = firstString(errObj, "message", "name")
			}
			if msg == "" {
				msg = "opencode session error"
			}
			children.settleRunning(protocol.ProviderSubagentFailed)
			return result, false, errors.New(msg)
		}
	}

	if ctx.Err() != nil {
		children.cancelRunning()
		abortCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		aReq, _ := http.NewRequestWithContext(abortCtx, http.MethodPost,
			baseURL+"/session/"+url.PathEscape(sessionID)+"/abort"+dirQuery, nil)
		if aResp, err := o.httpCli.Do(aReq); err == nil {
			_ = aResp.Body.Close()
		}
		cancel()
		return result, false, ctx.Err()
	}
	children.settleRunning(protocol.ProviderSubagentFailed)
	return result, false, nil
}

func (o *OpenCodeProvider) runCLITurn(ctx context.Context, bin string, prefix []string, v2 bool, req TurnRequest, sink EventSink) (TurnResult, error) {
	args := append(prefix, "run", "--format", "json")
	if v2 {
		// Without it OpenCode 2 hands the run to a background service, which does not see this process's environment.
		args = append(args, "--standalone")
	}
	if req.Model != "" && req.Model != "default" {
		args = append(args, "--model", req.Model)
	}
	if req.Resume != nil && req.Resume.SessionID != "" {
		args = append(args, "--session", req.Resume.SessionID)
	}
	if req.Mode == "plan" {
		args = append(args, "--agent", "plan")
	}
	prompt := appendAttachmentsToPrompt(req.Prompt, req.Attachments)
	if req.SystemPrompt != "" {
		prompt = "<system-instructions>\n" + req.SystemPrompt + "\n</system-instructions>\n\n" + prompt
	}
	args = append(args, prompt)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	req.Launch.apply(cmd)
	applyTurnEnv(cmd, req.Env)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf

	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, fmt.Errorf("start opencode: %w", err)
	}
	trackHarness(cmd, req.AgentID)
	defer untrackHarness(cmd)

	var result TurnResult
	seenTools := make(map[string]bool)
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			sink.OnAssistantDelta(line + "\n")
			result.LastText += line + "\n"
			continue
		}
		if sid, _ := ev["sessionID"].(string); sid != "" {
			result.Persistence = &protocol.AgentPersistenceHandle{Provider: "opencode", SessionID: sid}
		} else if sid, _ := ev["session_id"].(string); sid != "" {
			result.Persistence = &protocol.AgentPersistenceHandle{Provider: "opencode", SessionID: sid}
		}
		evType, _ := ev["type"].(string)
		part, _ := ev["part"].(map[string]any)
		switch evType {
		case "text":
			if part != nil {
				if txt, _ := part["text"].(string); txt != "" {
					sink.OnAssistantDelta(txt)
					result.LastText += txt
				}
			} else if txt, _ := ev["text"].(string); txt != "" {
				sink.OnAssistantDelta(txt)
				result.LastText += txt
			}
		case "reasoning":
			if part != nil {
				if txt, _ := part["text"].(string); txt != "" {
					sink.OnReasoningDelta(txt)
				}
			}
		case "tool_use", "tool":
			if part != nil {
				callID, _ := part["callID"].(string)
				toolName, _ := part["tool"].(string)
				if callID == "" {
					callID = toolName
				}
				state, _ := part["state"].(map[string]any)
				var rawInput map[string]any
				var outText, stStr string
				if state != nil {
					rawInput, _ = state["input"].(map[string]any)
					outText, _ = state["output"].(string)
					stStr, _ = state["status"].(string)
				}
				detail := normalizeToolDetail(toolName, rawInput)
				if outText != "" {
					detail.Output = outText
				}
				if !seenTools[callID] {
					seenTools[callID] = true
					sink.OnToolCallStart(callID, toolName, detail)
				}
				switch stStr {
				case "completed":
					sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, detail)
				case "error", "failed":
					sink.OnToolCallUpdate(callID, protocol.ToolCallFailed, detail)
				}
			}
		case "step_finish":
			if part != nil {
				if tokens, ok := part["tokens"].(map[string]any); ok {
					u := protocol.AgentUsage{}
					if v, ok := tokens["input"].(float64); ok {
						u.InputTokens = int(v)
					}
					if v, ok := tokens["output"].(float64); ok {
						u.OutputTokens = int(v)
					}
					if cost, ok := part["cost"].(float64); ok {
						u.TotalCostUSD = cost
					}
					result.Usage = &u
					sink.OnUsage(u)
				}
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, fmt.Errorf("opencode: %s", msg)
	}
	return result, nil
}

func (o *OpenCodeProvider) ListSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil
	}
	root := filepath.Join(home, ".local", "share", "opencode", "storage", "session")
	var out []protocol.ProviderSessionSummary
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var meta struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Directory string `json:"directory"`
			Time      struct {
				Updated int64 `json:"updated"`
			} `json:"time"`
		}
		if json.Unmarshal(b, &meta) != nil || meta.ID == "" {
			return nil
		}
		if cwd != "" && meta.Directory != "" && filepath.Clean(meta.Directory) != filepath.Clean(cwd) {
			return nil
		}
		title := strings.TrimSpace(meta.Title)
		if title == "" {
			title = "OpenCode session " + meta.ID[:min(8, len(meta.ID))]
		}
		ts := time.Now().UTC()
		if meta.Time.Updated > 0 {
			ts = time.UnixMilli(meta.Time.Updated).UTC()
		}
		out = append(out, protocol.ProviderSessionSummary{
			Provider:  "opencode",
			SessionID: meta.ID,
			Cwd:       meta.Directory,
			Title:     title,
			UpdatedAt: ts,
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if len(out) > 25 {
		out = out[:25]
	}
	return out, nil
}
