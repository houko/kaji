package protocol

import (
	"fmt"
	"slices"
	"strings"
)

// Session-to-session orchestration types: active-turn delivery behaviors, marked message sources, and the policy that decides which Kaji MCP tools a session receives.

// Active-turn behaviors for a message sent to a session that is already running a turn.
const (
	// ActiveTurnQueue waits until the running turn ends.
	ActiveTurnQueue = "queue"
	// ActiveTurnSteer joins the running turn when the provider can steer, and otherwise interrupts it.
	ActiveTurnSteer = "steer"
	// ActiveTurnInterrupt stops the running turn and starts a new one with the message.
	ActiveTurnInterrupt = "interrupt"
)

// Kinds of marked session message sources.
const (
	SessionMessageKindMessage      = "session-message"
	SessionMessageKindNotification = "session-notification"
	// SessionMessageKindUsageResume is the daemon continuing a turn once its account usage limit reset; it is recorded as a TimelineUsageResumed row, not as a user message.
	SessionMessageKindUsageResume = "usage-resume"
	// SessionMessageKindQuestion carries a child's ask_parent question to its parent; the parent answers with reply.
	SessionMessageKindQuestion = "session-question"
	// SessionMessageKindReply carries the parent's answer (or the ask timeout) back to the asking child.
	SessionMessageKindReply = "session-reply"
	// SessionMessageKindGoal is the daemon starting the next turn of the session's goal; it is recorded as a TimelineGoalTurn row, not as a user message.
	SessionMessageKindGoal = "goal"
	// SessionMessageKindPlugin is a plugin's session.turn.after asking the session to continue; Title is the plugin ID and the prompt is recorded as a plugin_continue row.
	SessionMessageKindPlugin = "plugin"
	// SessionMessageKindCompaction queues a compaction of the session's provider context behind its running turn; the queued text is the /compact command, and it is recorded as a TimelineCompaction row, not as a user message.
	SessionMessageKindCompaction = "compaction"
	// SessionMessageKindCompactRetry is the daemon sending a prompt again after compacting the context window that prompt's turn overflowed.
	SessionMessageKindCompactRetry = "compact-retry"
	// SessionMessageKindModelBackup is the daemon going on with a turn on a backup model after the turn's own model failed; it is recorded as a TimelineModelBackup row, not as a user message.
	SessionMessageKindModelBackup = "model-backup"
	// SessionMessageKindLock tells a session that a lock became its own or was taken from it; Title is the name of the lock, and no session is the source.
	SessionMessageKindLock = "lock"
	// SessionMessageKindChecks tells a session that checks of a change request failed; Title names the change request, and no session is the source.
	SessionMessageKindChecks = "checks"
)

// Events carried by a session-notification source.
const (
	SessionNotificationFinished           = "finished"
	SessionNotificationErrored            = "errored"
	SessionNotificationPermissionRequired = "permission-required"
	SessionNotificationClosed             = "closed"
	// SessionNotificationQuestionTimedOut marks the reply a child receives when its parent did not answer within the ask timeout.
	SessionNotificationQuestionTimedOut = "question-timed-out"
	// SessionNotificationLockGranted and SessionNotificationLockLost are the events of a lock source.
	SessionNotificationLockGranted = "lock-granted"
	SessionNotificationLockLost    = "lock-lost"
	// SessionNotificationChecksFailed and SessionNotificationChecksGivenUp are the events of a checks source. The second starts no turn: it notes that Kaji stopped sending the failures.
	SessionNotificationChecksFailed  = "checks-failed"
	SessionNotificationChecksGivenUp = "checks-given-up"
)

// SessionMessageSource marks a prompt that was sent by another session or by the daemon on a session's behalf (for example a child session's finish notification).
type SessionMessageSource struct {
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
	Title     string `json:"title,omitempty"`
	Event     string `json:"event,omitempty"`
	// TurnID is the turn of SessionID whose end a finish notice reports. A queued notice whose text was edited loses it.
	TurnID string `json:"turnId,omitempty"`
	// RequestID is the permission request of SessionID that a notice is about. A queued notice whose text was edited loses it.
	RequestID string `json:"requestId,omitempty"`
	// Handover and FromProvider name the failed model of a SessionMessageKindModelBackup turn.
	Handover     *ModelHandover `json:"handover,omitempty"`
	FromProvider string         `json:"fromProvider,omitempty"`
}

// Kaji MCP tool groups that can be switched off daemon-wide with DaemonConfig.DisabledKajiToolGroups.
const (
	KajiToolGroupOrchestration = "orchestration"
	KajiToolGroupSchedules     = "schedules"
	KajiToolGroupBrowser       = "browser"
	KajiToolGroupWorkspace     = "workspace"
	KajiToolGroupPullRequests  = "pull_requests"
	KajiToolGroupVisuals       = "visuals"
	// KajiToolGroupComputer is the computer_* tools, which also need DaemonConfig.SessionComputerUse.
	KajiToolGroupComputer = "computer"
)

// KajiToolGroups lists every Kaji MCP tool group in display order.
var KajiToolGroups = []string{KajiToolGroupOrchestration, KajiToolGroupWorkspace, KajiToolGroupSchedules, KajiToolGroupPullRequests, KajiToolGroupBrowser, KajiToolGroupComputer, KajiToolGroupVisuals}

// KajiToolGroupsLayoutVersion is the current tool group layout. Version 1 split the workspace/terminal tools and the pull request watch tools out of the orchestration group into the workspace and pull_requests groups.
const KajiToolGroupsLayoutVersion = 1

// MigrateKajiToolGroups upgrades DisabledKajiToolGroups written for an older group layout and stamps the current layout version. A legacy config that disabled orchestration also disabled the tools that now live in workspace and pull_requests, so those groups are disabled too. It reports whether the config changed. Configs already at the current version are left untouched, so a user can later enable workspace while keeping orchestration off.
func MigrateKajiToolGroups(c *DaemonConfig) bool {
	if c.KajiToolGroupsVersion >= KajiToolGroupsLayoutVersion {
		return false
	}
	if !c.KajiToolGroupEnabled(KajiToolGroupOrchestration) {
		for _, g := range []string{KajiToolGroupWorkspace, KajiToolGroupPullRequests} {
			if c.KajiToolGroupEnabled(g) {
				c.DisabledKajiToolGroups = append(c.DisabledKajiToolGroups, g)
			}
		}
	}
	c.KajiToolGroupsVersion = KajiToolGroupsLayoutVersion
	return true
}

// Tool exposure modes of a KajiToolsPolicy.
const (
	// KajiToolsModeAll lists every enabled tool at session start.
	KajiToolsModeAll = "all"
	// KajiToolsModeDeferred lists only the orchestration group plus tool_search and tool_call; the other groups load when tool_search matches them.
	KajiToolsModeDeferred = "deferred"
)

// ValidateKajiToolsModes rejects a per-provider kaji_tools mode other than all or deferred (compared case-insensitively; empty means all).
func ValidateKajiToolsModes(c DaemonConfig) error {
	ids := make([]string, 0, len(c.Providers))
	for id := range c.Providers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		p := c.Providers[id].KajiTools
		if p == nil || p.Mode == "" || strings.EqualFold(p.Mode, KajiToolsModeAll) || strings.EqualFold(p.Mode, KajiToolsModeDeferred) {
			continue
		}
		return fmt.Errorf("providers.%s.kaji_tools.mode must be %q or %q, got %q", id, KajiToolsModeAll, KajiToolsModeDeferred, p.Mode)
	}
	return nil
}

// KajiToolsPolicy limits the Kaji MCP tool catalog presented to sessions of one provider. Omitting it enables the complete catalog.
type KajiToolsPolicy struct {
	Enabled       *bool    `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	DisabledTools []string `json:"disabledTools,omitempty" yaml:"disabled_tools,omitempty"`
	// Mode is KajiToolsModeAll (the default) or KajiToolsModeDeferred.
	Mode string `json:"mode,omitempty" yaml:"mode,omitempty"`
}

// Deferred reports whether the policy defers every tool group except orchestration until tool_search loads it.
func (p *KajiToolsPolicy) Deferred() bool {
	return p != nil && strings.EqualFold(p.Mode, KajiToolsModeDeferred)
}

// ToolsEnabled reports whether the policy keeps the Kaji tool catalog on.
func (p *KajiToolsPolicy) ToolsEnabled() bool {
	return p == nil || p.Enabled == nil || *p.Enabled
}

// ToolEnabled reports whether the policy allows one tool by name.
func (p *KajiToolsPolicy) ToolEnabled(name string) bool {
	if !p.ToolsEnabled() {
		return false
	}
	if p == nil {
		return true
	}
	for _, t := range p.DisabledTools {
		if t == name {
			return false
		}
	}
	return true
}

// KajiToolGroupEnabled reports whether a tool group is enabled in the daemon config.
func (c DaemonConfig) KajiToolGroupEnabled(group string) bool {
	for _, g := range c.DisabledKajiToolGroups {
		if g == group {
			return false
		}
	}
	return true
}

// KajiToolsPolicyFor returns the per-provider tool policy, or nil when the provider has none.
func (c DaemonConfig) KajiToolsPolicyFor(providerID string) *KajiToolsPolicy {
	if conf, ok := c.Providers[providerID]; ok {
		return conf.KajiTools
	}
	return nil
}
