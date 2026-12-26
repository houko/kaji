//go:build !js

package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Plugin process protocol: newline-delimited JSON objects with a "type" field over the plugin's stdin/stdout, mirroring Paseo's plugin-process-protocol.ts. Any stdout line that is not such an object, and all of stderr, is recorded in the plugin's log tail.
const (
	pluginReadyTimeout   = 30 * time.Second
	pluginRequestTimeout = 30 * time.Second
	pluginStopGrace      = 5 * time.Second
)

// ProviderContribution registers an ACP agent provider launched by command.
type ProviderContribution struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Description string            `json:"description,omitempty"`
	Command     []string          `json:"command"`
	Env         map[string]string `json:"env,omitempty"`
	DocsURL     string            `json:"docsUrl,omitempty"`
	LaunchWrap  bool              `json:"launchWrap,omitempty"`
	Models      []struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		IsDefault bool   `json:"isDefault,omitempty"`
	} `json:"models,omitempty"`
}

// UsageSourceContribution registers a usage source answered by usage.fetch.
type UsageSourceContribution struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Provider string `json:"provider,omitempty"`
}

// TunnelProviderContribution registers a tunnel provider answered by tunnel.open / tunnel.close.
type TunnelProviderContribution struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// ToolContribution is a session tool definition; execution stays in the plugin process.
type ToolContribution struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// WorktreeManagerCaps declares that the plugin takes over git worktree creation (and optionally removal).
type WorktreeManagerCaps struct {
	HasRemove bool `json:"hasRemove"`
}

// Contributions is what a plugin process declares in its "ready" message. A later "ready" replaces it.
type Contributions struct {
	Methods         []string                     `json:"methods,omitempty"`
	Subscriptions   []string                     `json:"subscriptions,omitempty"`
	Providers       []ProviderContribution       `json:"providers,omitempty"`
	UsageSources    []UsageSourceContribution    `json:"usageSources,omitempty"`
	Hooks           []string                     `json:"hooks,omitempty"`
	Tools           []ToolContribution           `json:"tools,omitempty"`
	WorktreeManager *WorktreeManagerCaps         `json:"worktreeManager,omitempty"`
	TunnelProviders []TunnelProviderContribution `json:"tunnelProviders,omitempty"`
}

func (c Contributions) hasHook(name string) bool {
	for _, h := range c.Hooks {
		if h == name {
			return true
		}
	}
	return false
}

func (c Contributions) tool(name string) (ToolContribution, bool) {
	for _, t := range c.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return ToolContribution{}, false
}

// processMessage is the union of every plugin-to-daemon message.
type processMessage struct {
	Type           string          `json:"type"`
	RequestID      string          `json:"requestId,omitempty"`
	Output         json.RawMessage `json:"output,omitempty"`
	Error          string          `json:"error,omitempty"`
	SubscriptionID string          `json:"subscriptionId,omitempty"`
	Event          json.RawMessage `json:"event,omitempty"`
	ExposureID     string          `json:"exposureId,omitempty"`
	Level          string          `json:"level,omitempty"`
	Message        string          `json:"message,omitempty"`
	Notification   json.RawMessage `json:"notification,omitempty"`
	Item           json.RawMessage `json:"item,omitempty"`
	// Labels carries a workspace.labels.set request: {workspaceId, add, remove}.
	Labels json.RawMessage `json:"labels,omitempty"`
	Contributions
}

type processReply struct {
	output json.RawMessage
	err    error
}

type tunnelEvent struct {
	url string
	err error
}

type pluginProcess struct {
	pluginID string
	mgr      *Manager
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	logs     *logRing

	writeMu sync.Mutex
	reqSeq  atomic.Uint64

	mu       sync.Mutex
	status   string
	lastErr  string
	contrib  Contributions
	pending  map[string]chan processReply
	tunnels  map[string]chan tunnelEvent
	stopping bool

	readyOnce sync.Once
	ready     chan struct{}
	done      chan struct{}
	dead      atomic.Bool
}

// resolvePluginCommand resolves a manifest argv: a relative executable path stays confined to the plugin directory, a bare name resolves on PATH.
func resolvePluginCommand(root string, argv []string) ([]string, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, errors.New("plugin server.command must be a non-empty argv array")
	}
	out := append([]string(nil), argv...)
	exe := out[0]
	if strings.ContainsRune(exe, '/') || strings.ContainsRune(exe, filepath.Separator) {
		if filepath.IsAbs(exe) {
			return out, nil
		}
		full := filepath.Join(root, filepath.Clean(filepath.FromSlash(exe)))
		rel, err := filepath.Rel(root, full)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("plugin server command %q escapes plugin root", exe)
		}
		out[0] = full
		return out, nil
	}
	p, err := exec.LookPath(exe)
	if err != nil {
		return nil, fmt.Errorf("plugin server command %q not found on PATH", exe)
	}
	out[0] = p
	return out, nil
}

func startPluginProcess(mgr *Manager, p protocol.PluginManifest, logs *logRing) (*pluginProcess, error) {
	root, err := filepath.Abs(p.Path)
	if err != nil {
		return nil, err
	}
	argv, err := resolvePluginCommand(root, p.Server.Command)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = root
	dataDir := mgr.pluginDataDir(p.ID)
	env := append(os.Environ(),
		"KAJI_PLUGIN_ID="+p.ID,
		"KAJI_PLUGIN_DIR="+root,
		"KAJI_PLUGIN_DATA_DIR="+dataDir,
	)
	for k, v := range p.Server.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	setProcessGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderrW := &lineWriter{stream: "stderr", ring: logs}
	cmd.Stderr = stderrW
	// A child that outlives the server and holds its output must not hide that the server is gone.
	cmd.WaitDelay = toolExitGrace
	proc := &pluginProcess{
		pluginID: p.ID,
		mgr:      mgr,
		cmd:      cmd,
		stdin:    stdin,
		logs:     logs,
		status:   protocol.PluginStatusStarting,
		pending:  make(map[string]chan processReply),
		tunnels:  make(map[string]chan tunnelEvent),
		ready:    make(chan struct{}),
		done:     make(chan struct{}),
	}
	logs.add("kaji", "loading: "+strings.Join(argv, " "))
	if err := cmd.Start(); err != nil {
		logs.add("stderr", "start failed: "+err.Error())
		return nil, err
	}
	go proc.readLoop(stdout)
	go func() {
		werr := cmd.Wait()
		if errors.Is(werr, exec.ErrWaitDelay) {
			werr = nil
		}
		stderrW.flush()
		proc.exited(werr)
	}()

	settings, _ := mgr.GetSettings(p.ID)
	if settings == nil {
		settings = map[string]any{}
	}
	if err := proc.send(map[string]any{
		"type":              "initialize",
		"pluginId":          p.ID,
		"pluginDirectory":   root,
		"settingsDirectory": dataDir,
		"appVersion":        "kaji",
		"settings":          settings,
	}); err != nil {
		proc.stop()
		return nil, err
	}
	select {
	case <-proc.ready:
	case <-proc.done:
		return nil, fmt.Errorf("plugin %s exited before ready: %s", p.ID, proc.lastError())
	case <-time.After(pluginReadyTimeout):
		proc.stop()
		return nil, fmt.Errorf("plugin %s did not send ready within %s", p.ID, pluginReadyTimeout)
	}
	return proc, nil
}

func (p *pluginProcess) lastError() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastErr
}

func (p *pluginProcess) currentStatus() (string, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status, p.lastErr
}

func (p *pluginProcess) contributions() Contributions {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.contrib
}

func (p *pluginProcess) alive() bool {
	if p.dead.Load() {
		return false
	}
	select {
	case <-p.done:
		p.dead.Store(true)
		return false
	default:
		return true
	}
}

type pooledPluginEncoder struct {
	raw []byte
	buf bytes.Buffer
	enc *json.Encoder
}

var pluginSendEncPool = sync.Pool{
	New: func() any {
		pe := &pooledPluginEncoder{
			raw: make([]byte, 0, 512),
		}
		pe.buf.Grow(512)
		pe.enc = json.NewEncoder(&pe.buf)
		pe.enc.SetEscapeHTML(false)
		return pe
	},
}

func sortSmallStrings(keys []string) {
	for i := 1; i < len(keys); i++ {
		cur := keys[i]
		j := i - 1
		for j >= 0 && cur < keys[j] {
			keys[j+1] = keys[j]
			j--
		}
		keys[j+1] = cur
	}
}

func (pe *pooledPluginEncoder) writeJSONFallback(v any) error {
	pe.buf.Reset()
	if err := pe.enc.Encode(v); err != nil {
		return err
	}
	b := pe.buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	pe.raw = append(pe.raw, b...)
	return nil
}

func (pe *pooledPluginEncoder) writeJSONStringSafe(s string) error {
	baseLen := len(pe.raw)
	const hexDigits = "0123456789abcdef"
	pe.raw = append(pe.raw, '"')
	mark := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c < 0x80 && c != '"' && c != '\\' {
			continue
		}
		if c >= 0x80 {
			pe.raw = pe.raw[:baseLen]
			return pe.writeJSONFallback(s)
		}
		if mark < i {
			pe.raw = append(pe.raw, s[mark:i]...)
		}
		switch c {
		case '"':
			pe.raw = append(pe.raw, '\\', '"')
		case '\\':
			pe.raw = append(pe.raw, '\\', '\\')
		case '\n':
			pe.raw = append(pe.raw, '\\', 'n')
		case '\r':
			pe.raw = append(pe.raw, '\\', 'r')
		case '\t':
			pe.raw = append(pe.raw, '\\', 't')
		case '\b':
			pe.raw = append(pe.raw, '\\', 'b')
		case '\f':
			pe.raw = append(pe.raw, '\\', 'f')
		default:
			pe.raw = append(pe.raw, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0x0f])
		}
		mark = i + 1
	}
	if mark < len(s) {
		pe.raw = append(pe.raw, s[mark:]...)
	}
	pe.raw = append(pe.raw, '"')
	return nil
}

func (pe *pooledPluginEncoder) writeAnyValue(v any) error {
	switch tv := v.(type) {
	case nil:
		pe.raw = append(pe.raw, "null"...)
		return nil
	case string:
		return pe.writeJSONStringSafe(tv)
	case bool:
		if tv {
			pe.raw = append(pe.raw, "true"...)
		} else {
			pe.raw = append(pe.raw, "false"...)
		}
		return nil
	case int:
		pe.raw = strconv.AppendInt(pe.raw, int64(tv), 10)
		return nil
	case int64:
		pe.raw = strconv.AppendInt(pe.raw, tv, 10)
		return nil
	case uint64:
		pe.raw = strconv.AppendUint(pe.raw, tv, 10)
		return nil
	case json.RawMessage:
		if len(tv) == 0 {
			pe.raw = append(pe.raw, "null"...)
		} else {
			pe.raw = append(pe.raw, tv...)
		}
		return nil
	case map[string]any:
		if len(tv) <= 16 {
			return pe.writeAnyMap(tv)
		}
	case map[string]string:
		if len(tv) <= 16 {
			return pe.writeStringMap(tv)
		}
	}
	return pe.writeJSONFallback(v)
}

func (pe *pooledPluginEncoder) writeStringMap(m map[string]string) error {
	if m == nil {
		pe.raw = append(pe.raw, "null"...)
		return nil
	}
	if len(m) == 0 {
		pe.raw = append(pe.raw, '{', '}')
		return nil
	}
	var stackKeys [16]string
	keys := stackKeys[:0]
	for k := range m {
		keys = append(keys, k)
	}
	sortSmallStrings(keys)
	pe.raw = append(pe.raw, '{')
	for i, k := range keys {
		if i > 0 {
			pe.raw = append(pe.raw, ',')
		}
		if err := pe.writeJSONStringSafe(k); err != nil {
			return err
		}
		pe.raw = append(pe.raw, ':')
		if err := pe.writeJSONStringSafe(m[k]); err != nil {
			return err
		}
	}
	pe.raw = append(pe.raw, '}')
	return nil
}

func (pe *pooledPluginEncoder) writeAnyMap(m map[string]any) error {
	if m == nil {
		pe.raw = append(pe.raw, "null"...)
		return nil
	}
	if len(m) == 0 {
		pe.raw = append(pe.raw, '{', '}')
		return nil
	}
	var stackKeys [16]string
	keys := stackKeys[:0]
	for k := range m {
		keys = append(keys, k)
	}
	sortSmallStrings(keys)
	pe.raw = append(pe.raw, '{')
	for i, k := range keys {
		if i > 0 {
			pe.raw = append(pe.raw, ',')
		}
		if err := pe.writeJSONStringSafe(k); err != nil {
			return err
		}
		pe.raw = append(pe.raw, ':')
		if err := pe.writeAnyValue(m[k]); err != nil {
			return err
		}
	}
	pe.raw = append(pe.raw, '}')
	return nil
}

func (p *pluginProcess) send(msg map[string]any) error {
	pe := pluginSendEncPool.Get().(*pooledPluginEncoder)
	pe.raw = pe.raw[:0]
	defer func() {
		if cap(pe.raw) <= 64*1024 && pe.buf.Cap() <= 64*1024 {
			pe.raw = pe.raw[:0]
			pe.buf.Reset()
			pluginSendEncPool.Put(pe)
		}
	}()
	var payload []byte
	if len(msg) <= 16 {
		if err := pe.writeAnyMap(msg); err != nil {
			return err
		}
		pe.raw = append(pe.raw, '\n')
		payload = pe.raw
	} else {
		pe.buf.Reset()
		if err := pe.enc.Encode(msg); err != nil {
			return err
		}
		payload = pe.buf.Bytes()
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if !p.alive() {
		return fmt.Errorf("plugin %s is not running", p.pluginID)
	}
	_, err := p.stdin.Write(payload)
	return err
}

// call sends a correlated request and waits for its result or error message.
func (p *pluginProcess) call(ctx context.Context, msg map[string]any) (json.RawMessage, error) {
	var idBuf [24]byte
	idBytes := append(idBuf[:0], "req-"...)
	idBytes = strconv.AppendUint(idBytes, p.reqSeq.Add(1), 36)
	reqID := string(idBytes)
	msg["requestId"] = reqID
	ch := make(chan processReply, 1)
	p.mu.Lock()
	p.pending[reqID] = ch
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, reqID)
		p.mu.Unlock()
	}()
	if err := p.send(msg); err != nil {
		return nil, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, pluginRequestTimeout)
		defer cancel()
	}
	select {
	case r := <-ch:
		return r.output, r.err
	case <-p.done:
		return nil, fmt.Errorf("plugin %s stopped: %s", p.pluginID, p.lastError())
	case <-ctx.Done():
		return nil, fmt.Errorf("plugin %s %v timed out: %w", p.pluginID, msg["type"], ctx.Err())
	}
}

func skipPluginSpaces(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	return i
}

func scanPluginPlainString(b []byte, i int) ([]byte, int, bool) {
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

func skipPluginJSONValue(b []byte, i int) (int, bool) {
	i = skipPluginSpaces(b, i)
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

// handleFastPluginLine handles the common unescaped plugin messages (log, result, error, fatal)
// without reflection or encoding/json overhead. Returns false to fall back to json.Unmarshal.
func (p *pluginProcess) handleFastPluginLine(data []byte) bool {
	if len(data) < 2 || data[0] != '{' {
		return false
	}
	i := skipPluginSpaces(data, 1)
	if i < len(data) && data[i] == '}' {
		return false
	}
	var (
		typRaw    []byte
		reqIDRaw  []byte
		outputRaw []byte
		errRaw    []byte
		levelRaw  []byte
		msgRaw    []byte
	)
	for {
		key, next, ok := scanPluginPlainString(data, i)
		if !ok {
			return false
		}
		i = skipPluginSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipPluginSpaces(data, i+1)
		switch string(key) {
		case "type":
			v, vn, vok := scanPluginPlainString(data, i)
			if !vok {
				return false
			}
			typRaw = v
			i = vn
		case "requestId":
			v, vn, vok := scanPluginPlainString(data, i)
			if !vok {
				return false
			}
			reqIDRaw = v
			i = vn
		case "output":
			start := i
			end, vok := skipPluginJSONValue(data, i)
			if !vok {
				return false
			}
			outputRaw = data[start:end]
			i = end
		case "error":
			v, vn, vok := scanPluginPlainString(data, i)
			if !vok {
				return false
			}
			errRaw = v
			i = vn
		case "level":
			v, vn, vok := scanPluginPlainString(data, i)
			if !vok {
				return false
			}
			levelRaw = v
			i = vn
		case "message":
			v, vn, vok := scanPluginPlainString(data, i)
			if !vok {
				return false
			}
			msgRaw = v
			i = vn
		default:
			return false
		}
		i = skipPluginSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipPluginSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipPluginSpaces(data, i+1) != len(data) {
				return false
			}
			break
		}
		return false
	}
	switch string(typRaw) {
	case "log":
		if len(levelRaw) > 0 {
			var b [128]byte
			need := len(levelRaw) + len(msgRaw) + 3
			var buf []byte
			if need <= len(b) {
				buf = b[:0]
			} else {
				buf = make([]byte, 0, need)
			}
			buf = append(buf, '[')
			buf = append(buf, levelRaw...)
			buf = append(buf, ']', ' ')
			buf = append(buf, msgRaw...)
			p.logs.add("stdout", string(buf))
		} else {
			p.logs.add("stdout", string(msgRaw))
		}
		return true
	case "result", "error":
		p.mu.Lock()
		ch := p.pending[string(reqIDRaw)]
		p.mu.Unlock()
		if ch == nil {
			return true
		}
		var reply processReply
		if len(typRaw) == 5 { // "error"
			reply = processReply{err: errors.New(string(errRaw))}
		} else if len(outputRaw) > 0 {
			reply = processReply{output: bytes.Clone(outputRaw)}
		}
		select {
		case ch <- reply:
		default:
			p.logs.add("kaji", "ignored duplicate reply for "+string(reqIDRaw))
		}
		return true
	case "fatal":
		errStr := string(errRaw)
		p.mu.Lock()
		p.lastErr = errStr
		p.mu.Unlock()
		p.logs.add("stderr", "fatal: "+errStr)
		return true
	default:
		return false
	}
}

func (p *pluginProcess) readLoop(r io.Reader) {
	lines := stdiorpc.NewLineReader(r)
	for line := range lines.Lines() {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '{' && p.handleFastPluginLine(trimmed) {
			continue
		}
		var msg processMessage
		if trimmed[0] != '{' || json.Unmarshal(trimmed, &msg) != nil || msg.Type == "" {
			p.logs.add("stdout", string(trimmed))
			continue
		}
		p.handle(msg)
	}
	// A plugin whose output can no longer be read would block on a full pipe, so it is failed with the read error instead.
	if err := lines.Err(); err != nil {
		p.mu.Lock()
		if p.lastErr == "" {
			p.lastErr = "reading plugin output: " + err.Error()
		}
		p.mu.Unlock()
		killProcessGroup(p.cmd)
	}
}

func (p *pluginProcess) handle(msg processMessage) {
	switch msg.Type {
	case "ready":
		p.mu.Lock()
		p.contrib = msg.Contributions
		p.status = protocol.PluginStatusRunning
		p.mu.Unlock()
		first := false
		p.readyOnce.Do(func() {
			first = true
			p.logs.add("kaji", "ready")
			close(p.ready)
		})
		if !first {
			p.mgr.contributionsChanged()
		}
	case "result", "error":
		p.mu.Lock()
		ch := p.pending[msg.RequestID]
		p.mu.Unlock()
		if ch == nil {
			return
		}
		reply := processReply{output: msg.Output}
		if msg.Type == "error" {
			reply = processReply{err: errors.New(msg.Error)}
		}
		// Non-blocking: a duplicate reply for the same request must not stall the read loop, which also serves every other request.
		select {
		case ch <- reply:
		default:
			p.logs.add("kaji", "ignored duplicate reply for "+msg.RequestID)
		}
	case "hooks.changed", "worktree_manager.changed", "tunnel_providers.changed":
		// Paseo plugins re-register these contributions at runtime without re-sending ready.
		p.mu.Lock()
		switch msg.Type {
		case "hooks.changed":
			p.contrib.Hooks = msg.Hooks
		case "worktree_manager.changed":
			p.contrib.WorktreeManager = msg.WorktreeManager
		case "tunnel_providers.changed":
			p.contrib.TunnelProviders = msg.TunnelProviders
		}
		p.mu.Unlock()
		p.mgr.contributionsChanged()
	case "subscription.event":
		p.mgr.subscriptionEvent(p.pluginID, msg.SubscriptionID, msg.Event)
	case "subscription.closed":
		p.mgr.subscriptionClosed(msg.SubscriptionID, msg.Error)
	case "notification.send":
		var in NotificationInput
		if err := json.Unmarshal(msg.Notification, &in); err != nil {
			_ = p.send(map[string]any{"type": "notification.error", "requestId": msg.RequestID, "error": "invalid notification: " + err.Error()})
			return
		}
		status, id, err := p.mgr.dispatchNotification(p.pluginID, in)
		if err != nil {
			_ = p.send(map[string]any{"type": "notification.error", "requestId": msg.RequestID, "error": err.Error()})
			return
		}
		result := map[string]any{"status": status}
		if id != "" {
			result["notificationId"] = id
		}
		_ = p.send(map[string]any{"type": "notification.result", "requestId": msg.RequestID, "result": result})
	case "timeline.append":
		var req protocol.SessionTimelineAppendRequest
		err := json.Unmarshal(msg.Item, &req)
		if err == nil {
			req.PluginID = p.pluginID
			err = p.mgr.timelineAppend(req)
		}
		if err != nil {
			_ = p.send(map[string]any{"type": "timeline.append.error", "requestId": msg.RequestID, "error": err.Error()})
			return
		}
		_ = p.send(map[string]any{"type": "timeline.append.result", "requestId": msg.RequestID})
	case "workspace.labels.set":
		// Amp plugins label threads; a Kaji plugin labels workspaces through the same daemon path as sessions and the CLI.
		var req protocol.WorkspaceLabelsEditRequest
		err := json.Unmarshal(msg.Labels, &req)
		var res protocol.WorkspaceLabelsEditResponse
		if err == nil {
			res, err = p.mgr.setWorkspaceLabels(req)
		}
		if err != nil {
			_ = p.send(map[string]any{"type": "workspace.labels.set.error", "requestId": msg.RequestID, "error": err.Error()})
			return
		}
		_ = p.send(map[string]any{"type": "workspace.labels.set.result", "requestId": msg.RequestID, "result": res})
	case "tunnel.event":
		var ev struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		}
		_ = json.Unmarshal(msg.Event, &ev)
		if ev.URL != "" {
			p.deliverTunnel(msg.ExposureID, tunnelEvent{url: ev.URL})
		}
	case "tunnel.closed":
		errMsg := msg.Error
		if errMsg == "" {
			errMsg = "tunnel closed"
		}
		p.deliverTunnel(msg.ExposureID, tunnelEvent{err: errors.New(errMsg)})
		p.mgr.tunnelClosed(msg.ExposureID)
	case "log":
		text := msg.Message
		if msg.Level != "" {
			text = "[" + msg.Level + "] " + text
		}
		p.logs.add("stdout", text)
	case "fatal":
		p.mu.Lock()
		p.lastErr = msg.Error
		p.mu.Unlock()
		p.logs.add("stderr", "fatal: "+msg.Error)
	default:
		p.logs.add("kaji", "ignored unknown message type "+msg.Type)
	}
}

func (p *pluginProcess) deliverTunnel(exposureID string, ev tunnelEvent) {
	p.mu.Lock()
	ch := p.tunnels[exposureID]
	p.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- ev:
	default:
	}
}

// openTunnel asks the plugin to expose target and waits for the first URL event.
func (p *pluginProcess) openTunnel(ctx context.Context, providerID, exposureID, target string) (string, error) {
	ch := make(chan tunnelEvent, 4)
	p.mu.Lock()
	p.tunnels[exposureID] = ch
	p.mu.Unlock()
	if err := p.send(map[string]any{
		"type":       "tunnel.open",
		"exposureId": exposureID,
		"providerId": providerID,
		"target":     map[string]any{"url": target},
	}); err != nil {
		return "", err
	}
	select {
	case ev := <-ch:
		return ev.url, ev.err
	case <-p.done:
		return "", fmt.Errorf("plugin %s stopped", p.pluginID)
	case <-ctx.Done():
		_ = p.closeTunnel(exposureID)
		return "", ctx.Err()
	}
}

func (p *pluginProcess) closeTunnel(exposureID string) error {
	p.mu.Lock()
	delete(p.tunnels, exposureID)
	p.mu.Unlock()
	return p.send(map[string]any{"type": "tunnel.close", "exposureId": exposureID})
}

func (p *pluginProcess) exited(err error) {
	p.mu.Lock()
	stopping := p.stopping
	if stopping {
		p.status = protocol.PluginStatusStopped
	} else {
		p.status = protocol.PluginStatusFailed
		if p.lastErr == "" {
			if err != nil {
				p.lastErr = "process exited: " + err.Error()
			} else {
				p.lastErr = "process exited"
			}
		}
	}
	lastErr := p.lastErr
	p.mu.Unlock()
	p.dead.Store(true)
	close(p.done)
	if stopping {
		p.logs.add("kaji", "stopped")
	} else {
		p.logs.add("kaji", "failed: "+lastErr)
	}
	// Run outside the exit path: stop() may be waiting on done while holding no manager lock, but processExited takes it.
	go p.mgr.processExited(p)
}

// stop asks the plugin to shut down, then kills its process group after a grace period.
func (p *pluginProcess) stop() {
	p.mu.Lock()
	if p.stopping {
		p.mu.Unlock()
		<-p.done
		return
	}
	p.stopping = true
	p.mu.Unlock()
	p.logs.add("kaji", "stopping")
	_ = p.send(map[string]any{"type": "shutdown"})
	p.writeMu.Lock()
	_ = p.stdin.Close()
	p.writeMu.Unlock()
	select {
	case <-p.done:
	case <-time.After(pluginStopGrace):
		killProcessGroup(p.cmd)
		<-p.done
	}
	// Reap anything the plugin left in its process group.
	killProcessGroup(p.cmd)
}
