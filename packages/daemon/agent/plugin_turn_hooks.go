//go:build !js

package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agent/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Mutable plugin hooks on the agent's path: agent.turn.before rewrites or drops a turn's prompt, tool.permission.before decides a tool request before auto mode or the user sees it, and agent.turn.after may ask an idle agent to continue (see the hook constants in pkg/daemon/plugins/hooks.go for the plugin-facing contract).

// pluginContinueLimit is how many turns in a row one plugin may continue before the user has to speak again.
const pluginContinueLimit = 3

// errCanceledByPlugin settles a turn agent.turn.before dropped like a stopped turn, so the agent's next queued message still runs.
var errCanceledByPlugin = fmt.Errorf("canceled by plugin: %w", context.Canceled)

// TurnPrompt is the prompt agent.turn.before shows plugins: Text may be rewritten, Attachments are read-only, and Source is one of the protocol.PluginTurnSource values.
type TurnPrompt struct {
	Text        string
	Attachments []protocol.AgentAttachment
	Source      string
}

// TurnPromptResult is the prompt text after agent.turn.before, or the plugin that dropped the turn and its reason.
type TurnPromptResult struct {
	Text       string
	CanceledBy string
	Reason     string
}

// PermissionAction is the harness-independent view of a tool request that tool.permission.before shows next to the raw request.
type PermissionAction struct {
	Kind    string
	Tool    string
	Paths   []string
	Command string
	Cwd     string
}

// PermissionVerdict is a plugin's allow or deny of a tool request; UpdatedInput replaces the tool input of an allow.
type PermissionVerdict struct {
	PluginID     string
	Decision     string // protocol.PluginPermissionAllow or protocol.PluginPermissionDeny
	Reason       string
	UpdatedInput map[string]any
}

// turnInput is a turn's prompt as agent.turn.before sees it, with the daemon's framing added once the hooks ran.
type turnInput struct {
	text        string
	attachments []protocol.AgentAttachment
	source      string
	// frame turns the hooked text into the prompt the provider receives (another agent's message markup, a goal turn's directive); nil sends the text as is.
	frame func(text string) string
}

func (in turnInput) prompt(text string) string {
	if in.frame == nil {
		return text
	}
	return in.frame(text)
}

// goalTurnInput gives plugins an empty message for a goal turn and appends the daemon's directive, with its verdict contract, after whatever they add.
func goalTurnInput(in turnInput, directive string) turnInput {
	in.text = ""
	in.frame = func(text string) string {
		if strings.TrimSpace(text) == "" {
			return directive
		}
		return strings.TrimRight(text, " \t\r\n") + "\n\n" + directive
	}
	return in
}

// turnSourceLocked names where the prompt of a turn that is starting comes from; queued marks a prompt taken off the agent's queue. The first prompt after a schedule labels the agent with a new run is that run's. Caller holds la.mu.
func (la *liveAgent) turnSourceLocked(src *protocol.AgentMessageSource, queued bool) string {
	if src == nil {
		if run := la.snap.Labels[protocol.LabelScheduleRun]; run != "" && run != la.scheduleRun {
			la.scheduleRun = run
			return protocol.PluginTurnSourceSchedule
		}
		if queued {
			return protocol.PluginTurnSourceQueue
		}
		return protocol.PluginTurnSourceUser
	}
	switch src.Kind {
	case protocol.AgentMessageKindGoal:
		return protocol.PluginTurnSourceGoal
	case protocol.AgentMessageKindUsageResume:
		return protocol.PluginTurnSourceResume
	case protocol.AgentMessageKindPlugin:
		return protocol.PluginTurnSourcePlugin
	}
	return protocol.PluginTurnSourceAgent
}

// hookTurnPrompt runs agent.turn.before for a turn that is starting and returns the prompt the provider receives. ok is false when the turn already settled: a plugin dropped it, or it was stopped while the hooks ran.
func (m *Manager) hookTurnPrompt(ctx context.Context, la *liveAgent, turnID string, in turnInput, hooks LifecycleHooks) (prompt string, ok bool) {
	if hooks == nil {
		return in.prompt(in.text), true
	}
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	res := hooks.BeforeTurn(ctx, snap, turnID, TurnPrompt{Text: in.text, Attachments: in.attachments, Source: in.source})
	if err := ctx.Err(); err != nil {
		m.finishTurn(la, turnID, nil, err)
		final, _ := m.Get(snap.ID)
		hooks.TurnFinished(final, turnID, turnOutcome(err))
		return "", false
	}
	if res.CanceledBy != "" {
		m.cancelTurnByPlugin(la, snap.ID, turnID, in, res)
		final, _ := m.Get(snap.ID)
		hooks.TurnFinished(final, turnID, turnOutcome(errCanceledByPlugin))
		return "", false
	}
	return in.prompt(res.Text), true
}

// cancelTurnByPlugin records the prompt a plugin dropped and settles its turn like a stop that still lets the next queued message run. A user's own message goes back to the composer it was sent from.
func (m *Manager) cancelTurnByPlugin(la *liveAgent, agentID, turnID string, in turnInput, res TurnPromptResult) {
	_, _ = m.appendLiveTimelineItem(agentID, protocol.TimelineItem{
		Type:        protocol.TimelinePromptCanceled,
		ID:          "canceled-" + uuid.NewString()[:8],
		PluginID:    res.CanceledBy,
		Text:        in.text,
		Attachments: in.attachments,
		Cancel: &protocol.PromptCancel{
			Reason:           res.Reason,
			ReturnToComposer: in.source == protocol.PluginTurnSourceUser || in.source == protocol.PluginTurnSourceQueue,
		},
	})
	la.mu.Lock()
	la.dispatchAfterCancel = true
	la.mu.Unlock()
	m.finishTurn(la, turnID, nil, errCanceledByPlugin)
}

// pluginPermissionDecision asks tool.permission.before about a request that would reach auto mode or the user. done reports that a plugin allowed or denied it; the decision is recorded on the timeline like an auto review verdict, so it never reads as the user's.
func (m *Manager) pluginPermissionDecision(ctx context.Context, la *liveAgent, sink *managerSink, req protocol.AgentPermissionRequest) (resp protocol.PermissionResponseRequest, done bool) {
	hooks := m.lifecycleHooks()
	if hooks == nil {
		return protocol.PermissionResponseRequest{}, false
	}
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	a := autoreview.FromRequest(req, snap.Cwd)
	v, ok := hooks.BeforePermission(ctx, snap, req, PermissionAction{Kind: string(a.Kind), Tool: a.Tool, Paths: a.Paths, Command: a.Command, Cwd: a.Cwd})
	if !ok {
		return protocol.PermissionResponseRequest{}, false
	}
	review := protocol.AutoReview{Source: protocol.AutoReviewSourcePlugin, PluginID: v.PluginID, ToolName: req.ToolName, Target: a.Target(), Reason: v.Reason}
	resp = protocol.PermissionResponseRequest{AgentID: req.AgentID, PermissionID: req.ID}
	if v.Decision == protocol.PluginPermissionAllow {
		review.Decision = protocol.AutoReviewAllow
		resp.Decision = protocol.PermissionAllowOnce
		resp.UpdatedInput = v.UpdatedInput
	} else {
		review.Decision = protocol.AutoReviewBlock
		resp.Decision = protocol.PermissionDeny
		resp.Message = "Plugin " + v.PluginID + " denied this action."
		if v.Reason != "" {
			resp.Message = "Plugin " + v.PluginID + " denied this action: " + v.Reason
		}
	}
	sink.OnAutoReview(review)
	return resp, true
}

// pluginContinueGuard is the agent.turn.after loop guard: the plugin that continued the agent's last turns and how many in a row.
type pluginContinueGuard struct {
	pluginID string
	streak   int
}

// observe updates the guard for a prompt the agent takes: the user's own message resets it, and a plugin's continue extends that plugin's streak.
func (g *pluginContinueGuard) observe(src *protocol.AgentMessageSource) {
	switch {
	case src == nil:
		*g = pluginContinueGuard{}
	case src.Kind == protocol.AgentMessageKindPlugin:
		if g.pluginID == src.Title {
			g.streak++
		} else {
			*g = pluginContinueGuard{pluginID: src.Title, streak: 1}
		}
	}
}

// pluginContinueBlockedLocked says why the agent cannot take pluginID's continue request now, or "" when it can: it must be idle with no queued message, goal, pending permission or question, and pluginID must not have continued the last pluginContinueLimit turns in a row. Caller holds la.mu.
func (la *liveAgent) pluginContinueBlockedLocked(pluginID string) string {
	s := la.snap
	switch {
	case la.deleted || s.Archived || s.Status == protocol.AgentStatusClosed:
		return "the agent is archived or closed"
	case la.rewinding || la.moving || s.Status == protocol.AgentStatusRunning || s.Status == protocol.AgentStatusInitializing:
		return "the agent is busy"
	case len(s.QueuedMessages) > 0:
		return "the agent has queued input"
	case s.Goal != nil && (s.Goal.Status == protocol.GoalActive || s.Goal.Status == protocol.GoalUsageLimited):
		return "the agent is working on a goal"
	case len(s.PendingPermissions) > 0 || len(s.PendingQuestions) > 0:
		return "the agent is waiting for the user"
	case s.UsageLimit.WaitingForReset():
		return "the agent is waiting for its usage limit to reset"
	case la.continueGuard.pluginID == pluginID && la.continueGuard.streak >= pluginContinueLimit:
		return fmt.Sprintf("it continued the last %d turns in a row; the user has to send a message first", pluginContinueLimit)
	}
	return ""
}

// ContinueFromPlugin starts a turn with text because pluginID's agent.turn.after asked the agent to continue after turn turnID. It is refused when another turn settled since, or when pluginContinueBlockedLocked objects.
func (m *Manager) ContinueFromPlugin(agentID, turnID, pluginID, text string) error {
	la, ok := m.lookup(agentID)
	if !ok {
		return fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	reason := ""
	if la.lastTurnID != turnID {
		reason = "the agent moved on since that turn"
	} else {
		reason = la.pluginContinueBlockedLocked(pluginID)
	}
	la.mu.Unlock()
	if reason != "" {
		return fmt.Errorf("plugin %s cannot continue the agent: %s", pluginID, reason)
	}
	_, err := m.sendMessage(protocol.SendAgentMessageRequest{AgentID: agentID, Text: text}, &protocol.AgentMessageSource{Kind: protocol.AgentMessageKindPlugin, Title: pluginID})
	return err
}
