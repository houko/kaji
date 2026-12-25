//go:build !js

package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	HookAgentCreateBefore, HookAgentCreateAfter, HookAgentOpenBefore, HookAgentTurnBefore, HookToolPermissionBefore, HookAgentTurnAfter, HookAgentArchiveAfter,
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
	var contrib Contributions
	if proc != nil {
		contrib = proc.contributions()
	}
	var dirScripts map[string]string
	if p.Source != "builtin" {
		dirScripts = hookDirScripts(p.Path)
	}
	var out []protocol.PluginHook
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
			out = append(out, protocol.PluginHook{Name: name, Priority: hookPriority(p, name)})
		}
	}
	return out
}

// skipFailedParticipant records a participant of a mutable hook that failed or timed out: the hook goes on without it, and the plugin's log and a plugin notification (opening the agent) say why.
func (m *Manager) skipFailedParticipant(pluginID, hook, agentID string, err error) {
	failure := hookFailure(pluginID, hook, err)
	m.logRing(pluginID).add("stderr", failure.Error())
	in := NotificationInput{Title: hook + " failed", Body: err.Error(), Key: "hook-failure:" + hook}
	if agentID != "" {
		in.Open = &protocol.PluginNotificationOpen{Type: "agent", AgentID: agentID}
	}
	_, _, _ = m.dispatchNotification(pluginID, in)
}

// LogHookNote records in a plugin's log what became of a hook answer the daemon could not act on, such as a continue request the agent refused.
func (m *Manager) LogHookNote(pluginID, text string) {
	m.logRing(pluginID).add("kaji", text)
}

// --- agent.turn.before ---

// TurnPrompt is the prompt agent.turn.before shows: Text may be rewritten, Attachments are read-only.
type TurnPrompt struct {
	Text        string                     `json:"text"`
	Attachments []protocol.AgentAttachment `json:"attachments"`
}

// TurnBeforeRequest is agent.turn.before's input. AgentID and Cwd only route the call.
type TurnBeforeRequest struct {
	Agent   map[string]any `json:"agent"`
	TurnID  string         `json:"turnId"`
	Prompt  TurnPrompt     `json:"prompt"`
	Source  string         `json:"source"`
	AgentID string         `json:"-"`
	Cwd     string         `json:"-"`
}

// TurnBeforeResult is the prompt text after every agent.turn.before participant, or the cancel that dropped the turn.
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

// AgentTurnBefore chains agent.turn.before in priority order; each participant sees the text the previous one returned, and the first cancel stops the chain. A participant that fails, times out or answers something invalid is skipped (see HookAgentTurnBefore).
func (m *Manager) AgentTurnBefore(ctx context.Context, req TurnBeforeRequest) TurnBeforeResult {
	res := TurnBeforeResult{Text: req.Prompt.Text}
	for _, h := range m.participants(HookAgentTurnBefore) {
		in := req
		in.Prompt = TurnPrompt{Text: res.Text, Attachments: append([]protocol.AgentAttachment{}, req.Prompt.Attachments...)}
		out, err := h.call(ctx, HookAgentTurnBefore, req.Cwd, in)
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
			m.skipFailedParticipant(h.id(), HookAgentTurnBefore, req.AgentID, err)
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

// PermissionBeforeRequest is tool.permission.before's input. AgentID and Cwd only route the call.
type PermissionBeforeRequest struct {
	Agent   map[string]any                  `json:"agent"`
	Request protocol.AgentPermissionRequest `json:"request"`
	Action  PermissionAction                `json:"action"`
	AgentID string                          `json:"-"`
	Cwd     string                          `json:"-"`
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
			m.skipFailedParticipant(h.id(), HookToolPermissionBefore, req.AgentID, err)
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

// --- agent.turn.after ---

// TurnAfterRequest is agent.turn.after's input. AgentID and Cwd only route the call.
type TurnAfterRequest struct {
	Agent   map[string]any `json:"agent"`
	TurnID  string         `json:"turnId"`
	Outcome map[string]any `json:"outcome"`
	AgentID string         `json:"-"`
	Cwd     string         `json:"-"`
}

// TurnContinue is a participant's request that the agent go on with Text as a new turn.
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

// AgentTurnAfter calls every agent.turn.after participant in priority order and returns the first continue request. Callers run it off the turn's path: it waits for each participant in turn. A participant that fails, times out or answers something invalid is skipped.
func (m *Manager) AgentTurnAfter(ctx context.Context, req TurnAfterRequest) (TurnContinue, bool) {
	var first TurnContinue
	found := false
	for _, h := range m.participants(HookAgentTurnAfter) {
		out, err := h.call(ctx, HookAgentTurnAfter, req.Cwd, req)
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
			m.skipFailedParticipant(h.id(), HookAgentTurnAfter, req.AgentID, err)
			continue
		}
		if ans.Continue != nil && !found {
			first, found = TurnContinue{PluginID: h.id(), Text: strings.TrimSpace(ans.Continue.Text)}, true
		}
	}
	return first, found
}
