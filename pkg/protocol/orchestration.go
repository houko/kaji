package protocol

// Agent-to-agent orchestration types: active-turn delivery behaviors, marked message sources, and the policy that decides which Kaji MCP tools an agent receives.

// Active-turn behaviors for a message sent to an agent that is already running a turn.
const (
	// ActiveTurnQueue waits until the running turn ends.
	ActiveTurnQueue = "queue"
	// ActiveTurnSteer joins the running turn when the provider can steer, and otherwise interrupts it.
	ActiveTurnSteer = "steer"
	// ActiveTurnInterrupt stops the running turn and starts a new one with the message.
	ActiveTurnInterrupt = "interrupt"
)

// Kinds of marked agent message sources.
const (
	AgentMessageKindMessage      = "agent-message"
	AgentMessageKindNotification = "agent-notification"
	// AgentMessageKindUsageResume is the daemon continuing a turn once its account usage limit reset; it is recorded as a TimelineUsageResumed row, not as a user message.
	AgentMessageKindUsageResume = "usage-resume"
)

// Events carried by an agent-notification source.
const (
	AgentNotificationFinished           = "finished"
	AgentNotificationErrored            = "errored"
	AgentNotificationPermissionRequired = "permission-required"
	AgentNotificationClosed             = "closed"
)

// AgentMessageSource marks a prompt that was sent by another agent or by the daemon on an agent's behalf (for example a child agent's finish notification).
type AgentMessageSource struct {
	Kind    string `json:"kind"`
	AgentID string `json:"agentId"`
	Title   string `json:"title,omitempty"`
	Event   string `json:"event,omitempty"`
}

// Kaji MCP tool groups that can be switched off daemon-wide with DaemonConfig.DisabledKajiToolGroups.
const (
	KajiToolGroupOrchestration = "orchestration"
	KajiToolGroupSchedules     = "schedules"
	KajiToolGroupBrowser       = "browser"
)

// KajiToolGroups lists every Kaji MCP tool group in display order.
var KajiToolGroups = []string{KajiToolGroupOrchestration, KajiToolGroupSchedules, KajiToolGroupBrowser}

// KajiToolsPolicy limits the Kaji MCP tool catalog presented to agents of one provider. Omitting it enables the complete catalog.
type KajiToolsPolicy struct {
	Enabled       *bool    `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	DisabledTools []string `json:"disabledTools,omitempty" yaml:"disabled_tools,omitempty"`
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
