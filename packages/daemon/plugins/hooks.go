//go:build !js

package plugins

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Lifecycle hook names, following Paseo's subject.operation.position convention (public-docs/plugins/hooks.md).
const (
	HookWorkspaceCreateAfter  = "workspace.create.after"
	HookWorkspaceArchiveAfter = "workspace.archive.after"
	HookWorktreeCreateBefore  = "worktree.create.before"
	HookWorktreeCreateAfter   = "worktree.create.after"
	HookSessionCreateBefore   = "session.create.before"
	HookSessionCreateAfter    = "session.create.after"
	HookSessionOpenBefore     = "session.open.before"
	HookSessionArchiveAfter   = "session.archive.after"
	// HookSessionTurnBefore waits for every participant, in priority order, before a turn's prompt reaches the session. Input: {"session": {...}, "turnId": "...", "prompt": {"text": "...", "attachments": [...]}, "source": "user"|"queue"|"goal"|"schedule"|"session"|"plugin"|"resume"}. Output, every field optional: {"text": "..."} replaces the prompt text, {"appendText": "..."} appends to it (after any replacement, separated by a blank line), {"cancel": true, "reason": "..."} drops the turn. Each participant sees the text the previous one returned; attachments are read-only, and daemon directives (a goal turn's verdict contract, another session's message markup) are added after the hooks ran, so a plugin cannot strip them. A cancel stops the chain, records "Cancelled by <plugin>: <reason>" on the timeline and puts a user's own message back into the composer. Example, a prompt enhancer with "hookPriorities": {"session.turn.before": 50} in its manifest whose hook script prints {"appendText": "Run the tests before you answer."}.
	HookSessionTurnBefore = "session.turn.before"
	// HookSessionTurnAfter reaches every participant once a turn ended, without delaying the session. Input: {"session": {...}, "turnId": "...", "outcome": {"kind": "completed"|"failed"|"canceled", ...}}. Output, optional: {"continue": {"text": "..."}} asks the session to go on with text as a new turn from source "plugin". The first continue in priority order wins, and only after a completed turn of an idle session with no queued message, goal, pending permission or question; a plugin that continued the previous 3 turns in a row is refused until the user sends a message.
	HookSessionTurnAfter = "session.turn.after"
	// HookToolPermissionBefore waits for participants, in priority order, before a tool request that would reach auto mode's review or the user's permission card. Input: {"session": {...}, "request": SessionPermissionRequest, "action": {"kind": "read"|"edit"|"shell"|"network"|"other", "tool": "...", "paths": [...], "command": "...", "cwd": "..."}}. Output: {"decision": "allow"|"deny"|"ask", "reason": "...", "updatedInput": {...}}; updatedInput replaces the tool input and applies to allow only. The first allow or deny wins and is recorded on the timeline as the plugin's decision; ask or no answer leaves the request to auto mode or the user. It runs only for harnesses that route tool approvals through Kaji (Claude Code's can_use_tool, ACP session/request_permission, OpenCode permissions); sessions in a bypass mode such as Full access never ask, so the hook never runs for them. Example, a guard whose hook script prints {"decision": "deny", "reason": "rm -rf outside the worktree"} when action.kind is "shell", action.command contains "rm -rf" and a path it names lies outside agent.cwd.
	HookToolPermissionBefore = "tool.permission.before"
	HookTerminalCreateBefore = "terminal.create.before"
	HookCommandRunBefore     = "command.run.before"

	// legacyWorktreeCreateHook is Kaji's original script hook name, still run after worktree creation.
	legacyWorktreeCreateHook = "onWorktreeCreate"

	worktreeManagerTimeout = 120 * time.Second
)

// hookTimeout bounds one participant's answer to one hook.
var hookTimeout = 30 * time.Second

// hookParticipant is one plugin answering a hook, through its server process or a hook script.
type hookParticipant struct {
	plugin protocol.PluginManifest
	proc   *pluginProcess
	script string
}

func (h hookParticipant) id() string { return h.plugin.ID }

// participants returns every active plugin answering hook, by its manifest priority for the hook (lower first, see PluginManifest.HookPriorities) and then plugin ID.
func (m *Manager) participants(hook string) []hookParticipant {
	list, hooksDirs, err := m.listPluginsCached()
	if err != nil {
		return nil
	}
	m.mu.Lock()
	global := m.global
	hasProcs := len(m.procs) > 0
	var procsCopy map[string]*pluginProcess
	if hasProcs {
		procsCopy = make(map[string]*pluginProcess, len(m.procs))
		for id, proc := range m.procs {
			if proc != nil && proc.alive() {
				procsCopy[id] = proc
			}
		}
	}
	m.mu.Unlock()

	var outBuf [8]hookParticipant
	out := outBuf[:0]
	for i := range list {
		p := &list[i]
		if !p.Enabled || (p.Source != "builtin" && !global) {
			continue
		}
		if hasProcs {
			if proc := procsCopy[p.ID]; proc != nil && proc.contributions().hasHook(hook) {
				out = append(out, hookParticipant{plugin: *p, proc: proc})
				continue
			}
		}
		if p.Source != "builtin" {
			if rel := scriptHookPathAtPtr(p, hooksDirs[i], hook); rel != "" {
				out = append(out, hookParticipant{plugin: *p, script: rel})
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b hookParticipant) int {
			return cmp.Or(cmp.Compare(hookPriority(a.plugin, hook), hookPriority(b.plugin, hook)), cmp.Compare(a.id(), b.id()))
		})
	}
	res := make([]hookParticipant, len(out))
	copy(res, out)
	return res
}

// call runs one participant with input and returns its JSON output (nil means unchanged).
func (h hookParticipant) call(ctx context.Context, hook, cwd string, input any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()
	if h.proc != nil {
		out, err := h.proc.call(ctx, map[string]any{"type": "hook", "name": hook, "input": input})
		if err != nil {
			return nil, err
		}
		if t := bytes.TrimSpace(out); len(t) == 0 || bytes.Equal(t, []byte("null")) {
			return nil, nil
		}
		return out, nil
	}
	stdout, stderr, code, err := runPluginScript(ctx, h.plugin, h.script, cwd, "", hook, input)
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		if code != 0 {
			msg = fmt.Sprintf("exit %d: %s", code, msg)
		}
		return nil, errors.New(msg)
	}
	// A script answers with a JSON object on stdout; any other output leaves the request unchanged.
	if t := strings.TrimSpace(stdout); strings.HasPrefix(t, "{") {
		return json.RawMessage(t), nil
	}
	return nil, nil
}

func hookFailure(pluginID, hook string, err error) error {
	return fmt.Errorf("Plugin %s %s failed: %w", pluginID, hook, err)
}

// keepSelectedWrap enforces the one-wrap-per-launch rule: the first wrap wins, later hooks may omit it or repeat it.
func keepSelectedWrap(current, next []string) ([]string, error) {
	if len(next) == 0 {
		return current, nil
	}
	if strings.TrimSpace(next[0]) == "" || !filepath.IsAbs(next[0]) {
		return nil, fmt.Errorf("launch wrap executable %q must be an absolute path", next[0])
	}
	for _, a := range next {
		if a == "" {
			return nil, errors.New("launch wrap contains an empty argument")
		}
	}
	if len(current) > 0 {
		if len(current) != len(next) {
			return nil, errors.New("a different launch wrap was already selected")
		}
		for i := range current {
			if current[i] != next[i] {
				return nil, errors.New("a different launch wrap was already selected")
			}
		}
		return current, nil
	}
	return append([]string(nil), next...), nil
}

// ApplyLaunchWrap returns argv started behind wrap: [...wrap, ...argv].
func ApplyLaunchWrap(wrap, argv []string) []string {
	if len(wrap) == 0 {
		return argv
	}
	out := make([]string, 0, len(wrap)+len(argv))
	out = append(out, wrap...)
	return append(out, argv...)
}

func copyEnv(env map[string]string) map[string]string {
	out := make(map[string]string, len(env))
	for k, v := range env {
		out[k] = v
	}
	return out
}

// --- session.create.before ---

// SessionCreateHookRequest is session.create.before's request: saved config (cwd and workspace fixed), initial-launch env, and metadata.
type SessionCreateHookRequest struct {
	Config      protocol.SessionConfig `json:"config"`
	Cwd         string                 `json:"cwd"`
	Env         map[string]string      `json:"env,omitempty"`
	Metadata    map[string]any         `json:"metadata"`
	WorkspaceID string                 `json:"workspaceId,omitempty"`
}

// SessionCreateBefore chains session.create.before across plugins.
func (m *Manager) SessionCreateBefore(ctx context.Context, req SessionCreateHookRequest) (SessionCreateHookRequest, error) {
	if req.Metadata == nil {
		req.Metadata = map[string]any{}
	}
	for _, h := range m.participants(HookSessionCreateBefore) {
		out, err := h.call(ctx, HookSessionCreateBefore, req.Cwd, map[string]any{"request": req})
		if err != nil {
			return req, hookFailure(h.id(), HookSessionCreateBefore, err)
		}
		if out == nil {
			continue
		}
		var next SessionCreateHookRequest
		if err := json.Unmarshal(out, &next); err != nil {
			return req, hookFailure(h.id(), HookSessionCreateBefore, fmt.Errorf("invalid result: %w", err))
		}
		next.Cwd = req.Cwd
		next.WorkspaceID = req.WorkspaceID
		if next.Metadata == nil {
			next.Metadata = map[string]any{}
		}
		req = next
	}
	return req, nil
}

// --- session.open.before ---

// SessionOpenRequest is session.open.before's request. Only Env, AppendSystemPrompt, Tools, McpServers and Wrap may change.
type SessionOpenRequest struct {
	SessionID          string                              `json:"sessionId"`
	WorkspaceID        string                              `json:"workspaceId,omitempty"`
	ParentSessionID    string                              `json:"parentSessionId,omitempty"`
	Provider           string                              `json:"provider"`
	Cwd                string                              `json:"cwd"`
	Title              string                              `json:"title,omitempty"`
	Labels             map[string]string                   `json:"labels"`
	Reason             string                              `json:"reason"`  // "create" | "resume"
	Purpose            string                              `json:"purpose"` // "interactive"
	Env                map[string]string                   `json:"env"`
	AppendSystemPrompt []string                            `json:"appendSystemPrompt,omitempty"`
	Tools              []string                            `json:"tools"`
	McpServers         map[string]protocol.McpServerConfig `json:"mcpServers"`
	Wrap               []string                            `json:"wrap,omitempty"`
}

// SessionLaunch is the merged launch-only contribution of every session.open.before hook.
type SessionLaunch struct {
	Env                map[string]string
	Wrap               []string
	AppendSystemPrompt []string
	McpServers         map[string]protocol.McpServerConfig
}

// SessionOpenBefore chains session.open.before. Env, system prompt additions and the wrap accumulate across plugins; tools and MCP servers are per plugin and merged in participant order, failing on a name collision. Attached tools are served through the plugin tools MCP endpoint.
func (m *Manager) SessionOpenBefore(ctx context.Context, req SessionOpenRequest) (SessionLaunch, error) {
	launch := SessionLaunch{Env: copyEnv(req.Env), McpServers: map[string]protocol.McpServerConfig{}}
	if req.Labels == nil {
		req.Labels = map[string]string{}
	}
	serverOwner := map[string]string{}
	for _, h := range m.participants(HookSessionOpenBefore) {
		in := req
		in.Env = copyEnv(launch.Env)
		in.AppendSystemPrompt = append([]string(nil), launch.AppendSystemPrompt...)
		in.Wrap = launch.Wrap
		in.Tools = []string{}
		in.McpServers = map[string]protocol.McpServerConfig{}
		out, err := h.call(ctx, HookSessionOpenBefore, req.Cwd, map[string]any{"request": in})
		if err != nil {
			return SessionLaunch{}, hookFailure(h.id(), HookSessionOpenBefore, err)
		}
		if out == nil {
			continue
		}
		var next SessionOpenRequest
		if err := json.Unmarshal(out, &next); err != nil {
			return SessionLaunch{}, hookFailure(h.id(), HookSessionOpenBefore, fmt.Errorf("invalid result: %w", err))
		}
		if next.Env != nil {
			launch.Env = next.Env
		}
		launch.AppendSystemPrompt = next.AppendSystemPrompt
		wrap, err := keepSelectedWrap(launch.Wrap, next.Wrap)
		if err != nil {
			return SessionLaunch{}, hookFailure(h.id(), HookSessionOpenBefore, err)
		}
		launch.Wrap = wrap
		for name, cfg := range next.McpServers {
			if prev, dup := serverOwner[name]; dup {
				return SessionLaunch{}, fmt.Errorf("MCP server %q from plugin %s collides with plugin %s", name, h.id(), prev)
			}
			serverOwner[name] = h.id()
			launch.McpServers[name] = cfg
		}
		if len(next.Tools) > 0 {
			if h.proc == nil {
				return SessionLaunch{}, hookFailure(h.id(), HookSessionOpenBefore, errors.New("tools require a plugin server process"))
			}
			var defs []ToolContribution
			contrib := h.proc.contributions()
			for _, name := range next.Tools {
				def, ok := contrib.tool(name)
				if !ok {
					return SessionLaunch{}, hookFailure(h.id(), HookSessionOpenBefore, fmt.Errorf("unknown tool %q", name))
				}
				defs = append(defs, def)
			}
			name := "plugin-" + h.id()
			if prev, dup := serverOwner[name]; dup {
				return SessionLaunch{}, fmt.Errorf("MCP server %q from plugin %s collides with plugin %s", name, h.id(), prev)
			}
			cfg, err := m.tools.attach(h.id(), toolSession{ID: req.SessionID, WorkspaceID: req.WorkspaceID, ParentSessionID: req.ParentSessionID, Provider: req.Provider, Cwd: req.Cwd, Title: req.Title}, defs)
			if err != nil {
				return SessionLaunch{}, hookFailure(h.id(), HookSessionOpenBefore, err)
			}
			serverOwner[name] = h.id()
			launch.McpServers[name] = cfg
		}
	}
	return launch, nil
}

// --- terminal.create.before ---

// TerminalCreateRequest is terminal.create.before's request. Only Env and Wrap may change.
type TerminalCreateRequest struct {
	WorkspaceID string            `json:"workspaceId"`
	Cwd         string            `json:"cwd"`
	Source      string            `json:"source"` // "client" | "session" | "script" | "worktree"
	Name        string            `json:"name,omitempty"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env"`
	Wrap        []string          `json:"wrap,omitempty"`
}

// TerminalCreateBefore chains terminal.create.before; a hook error refuses the terminal.
func (m *Manager) TerminalCreateBefore(ctx context.Context, req TerminalCreateRequest) (TerminalCreateRequest, error) {
	if req.Env == nil {
		req.Env = map[string]string{}
	}
	for _, h := range m.participants(HookTerminalCreateBefore) {
		out, err := h.call(ctx, HookTerminalCreateBefore, req.Cwd, map[string]any{"request": req})
		if err != nil {
			return req, hookFailure(h.id(), HookTerminalCreateBefore, err)
		}
		if out == nil {
			continue
		}
		var next TerminalCreateRequest
		if err := json.Unmarshal(out, &next); err != nil {
			return req, hookFailure(h.id(), HookTerminalCreateBefore, fmt.Errorf("invalid result: %w", err))
		}
		if next.Env != nil {
			req.Env = next.Env
		}
		if req.Wrap, err = keepSelectedWrap(req.Wrap, next.Wrap); err != nil {
			return req, hookFailure(h.id(), HookTerminalCreateBefore, err)
		}
	}
	return req, nil
}

// --- command.run.before ---

// CommandRunRequest is command.run.before's request for a worktree setup or teardown command. Only Env and Wrap may change.
type CommandRunRequest struct {
	WorkspaceID string            `json:"workspaceId,omitempty"`
	Cwd         string            `json:"cwd"`
	Purpose     string            `json:"purpose"` // "setup" | "teardown"
	Command     string            `json:"command"`
	Env         map[string]string `json:"env"`
	Wrap        []string          `json:"wrap,omitempty"`
}

// CommandRunBefore chains command.run.before; a hook error refuses the command.
func (m *Manager) CommandRunBefore(ctx context.Context, req CommandRunRequest) (CommandRunRequest, error) {
	if req.Env == nil {
		req.Env = map[string]string{}
	}
	for _, h := range m.participants(HookCommandRunBefore) {
		out, err := h.call(ctx, HookCommandRunBefore, req.Cwd, map[string]any{"request": req})
		if err != nil {
			return req, hookFailure(h.id(), HookCommandRunBefore, err)
		}
		if out == nil {
			continue
		}
		var next CommandRunRequest
		if err := json.Unmarshal(out, &next); err != nil {
			return req, hookFailure(h.id(), HookCommandRunBefore, fmt.Errorf("invalid result: %w", err))
		}
		if next.Env != nil {
			req.Env = next.Env
		}
		if req.Wrap, err = keepSelectedWrap(req.Wrap, next.Wrap); err != nil {
			return req, hookFailure(h.id(), HookCommandRunBefore, err)
		}
	}
	return req, nil
}

var (
	bashPathMu   sync.RWMutex
	bashPathEnv  string
	bashPathVal  string
	bashPathInit bool
)

// LifecycleShellArgv is how a worktree setup/teardown command line runs: bash -c on macOS and Linux (sh when bash is missing), cmd /C on Windows.
func LifecycleShellArgv(command string) []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd", "/C", command}
	}
	pathEnv := os.Getenv("PATH")
	bashPathMu.RLock()
	if bashPathInit && bashPathEnv == pathEnv {
		p := bashPathVal
		bashPathMu.RUnlock()
		if p != "" {
			return []string{p, "-c", command}
		}
		return []string{"/bin/sh", "-c", command}
	}
	bashPathMu.RUnlock()

	p, err := exec.LookPath("bash")
	if err != nil {
		p = ""
	}
	bashPathMu.Lock()
	bashPathEnv = pathEnv
	bashPathVal = p
	bashPathInit = true
	bashPathMu.Unlock()
	if p != "" {
		return []string{p, "-c", command}
	}
	return []string{"/bin/sh", "-c", command}
}

// RunLifecycleCommand runs one worktree setup or teardown command after command.run.before, applying the hook's env and launch wrap. Worktree setup/teardown runners call it for every command.
func (m *Manager) RunLifecycleCommand(ctx context.Context, req CommandRunRequest, stdout, stderr io.Writer) error {
	req, err := m.CommandRunBefore(ctx, req)
	if err != nil {
		return err
	}
	argv := ApplyLaunchWrap(req.Wrap, LifecycleShellArgv(req.Command))
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = req.Cwd
	env := os.Environ()
	for k, v := range req.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

// --- worktree.create.before / worktree managers / worktree.create.after ---

// WorktreeCreateRequest is worktree.create.before's request. RepoRoot and SourceCheckout are read-only.
type WorktreeCreateRequest struct {
	Kind           string `json:"kind"` // "branch-off"
	Branch         string `json:"branch"`
	BaseRef        string `json:"baseRef,omitempty"`
	Slug           string `json:"slug,omitempty"`
	Path           string `json:"path,omitempty"`
	RepoRoot       string `json:"repoRoot"`
	SourceCheckout string `json:"sourceCheckout"`
}

// WorktreeCreateBefore chains worktree.create.before and validates any destination a plugin chose.
func (m *Manager) WorktreeCreateBefore(ctx context.Context, req WorktreeCreateRequest) (WorktreeCreateRequest, error) {
	for _, h := range m.participants(HookWorktreeCreateBefore) {
		out, err := h.call(ctx, HookWorktreeCreateBefore, req.SourceCheckout, map[string]any{"request": req})
		if err != nil {
			return req, hookFailure(h.id(), HookWorktreeCreateBefore, err)
		}
		if out == nil {
			continue
		}
		var next WorktreeCreateRequest
		if err := json.Unmarshal(out, &next); err != nil {
			return req, hookFailure(h.id(), HookWorktreeCreateBefore, fmt.Errorf("invalid result: %w", err))
		}
		next.RepoRoot = req.RepoRoot
		next.SourceCheckout = req.SourceCheckout
		if strings.TrimSpace(next.Branch) == "" {
			return req, hookFailure(h.id(), HookWorktreeCreateBefore, errors.New("branch is required"))
		}
		if next.Path != req.Path {
			if err := validateWorktreeDestination(next.Path, req.RepoRoot); err != nil {
				return req, hookFailure(h.id(), HookWorktreeCreateBefore, err)
			}
		}
		req = next
	}
	return req, nil
}

func validateWorktreeDestination(path, repoRoot string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("worktree path %q must be absolute", path)
	}
	clean := filepath.Clean(path)
	if clean == string(filepath.Separator) {
		return errors.New("worktree path must not be the filesystem root")
	}
	if home, err := os.UserHomeDir(); err == nil && clean == filepath.Clean(home) {
		return errors.New("worktree path must not be the home directory")
	}
	if _, err := os.Stat(clean); err == nil {
		return fmt.Errorf("worktree path %q already exists", clean)
	}
	repo := filepath.Clean(repoRoot)
	if clean == repo {
		return errors.New("worktree path must not be the repository root")
	}
	if rel, err := filepath.Rel(clean, repo); err == nil && !strings.HasPrefix(rel, "..") {
		return errors.New("worktree path must not be an ancestor of the repository")
	}
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		if part == ".git" {
			return errors.New("worktree path must not be inside a .git directory")
		}
	}
	return nil
}

// WorktreeManagerCreate lets the first running plugin that registered a worktree manager create the worktree. handled is false when no plugin manages worktrees.
func (m *Manager) WorktreeManagerCreate(ctx context.Context, req WorktreeCreateRequest) (path string, pluginID string, handled bool, err error) {
	for _, proc := range m.running() {
		if proc.contributions().WorktreeManager == nil {
			continue
		}
		p, ok := m.get(proc.pluginID)
		if !ok || !m.active(p) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, worktreeManagerTimeout)
		out, cerr := proc.call(cctx, map[string]any{"type": "worktree.create", "request": req})
		cancel()
		if cerr != nil {
			return "", proc.pluginID, true, hookFailure(proc.pluginID, "worktree.create", cerr)
		}
		var res struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(out, &res)
		if res.Path == "" {
			res.Path = req.Path
		}
		if res.Path == "" {
			return "", proc.pluginID, true, hookFailure(proc.pluginID, "worktree.create", errors.New("result has no path"))
		}
		return res.Path, proc.pluginID, true, nil
	}
	return "", "", false, nil
}

// WorktreeRemoveRequest asks the owning worktree manager plugin to remove a worktree.
type WorktreeRemoveRequest struct {
	RepoRoot string `json:"repoRoot"`
	Path     string `json:"path"`
	Force    bool   `json:"force,omitempty"`
}

// WorktreeManagerRemove asks pluginID's worktree manager to remove a worktree. handled is false when the plugin is gone, has no remove handler, or declines, so the caller falls back to git.
func (m *Manager) WorktreeManagerRemove(ctx context.Context, pluginID string, req WorktreeRemoveRequest) (bool, error) {
	proc := m.process(pluginID)
	if proc == nil {
		return false, nil
	}
	caps := proc.contributions().WorktreeManager
	if caps == nil || !caps.HasRemove {
		return false, nil
	}
	cctx, cancel := context.WithTimeout(ctx, worktreeManagerTimeout)
	defer cancel()
	out, err := proc.call(cctx, map[string]any{"type": "worktree.remove", "request": req})
	if err != nil {
		return true, hookFailure(pluginID, "worktree.remove", err)
	}
	t := bytes.TrimSpace(out)
	if bytes.Equal(t, []byte("false")) {
		return false, nil
	}
	var res struct {
		Declined bool `json:"declined"`
	}
	if json.Unmarshal(t, &res) == nil && res.Declined {
		return false, nil
	}
	return true, nil
}

// WorktreeInfo is worktree.create.after's payload.
type WorktreeInfo struct {
	Path           string `json:"path"`
	Branch         string `json:"branch"`
	BaseRef        string `json:"baseRef,omitempty"`
	SourceCheckout string `json:"sourceCheckout"`
}

// WorktreeCreateAfter runs worktree.create.after (waiting; an error aborts creation) and then Kaji's legacy onWorktreeCreate script hooks.
func (m *Manager) WorktreeCreateAfter(ctx context.Context, wt WorktreeInfo) error {
	for _, h := range m.participants(HookWorktreeCreateAfter) {
		if _, err := h.call(ctx, HookWorktreeCreateAfter, wt.Path, map[string]any{"worktree": wt}); err != nil {
			return hookFailure(h.id(), HookWorktreeCreateAfter, err)
		}
	}
	m.RunHook(ctx, legacyWorktreeCreateHook, wt.Path, map[string]any{
		"repoRoot":    wt.SourceCheckout,
		"worktreeDir": wt.Path,
		"branch":      wt.Branch,
		"baseBranch":  wt.BaseRef,
	})
	return nil
}

// --- notification hooks ---

// Notify fires a non-waiting hook (session.create.after, session.archive.after, workspace.create.after, ...). Errors are logged against the plugin and the operation continues.
func (m *Manager) Notify(hook, cwd string, event any) {
	parts := m.participants(hook)
	if len(parts) == 0 {
		return
	}
	go func() {
		for _, h := range parts {
			if _, err := h.call(context.Background(), hook, cwd, event); err != nil {
				m.logRing(h.id()).add("stderr", hookFailure(h.id(), hook, err).Error())
			}
		}
	}()
}
