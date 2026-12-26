//go:build !js

package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// hookPriority is p's priority for hook: its manifest entry, else protocol.DefaultPluginHookPriority.
func hookPriority(p protocol.PluginManifest, hook string) int {
	if v, ok := p.HookPriorities[hook]; ok {
		return v
	}
	return protocol.DefaultPluginHookPriority
}

// lifecycleHookNames lists the lifecycle hooks in documentation order.
var lifecycleHookNames = []string{
	HookWorkspaceCreateAfter, HookWorkspaceArchiveAfter, HookWorktreeCreateBefore, HookWorktreeCreateAfter,
	HookSessionCreateBefore, HookSessionCreateAfter, HookSessionOpenBefore, HookSessionTurnBefore, HookToolPermissionBefore, HookSessionTurnAfter, HookSessionArchiveAfter,
	HookTerminalCreateBefore, HookCommandRunBefore,
}

// activeHooks lists the hooks p answers now, as participants() would find it, with its priority for each.
func (m *Manager) activeHooks(p protocol.PluginManifest) []protocol.PluginHook {
	return m.activeHooksWithGlobal(p, m.GlobalEnabled())
}

func (m *Manager) activeHooksWithGlobal(p protocol.PluginManifest, global bool) []protocol.PluginHook {
	if !activeWithGlobal(p, global) {
		return nil
	}
	proc := m.process(p.ID)
	hooksDir := ""
	if p.Source != "builtin" && strings.TrimSpace(p.Path) != "" {
		hooksDir = filepath.Join(p.Path, "hooks")
	}
	return activeHooksResolved(p, hooksDir, proc)
}

func activeHooksResolved(p protocol.PluginManifest, hooksDir string, proc *pluginProcess) []protocol.PluginHook {
	return activeHooksResolvedPtr(&p, hooksDir, proc)
}

func activeHooksResolvedPtr(p *protocol.PluginManifest, hooksDir string, proc *pluginProcess) []protocol.PluginHook {
	var contrib Contributions
	if proc != nil {
		contrib = proc.contributions()
	}
	var dirScripts map[string]string
	var cachedActive []protocol.PluginHook
	if p.Source != "builtin" && hooksDir != "" {
		dirScripts, cachedActive = hookDirCachedAt(hooksDir)
	}
	if proc == nil && len(p.Hooks) == 0 {
		if len(cachedActive) == 0 {
			return nil
		}
		if len(p.HookPriorities) == 0 {
			out := make([]protocol.PluginHook, len(cachedActive))
			copy(out, cachedActive)
			return out
		}
		out := make([]protocol.PluginHook, len(cachedActive))
		for i, h := range cachedActive {
			out[i] = protocol.PluginHook{Name: h.Name, Priority: hookPriority(*p, h.Name)}
		}
		return out
	}
	var outBuf [16]protocol.PluginHook
	out := outBuf[:0]
	for _, name := range lifecycleHookNames {
		has := proc != nil && contrib.hasHook(name)
		if !has && p.Source != "builtin" {
			if p.Hooks != nil && strings.TrimSpace(p.Hooks[name]) != "" {
				has = true
			} else if dirScripts != nil && dirScripts[name] != "" {
				has = true
			}
		}
		if has {
			out = append(out, protocol.PluginHook{Name: name, Priority: hookPriority(*p, name)})
		}
	}
	if len(out) == 0 {
		return nil
	}
	res := make([]protocol.PluginHook, len(out))
	copy(res, out)
	return res
}

// skipFailedParticipant records a participant of a mutable hook that failed or timed out: the hook goes on without it, and the plugin's log and a plugin notification (opening the session) say why.
func (m *Manager) skipFailedParticipant(pluginID, hook, sessionID string, err error) {
	failure := hookFailure(pluginID, hook, err)
	m.logRing(pluginID).add("stderr", failure.Error())
	in := NotificationInput{Title: hook + " failed", Body: err.Error(), Key: "hook-failure:" + hook}
	if sessionID != "" {
		in.Open = &protocol.PluginNotificationOpen{Type: "session", SessionID: sessionID}
	}
	_, _, _ = m.dispatchNotification(pluginID, in)
}

// LogHookNote records in a plugin's log what became of a hook answer the daemon could not act on, such as a continue request the session refused.
func (m *Manager) LogHookNote(pluginID, text string) {
	m.logRing(pluginID).add("kaji", text)
}

// --- session.turn.before ---

// TurnPrompt is the prompt session.turn.before shows: Text may be rewritten, Attachments are read-only.
type TurnPrompt struct {
	Text        string                       `json:"text"`
	Attachments []protocol.SessionAttachment `json:"attachments"`
}

// TurnBeforeRequest is session.turn.before's input. SessionID and Cwd only route the call.
type TurnBeforeRequest struct {
	Session   map[string]any `json:"session"`
	TurnID    string         `json:"turnId"`
	Prompt    TurnPrompt     `json:"prompt"`
	Source    string         `json:"source"`
	SessionID string         `json:"-"`
	Cwd       string         `json:"-"`
}

// TurnBeforeResult is the prompt text after every session.turn.before participant, or the cancel that dropped the turn.
type TurnBeforeResult struct {
	Text string
	// CanceledBy is the plugin that dropped the turn, with its Reason; empty when the turn goes ahead.
	CanceledBy string
	Reason     string
}

type turnBeforeAnswer struct {
	Text       *string `json:"text"`
	AppendText string  `json:"appendText"`
	Cancel     bool    `json:"cancel"`
	Reason     string  `json:"reason"`
}

// SessionTurnBefore chains session.turn.before in priority order; each participant sees the text the previous one returned, and the first cancel stops the chain. A participant that fails, times out or answers something invalid is skipped (see HookSessionTurnBefore).
func (m *Manager) SessionTurnBefore(ctx context.Context, req TurnBeforeRequest) TurnBeforeResult {
	res := TurnBeforeResult{Text: req.Prompt.Text}
	for _, h := range m.participants(HookSessionTurnBefore) {
		in := req
		in.Prompt = TurnPrompt{Text: res.Text, Attachments: append([]protocol.SessionAttachment{}, req.Prompt.Attachments...)}
		out, err := h.call(ctx, HookSessionTurnBefore, req.Cwd, in)
		if err == nil && out == nil {
			continue
		}
		var ans turnBeforeAnswer
		if err == nil {
			if uerr := json.Unmarshal(out, &ans); uerr != nil {
				err = fmt.Errorf("invalid result: %w", uerr)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				// The caller gave up (the turn was stopped); the plugin did not fail.
				return res
			}
			m.skipFailedParticipant(h.id(), HookSessionTurnBefore, req.SessionID, err)
			continue
		}
		if ans.Cancel {
			return TurnBeforeResult{Text: res.Text, CanceledBy: h.id(), Reason: strings.TrimSpace(ans.Reason)}
		}
		if ans.Text != nil {
			res.Text = *ans.Text
		}
		if add := strings.TrimSpace(ans.AppendText); add != "" {
			if strings.TrimSpace(res.Text) == "" {
				res.Text = add
			} else {
				res.Text = strings.TrimRight(res.Text, " \t\r\n") + "\n\n" + add
			}
		}
	}
	return res
}

// --- tool.permission.before ---

// PermissionAction is the harness-independent view of a tool request tool.permission.before shows next to the raw request.
type PermissionAction struct {
	Kind    string   `json:"kind"`
	Tool    string   `json:"tool"`
	Paths   []string `json:"paths"`
	Command string   `json:"command,omitempty"`
	Cwd     string   `json:"cwd"`
}

// PermissionBeforeRequest is tool.permission.before's input. SessionID and Cwd only route the call.
type PermissionBeforeRequest struct {
	Session   map[string]any                    `json:"session"`
	Request   protocol.SessionPermissionRequest `json:"request"`
	Action    PermissionAction                  `json:"action"`
	SessionID string                            `json:"-"`
	Cwd       string                            `json:"-"`
}

// PermissionBeforeResult is the first allow or deny a tool.permission.before participant answered.
type PermissionBeforeResult struct {
	PluginID string
	Decision string // protocol.PluginPermissionAllow or protocol.PluginPermissionDeny
	Reason   string
	// UpdatedInput replaces the tool input of an allow.
	UpdatedInput map[string]any
}

type permissionBeforeAnswer struct {
	Decision     string         `json:"decision"`
	Reason       string         `json:"reason"`
	UpdatedInput map[string]any `json:"updatedInput"`
}

// ToolPermissionBefore asks tool.permission.before participants in priority order and returns the first allow or deny; decided is false when every participant answered ask or nothing, so the request goes on to auto mode or the user. A participant that fails, times out or answers something invalid is skipped.
func (m *Manager) ToolPermissionBefore(ctx context.Context, req PermissionBeforeRequest) (res PermissionBeforeResult, decided bool) {
	for _, h := range m.participants(HookToolPermissionBefore) {
		out, err := h.call(ctx, HookToolPermissionBefore, req.Cwd, req)
		if err == nil && out == nil {
			continue
		}
		var ans permissionBeforeAnswer
		if err == nil {
			if uerr := json.Unmarshal(out, &ans); uerr != nil {
				err = fmt.Errorf("invalid result: %w", uerr)
			}
		}
		if err == nil {
			switch ans.Decision {
			case protocol.PluginPermissionAllow, protocol.PluginPermissionDeny, protocol.PluginPermissionAsk, "":
			default:
				err = fmt.Errorf("invalid decision %q (want allow, deny or ask)", ans.Decision)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				// The caller gave up (the turn was stopped); the plugin did not fail.
				return PermissionBeforeResult{}, false
			}
			m.skipFailedParticipant(h.id(), HookToolPermissionBefore, req.SessionID, err)
			continue
		}
		switch ans.Decision {
		case protocol.PluginPermissionAllow:
			return PermissionBeforeResult{PluginID: h.id(), Decision: ans.Decision, Reason: strings.TrimSpace(ans.Reason), UpdatedInput: ans.UpdatedInput}, true
		case protocol.PluginPermissionDeny:
			return PermissionBeforeResult{PluginID: h.id(), Decision: ans.Decision, Reason: strings.TrimSpace(ans.Reason)}, true
		}
	}
	return PermissionBeforeResult{}, false
}

// --- session.turn.after ---

// TurnAfterRequest is session.turn.after's input. SessionID and Cwd only route the call.
type TurnAfterRequest struct {
	Session   map[string]any `json:"session"`
	TurnID    string         `json:"turnId"`
	Outcome   map[string]any `json:"outcome"`
	SessionID string         `json:"-"`
	Cwd       string         `json:"-"`
}

// TurnContinue is a participant's request that the session go on with Text as a new turn.
type TurnContinue struct {
	PluginID string
	Text     string
}

type turnAfterAnswer struct {
	Continue *struct {
		Text string `json:"text"`
	} `json:"continue"`
}

// errEmptyContinue rejects a continue without text.
var errEmptyContinue = errors.New("continue.text is required")

// SessionTurnAfter calls every session.turn.after participant in priority order and returns the first continue request. Callers run it off the turn's path: it waits for each participant in turn. A participant that fails, times out or answers something invalid is skipped.
func (m *Manager) SessionTurnAfter(ctx context.Context, req TurnAfterRequest) (TurnContinue, bool) {
	var first TurnContinue
	found := false
	for _, h := range m.participants(HookSessionTurnAfter) {
		out, err := h.call(ctx, HookSessionTurnAfter, req.Cwd, req)
		if err == nil && out == nil {
			continue
		}
		var ans turnAfterAnswer
		if err == nil {
			if uerr := json.Unmarshal(out, &ans); uerr != nil {
				err = fmt.Errorf("invalid result: %w", uerr)
			} else if ans.Continue != nil && strings.TrimSpace(ans.Continue.Text) == "" {
				err = errEmptyContinue
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				// The caller gave up (the turn was stopped); the plugin did not fail.
				return first, found
			}
			m.skipFailedParticipant(h.id(), HookSessionTurnAfter, req.SessionID, err)
			continue
		}
		if ans.Continue != nil && !found {
			first, found = TurnContinue{PluginID: h.id(), Text: strings.TrimSpace(ans.Continue.Text)}, true
		}
	}
	return first, found
}
