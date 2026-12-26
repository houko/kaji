//go:build !js

package providers

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ACPProviderSpec configures an ACP (Agent Client Protocol) JSON-RPC 2.0 or streaming CLI provider.
type ACPProviderSpec struct {
	ID             string
	Label          string
	Description    string
	Command        string
	Args           []string
	Env            map[string]string
	DocsURL        string
	InstallCommand string
	Source         string
	Models         []protocol.AgentModelDefinition
	// ForceJSONRPC selects ACP JSON-RPC regardless of argv (plugin-registered ACP providers).
	ForceJSONRPC bool
	// Vendor names the agent whose own tool calls and notifications Kaji translates (see acpVendors); empty keeps the generic mapping. It is a name rather than functions because worker processes build the provider from this spec.
	Vendor string
	// AuthMethod is the ACP authentication method requested after the handshake, for an agent whose credentials come with its launch; empty leaves the agent to its own sign-in.
	AuthMethod string
}

// ACPProvider runs an Agent Client Protocol (JSON-RPC 2.0 over stdio) coding agent subprocess,
// falling back to line-streaming CLI mode when the provider is not configured for ACP/RPC.
type ACPProvider struct {
	spec          ACPProviderSpec
	conf          protocol.ProviderUserConf
	vendor        acpVendor
	defaultModels []protocol.AgentModelDefinition

	cmdMu        sync.Mutex
	lastCommands []protocol.SlashCommand
}

func NewACPProvider(spec ACPProviderSpec, conf protocol.ProviderUserConf) *ACPProvider {
	if spec.Source == "" {
		spec.Source = "builtin"
	}
	defaultModels := spec.Models
	if len(defaultModels) == 0 {
		defaultModels = []protocol.AgentModelDefinition{
			{Provider: spec.ID, ID: "default", Label: "Default", IsDefault: true, IsSelectable: true},
		}
	}
	return &ACPProvider{spec: spec, conf: conf, vendor: acpVendors[spec.Vendor], defaultModels: defaultModels}
}

func (p *ACPProvider) ID() string { return p.spec.ID }

func (p *ACPProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
	}
}

func (p *ACPProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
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
		Source:         p.spec.Source,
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

// launch resolves the executable, arguments and environment for one run, applying a profile command (which replaces the spec command and args) and profile environment.
func (p *ACPProvider) launch(l LaunchOverride) (bin string, args []string, env []string, ok bool) {
	if len(l.Command) > 0 {
		bin, args, ok = l.resolve("", "")
	} else {
		bin, ok = lookupBinary(p.conf.BinaryPath, p.spec.Command)
		args = append([]string(nil), p.spec.Args...)
	}
	extra := make(map[string]string, len(p.spec.Env))
	for k, v := range p.spec.Env {
		extra[k] = v
	}
	env = LaunchOverride{Env: l.Env, ShimDir: l.ShimDir}.environ(extra)
	return bin, args, env, ok
}

func (p *ACPProvider) usesJSONRPC() bool {
	if p.spec.ForceJSONRPC {
		return true
	}
	return acpArgsUseJSONRPC(p.spec.Args)
}

func acpArgsUseJSONRPC(args []string) bool {
	for _, a := range args {
		low := strings.ToLower(a)
		if strings.Contains(low, "acp") || low == "rpc" || strings.Contains(low, "stdio") {
			return true
		}
	}
	return false
}

func (p *ACPProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, args, env, ok := p.launch(req.Launch)
	if !ok {
		return TurnResult{}, fmt.Errorf("%s CLI (%s) not found on PATH", p.spec.Label, p.spec.Command)
	}
	if acpArgsUseJSONRPC(args) || len(req.Launch.Command) > 0 {
		return p.runACPTurn(ctx, bin, args, env, req, sink)
	}
	return p.runStreamingCLITurn(ctx, bin, args, env, req, sink)
}

func (p *ACPProvider) runACPTurn(ctx context.Context, bin string, args, env []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	cmd, end := harnessCommand(ctx, bin, args...)
	defer end()
	cmd.Dir = req.Cwd
	cmd.Env = env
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
		return TurnResult{}, err
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var (
		result    TurnResult
		lastText  strings.Builder
		seenTools = make(map[string]bool)
		stateMu   sync.Mutex
		state     acpSessionState
		usage     protocol.SessionUsage
		toolCalls = make(map[string]*ACPToolCall)
		mcpNames  = sortedKeys(req.McpServers)
		terminals = newACPTerminals(req.Cwd, env)
		// replaying is set while an earlier session is reopened: session/load streams the whole history again, which is not output of this turn.
		replaying atomic.Bool
	)
	defer terminals.closeAll()

	// Only trust capabilities from this process, never a different session's cached catalog.
	swarm := p.spec.ID == "antigravity" && strings.HasPrefix(req.Prompt, "/swarm ")
	var ready chan struct{}
	var onCommands func([]protocol.SlashCommand)
	if swarm {
		ready = make(chan struct{}, 1)
		onCommands = func(cmds []protocol.SlashCommand) {
			for _, cmd := range cmds {
				if cmd.Name == "/swarm" {
					select {
					case ready <- struct{}{}:
					default:
					}
					return
				}
			}
		}
	}
	// Notifications are handled in arrival order on the read goroutine; requests that wait on the user or on disk reply from their own goroutine.
	conn := stdiorpc.New(stdin, stdout, stdiorpc.Options{Name: "acp", Handle: func(r *stdiorpc.Request) {
		switch r.Method {
		case "session/update":
			p.handleACPSessionNotification(r.Params, sink, &lastText, seenTools, toolCalls, mcpNames, &stateMu, &state, &usage, replaying.Load(), onCommands)
		case "session/request_permission":
			go p.handleACPPermission(ctx, r, req, sink)
		case "fs/read_text_file":
			go p.handleACPReadTextFile(r, req.Cwd, req.ExtraDirs...)
		case "fs/write_text_file":
			go p.handleACPWriteTextFile(r, req.Cwd, req.ExtraDirs...)
		case "terminal/create", "terminal/output", "terminal/wait_for_exit", "terminal/kill", "terminal/release":
			go terminals.handle(r.Method, r.Params, r.Reply)
		default:
			if r.Notif && p.vendor.notification != nil && p.vendor.notification(r.Method, r.Params, sink) {
				return
			}
			_ = r.Reply(nil, stdiorpc.MethodNotFound("method not supported: "+r.Method))
		}
	}})
	call := func(method string, params any) (json.RawMessage, error) {
		return conn.Call(ctx, method, params)
	}
	exitError := func(err error) error {
		return harnessExitError(ctx, p.spec.Label, err, cmd, conn.Drained(), &stderrBuf)
	}
	// stop ends the turn's process after a failed handshake: the read loop drains before Wait closes stdout.
	stop := func() {
		_ = conn.Close()
		_ = cmd.Process.Kill()
		<-conn.Drained()
		_ = cmd.Wait()
	}

	// 1. Initialize ACP handshake
	initRaw, err := call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": acpClientCapabilities(req.Options),
		"clientInfo":         map[string]any{"name": "kaji", "version": "0.1.0"},
	})
	if err != nil {
		// A launcher that gave up before the agent started (EveryAPI signed out) says why on stderr only.
		err = exitError(err)
		stop()
		return result, err
	}

	if p.spec.AuthMethod != "" {
		if _, err := call("authenticate", map[string]any{"methodId": p.spec.AuthMethod}); err != nil {
			err = exitError(err)
			stop()
			return result, err
		}
	}

	mcpList := buildACPMcpServers(req.McpServers)
	if v, set := optionBool(req.Options, "supportsMcpServers"); set && !v {
		mcpList = []any{}
	}

	inFolders := func(params map[string]any) map[string]any {
		if len(req.ExtraDirs) > 0 && acpTakesDirectories(initRaw) {
			params["additionalDirectories"] = req.ExtraDirs
		}
		return params
	}

	// 2. Open or resume ACP session
	providerSessionID := ""
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		var refused error
		replaying.Store(true)
		for _, method := range acpResumeMethods(initRaw) {
			raw, err := call(method, inFolders(map[string]any{
				"sessionId":  req.Resume.ProviderSessionID,
				"cwd":        req.Cwd,
				"mcpServers": mcpList,
			}))
			if err != nil {
				if !acpUnknownMethod(err) {
					refused = err
				}
				continue
			}
			providerSessionID = req.Resume.ProviderSessionID
			stateMu.Lock()
			state = parseACPSessionState(p.spec.ID, raw)
			stateMu.Unlock()
			break
		}
		replaying.Store(false)
		// An agent that cannot reopen sessions at all starts a new one below.
		if providerSessionID == "" && refused != nil && acpCanReload(initRaw) {
			err := exitError(refused)
			stop()
			if acpLostSession(refused) {
				err = &SessionLostError{Message: refused.Error()}
			}
			return result, err
		}
	}
	if providerSessionID == "" {
		raw, err := call("session/new", inFolders(map[string]any{
			"cwd":        req.Cwd,
			"mcpServers": mcpList,
		}))
		if err != nil {
			err = exitError(err)
			stop()
			return result, err
		}
		var newResp struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(raw, &newResp)
		providerSessionID = newResp.SessionID
		stateMu.Lock()
		state = parseACPSessionState(p.spec.ID, raw)
		stateMu.Unlock()
	}
	if providerSessionID != "" {
		result.Persistence = &protocol.SessionPersistenceHandle{Provider: p.spec.ID, ProviderSessionID: providerSessionID}
	}

	// Apply mode, model and thinking level through the session's own modes, models and config options.
	if providerSessionID != "" {
		stateMu.Lock()
		snapshot := state
		stateMu.Unlock()
		for _, step := range acpSelectionCalls(&snapshot, providerSessionID, req) {
			raw, err := call(step.method, step.params)
			if err != nil {
				if !step.bestEffort {
					sink.OnNotice("warning", fmt.Sprintf("%s: %s", p.spec.Label, err.Error()))
				}
				continue
			}
			if step.method == "session/set_config_option" {
				stateMu.Lock()
				state.applyConfigOptions(raw)
				stateMu.Unlock()
			}
		}
	}

	// 3. Send prompt turn with system prompt & attachments
	if swarm {
		select {
		case <-ready:
		case <-ctx.Done():
			stop()
			return result, ctx.Err()
		case <-time.After(8 * time.Second):
			stop()
			return result, errors.New("Antigravity did not advertise /swarm. Check agy version and account access")
		}
	}
	promptReq := req
	if swarm && req.SystemPrompt != "" {
		// AGY parses slash commands at the start of the first text block.
		promptReq.Prompt = "/swarm " + acpSystemInstructions(req.SystemPrompt) + "\n" + strings.TrimPrefix(req.Prompt, "/swarm ")
		promptReq.SystemPrompt = ""
	}
	promptBlocks := buildACPPromptBlocks(promptReq)
	promptParams := map[string]any{
		"sessionId": providerSessionID,
		"prompt":    promptBlocks,
	}
	if err := ctx.Err(); err != nil {
		stop()
		return result, err
	}
	// A stopped turn is canceled over the protocol: the agent ends what it runs and then answers the prompt, or it is killed.
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.Notify("session/cancel", map[string]any{"sessionId": providerSessionID})
	})
	promptRaw, promptErr := conn.Call(context.WithoutCancel(ctx), "session/prompt", promptParams)
	stopCancel()
	if promptErr == nil {
		if u := parseACPPromptUsage(promptRaw); u != nil {
			stateMu.Lock()
			usage.InputTokens, usage.OutputTokens, usage.CachedInputTokens = u.InputTokens, u.OutputTokens, u.CachedInputTokens
			merged := usage
			stateMu.Unlock()
			result.Usage = &merged
			sink.OnUsage(merged)
		}
	}
	if ctx.Err() != nil {
		promptErr = ctx.Err()
	} else if promptErr == nil {
		promptErr = acpStopError(p.spec.Label, promptRaw)
	}
	promptErr = exitError(promptErr)
	_ = conn.Close()
	// The turn is over: an agent or a command it left behind that keeps the output open must not hold it up.
	lingered := time.AfterFunc(harnessExitGrace, end)
	<-conn.Drained()
	result.LastText = lastText.String()
	waitErr := waitHarness(cmd)
	if promptErr != nil {
		return result, promptErr
	}
	if lingered.Stop() && waitErr != nil && ctx.Err() == nil {
		if msg := strings.TrimSpace(stderrBuf.String()); msg != "" {
			return result, errors.New(msg)
		}
		return result, waitErr
	}
	return result, nil
}

const (
	acpChunkNone uint8 = iota
	acpChunkMessage
	acpChunkThought
)

// fastExtractACPTextChunk parses common streaming agent_message_chunk / agent_thought_chunk notifications
// directly from JSON bytes without reflection or intermediate allocations, returning ok=false on any
// non-trivial JSON shape (such as \uXXXX escapes, non-string fields, or other update kinds) so the caller
// falls back to encoding/json.
func fastExtractACPTextChunk(raw []byte) (uint8, string, bool) {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return acpChunkNone, "", false
	}
	i = skipJSONWS(raw, i+1)
	var (
		kind    uint8
		text    string
		hasText bool
		seenUpd bool
	)
	for i < len(raw) && raw[i] != '}' {
		kStart, kEnd, next, ok := scanSimpleJSONString(raw, i)
		if !ok {
			return acpChunkNone, "", false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return acpChunkNone, "", false
		}
		i = skipJSONWS(raw, i+1)
		key := raw[kStart:kEnd]
		if string(key) == "update" {
			if seenUpd || i >= len(raw) || raw[i] != '{' {
				return acpChunkNone, "", false
			}
			seenUpd = true
			i = skipJSONWS(raw, i+1)
			for i < len(raw) && raw[i] != '}' {
				ukStart, ukEnd, unext, uok := scanSimpleJSONString(raw, i)
				if !uok {
					return acpChunkNone, "", false
				}
				i = skipJSONWS(raw, unext)
				if i >= len(raw) || raw[i] != ':' {
					return acpChunkNone, "", false
				}
				i = skipJSONWS(raw, i+1)
				ukey := raw[ukStart:ukEnd]
				switch string(ukey) {
				case "sessionUpdate":
					vStart, vEnd, vnext, vok := scanSimpleJSONString(raw, i)
					if !vok {
						return acpChunkNone, "", false
					}
					switch string(raw[vStart:vEnd]) {
					case "agent_message_chunk":
						kind = acpChunkMessage
					case "agent_thought_chunk":
						kind = acpChunkThought
					default:
						return acpChunkNone, "", false
					}
					i = vnext
				case "content":
					if i >= len(raw) || raw[i] != '{' {
						return acpChunkNone, "", false
					}
					i = skipJSONWS(raw, i+1)
					for i < len(raw) && raw[i] != '}' {
						ckStart, ckEnd, cnext, cok := scanSimpleJSONString(raw, i)
						if !cok {
							return acpChunkNone, "", false
						}
						i = skipJSONWS(raw, cnext)
						if i >= len(raw) || raw[i] != ':' {
							return acpChunkNone, "", false
						}
						i = skipJSONWS(raw, i+1)
						ckey := raw[ckStart:ckEnd]
						if string(ckey) == "text" {
							t, tnext, tok := readFastJSONString(raw, i)
							if !tok {
								return acpChunkNone, "", false
							}
							text = t
							hasText = true
							i = tnext
						} else if string(ckey) == "type" {
							_, _, tnext, tok := scanSimpleJSONString(raw, i)
							if !tok {
								return acpChunkNone, "", false
							}
							i = tnext
						} else {
							return acpChunkNone, "", false
						}
						i = skipJSONWS(raw, i)
						if i < len(raw) && raw[i] == ',' {
							i = skipJSONWS(raw, i+1)
							if i >= len(raw) || raw[i] == '}' {
								return acpChunkNone, "", false
							}
						} else if i >= len(raw) || raw[i] != '}' {
							return acpChunkNone, "", false
						}
					}
					if i >= len(raw) || raw[i] != '}' {
						return acpChunkNone, "", false
					}
					i++
				default:
					return acpChunkNone, "", false
				}
				i = skipJSONWS(raw, i)
				if i < len(raw) && raw[i] == ',' {
					i = skipJSONWS(raw, i+1)
					if i >= len(raw) || raw[i] == '}' {
						return acpChunkNone, "", false
					}
				} else if i >= len(raw) || raw[i] != '}' {
					return acpChunkNone, "", false
				}
			}
			if i >= len(raw) || raw[i] != '}' {
				return acpChunkNone, "", false
			}
			i++
		} else if string(key) == "sessionId" {
			_, _, vnext, vok := scanSimpleJSONString(raw, i)
			if !vok {
				return acpChunkNone, "", false
			}
			i = vnext
		} else {
			return acpChunkNone, "", false
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return acpChunkNone, "", false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return acpChunkNone, "", false
		}
	}
	if i >= len(raw) || raw[i] != '}' {
		return acpChunkNone, "", false
	}
	i = skipJSONWS(raw, i+1)
	if i != len(raw) || kind == acpChunkNone || !hasText {
		return acpChunkNone, "", false
	}
	return kind, text, true
}

// writeBuilderString2x appends s to b using 2x capacity growth instead of Go's 1.25x slice growth curve,
// cutting reallocations and copied bytes by ~2x for long streaming replies.
func writeBuilderString2x(b *strings.Builder, s string) {
	if b.Cap()-b.Len() < len(s) {
		if b.Cap() == 0 {
			b.Grow(max(len(s), 512))
		} else {
			b.Grow(len(s))
		}
	}
	b.WriteString(s)
}

func writeBuilderBytes2x(b *strings.Builder, p []byte) {
	if b.Cap()-b.Len() < len(p) {
		if b.Cap() == 0 {
			b.Grow(max(len(p), 512))
		} else {
			b.Grow(len(p))
		}
	}
	b.Write(p)
}

func skipJSONWS(b []byte, i int) int {
	if i >= len(b) || b[i] > ' ' {
		return i
	}
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

const (
	jsonSwarOnes  = 0x0101010101010101
	jsonSwarHigh  = 0x8080808080808080
	jsonSwarCtrl  = 0x2020202020202020
	jsonSwarQuote = 0x2222222222222222
	jsonSwarSlash = 0x5c5c5c5c5c5c5c5c
)

// scanJSONStringClean advances i past bytes that are not '"', '\\', or < 0x20 using 8-byte SWAR checks.
func scanJSONStringClean(b []byte, i int) int {
	n := len(b)
	for i+8 <= n {
		w := binary.LittleEndian.Uint64(b[i : i+8])
		x1 := w ^ jsonSwarQuote
		x2 := w ^ jsonSwarSlash
		mask := ((w - jsonSwarCtrl) &^ w & jsonSwarHigh) |
			((x1 - jsonSwarOnes) &^ x1 & jsonSwarHigh) |
			((x2 - jsonSwarOnes) &^ x2 & jsonSwarHigh)
		if mask != 0 {
			return i + (bits.TrailingZeros64(mask) >> 3)
		}
		i += 8
	}
	return i
}

// scanSimpleJSONString scans a JSON string literal containing no escape sequences or control bytes.
func scanSimpleJSONString(b []byte, i int) (start, end, next int, ok bool) {
	if i >= len(b) || b[i] != '"' {
		return 0, 0, 0, false
	}
	i++
	start = i
	i = scanJSONStringClean(b, i)
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return start, i, i + 1, true
		}
		if c == '\\' || c < 0x20 {
			return 0, 0, 0, false
		}
		i++
	}
	return 0, 0, 0, false
}

// readFastJSONBytes reads a JSON string literal into either a zero-copy sub-slice of b (when unescaped)
// or into *scratch (when single-character escapes are present). Any \uXXXX escape returns ok=false.
func readFastJSONBytes(b []byte, i int, scratch *[]byte) ([]byte, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return nil, 0, false
	}
	i++
	start := i
	i = scanJSONStringClean(b, i)
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return b[start:i], i + 1, true
		}
		if c < 0x20 {
			return nil, 0, false
		}
		if c == '\\' {
			var out []byte
			if scratch != nil {
				out = append((*scratch)[:0], b[start:i]...)
			} else {
				out = make([]byte, 0, i-start+32)
				out = append(out, b[start:i]...)
			}
			for i < len(b) {
				ch := b[i]
				if ch == '"' {
					if scratch != nil {
						*scratch = out
					}
					return out, i + 1, true
				}
				if ch < 0x20 {
					return nil, 0, false
				}
				if ch == '\\' {
					i++
					if i >= len(b) {
						return nil, 0, false
					}
					switch b[i] {
					case '"', '\\', '/':
						out = append(out, b[i])
					case 'n':
						out = append(out, '\n')
					case 'r':
						out = append(out, '\r')
					case 't':
						out = append(out, '\t')
					case 'b':
						out = append(out, '\b')
					case 'f':
						out = append(out, '\f')
					default:
						return nil, 0, false
					}
					i++
					continue
				}
				runStart := i
				i = scanJSONStringClean(b, i)
				if i > runStart {
					out = append(out, b[runStart:i]...)
					continue
				}
				out = append(out, ch)
				i++
			}
			return nil, 0, false
		}
		i++
	}
	return nil, 0, false
}

// readFastJSONString reads a JSON string literal supporting common single-character escapes.
// Any \uXXXX escape falls back to encoding/json.
func readFastJSONString(b []byte, i int) (string, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return "", 0, false
	}
	i++
	start := i
	i = scanJSONStringClean(b, i)
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return string(b[start:i]), i + 1, true
		}
		if c < 0x20 {
			return "", 0, false
		}
		if c == '\\' {
			var stackBuf [256]byte
			out := append(stackBuf[:0], b[start:i]...)
			for i < len(b) {
				ch := b[i]
				if ch == '"' {
					return string(out), i + 1, true
				}
				if ch < 0x20 {
					return "", 0, false
				}
				if ch == '\\' {
					i++
					if i >= len(b) {
						return "", 0, false
					}
					switch b[i] {
					case '"', '\\', '/':
						out = append(out, b[i])
					case 'n':
						out = append(out, '\n')
					case 'r':
						out = append(out, '\r')
					case 't':
						out = append(out, '\t')
					case 'b':
						out = append(out, '\b')
					case 'f':
						out = append(out, '\f')
					default:
						return "", 0, false
					}
					i++
					continue
				}
				runStart := i
				i = scanJSONStringClean(b, i)
				if i > runStart {
					out = append(out, b[runStart:i]...)
					continue
				}
				out = append(out, ch)
				i++
			}
			return "", 0, false
		}
		i++
	}
	return "", 0, false
}

// skipJSONString skips a JSON string starting at b[i] == '"', returning the index after closing '"'.
func skipJSONString(b []byte, i int) (int, bool) {
	i++
	for i < len(b) {
		i = scanJSONStringClean(b, i)
		if i >= len(b) {
			return 0, false
		}
		c := b[i]
		if c == '"' {
			return i + 1, true
		}
		if c < 0x20 {
			return 0, false
		}
		if c == '\\' {
			i += 2
			if i > len(b) {
				return 0, false
			}
			continue
		}
		i++
	}
	return 0, false
}

// skipJSONValue skips one JSON value starting at b[i], returning the index after it.
// Uses an iterative stack for nested objects/arrays to avoid recursion overhead on large payloads.
func skipJSONValue(b []byte, i, depth int) (int, bool) {
	if depth > 16 || i >= len(b) {
		return 0, false
	}
	var stack [18]byte // '}' for object, ']' for array
	sp := 0
	maxSp := 17 - depth

	for {
		if i >= len(b) {
			return 0, false
		}
		switch b[i] {
		case '"':
			var ok bool
			i, ok = skipJSONString(b, i)
			if !ok {
				return 0, false
			}
		case '{':
			if sp >= maxSp {
				return 0, false
			}
			i = skipJSONWS(b, i+1)
			if i >= len(b) {
				return 0, false
			}
			if b[i] == '}' {
				i++
			} else {
				if b[i] != '"' {
					return 0, false
				}
				var ok bool
				i, ok = skipJSONString(b, i)
				if !ok {
					return 0, false
				}
				i = skipJSONWS(b, i)
				if i >= len(b) || b[i] != ':' {
					return 0, false
				}
				i = skipJSONWS(b, i+1)
				stack[sp] = '}'
				sp++
				continue
			}
		case '[':
			if sp >= maxSp {
				return 0, false
			}
			i = skipJSONWS(b, i+1)
			if i >= len(b) {
				return 0, false
			}
			if b[i] == ']' {
				i++
			} else {
				stack[sp] = ']'
				sp++
				continue
			}
		case 't':
			if i+4 <= len(b) && string(b[i:i+4]) == "true" {
				i += 4
			} else {
				return 0, false
			}
		case 'f':
			if i+5 <= len(b) && string(b[i:i+5]) == "false" {
				i += 5
			} else {
				return 0, false
			}
		case 'n':
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				return 0, false
			}
		default:
			start := i
			if b[i] == '-' {
				i++
			}
			digits := 0
			for i < len(b) && b[i] >= '0' && b[i] <= '9' {
				digits++
				i++
			}
			if digits == 0 {
				return 0, false
			}
			if i < len(b) && b[i] == '.' {
				i++
				frac := 0
				for i < len(b) && b[i] >= '0' && b[i] <= '9' {
					frac++
					i++
				}
				if frac == 0 {
					return 0, false
				}
			}
			if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
				i++
				if i < len(b) && (b[i] == '+' || b[i] == '-') {
					i++
				}
				exp := 0
				for i < len(b) && b[i] >= '0' && b[i] <= '9' {
					exp++
					i++
				}
				if exp == 0 {
					return 0, false
				}
			}
			if i == start {
				return 0, false
			}
		}

		// Close any completed containers and advance to the next sibling element/member.
		for {
			if sp == 0 {
				return i, true
			}
			i = skipJSONWS(b, i)
			if i >= len(b) {
				return 0, false
			}
			wantClose := stack[sp-1]
			if b[i] == wantClose {
				i++
				sp--
				continue
			}
			if b[i] != ',' {
				return 0, false
			}
			i = skipJSONWS(b, i+1)
			if wantClose == '}' {
				if i >= len(b) || b[i] != '"' {
					return 0, false
				}
				var ok bool
				i, ok = skipJSONString(b, i)
				if !ok {
					return 0, false
				}
				i = skipJSONWS(b, i)
				if i >= len(b) || b[i] != ':' {
					return 0, false
				}
				i = skipJSONWS(b, i+1)
			}
			break
		}
	}
}

type acpContentText struct {
	Text string
}

func (c *acpContentText) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '{' {
		return nil
	}
	var obj struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b, &obj); err != nil {
		return err
	}
	c.Text = obj.Text
	return nil
}

// fastExtractACPUsageUpdate parses simple {"update":{"sessionUpdate":"usage_update","used":N,"size":M}} notifications
// without reflection or allocations, returning ok=false on any non-trivial shape.
func fastExtractACPUsageUpdate(raw []byte) (used, size float64, ok bool) {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return 0, 0, false
	}
	i = skipJSONWS(raw, i+1)
	var seenKind, seenUsed, seenSize, seenUpd bool
	for i < len(raw) && raw[i] != '}' {
		kStart, kEnd, next, kok := scanSimpleJSONString(raw, i)
		if !kok {
			return 0, 0, false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return 0, 0, false
		}
		i = skipJSONWS(raw, i+1)
		key := raw[kStart:kEnd]
		if string(key) == "update" {
			if seenUpd || i >= len(raw) || raw[i] != '{' {
				return 0, 0, false
			}
			seenUpd = true
			i = skipJSONWS(raw, i+1)
			for i < len(raw) && raw[i] != '}' {
				ukStart, ukEnd, unext, uok := scanSimpleJSONString(raw, i)
				if !uok {
					return 0, 0, false
				}
				i = skipJSONWS(raw, unext)
				if i >= len(raw) || raw[i] != ':' {
					return 0, 0, false
				}
				i = skipJSONWS(raw, i+1)
				ukey := raw[ukStart:ukEnd]
				switch string(ukey) {
				case "sessionUpdate":
					vStart, vEnd, vnext, vok := scanSimpleJSONString(raw, i)
					if !vok || string(raw[vStart:vEnd]) != "usage_update" {
						return 0, 0, false
					}
					seenKind = true
					i = vnext
				case "used":
					v, vnext, vok := scanFastJSONNumber(raw, i)
					if !vok {
						return 0, 0, false
					}
					used = v
					seenUsed = true
					i = vnext
				case "size":
					v, vnext, vok := scanFastJSONNumber(raw, i)
					if !vok {
						return 0, 0, false
					}
					size = v
					seenSize = true
					i = vnext
				default:
					return 0, 0, false
				}
				i = skipJSONWS(raw, i)
				if i < len(raw) && raw[i] == ',' {
					i = skipJSONWS(raw, i+1)
					if i >= len(raw) || raw[i] == '}' {
						return 0, 0, false
					}
				} else if i >= len(raw) || raw[i] != '}' {
					return 0, 0, false
				}
			}
			if i >= len(raw) || raw[i] != '}' {
				return 0, 0, false
			}
			i++
		} else if string(key) == "sessionId" {
			_, _, vnext, vok := scanSimpleJSONString(raw, i)
			if !vok {
				return 0, 0, false
			}
			i = vnext
		} else {
			return 0, 0, false
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return 0, 0, false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return 0, 0, false
		}
	}
	if i >= len(raw) || raw[i] != '}' {
		return 0, 0, false
	}
	i = skipJSONWS(raw, i+1)
	if i != len(raw) || !seenKind || !seenUsed || !seenSize {
		return 0, 0, false
	}
	return used, size, true
}

func scanFastJSONNumber(b []byte, i int) (float64, int, bool) {
	start := i
	if i < len(b) && b[i] == '-' {
		i++
	}
	digits := 0
	isInt := true
	var intVal int64
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		if digits < 15 {
			intVal = intVal*10 + int64(b[i]-'0')
		} else {
			isInt = false
		}
		digits++
		i++
	}
	if digits == 0 {
		return 0, 0, false
	}
	if i < len(b) && (b[i] == '.' || b[i] == 'e' || b[i] == 'E') {
		isInt = false
		for i < len(b) {
			c := b[i]
			if (c >= '0' && c <= '9') || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-' {
				i++
				continue
			}
			break
		}
	}
	if isInt {
		if b[start] == '-' {
			intVal = -intVal
		}
		return float64(intVal), i, true
	}
	v, err := strconv.ParseFloat(string(b[start:i]), 64)
	if err != nil {
		return 0, 0, false
	}
	return v, i, true
}

type acpNotificationUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content"`
	CurrentModeID string          `json:"currentModeId"`
	Title         *string         `json:"title"`
	Used          float64         `json:"used"`
	Size          float64         `json:"size"`
	ToolCallID    string          `json:"toolCallId"`
	Name          string          `json:"name"`
	Kind          string          `json:"kind"`
	Status        string          `json:"status"`
	RawInput      json.RawMessage `json:"rawInput"`
	RawOutput     json.RawMessage `json:"rawOutput"`
	Locations     []struct {
		Path string `json:"path"`
	} `json:"locations"`
	Entries []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"entries"`
}

// fastExtractACPToolCall parses common flat tool_call / tool_call_update notifications without reflection,
// supporting string fields and a flat string-valued rawInput object. Complex shapes return ok=false
// and fall back to encoding/json.
func fastExtractACPToolCall(raw []byte) (u acpNotificationUpdate, titleStr string, rawInputMap map[string]any, rawOutputStr string, hasRawInput, hasRawOutput, ok bool) {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return u, "", nil, "", false, false, false
	}
	i = skipJSONWS(raw, i+1)
	var seenUpd, seenKind bool
	for i < len(raw) && raw[i] != '}' {
		kStart, kEnd, next, kok := scanSimpleJSONString(raw, i)
		if !kok {
			return u, "", nil, "", false, false, false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return u, "", nil, "", false, false, false
		}
		i = skipJSONWS(raw, i+1)
		key := raw[kStart:kEnd]
		if string(key) == "update" {
			if seenUpd || i >= len(raw) || raw[i] != '{' {
				return u, "", nil, "", false, false, false
			}
			seenUpd = true
			i = skipJSONWS(raw, i+1)
			for i < len(raw) && raw[i] != '}' {
				ukStart, ukEnd, unext, uok := scanSimpleJSONString(raw, i)
				if !uok {
					return u, "", nil, "", false, false, false
				}
				i = skipJSONWS(raw, unext)
				if i >= len(raw) || raw[i] != ':' {
					return u, "", nil, "", false, false, false
				}
				i = skipJSONWS(raw, i+1)
				ukey := raw[ukStart:ukEnd]
				switch string(ukey) {
				case "sessionUpdate":
					vStart, vEnd, vnext, vok := scanSimpleJSONString(raw, i)
					if !vok {
						return u, "", nil, "", false, false, false
					}
					sv := string(raw[vStart:vEnd])
					if sv != "tool_call" && sv != "tool_call_update" {
						return u, "", nil, "", false, false, false
					}
					u.SessionUpdate = sv
					seenKind = true
					i = vnext
				case "toolCallId":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return u, "", nil, "", false, false, false
					}
					u.ToolCallID = s
					i = vnext
				case "name":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return u, "", nil, "", false, false, false
					}
					u.Name = s
					i = vnext
				case "title":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return u, "", nil, "", false, false, false
					}
					titleStr = s
					i = vnext
				case "kind":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return u, "", nil, "", false, false, false
					}
					u.Kind = s
					i = vnext
				case "status":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return u, "", nil, "", false, false, false
					}
					u.Status = s
					i = vnext
				case "rawOutput":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return u, "", nil, "", false, false, false
					}
					rawOutputStr = s
					hasRawOutput = true
					i = vnext
				case "rawInput":
					if i >= len(raw) || raw[i] != '{' {
						return u, "", nil, "", false, false, false
					}
					i = skipJSONWS(raw, i+1)
					m := make(map[string]any, 4)
					for i < len(raw) && raw[i] != '}' {
						fk, fnext, fok := readFastJSONString(raw, i)
						if !fok {
							return u, "", nil, "", false, false, false
						}
						i = skipJSONWS(raw, fnext)
						if i >= len(raw) || raw[i] != ':' {
							return u, "", nil, "", false, false, false
						}
						i = skipJSONWS(raw, i+1)
						fv, vnext, vok := readFastJSONString(raw, i)
						if !vok {
							return u, "", nil, "", false, false, false
						}
						m[fk] = fv
						i = skipJSONWS(raw, vnext)
						if i < len(raw) && raw[i] == ',' {
							i = skipJSONWS(raw, i+1)
							if i >= len(raw) || raw[i] == '}' {
								return u, "", nil, "", false, false, false
							}
						} else if i >= len(raw) || raw[i] != '}' {
							return u, "", nil, "", false, false, false
						}
					}
					if i >= len(raw) || raw[i] != '}' {
						return u, "", nil, "", false, false, false
					}
					i++
					rawInputMap = m
					hasRawInput = true
				default:
					return u, "", nil, "", false, false, false
				}
				i = skipJSONWS(raw, i)
				if i < len(raw) && raw[i] == ',' {
					i = skipJSONWS(raw, i+1)
					if i >= len(raw) || raw[i] == '}' {
						return u, "", nil, "", false, false, false
					}
				} else if i >= len(raw) || raw[i] != '}' {
					return u, "", nil, "", false, false, false
				}
			}
			if i >= len(raw) || raw[i] != '}' {
				return u, "", nil, "", false, false, false
			}
			i++
		} else if string(key) == "sessionId" {
			_, _, vnext, vok := scanSimpleJSONString(raw, i)
			if !vok {
				return u, "", nil, "", false, false, false
			}
			i = vnext
		} else {
			return u, "", nil, "", false, false, false
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return u, "", nil, "", false, false, false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return u, "", nil, "", false, false, false
		}
	}
	if i >= len(raw) || raw[i] != '}' {
		return u, "", nil, "", false, false, false
	}
	i = skipJSONWS(raw, i+1)
	if i != len(raw) || !seenKind {
		return u, "", nil, "", false, false, false
	}
	return u, titleStr, rawInputMap, rawOutputStr, hasRawInput, hasRawOutput, true
}

// decodeACPJSONValue decodes raw JSON into string directly when it is a JSON string literal,
// falling back to encoding/json for objects/arrays/numbers.
func decodeACPJSONValue(raw json.RawMessage) any {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) {
		return nil
	}
	if raw[i] == '"' {
		if s, next, ok := readFastJSONString(raw, i); ok && skipJSONWS(raw, next) == len(raw) {
			return s
		}
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v
}

const (
	acpFastNone uint8 = iota
	acpFastMessage
	acpFastThought
	acpFastUsage
	acpFastToolCall
)

type acpFastParsed struct {
	kind         uint8
	text         string
	used         float64
	size         float64
	update       acpNotificationUpdate
	title        string
	rawInputMap  map[string]any
	rawOutputStr string
	hasRawInput  bool
	hasRawOutput bool
}

// fastParseACPNotification parses high-frequency ACP session/update notifications
// (agent_message_chunk, agent_thought_chunk, usage_update, flat tool_call/tool_call_update)
// in a single zero-reflection pass, returning ok=false on any other shape so the caller
// falls back to encoding/json.
func fastParseACPNotification(raw []byte) (res acpFastParsed, ok bool) {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return res, false
	}
	i = skipJSONWS(raw, i+1)
	var (
		seenUpd    bool
		hasContent bool
		hasText    bool
		seenUsed   bool
		seenSize   bool
	)
	for i < len(raw) && raw[i] != '}' {
		kStart, kEnd, next, kok := scanSimpleJSONString(raw, i)
		if !kok {
			return res, false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return res, false
		}
		i = skipJSONWS(raw, i+1)
		key := raw[kStart:kEnd]
		if string(key) == "update" {
			if seenUpd || i >= len(raw) || raw[i] != '{' {
				return res, false
			}
			seenUpd = true
			i = skipJSONWS(raw, i+1)
			for i < len(raw) && raw[i] != '}' {
				ukStart, ukEnd, unext, uok := scanSimpleJSONString(raw, i)
				if !uok {
					return res, false
				}
				i = skipJSONWS(raw, unext)
				if i >= len(raw) || raw[i] != ':' {
					return res, false
				}
				i = skipJSONWS(raw, i+1)
				ukey := raw[ukStart:ukEnd]
				switch string(ukey) {
				case "sessionUpdate":
					vStart, vEnd, vnext, vok := scanSimpleJSONString(raw, i)
					if !vok {
						return res, false
					}
					switch string(raw[vStart:vEnd]) {
					case "agent_message_chunk":
						res.kind = acpFastMessage
					case "agent_thought_chunk":
						res.kind = acpFastThought
					case "usage_update":
						res.kind = acpFastUsage
					case "tool_call":
						res.kind = acpFastToolCall
						res.update.SessionUpdate = "tool_call"
					case "tool_call_update":
						res.kind = acpFastToolCall
						res.update.SessionUpdate = "tool_call_update"
					default:
						return res, false
					}
					i = vnext
				case "content":
					if hasContent || i >= len(raw) || raw[i] != '{' {
						return res, false
					}
					hasContent = true
					i = skipJSONWS(raw, i+1)
					for i < len(raw) && raw[i] != '}' {
						ckStart, ckEnd, cnext, cok := scanSimpleJSONString(raw, i)
						if !cok {
							return res, false
						}
						i = skipJSONWS(raw, cnext)
						if i >= len(raw) || raw[i] != ':' {
							return res, false
						}
						i = skipJSONWS(raw, i+1)
						ckey := raw[ckStart:ckEnd]
						if string(ckey) == "text" {
							t, tnext, tok := readFastJSONString(raw, i)
							if !tok {
								return res, false
							}
							res.text = t
							hasText = true
							i = tnext
						} else if string(ckey) == "type" {
							_, _, tnext, tok := scanSimpleJSONString(raw, i)
							if !tok {
								return res, false
							}
							i = tnext
						} else {
							return res, false
						}
						i = skipJSONWS(raw, i)
						if i < len(raw) && raw[i] == ',' {
							i = skipJSONWS(raw, i+1)
							if i >= len(raw) || raw[i] == '}' {
								return res, false
							}
						} else if i >= len(raw) || raw[i] != '}' {
							return res, false
						}
					}
					if i >= len(raw) || raw[i] != '}' {
						return res, false
					}
					i++
				case "used":
					v, vnext, vok := scanFastJSONNumber(raw, i)
					if !vok {
						return res, false
					}
					res.used = v
					seenUsed = true
					i = vnext
				case "size":
					v, vnext, vok := scanFastJSONNumber(raw, i)
					if !vok {
						return res, false
					}
					res.size = v
					seenSize = true
					i = vnext
				case "toolCallId":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return res, false
					}
					res.update.ToolCallID = s
					i = vnext
				case "name":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return res, false
					}
					res.update.Name = s
					i = vnext
				case "title":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return res, false
					}
					res.title = s
					i = vnext
				case "kind":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return res, false
					}
					res.update.Kind = s
					i = vnext
				case "status":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return res, false
					}
					res.update.Status = s
					i = vnext
				case "rawOutput":
					s, vnext, vok := readFastJSONString(raw, i)
					if !vok {
						return res, false
					}
					res.rawOutputStr = s
					res.hasRawOutput = true
					i = vnext
				case "rawInput":
					if i >= len(raw) || raw[i] != '{' {
						return res, false
					}
					i = skipJSONWS(raw, i+1)
					m := make(map[string]any, 4)
					for i < len(raw) && raw[i] != '}' {
						fk, fnext, fok := readFastJSONString(raw, i)
						if !fok {
							return res, false
						}
						i = skipJSONWS(raw, fnext)
						if i >= len(raw) || raw[i] != ':' {
							return res, false
						}
						i = skipJSONWS(raw, i+1)
						fv, vnext, vok := readFastJSONString(raw, i)
						if !vok {
							return res, false
						}
						m[fk] = fv
						i = skipJSONWS(raw, vnext)
						if i < len(raw) && raw[i] == ',' {
							i = skipJSONWS(raw, i+1)
							if i >= len(raw) || raw[i] == '}' {
								return res, false
							}
						} else if i >= len(raw) || raw[i] != '}' {
							return res, false
						}
					}
					if i >= len(raw) || raw[i] != '}' {
						return res, false
					}
					i++
					res.rawInputMap = m
					res.hasRawInput = true
				default:
					return res, false
				}
				i = skipJSONWS(raw, i)
				if i < len(raw) && raw[i] == ',' {
					i = skipJSONWS(raw, i+1)
					if i >= len(raw) || raw[i] == '}' {
						return res, false
					}
				} else if i >= len(raw) || raw[i] != '}' {
					return res, false
				}
			}
			if i >= len(raw) || raw[i] != '}' {
				return res, false
			}
			i++
		} else if string(key) == "sessionId" {
			_, _, vnext, vok := scanSimpleJSONString(raw, i)
			if !vok {
				return res, false
			}
			i = vnext
		} else {
			return res, false
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return res, false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return res, false
		}
	}
	if i >= len(raw) || raw[i] != '}' {
		return res, false
	}
	i = skipJSONWS(raw, i+1)
	if i != len(raw) {
		return res, false
	}
	switch res.kind {
	case acpFastMessage, acpFastThought:
		if !hasText {
			return res, false
		}
		return res, true
	case acpFastUsage:
		if !seenUsed || !seenSize {
			return res, false
		}
		return res, true
	case acpFastToolCall:
		if hasContent {
			// Tool call carried a content block; fall back so Content is decoded fully.
			return res, false
		}
		return res, true
	default:
		return res, false
	}
}

// handleACPSessionNotification parses a session/update notification in a single pass,
// keeping the high-frequency agent_message_chunk, agent_thought_chunk, usage_update, and flat tool_call paths
// free of reflection/map allocations and avoiding multi-pass scanning.
func (p *ACPProvider) handleACPSessionNotification(
	raw json.RawMessage,
	sink EventSink,
	lastText *strings.Builder,
	seenTools map[string]bool,
	toolCalls map[string]*ACPToolCall,
	mcpNames []string,
	stateMu *sync.Mutex,
	st *acpSessionState,
	usage *protocol.SessionUsage,
	replaying bool,
	onCommands func([]protocol.SlashCommand),
) {
	if fp, ok := fastParseACPNotification(raw); ok {
		switch fp.kind {
		case acpFastMessage:
			if replaying || fp.text == "" {
				return
			}
			sink.OnAssistantDelta(fp.text)
			writeBuilderString2x(lastText, fp.text)
			return
		case acpFastThought:
			if replaying || fp.text == "" {
				return
			}
			sink.OnReasoningDelta(fp.text)
			return
		case acpFastUsage:
			if fp.size <= 0 || fp.used < 0 {
				return
			}
			stateMu.Lock()
			usage.ContextWindowMaxTokens = int(fp.size)
			usage.ContextWindowUsed = int(fp.used)
			snapshot := *usage
			stateMu.Unlock()
			sink.OnUsage(snapshot)
			return
		case acpFastToolCall:
			if replaying {
				return
			}
			var rawInputVal, rawOutputVal any
			if fp.hasRawInput {
				rawInputVal = fp.rawInputMap
			}
			if fp.hasRawOutput {
				rawOutputVal = fp.rawOutputStr
			}
			p.dispatchACPToolCall(&fp.update, fp.title, fp.rawInputMap, rawInputVal, rawOutputVal, fp.hasRawInput, fp.hasRawOutput, sink, seenTools, toolCalls, mcpNames)
			return
		}
	}

	var env struct {
		Update acpNotificationUpdate `json:"update"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	u := &env.Update
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if replaying || len(u.Content) == 0 {
			return
		}
		var ct acpContentText
		if json.Unmarshal(u.Content, &ct) == nil && ct.Text != "" {
			sink.OnAssistantDelta(ct.Text)
			lastText.WriteString(ct.Text)
		}
	case "agent_thought_chunk":
		if replaying || len(u.Content) == 0 {
			return
		}
		var ct acpContentText
		if json.Unmarshal(u.Content, &ct) == nil && ct.Text != "" {
			sink.OnReasoningDelta(ct.Text)
		}
	case "tool_call", "tool_call_update":
		if replaying {
			return
		}
		p.handleACPTypedToolCall(u, sink, seenTools, toolCalls, mcpNames)
	case "plan":
		if replaying || len(u.Entries) == 0 {
			return
		}
		todos := make([]protocol.TodoItem, 0, len(u.Entries))
		for idx, entry := range u.Entries {
			status := entry.Status
			if status == "" {
				status = "pending"
			}
			todos = append(todos, protocol.TodoItem{
				ID:      "acp-plan-" + strconv.Itoa(idx),
				Content: entry.Content,
				Status:  status,
			})
		}
		if len(todos) > 0 {
			sink.OnTodos(todos)
		}
	case "available_commands_update":
		cmds := parseACPCommands(raw)
		if onCommands != nil {
			onCommands(cmds)
		}
		p.SetCommands(cmds)
		if s, ok := sink.(CommandsSink); ok {
			s.OnCommands(cmds)
		}
	case "current_mode_update":
		if u.CurrentModeID == "" {
			return
		}
		stateMu.Lock()
		st.CurrentModeID = u.CurrentModeID
		stateMu.Unlock()
		reportSessionInfo(sink, SessionInfo{ModeID: u.CurrentModeID})
	case "config_option_update":
		var params struct {
			Update json.RawMessage `json:"update"`
		}
		if json.Unmarshal(raw, &params) == nil && len(params.Update) > 0 {
			stateMu.Lock()
			st.applyConfigOptions(params.Update)
			stateMu.Unlock()
		}
	case "usage_update":
		if u.Size <= 0 || u.Used < 0 {
			return
		}
		stateMu.Lock()
		usage.ContextWindowMaxTokens = int(u.Size)
		usage.ContextWindowUsed = int(u.Used)
		snapshot := *usage
		stateMu.Unlock()
		sink.OnUsage(snapshot)
	case "session_info_update":
		if u.Title != nil && strings.TrimSpace(*u.Title) != "" {
			reportSessionInfo(sink, SessionInfo{Title: strings.TrimSpace(*u.Title)})
		}
	}
}

func (p *ACPProvider) handleACPTypedToolCall(
	u *acpNotificationUpdate,
	sink EventSink,
	seenTools map[string]bool,
	toolCalls map[string]*ACPToolCall,
	mcpNames []string,
) {
	var rawInputMap map[string]any
	var rawInputVal any
	hasRawInput := len(u.RawInput) > 0
	if hasRawInput {
		rawInputVal = decodeACPJSONValue(u.RawInput)
		rawInputMap, _ = rawInputVal.(map[string]any)
	}
	var rawOutputVal any
	hasRawOutput := len(u.RawOutput) > 0
	if hasRawOutput {
		rawOutputVal = decodeACPJSONValue(u.RawOutput)
	}
	title := ""
	if u.Title != nil {
		title = *u.Title
	}
	p.dispatchACPToolCall(u, title, rawInputMap, rawInputVal, rawOutputVal, hasRawInput, hasRawOutput, sink, seenTools, toolCalls, mcpNames)
}

func (p *ACPProvider) dispatchACPToolCall(
	u *acpNotificationUpdate,
	title string,
	rawInputMap map[string]any,
	rawInputVal any,
	rawOutputVal any,
	hasRawInput bool,
	hasRawOutput bool,
	sink EventSink,
	seenTools map[string]bool,
	toolCalls map[string]*ACPToolCall,
	mcpNames []string,
) {
	callID := u.ToolCallID
	if callID == "" {
		callID = title
	}

	// An update only names what changed, so the row is made from everything known about the call.
	prev := toolCalls[callID]
	var call ACPToolCall
	if prev != nil {
		call = *prev
	}
	call.merge(u, title, rawInputVal, hasRawInput, rawOutputVal, hasRawOutput)
	call.MCPServers = mcpNames
	name := title
	var detail *protocol.ToolCallDetail
	if p.vendor.toolCall != nil {
		if n, d := p.vendor.toolCall(call, prev); d != nil {
			detail = d
			if n != "" {
				name = n
			}
		}
	}
	if detail == nil {
		detail = acpToolDetail(call)
	}
	if prev != nil {
		*prev = call
	} else {
		toolCalls[callID] = &call
	}
	if !seenTools[callID] {
		seenTools[callID] = true
		sink.OnToolCallStart(callID, name, detail)
	}
	switch u.Status {
	case "completed":
		sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, detail)
	case "failed":
		sink.OnToolCallUpdate(callID, protocol.ToolCallFailed, detail)
	}
}

func (p *ACPProvider) handleACPUpdate(raw json.RawMessage, sink EventSink, lastText *strings.Builder, seenTools map[string]bool, toolCalls map[string]*ACPToolCall, mcpNames []string) {
	var params struct {
		Update map[string]any `json:"update"`
	}
	if json.Unmarshal(raw, &params) != nil || params.Update == nil {
		return
	}
	u := params.Update
	kind, _ := u["sessionUpdate"].(string)
	switch kind {
	case "agent_message_chunk":
		if content, ok := u["content"].(map[string]any); ok {
			if txt, _ := content["text"].(string); txt != "" {
				sink.OnAssistantDelta(txt)
				lastText.WriteString(txt)
			}
		}
	case "agent_thought_chunk":
		if content, ok := u["content"].(map[string]any); ok {
			if txt, _ := content["text"].(string); txt != "" {
				sink.OnReasoningDelta(txt)
			}
		}
	case "tool_call", "tool_call_update":
		callID, _ := u["toolCallId"].(string)
		title, _ := u["title"].(string)
		statusStr, _ := u["status"].(string)
		rawInput, _ := u["rawInput"].(map[string]any)
		detail := normalizeToolDetail(title, rawInput)
		if out, _ := u["rawOutput"].(string); out != "" {
			detail.Output = out
		}
		if callID == "" {
			callID = title
		}
		name := title
		if p.vendor.toolCall != nil {
			prev := toolCalls[callID]
			call := mergeACPToolCall(u, prev)
			call.MCPServers = mcpNames
			toolCalls[callID] = &call
			if n, d := p.vendor.toolCall(call, prev); d != nil {
				detail = d
				if n != "" {
					name = n
				}
			}
		}
		if !seenTools[callID] {
			seenTools[callID] = true
			sink.OnToolCallStart(callID, name, detail)
		}
		switch statusStr {
		case "completed":
			sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, detail)
		case "failed":
			sink.OnToolCallUpdate(callID, protocol.ToolCallFailed, detail)
		}
	case "plan":
		if entries, ok := u["entries"].([]any); ok {
			var todos []protocol.TodoItem
			for idx, rawEntry := range entries {
				if m, ok := rawEntry.(map[string]any); ok {
					content, _ := m["content"].(string)
					status, _ := m["status"].(string)
					if status == "" {
						status = "pending"
					}
					todos = append(todos, protocol.TodoItem{
						ID:      fmt.Sprintf("acp-plan-%d", idx),
						Content: content,
						Status:  status,
					})
				}
			}
			if len(todos) > 0 {
				sink.OnTodos(todos)
			}
		}
	}
}

// acpResumeMethods lists the calls that reopen a session, in order: session/resume when the agent advertises it, since it does not replay the history, then session/load.
func acpResumeMethods(initResult json.RawMessage) []string {
	var init struct {
		AgentCapabilities struct {
			SessionCapabilities struct {
				Resume json.RawMessage `json:"resume"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initResult, &init)
	if r := string(init.AgentCapabilities.SessionCapabilities.Resume); r != "" && r != "null" && r != "false" {
		return []string{"session/resume", "session/load"}
	}
	return []string{"session/load"}
}

// resolveACPPath finds the file an agent names, which must lie in cwd or in one of the further folders of its workspace.
func resolveACPPath(cwd, requested string, extra ...string) (string, error) {
	if strings.TrimSpace(requested) == "" {
		return "", errors.New("empty path")
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	var target string
	if filepath.IsAbs(requested) {
		target = filepath.Clean(requested)
	} else {
		target = filepath.Clean(filepath.Join(absCwd, requested))
	}
	inside := func(dir string) bool {
		rel, err := filepath.Rel(dir, target)
		return err == nil && filepath.IsLocal(rel)
	}
	if !inside(absCwd) && !slices.ContainsFunc(extra, inside) {
		return "", fmt.Errorf("path %q escapes workspace %q", requested, absCwd)
	}
	if store.OwnFile(target) {
		return "", store.ErrOwnFile
	}
	return target, nil
}

func (p *ACPProvider) handleACPReadTextFile(r *stdiorpc.Request, cwd string, extra ...string) {
	var params struct {
		Path  string `json:"path"`
		Line  int    `json:"line,omitempty"`
		Limit int    `json:"limit,omitempty"`
	}
	_ = json.Unmarshal(r.Params, &params)
	target, err := resolveACPPath(cwd, params.Path, extra...)
	if err != nil {
		_ = r.Reply(nil, stdiorpc.InvalidParams(err.Error()))
		return
	}
	data, err := os.ReadFile(target)
	if err != nil {
		_ = r.Reply(nil, err)
		return
	}
	content := string(data)
	if params.Line > 1 || params.Limit > 0 {
		lines := strings.Split(content, "\n")
		start := 0
		if params.Line > 1 {
			start = params.Line - 1
		}
		if start > len(lines) {
			start = len(lines)
		}
		end := len(lines)
		if params.Limit > 0 && start+params.Limit < end {
			end = start + params.Limit
		}
		content = strings.Join(lines[start:end], "\n")
	}
	_ = r.Reply(map[string]any{"content": content}, nil)
}

func (p *ACPProvider) handleACPWriteTextFile(r *stdiorpc.Request, cwd string, extra ...string) {
	var params struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	_ = json.Unmarshal(r.Params, &params)
	target, err := resolveACPPath(cwd, params.Path, extra...)
	if err != nil {
		_ = r.Reply(nil, stdiorpc.InvalidParams(err.Error()))
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		_ = r.Reply(nil, err)
		return
	}
	if err := os.WriteFile(target, []byte(params.Content), 0o644); err != nil {
		_ = r.Reply(nil, err)
		return
	}
	_ = r.Reply(map[string]any{}, nil)
}

func buildACPMcpServers(servers map[string]protocol.McpServerConfig) []any {
	if len(servers) == 0 {
		return []any{}
	}
	out := make([]any, 0, len(servers))
	for name, cfg := range servers {
		if cfg.URL != "" {
			typ := cfg.Type
			if typ == "" {
				typ = "http"
			}
			// Agents that check the types refuse the session when one of these lists is null.
			headers := []map[string]string{}
			for k, v := range cfg.Headers {
				headers = append(headers, map[string]string{"name": k, "value": v})
			}
			out = append(out, map[string]any{
				"type":    typ,
				"name":    name,
				"url":     cfg.URL,
				"headers": headers,
			})
		} else if cfg.Command != "" {
			envList := []map[string]string{}
			for k, v := range cfg.Env {
				envList = append(envList, map[string]string{"name": k, "value": v})
			}
			out = append(out, map[string]any{
				"name":    name,
				"command": cfg.Command,
				"args":    append([]string{}, cfg.Args...),
				"env":     envList,
			})
		}
	}
	return out
}

// acpStopError is why an answered prompt was not finished, nil when it was. "cancelled" is no failure: the turn was stopped, or the agent ended it after a refused permission.
func acpStopError(label string, result json.RawMessage) error {
	var res struct {
		StopReason string `json:"stopReason"`
	}
	_ = json.Unmarshal(result, &res)
	switch res.StopReason {
	case "refusal":
		return fmt.Errorf("%s refused to go on with this request", label)
	case "max_tokens":
		return fmt.Errorf("%s stopped before it was done: the reply reached the most output tokens the model allows", label)
	case "max_turn_requests":
		return fmt.Errorf("%s stopped before it was done: the turn reached the most model requests the agent allows", label)
	}
	return nil
}

func acpSystemInstructions(text string) string {
	return "<system-instructions>\n" + text + "\n</system-instructions>"
}

func buildACPPromptBlocks(req TurnRequest) []map[string]any {
	var blocks []map[string]any
	if req.SystemPrompt != "" {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": acpSystemInstructions(req.SystemPrompt),
		})
	}
	// Models refuse an empty text block, so attachments sent alone go without one.
	if req.Prompt != "" || len(req.Attachments) == 0 {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": req.Prompt,
		})
	}
	for _, a := range req.Attachments {
		if a.Type == protocol.AttachmentPRContext {
			// PR comments, threads and checks carry their text inline; their Path is a dedupe key, not a file to link.
			if text := strings.TrimSpace(a.Data); text != "" {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": fmt.Sprintf("<context name=%q>\n%s\n</context>", a.Name, text),
				})
			}
			continue
		}
		if protocol.IsForgeAttachment(a) {
			blocks = append(blocks, map[string]any{"type": "text", "text": protocol.RenderForgeAttachment(a)})
			continue
		}
		if protocol.IsContextAttachment(a) {
			blocks = append(blocks, map[string]any{"type": "text", "text": protocol.RenderContextAttachment(a)})
			continue
		}
		if pic, ok := openPicture(req.Cwd, a); ok {
			blocks = append(blocks, map[string]any{"type": "image", "mimeType": pic.MimeType, "data": pic.base64()})
			continue
		}
		if a.Path != "" {
			blocks = append(blocks, map[string]any{
				"type":     "resource_link",
				"name":     a.Name,
				"uri":      fileURI(attachedFile(req.Cwd, a.Path)),
				"mimeType": a.MimeType,
			})
		}
	}
	return blocks
}

func (p *ACPProvider) handleACPPermission(ctx context.Context, r *stdiorpc.Request, req TurnRequest, sink EventSink) {
	var params struct {
		ToolCall struct {
			ToolCallID string         `json:"toolCallId"`
			Title      string         `json:"title"`
			RawInput   map[string]any `json:"rawInput"`
		} `json:"toolCall"`
		Options []acpPermissionOption `json:"options"`
	}
	_ = json.Unmarshal(r.Params, &params)
	decision := protocol.PermissionAllowOnce
	if req.AskPermission != nil {
		d, err := req.AskPermission(ctx, protocol.SessionPermissionRequest{
			ToolName:    params.ToolCall.Title,
			Description: params.ToolCall.Title,
			Input:       params.ToolCall.RawInput,
		})
		if err == nil {
			decision = d
		} else {
			decision = protocol.PermissionDeny
		}
	}
	outcome := map[string]any{"outcome": "cancelled"}
	if id, ok := chooseACPPermissionOption(params.Options, decision); ok {
		outcome = map[string]any{"outcome": "selected", "optionId": id}
	} else if decision != protocol.PermissionDeny {
		sink.OnNotice("warning", "The agent offered no option that grants only what was allowed, so the request was cancelled")
	}
	_ = r.Reply(map[string]any{"outcome": outcome}, nil)
}

// acpPermissionOption is one answer an agent offers for a permission request.
type acpPermissionOption struct {
	OptionID string `json:"optionId"`
	Kind     string `json:"kind"`
}

// acpSessionAllowOptions are the ids of grants that end with the agent's session. ACP has no kind for them, so agents send them as allow_always, next to grants they save for good.
var acpSessionAllowOptions = map[string]bool{"allow_for_session": true, "allow_session": true, "allow_permissions_session": true}

// chooseACPPermissionOption picks the agent's option for a decision; ok is false when none of them fits. Agents save an allow_always for the project or the user, and several list it first, so both approvals take the single grant: Kaji itself remembers "always" for the session. A grant for the agent's session comes next, and allow_always is left to the user who chose "always" and to agents that offer nothing narrower. A denial never becomes a saved rejection.
// CodeBuddy Code sends the bare kinds "allow" and "reject", which stand for this one request.
func chooseACPPermissionOption(options []acpPermissionOption, d protocol.PermissionDecision) (id string, ok bool) {
	find := func(match func(acpPermissionOption) bool) bool {
		for _, o := range options {
			if o.OptionID != "" && match(o) {
				id, ok = o.OptionID, true
				return true
			}
		}
		return false
	}
	if d != protocol.PermissionAllowOnce && d != protocol.PermissionAllowAlways {
		find(func(o acpPermissionOption) bool { return o.Kind == "reject_once" || o.Kind == "reject" })
		return id, ok
	}
	if find(func(o acpPermissionOption) bool {
		return (o.Kind == "allow_once" || o.Kind == "allow") && !acpSessionAllowOptions[o.OptionID]
	}) {
		return id, ok
	}
	if find(func(o acpPermissionOption) bool {
		return (o.Kind == "allow_always" || o.Kind == "allow") && acpSessionAllowOptions[o.OptionID]
	}) {
		return id, ok
	}
	if d == protocol.PermissionAllowAlways {
		find(func(o acpPermissionOption) bool { return o.Kind == "allow_always" })
	}
	return id, ok
}

func (p *ACPProvider) runStreamingCLITurn(ctx context.Context, bin string, args, env []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	args = append(append([]string(nil), args...), appendAttachmentsToPrompt(req.Prompt, req.Attachments))

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	cmd.Env = env
	applyTurnEnv(cmd, req.Env)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf lockedBuffer
	cmd.Stderr = &stderrBuf
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, err
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var result TurnResult
	var lastText strings.Builder
	lines := stdiorpc.NewLineReader(stdout)
	for raw := range lines.Lines() {
		line := string(raw)
		var ev map[string]any
		if err := json.Unmarshal(raw, &ev); err == nil {
			if txt, ok := ev["text"].(string); ok && txt != "" {
				sink.OnAssistantDelta(txt)
				lastText.WriteString(txt)
				continue
			}
			if delta, ok := ev["delta"].(string); ok && delta != "" {
				sink.OnAssistantDelta(delta)
				lastText.WriteString(delta)
				continue
			}
		}
		if strings.TrimSpace(line) != "" {
			sink.OnAssistantDelta(line + "\n")
			lastText.WriteString(line)
			lastText.WriteByte('\n')
		}
	}
	result.LastText = lastText.String()
	if readErr := lines.Err(); readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return result, fmt.Errorf("reading %s output: %w", p.spec.Label, readErr)
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, errors.New(msg)
	}
	return result, nil
}

func (p *ACPProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
