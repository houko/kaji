//go:build !js

package agent

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// KajiMCPServerName is the MCP server name under which the daemon's own tools are injected into agents.
const KajiMCPServerName = "kaji"

// KajiMCPPath is the daemon HTTP path serving the agent-facing MCP tools.
const KajiMCPPath = "/mcp/agents"

// Environment variables exported to every provider process so tools and the CLI know which agent is calling.
const (
	EnvAgentID     = "KAJI_AGENT_ID"
	EnvAgentCwd    = "KAJI_AGENT_CWD"
	EnvWorkspaceID = "KAJI_WORKSPACE_ID"
)

// FollowLimit is how long a child with pending work is followed before its last reply is reported.
const FollowLimit = 24 * time.Hour

// ownTurnGrace is how long an agent has to start a turn of its own after its last background subagent ended. Without one its followers are told that it finished.
const ownTurnGrace = 2 * time.Minute

const finishNotificationMessageLimit = 4000

// RuntimeTools configures how the daemon offers its own MCP tools to the agents it launches.
type RuntimeTools struct {
	// MCPURL is the absolute URL of the daemon's agent MCP endpoint; empty disables injection.
	MCPURL string
	// Enabled decides whether an agent of providerID receives the Kaji tools; agentOptIn is the agent's own InjectKajiTools flag.
	Enabled func(providerID string, agentOptIn bool) bool
	// AskTimeout returns how long an ask_parent question waits for a reply; nil or a non-positive duration waits indefinitely.
	AskTimeout func() time.Duration
}

// DeliveryReceipt describes what happened to a message delivered to an agent.
type DeliveryReceipt struct {
	Agent    protocol.AgentSnapshot `json:"agent"`
	Behavior string                 `json:"activeTurnBehavior"`
	Running  bool                   `json:"running"`
	Guidance string                 `json:"guidance"`
	// QueuedMessageID is the queue entry an agent sender's message waits in; empty when it started a turn or joined the running one.
	QueuedMessageID string `json:"queuedMessageId,omitempty"`
	// PendingFromSender lists the sender's other messages still waiting in the recipient's queue.
	PendingFromSender []QueueEntry `json:"pendingFromSender,omitempty"`
}

type orchestration struct {
	mu     sync.Mutex
	secret []byte
	tools  RuntimeTools
	launch map[string]store.AgentLaunchConfig
	subs   map[string]store.FinishSubscription
	subsByChild  map[string]map[string]struct{}
	subsByCaller map[string]map[string]struct{}
	// following holds the subscriptions whose remote child is being followed (see swarm.go); remotePoll is the constant remotePollInterval, shorter in tests.
	following   map[string]bool
	remotePoll  time.Duration
	fetchBranch BranchFetcher
	// swarms holds the swarms whose results are not out yet, by group ID; swarmChanged is told when one of their workers ends.
	swarms       map[string]store.Swarm
	swarmChanged func(swarmID, childID string)
	timers       map[string]*time.Timer
	followLimit  time.Duration
	// ownTurnGrace is the constant of that name, shorter in tests.
	ownTurnGrace time.Duration
	// questions holds open ask_parent questions by ID; questionTimers their deadlines.
	questions      map[string]store.ParentQuestion
	questionTimers map[string]*time.Timer
	// waitsForLock returns the lock whose queue an agent waits in.
	waitsForLock func(agentID string) (string, bool)
	// waitCheckInterval is the constant of that name, shorter in tests.
	waitCheckInterval time.Duration
}

func newOrchestration() *orchestration {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		panic(fmt.Sprintf("agent token secret: %v", err))
	}
	return &orchestration{
		secret:       secret,
		launch:       make(map[string]store.AgentLaunchConfig),
		subs:         make(map[string]store.FinishSubscription),
		subsByChild:  make(map[string]map[string]struct{}),
		subsByCaller: make(map[string]map[string]struct{}),
		timers:       make(map[string]*time.Timer),
		followLimit:  FollowLimit,
		following:    make(map[string]bool),
		swarms:       make(map[string]store.Swarm),
		remotePoll:   remotePollInterval,

		ownTurnGrace:      ownTurnGrace,
		waitCheckInterval: waitCheckInterval,

		questions:      make(map[string]store.ParentQuestion),
		questionTimers: make(map[string]*time.Timer),
	}
}

// loadOrchestration restores launch configs (system prompts survive a restart), finish subscriptions and open ask_parent questions.
func (m *Manager) loadOrchestration() error {
	m.mu.RLock()
	ids := make([]string, 0, len(m.agents))
	for id := range m.agents {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	for _, id := range ids {
		cfg, ok, err := m.store.GetAgentLaunchConfig(id)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		m.orch.mu.Lock()
		m.orch.launch[id] = cfg
		m.orch.mu.Unlock()
		m.mu.RLock()
		la := m.agents[id]
		m.mu.RUnlock()
		la.mu.Lock()
		la.systemPrompt = cfg.SystemPrompt
		la.mu.Unlock()
	}
	subs, err := m.store.ListFinishSubscriptions()
	if err != nil {
		return err
	}
	groups := make(map[string]bool)
	for _, sub := range subs {
		if m.Gone(sub.CallerAgentID) || (sub.Remote == nil && sub.Queued == nil && m.Gone(sub.ChildAgentID)) {
			_ = m.store.DeleteFinishSubscription(sub.ID)
			continue
		}
		if _, ok := m.Get(sub.CallerAgentID); !ok {
			continue
		}
		if _, ok := m.Get(sub.ChildAgentID); !ok && sub.Remote == nil && sub.Queued == nil {
			continue
		}
		m.orch.mu.Lock()
		m.orch.putSubLocked(sub)
		m.orch.mu.Unlock()
		if sub.FollowingSince != nil {
			m.armFollowLimit(sub)
			// What the child went on with may have ended with the previous daemon.
			time.AfterFunc(m.orch.ownTurnGrace, func() { m.reportSettled(sub.ChildAgentID) })
		}
		if sub.GroupID != "" {
			groups[sub.GroupID] = true
		}
	}
	if err := m.loadSwarms(groups); err != nil {
		return err
	}
	for id := range groups {
		// The daemon may have stopped between the last child's end and the message about it.
		time.AfterFunc(0, func() { m.deliverGathered(id) })
	}
	return m.loadParentQuestions()
}

// SetRuntimeTools configures MCP injection for turns started from now on.
func (m *Manager) SetRuntimeTools(rt RuntimeTools) {
	m.orch.mu.Lock()
	m.orch.tools = rt
	m.orch.mu.Unlock()
}

// SetLockWaits tells the manager which agents wait for a lock, and for which one. The end of such an agent's turn is not the end of its work.
func (m *Manager) SetLockWaits(waits func(agentID string) (string, bool)) {
	m.orch.mu.Lock()
	m.orch.waitsForLock = waits
	m.orch.mu.Unlock()
}

func (m *Manager) waitsForLock(agentID string) bool {
	_, waits := m.lockWait(agentID)
	return waits
}

func (m *Manager) lockWait(agentID string) (name string, waits bool) {
	m.orch.mu.Lock()
	lookup := m.orch.waitsForLock
	m.orch.mu.Unlock()
	if lookup == nil {
		return "", false
	}
	return lookup(agentID)
}

// inLaterTurn reports whether the agent already runs a turn after turnID.
func (m *Manager) inLaterTurn(agentID, turnID string) bool {
	snap, ok := m.Get(agentID)
	return ok && snap.Status == protocol.AgentStatusRunning && snap.ActiveTurnID != "" && snap.ActiveTurnID != turnID
}

// NotifyLock sends an agent the marked message that it got or lost the lock called name; event is one of the AgentNotificationLock events.
func (m *Manager) NotifyLock(agentID, event, name, text string) error {
	_, err := m.sendMessage(protocol.SendAgentMessageRequest{AgentID: agentID, Text: text}, &protocol.AgentMessageSource{Kind: protocol.AgentMessageKindLock, Title: name, Event: event})
	return err
}

// SetAgentTokenKey derives the agents' MCP tokens from key, a secret that stays the same across daemon restarts, so a session that outlives the daemon keeps its access. Without it the tokens of one daemon process stop working when it ends.
func (m *Manager) SetAgentTokenKey(key []byte) {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("kaji agent mcp token"))
	m.orch.mu.Lock()
	m.orch.secret = mac.Sum(nil)
	m.orch.mu.Unlock()
}

// AgentToken returns the capability token an agent presents to the daemon's MCP endpoint.
func (m *Manager) AgentToken(agentID string) string {
	m.orch.mu.Lock()
	secret := m.orch.secret
	m.orch.mu.Unlock()
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(agentID))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyAgentToken reports whether token authenticates agentID and the agent still exists.
func (m *Manager) VerifyAgentToken(agentID, token string) bool {
	if agentID == "" || token == "" {
		return false
	}
	if !hmac.Equal([]byte(m.AgentToken(agentID)), []byte(token)) {
		return false
	}
	_, ok := m.Get(agentID)
	return ok
}

func (m *Manager) saveLaunchConfig(agentID string, cfg protocol.AgentConfig) error {
	launch := store.AgentLaunchConfig{
		SystemPrompt:    cfg.SystemPrompt,
		McpServers:      cfg.McpServers,
		InjectKajiTools: cfg.InjectKajiTools,
	}
	if launch.SystemPrompt == "" && len(launch.McpServers) == 0 && !launch.InjectKajiTools {
		return nil
	}
	if err := m.store.SaveAgentLaunchConfig(agentID, launch); err != nil {
		return err
	}
	m.orch.mu.Lock()
	m.orch.launch[agentID] = launch
	m.orch.mu.Unlock()
	return nil
}

// turnMcpServers merges the agent's configured MCP servers with the daemon's own server. A server the user configured under the same name wins.
func (m *Manager) turnMcpServers(snap protocol.AgentSnapshot) map[string]protocol.McpServerConfig {
	m.orch.mu.Lock()
	launch := m.orch.launch[snap.ID]
	tools := m.orch.tools
	m.orch.mu.Unlock()

	out := make(map[string]protocol.McpServerConfig, len(launch.McpServers)+1)
	for name, cfg := range launch.McpServers {
		out[name] = cfg
	}
	if _, taken := out[KajiMCPServerName]; !taken && tools.MCPURL != "" && m.providerTakesMcp(snap.Provider) {
		if tools.Enabled == nil || tools.Enabled(snap.Provider, launch.InjectKajiTools) {
			out[KajiMCPServerName] = protocol.McpServerConfig{
				Type:    "http",
				URL:     tools.MCPURL + "?callerAgentId=" + url.QueryEscape(snap.ID),
				Headers: map[string]string{"Authorization": "Bearer " + m.AgentToken(snap.ID)},
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// KajiToolsOffered reports whether turns of an agent of providerID receive the daemon's own MCP server, applying the same checks as turnMcpServers. agentID names an existing agent whose InjectKajiTools opt-in counts; "" stands for an agent about to be created without one.
func (m *Manager) KajiToolsOffered(providerID, agentID string) bool {
	m.orch.mu.Lock()
	launch := m.orch.launch[agentID]
	tools := m.orch.tools
	m.orch.mu.Unlock()
	if _, taken := launch.McpServers[KajiMCPServerName]; taken || tools.MCPURL == "" || !m.providerTakesMcp(providerID) {
		return false
	}
	return tools.Enabled == nil || tools.Enabled(providerID, launch.InjectKajiTools)
}

func (m *Manager) providerTakesMcp(providerID string) bool {
	prov, ok := m.getRegistry().Get(providerID)
	return ok && prov.Capabilities().SupportsMcpServers
}

func (m *Manager) providerCanSteer(providerID string) bool {
	prov, ok := m.getRegistry().Get(providerID)
	if !ok {
		return false
	}
	sp, ok := prov.(providers.SteeringProvider)
	return ok && sp.SupportsSteering()
}

// SetWorktreeEnv installs what agents learn about the worktree of their workspace, such as the port that is its own; other workspaces have nothing to tell.
func (m *Manager) SetWorktreeEnv(fn func(workspaceID string) map[string]string) {
	m.worktreeEnv.Store(&fn)
}

// withWorktreeEnv layers the agent's configured environment over that of its worktree, as a workspace's own variables do for its scripts.
func (m *Manager) withWorktreeEnv(workspaceID string, configured map[string]string) map[string]string {
	fn := m.worktreeEnv.Load()
	if fn == nil || workspaceID == "" {
		return configured
	}
	return mergeTurnEnv((*fn)(workspaceID), configured)
}

// turnEnv is the per-agent environment exported to provider processes.
func turnEnv(snap protocol.AgentSnapshot) map[string]string {
	env := map[string]string{
		EnvAgentID:  snap.ID,
		EnvAgentCwd: snap.Cwd,
	}
	if snap.WorkspaceID != "" {
		env[EnvWorkspaceID] = snap.WorkspaceID
	}
	return env
}

// mergeTurnEnv layers the Kaji identity variables over the agent's configured environment so a user-supplied env can never spoof KAJI_AGENT_ID and friends.
func mergeTurnEnv(configured, identity map[string]string) map[string]string {
	out := make(map[string]string, len(configured)+len(identity))
	for k, v := range configured {
		out[k] = v
	}
	for k, v := range identity {
		out[k] = v
	}
	return out
}

// resolveCreateCaller makes an agent created by another agent its subagent and places it in the caller's workspace unless a workspace is given.
func (m *Manager) resolveCreateCaller(req protocol.CreateAgentRequest) (protocol.CreateAgentRequest, error) {
	if req.CallerAgentID != "" {
		caller, ok := m.Get(req.CallerAgentID)
		if !ok {
			return req, fmt.Errorf("caller agent %q not found", req.CallerAgentID)
		}
		if req.Config.ParentAgentID == "" {
			req.Config.ParentAgentID = caller.ID
		}
		if req.WorkspaceID == "" {
			req.WorkspaceID = caller.WorkspaceID
			if req.Cwd == "" {
				req.Cwd = caller.Cwd
			}
		}
	}
	if req.Cwd == "" && req.WorkspaceID != "" {
		if ws, ok, err := m.store.GetWorkspace(req.WorkspaceID); err == nil && ok {
			req.Cwd = ws.Cwd
		}
	}
	return req, nil
}

// inheritFromCaller fills in what an agent leaves out of a request for a child, after applyProfile had its say. Without a provider the child runs what its caller runs, or the model the user chose for such agents when it names no model either. A request that names a provider or model gets that provider's own defaults for the rest, since models and thinking levels belong to a provider. A child in the caller's project also follows the task rules the caller was given.
func (m *Manager) inheritFromCaller(req *protocol.CreateAgentRequest) {
	caller, ok := m.Get(req.CallerAgentID)
	if !ok {
		return
	}
	cfg := &req.Config
	if cfg.Provider == "" {
		run := protocol.ChildAgentModel{Provider: caller.Provider, Model: caller.Model, ThinkingOption: caller.ThinkingOption}
		if chosen := m.limitConfig().ChildAgentModel; cfg.Model == "" && m.providerReady(chosen.Provider) {
			run = chosen
		}
		cfg.Provider = run.Provider
		if cfg.Model == "" {
			cfg.Model = run.Model
			cfg.ThinkingOption = cmp.Or(cfg.ThinkingOption, run.ThinkingOption)
		}
	}
	if cfg.Rules == nil && m.sameProject(caller.WorkspaceID, req.WorkspaceID) {
		cfg.Rules = slices.Clone(caller.Rules)
	}
}

// providerReady reports whether an agent can run on a provider now: it is known, switched on and installed.
func (m *Manager) providerReady(id string) bool {
	p, ok := m.getRegistry().Get(id)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snap := p.Snapshot(ctx)
	return snap.Enabled && snap.Status == protocol.ProviderStatusReady
}

// sameProject reports whether two workspaces are the same one or belong to one project.
func (m *Manager) sameProject(a, b string) bool {
	if a == b {
		return true
	}
	wa, okA, errA := m.store.GetWorkspace(a)
	wb, okB, errB := m.store.GetWorkspace(b)
	return errA == nil && errB == nil && okA && okB && wa.ProjectID != "" && wa.ProjectID == wb.ProjectID
}

// SendMessage delivers a prompt to an agent, honoring SourceAgentID, ActiveTurnBehavior and NotifyOnFinish.
func (m *Manager) SendMessage(req protocol.SendAgentMessageRequest) (protocol.AgentSnapshot, error) {
	receipt, err := m.Deliver(req)
	return receipt.Agent, err
}

// Deliver sends a prompt and reports, for agent senders, what happens to it and how to change that.
func (m *Manager) Deliver(req protocol.SendAgentMessageRequest) (DeliveryReceipt, error) {
	target, ok := m.Get(req.AgentID)
	if !ok {
		return DeliveryReceipt{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	behavior := strings.TrimSpace(req.ActiveTurnBehavior)
	switch behavior {
	case "", protocol.ActiveTurnQueue, protocol.ActiveTurnSteer, protocol.ActiveTurnInterrupt:
	default:
		return DeliveryReceipt{}, fmt.Errorf("unknown activeTurnBehavior %q (want queue, steer or interrupt)", behavior)
	}
	if behavior == "" {
		behavior = protocol.ActiveTurnQueue
	}
	var src *protocol.AgentMessageSource
	if req.SourceAgentID != "" {
		if req.SourceAgentID == req.AgentID {
			return DeliveryReceipt{}, errors.New("an agent cannot send a message to itself")
		}
		sender, ok := m.Get(req.SourceAgentID)
		if !ok {
			return DeliveryReceipt{}, fmt.Errorf("source agent %q not found", req.SourceAgentID)
		}
		src = &protocol.AgentMessageSource{Kind: protocol.AgentMessageKindMessage, AgentID: sender.ID, Title: sender.Title}
		m.markReported(sender, target.ID)
	}
	// Subscribe before dispatch so a turn that ends at once is still reported; a message that is not delivered takes its subscription back.
	subID := ""
	if src != nil && req.NotifyOnFinish {
		subID = m.SubscribeFinish(src.AgentID, target.ID)
	}

	running := target.Status == protocol.AgentStatusRunning || target.Status == protocol.AgentStatusInitializing
	canSteer := m.providerCanSteer(target.Provider)
	receipt := DeliveryReceipt{Behavior: behavior, Running: running, Guidance: describeAgentMessage(behavior, running, canSteer)}
	var (
		snap protocol.AgentSnapshot
		err  error
	)
	snap, err = m.withReceipt(req, func(messageID string) (protocol.AgentSnapshot, error) {
		switch {
		case running && behavior == protocol.ActiveTurnSteer && canSteer:
			return m.steer(req, messageID, src)
		case running && behavior != protocol.ActiveTurnQueue:
			return m.interruptWith(req, messageID, src)
		}
		return m.deliverMessage(req, messageID, src)
	})
	if err != nil && subID != "" {
		m.dropSubscription(subID)
	}
	receipt.Agent = snap
	if err == nil && src != nil {
		// Each delivery allocates its own src, and a queued entry keeps that pointer, so pointer identity finds this message's entry.
		for _, q := range snap.QueuedMessages {
			if q.Source == src {
				receipt.QueuedMessageID = q.ID
				if behavior == protocol.ActiveTurnSteer && canSteer {
					// The running turn had no room for the message or was just ending.
					receipt.Guidance = describeAgentMessage(protocol.ActiveTurnQueue, running, canSteer)
				}
				break
			}
		}
		receipt.PendingFromSender = pendingFrom(snap, src.AgentID, receipt.QueuedMessageID)
		if n := len(receipt.PendingFromSender); n > 0 {
			receipt.Guidance += fmt.Sprintf(" You have %d other message(s) still waiting in this agent's queue (pendingFromSender). If this message corrects or extends them, fix the queue with update_queued_message, merge_queued_messages or remove_queued_message so the agent reads one current order instead of a correction.", n)
		}
	}
	return receipt, err
}

// interruptWith puts the message at the front of the queue and cancels the running turn, which then dispatches it.
func (m *Manager) interruptWith(req protocol.SendAgentMessageRequest, messageID string, src *protocol.AgentMessageSource) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[req.AgentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	la.mu.Lock()
	cancel := la.cancelTurn
	if cancel == nil {
		la.mu.Unlock()
		return m.deliverMessage(req, messageID, src)
	}
	msg := protocol.QueuedMessage{
		ID:              "q-" + uuid.NewString()[:8],
		Text:            req.Text,
		Attachments:     req.Attachments,
		CreatedAt:       time.Now().UTC(),
		ClientMessageID: messageID,
		Source:          src,
		// A message that interrupts the turn keeps its own stall limit.
		TurnStallMinutes: req.TurnStallMinutes,
	}
	la.snap.QueuedMessages = append([]protocol.QueuedMessage{msg}, la.snap.QueuedMessages...)
	la.dispatchAfterCancel = true
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	cancel()
	return saved, nil
}

// describeAgentMessage tells the sender, at admission, what happens to its message and how to change it.
func describeAgentMessage(behavior string, running, canSteer bool) string {
	const doNotRepeat = "The follow-up carries this message ahead of it, so do not send this message again."
	if !running {
		return "The agent is idle, so your message starts a turn now."
	}
	switch behavior {
	case protocol.ActiveTurnInterrupt:
		return "Interrupting the running turn. A new turn starts with your message."
	case protocol.ActiveTurnSteer:
		if canSteer {
			return "Steering the running turn. The agent reads your message at its next step and keeps working."
		}
		return "This agent's provider cannot steer, so your message interrupts the running turn. A new turn starts with your message."
	}
	waiting := "Queued, not delivered yet. The agent is working and reads your message when its current turn ends."
	if canSteer {
		return waiting + ` If the message cannot wait, send a short follow-up with activeTurnBehavior "steer" (it joins the running turn) or "interrupt" (it stops the turn and starts a new one). ` + doNotRepeat
	}
	return waiting + ` If the message cannot wait, send a short follow-up with activeTurnBehavior "interrupt" (it stops the turn and starts a new one). This agent's provider cannot steer, so "steer" also stops the turn. ` + doNotRepeat
}

// Timeline tool names for marked messages; clients render them as completed tool calls with the sender as label.
var notificationToolNames = map[string]string{
	protocol.AgentNotificationFinished:           "agent_finished",
	protocol.AgentNotificationErrored:            "agent_errored",
	protocol.AgentNotificationPermissionRequired: "agent_needs_permission",
	protocol.AgentNotificationClosed:             "agent_closed",
	protocol.AgentNotificationLockGranted:        "lock_granted",
	protocol.AgentNotificationLockLost:           "lock_lost",
}

// Timeline tool names for the other marked message kinds.
var sourcedKindToolNames = map[string]string{
	protocol.AgentMessageKindQuestion: "agent_question",
	protocol.AgentMessageKindReply:    "agent_reply",
	protocol.AgentMessageKindPlugin:   "plugin_continue",
}

// agentMessageCallPrefix starts the call ID of every row sourcedMessageItem makes.
const agentMessageCallPrefix = "kaji-agent-message:"

// sourcedMessageItem turns a prompt row into the completed tool-call row clients show for a message from another agent or the daemon.
func sourcedMessageItem(item protocol.TimelineItem, src *protocol.AgentMessageSource) protocol.TimelineItem {
	name := "agent_message"
	if src.Kind == protocol.AgentMessageKindNotification || src.Kind == protocol.AgentMessageKindLock {
		if n, ok := notificationToolNames[src.Event]; ok {
			name = n
		}
	} else if n, ok := sourcedKindToolNames[src.Kind]; ok {
		name = n
	}
	label := src.Title
	if label == "" {
		label = src.AgentID
	}
	detailType := protocol.ToolDetailSubAgent
	if src.Kind == protocol.AgentMessageKindLock {
		detailType = protocol.ToolDetailPlainText
	}
	return protocol.TimelineItem{
		Type:          protocol.TimelineToolCall,
		ID:            item.ID,
		TurnID:        item.TurnID,
		CallID:        agentMessageCallPrefix + item.ID,
		ToolName:      name,
		ToolStatus:    protocol.ToolCallCompleted,
		Attachments:   item.Attachments,
		CheckpointRef: item.CheckpointRef,
		Detail: &protocol.ToolCallDetail{
			Type:        detailType,
			SubAgentID:  src.AgentID,
			Description: label,
			Output:      item.Text,
		},
	}
}

// formatAgentMessage appends a marker naming the sender to the text a provider receives. The marker follows the body so the first character stays the sender's (providers read slash commands there), and `length` bounds the body so marker syntax inside it cannot split it.
func formatAgentMessage(id string, src *protocol.AgentMessageSource, text string) string {
	text = strings.TrimLeft(text, " \t\r\n")
	attrs := [][2]string{{"kind", src.Kind}, {"message-id", id}}
	if src.Kind == protocol.AgentMessageKindLock {
		attrs = append(attrs, [2]string{"lock", src.Title})
	} else {
		attrs = append(attrs, [2]string{"source-agent-id", src.AgentID})
		if src.Title != "" {
			attrs = append(attrs, [2]string{"source-agent-title", src.Title})
		}
	}
	if src.Event != "" {
		attrs = append(attrs, [2]string{"event", src.Event})
	}
	attrs = append(attrs, [2]string{"length", strconv.Itoa(len([]rune(text)))})
	var b strings.Builder
	b.WriteString(text)
	b.WriteString("\n\n<kaji-message")
	for _, a := range attrs {
		b.WriteString(" ")
		b.WriteString(a[0])
		b.WriteString(`="`)
		b.WriteString(escapeXMLAttr(a[1]))
		b.WriteString(`"`)
	}
	b.WriteString("/>")
	return b.String()
}

var xmlAttrReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func escapeXMLAttr(s string) string {
	return xmlAttrReplacer.Replace(s)
}

func (o *orchestration) putSubLocked(sub store.FinishSubscription) {
	if prev, ok := o.subs[sub.ID]; ok {
		if prev.ChildAgentID != sub.ChildAgentID {
			if m := o.subsByChild[prev.ChildAgentID]; m != nil {
				delete(m, sub.ID)
				if len(m) == 0 {
					delete(o.subsByChild, prev.ChildAgentID)
				}
			}
		}
		if prev.CallerAgentID != sub.CallerAgentID {
			if m := o.subsByCaller[prev.CallerAgentID]; m != nil {
				delete(m, sub.ID)
				if len(m) == 0 {
					delete(o.subsByCaller, prev.CallerAgentID)
				}
			}
		}
	}
	o.subs[sub.ID] = sub
	if o.subsByChild[sub.ChildAgentID] == nil {
		o.subsByChild[sub.ChildAgentID] = make(map[string]struct{})
	}
	o.subsByChild[sub.ChildAgentID][sub.ID] = struct{}{}
	if o.subsByCaller[sub.CallerAgentID] == nil {
		o.subsByCaller[sub.CallerAgentID] = make(map[string]struct{})
	}
	o.subsByCaller[sub.CallerAgentID][sub.ID] = struct{}{}
}

func (o *orchestration) deleteSubLocked(id string) {
	sub, ok := o.subs[id]
	if !ok {
		return
	}
	delete(o.subs, id)
	if m := o.subsByChild[sub.ChildAgentID]; m != nil {
		delete(m, id)
		if len(m) == 0 {
			delete(o.subsByChild, sub.ChildAgentID)
		}
	}
	if m := o.subsByCaller[sub.CallerAgentID]; m != nil {
		delete(m, id)
		if len(m) == 0 {
			delete(o.subsByCaller, sub.CallerAgentID)
		}
	}
}

// ---- finish subscriptions ----

// SubscribeFinish records that caller wants a message when child finishes, errors, needs permission or is closed, and returns the subscription ID. It replaces an earlier subscription for the same pair.
func (m *Manager) SubscribeFinish(callerID, childID string) string {
	if callerID == "" || childID == "" || callerID == childID {
		return ""
	}
	groupID := ""
	m.orch.mu.Lock()
	for id := range m.orch.subsByChild[childID] {
		sub := m.orch.subs[id]
		if sub.CallerAgentID == callerID {
			// More work for a gathered child keeps its group waiting for it.
			groupID = sub.GroupID
			m.orch.deleteSubLocked(id)
			m.stopFollowTimerLocked(id)
			_ = m.store.DeleteFinishSubscription(id)
		}
	}
	sub := store.FinishSubscription{
		ID:            "fs-" + uuid.NewString()[:8],
		CallerAgentID: callerID,
		ChildAgentID:  childID,
		GroupID:       groupID,
		CreatedAt:     time.Now().UTC(),
	}
	m.orch.putSubLocked(sub)
	m.orch.mu.Unlock()
	_ = m.store.SaveFinishSubscription(sub)
	return sub.ID
}

// FinishSubscriptions lists the subscriptions where agentID is the caller.
func (m *Manager) FinishSubscriptions(callerID string) []store.FinishSubscription {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	ids := m.orch.subsByCaller[callerID]
	if len(ids) == 0 {
		return nil
	}
	out := make([]store.FinishSubscription, 0, len(ids))
	for id := range ids {
		out = append(out, m.orch.subs[id])
	}
	return out
}

func (m *Manager) subsForChild(childID string) []store.FinishSubscription {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	ids := m.orch.subsByChild[childID]
	if len(ids) == 0 {
		return nil
	}
	var out []store.FinishSubscription
	for id := range ids {
		sub := m.orch.subs[id]
		if !sub.Done {
			out = append(out, sub)
		}
	}
	return out
}

// dropSubscription ends a subscription; the others of its group no longer wait for it.
func (m *Manager) dropSubscription(id string) {
	if groupID := m.forgetSubscription(id); groupID != "" {
		m.deliverGathered(groupID)
	}
}

func (m *Manager) forgetSubscription(id string) (groupID string) {
	m.orch.mu.Lock()
	groupID, childID := m.orch.subs[id].GroupID, m.orch.subs[id].ChildAgentID
	m.orch.deleteSubLocked(id)
	m.stopFollowTimerLocked(id)
	m.orch.mu.Unlock()
	_ = m.store.DeleteFinishSubscription(id)
	m.tellSwarm(groupID, childID)
	return groupID
}

func (m *Manager) stopFollowTimerLocked(id string) {
	if t, ok := m.orch.timers[id]; ok {
		t.Stop()
		delete(m.orch.timers, id)
	}
}

// UnsubscribeFinish ends what callerID still hears about childID. Whoever else follows the child is not affected, and a child that already ended stays in the message of its group.
func (m *Manager) UnsubscribeFinish(callerID, childID string) {
	for _, sub := range m.FinishSubscriptions(callerID) {
		if sub.ChildAgentID == childID && !sub.Done {
			m.dropSubscription(sub.ID)
		}
	}
}

// AbortFor is Abort on behalf of callerID, which needs no message about the end it causes. Stopping an agent between two turns does not end its work, so the caller keeps following that one.
func (m *Manager) AbortFor(callerID, agentID string) error {
	if snap, ok := m.Get(agentID); ok && callerID != "" && snap.ActiveTurnID != "" {
		m.UnsubscribeFinish(callerID, agentID)
	}
	return m.Abort(agentID)
}

// WaitForAgent is WaitForFinish on behalf of callerID, which is not told again about the end it waited for, even if the message about it is already queued. A caller that stopped waiting before the end, or whose turn is over, never saw the result and still gets the message.
func (m *Manager) WaitForAgent(ctx context.Context, callerID, agentID string) (protocol.WaitForFinishResponse, error) {
	before, _ := m.Get(callerID)
	res, turnID, err := m.waitForFinish(ctx, agentID)
	if err != nil || turnID == "" || ctx.Err() != nil {
		return res, err
	}
	if now, _ := m.Get(callerID); now.ActiveTurnID == "" || now.ActiveTurnID != before.ActiveTurnID {
		return res, nil
	}
	m.markTurnReported(agentID, callerID, turnID)
	m.withdrawTurnNotice(callerID, agentID, turnID)
	return res, nil
}

// withdrawTurnNotice takes the message about the end of childID's turn turnID off the caller's queue, if it still waits there unchanged.
func (m *Manager) withdrawTurnNotice(callerID, childID, turnID string) {
	_, _ = m.editQueue(callerID, func(snap protocol.AgentSnapshot) ([]protocol.QueuedMessage, error) {
		next := slices.DeleteFunc(slices.Clone(snap.QueuedMessages), func(q protocol.QueuedMessage) bool {
			return q.Source != nil && q.Source.Kind == protocol.AgentMessageKindNotification && q.Source.AgentID == childID && q.Source.TurnID == turnID
		})
		if len(next) == len(snap.QueuedMessages) {
			return nil, errNoNotice
		}
		return next, nil
	})
}

// errNoNotice leaves a queue without the notice to withdraw as it is.
var errNoNotice = errors.New("no such notice is queued")

// markReported notes that child messaged caller during its running turn, so that turn's end needs no separate notice.
func (m *Manager) markReported(child protocol.AgentSnapshot, callerID string) {
	if child.ActiveTurnID != "" {
		m.markTurnReported(child.ID, callerID, child.ActiveTurnID)
	}
}

// markTurnReported notes that callerID knows how childID's turn turnID ended or will hear it from the child.
func (m *Manager) markTurnReported(childID, callerID, turnID string) {
	m.orch.mu.Lock()
	var changed []store.FinishSubscription
	for id := range m.orch.subsByChild[childID] {
		sub := m.orch.subs[id]
		if sub.CallerAgentID == callerID {
			sub.ReportedTurnID = turnID
			m.orch.subs[id] = sub
			changed = append(changed, sub)
		}
	}
	m.orch.mu.Unlock()
	for _, sub := range changed {
		_ = m.store.SaveFinishSubscription(sub)
	}
}

// turnReported reports whether the subscription's caller already knows how the child's turn ended.
func (m *Manager) turnReported(subID, turnID string) bool {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	return turnID != "" && m.orch.subs[subID].ReportedTurnID == turnID
}

type finishNotice struct {
	reason string
	// turnID is the child's turn whose end the notice reports; empty when it reports something else.
	turnID      string
	event       string
	pendingWork bool
	followLimit bool
	permission  *protocol.AgentPermissionRequest
	// held is the cost cap or budget that keeps the child from taking another turn.
	held *protocol.TurnLimit
	// lastReply is the last response of a child on another host, whose timeline is not here.
	lastReply string
	// work says where the commits of a swarm worker are.
	work string
}

// notifyFinishSettled runs when a child's turn ends. Each turn end reports at once; when queued work will start the child's next turn, the notice says so and the subscription follows the child until it settles or FollowLimit passes.
func (m *Manager) notifyFinishSettled(child protocol.AgentSnapshot, turnID string, turnErr error, pendingWork bool) {
	if !pendingWork {
		m.releaseSwarmWorker(child)
	}
	for _, sub := range m.subsForChild(child.ID) {
		switch {
		case errors.Is(turnErr, context.Canceled) && pendingWork:
			// The turn was replaced by queued work (an interrupt); keep watching silently.
			m.startFollowing(sub)
		case errors.Is(turnErr, context.Canceled):
			m.endSubscription(sub, child, finishNotice{reason: "was canceled", event: protocol.AgentNotificationErrored}, turnID)
		case turnErr != nil:
			m.endSubscription(sub, child, finishNotice{reason: "errored", event: protocol.AgentNotificationErrored}, turnID)
		case heldAt(child, turnID) != nil:
			// The child stopped for its cost cap or budget; its next turn waits until the limit is raised.
			held := heldAt(child, turnID)
			reason := "stopped: it used up its budget"
			if held.Kind == protocol.LimitCostCap {
				reason = "stopped: it reached its cost cap"
			}
			m.endSubscription(sub, child, finishNotice{reason: reason, event: protocol.AgentNotificationFinished, held: held}, turnID)
		case pendingWork:
			m.startFollowing(sub)
			if sub.GroupID == "" {
				m.deliverTurnNotice(sub, child, finishNotice{reason: "finished", turnID: turnID, event: protocol.AgentNotificationFinished, pendingWork: true})
			}
		case m.waitsForLock(child.ID) || m.hasBackgroundSubagents(child.ID) || m.inLaterTurn(child.ID, turnID):
			// The child ended its turn to wait for a lock or for its own background subagents, which start its next one or already did; keep watching silently.
			m.startFollowing(sub)
		default:
			m.endSubscription(sub, child, finishNotice{reason: "finished", event: protocol.AgentNotificationFinished}, turnID)
		}
	}
}

// runsSubagents reports whether subagents of the provider's own still work after the turn that started them. The caller holds the agent's lock.
func runsSubagents(snap protocol.AgentSnapshot) bool {
	return slices.ContainsFunc(snap.ProviderSubagents, func(s protocol.ProviderSubagent) bool {
		return s.Background && !s.Status.Finished()
	})
}

func (m *Manager) hasBackgroundSubagents(agentID string) bool {
	la, ok := m.lookup(agentID)
	if !ok {
		return false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return runsSubagents(la.snap)
}

// awaitOwnTurnLocked runs when an agent's last background subagent ended. The provider usually starts a turn about that, whose end reports the agent; followers of an agent that stays idle are told after ownTurnGrace. The caller holds la.mu.
func (m *Manager) awaitOwnTurnLocked(la *liveAgent) {
	if la.subagentsDone != nil {
		la.subagentsDone.Stop()
	}
	agentID := la.snap.ID
	la.subagentsDone = time.AfterFunc(m.orch.ownTurnGrace, func() { m.reportSettled(agentID) })
}

// reportSettled tells the callers that follow an agent after a finished turn that it is done, unless something still keeps it going.
func (m *Manager) reportSettled(agentID string) {
	la, ok := m.lookup(agentID)
	if !ok {
		return
	}
	la.mu.Lock()
	child := la.snap
	goesOn := child.ActiveTurnID != "" || child.Status == protocol.AgentStatusInitializing || la.handover != nil || len(child.QueuedMessages) > 0 || runsSubagents(child)
	la.mu.Unlock()
	if goesOn || m.waitsForLock(agentID) {
		return
	}
	for _, sub := range m.subsForChild(agentID) {
		if sub.FollowingSince != nil {
			m.endSubscription(sub, child, finishNotice{reason: "finished", event: protocol.AgentNotificationFinished}, "")
		}
	}
}

// heldAt returns the cost cap or budget that the child's turn turnID ended in, or nil.
func heldAt(child protocol.AgentSnapshot, turnID string) *protocol.TurnLimit {
	if child.Limits == nil || !child.Limits.Stop.Holds() || child.Limits.Stop.TurnID != turnID {
		return nil
	}
	return child.Limits.Stop
}

// notifyFinishPermission reports a permission request; the subscription stays so the caller still hears how the child ends.
func (m *Manager) notifyFinishPermission(child protocol.AgentSnapshot, req protocol.AgentPermissionRequest) {
	for _, sub := range m.subsForChild(child.ID) {
		r := req
		m.deliverNotice(sub, child, finishNotice{reason: "needs permission", event: protocol.AgentNotificationPermissionRequired, permission: &r})
	}
}

// releaseOrchestration runs before an agent is deleted: callers following it hear it was closed, children waiting on its answer are released, and its own subscriptions, questions and launch config go away.
func (m *Manager) releaseOrchestration(agentID string) {
	if child, ok := m.Get(agentID); ok {
		m.notifyFinishClosed(child)
	}
	m.closeParentQuestions(agentID)
	for _, sub := range m.FinishSubscriptions(agentID) {
		m.forgetSubscription(sub.ID)
		m.forgetSwarm(sub.GroupID)
	}
	m.orch.mu.Lock()
	delete(m.orch.launch, agentID)
	m.orch.mu.Unlock()
	_ = m.store.DeleteAgentLaunchConfig(agentID)
}

// notifyFinishClosed tells every caller following child that it was closed (deleted or archived) and ends those subscriptions.
func (m *Manager) notifyFinishClosed(child protocol.AgentSnapshot) {
	for _, sub := range m.subsForChild(child.ID) {
		m.endSubscription(sub, child, finishNotice{reason: "was closed", event: protocol.AgentNotificationClosed}, "")
	}
}

func (m *Manager) startFollowing(sub store.FinishSubscription) {
	if sub.FollowingSince != nil {
		return
	}
	now := time.Now().UTC()
	m.orch.mu.Lock()
	cur, ok := m.orch.subs[sub.ID]
	if !ok {
		m.orch.mu.Unlock()
		return
	}
	cur.FollowingSince = &now
	m.orch.subs[sub.ID] = cur
	m.orch.mu.Unlock()
	_ = m.store.SaveFinishSubscription(cur)
	m.armFollowLimit(cur)
}

func (m *Manager) armFollowLimit(sub store.FinishSubscription) {
	if sub.FollowingSince == nil {
		return
	}
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	m.stopFollowTimerLocked(sub.ID)
	wait := time.Until(sub.FollowingSince.Add(m.orch.followLimit))
	if wait < 0 {
		wait = 0
	}
	id := sub.ID
	m.orch.timers[id] = time.AfterFunc(wait, func() { m.followLimitReached(id) })
}

func (m *Manager) followLimitReached(subID string) {
	m.orch.mu.Lock()
	sub, ok := m.orch.subs[subID]
	delete(m.orch.timers, subID)
	m.orch.mu.Unlock()
	if !ok {
		return
	}
	child, ok := m.Get(sub.ChildAgentID)
	if !ok {
		m.dropSubscription(subID)
		return
	}
	m.endSubscription(sub, child, finishNotice{reason: "finished", event: protocol.AgentNotificationFinished, followLimit: true}, "")
}

// deliverTurnNotice is deliverNotice for the end of a turn, which a caller that already knows of it is not told. The caller may learn of it from a wait that returns meanwhile: it marks the turn before it looks for the notice, so one of the two sides always takes the notice back.
func (m *Manager) deliverTurnNotice(sub store.FinishSubscription, child protocol.AgentSnapshot, n finishNotice) {
	if m.turnReported(sub.ID, n.turnID) {
		return
	}
	m.deliverNotice(sub, child, n)
	if m.turnReported(sub.ID, n.turnID) {
		m.withdrawTurnNotice(sub.CallerAgentID, child.ID, n.turnID)
	}
}

// deliverNotice queues a marked notification on the caller. A caller that is gone, closed or archived silently ends the subscription.
func (m *Manager) deliverNotice(sub store.FinishSubscription, child protocol.AgentSnapshot, n finishNotice) {
	caller, ok := m.Get(sub.CallerAgentID)
	if !ok || caller.Archived || caller.Status == protocol.AgentStatusClosed {
		m.dropSubscription(sub.ID)
		return
	}
	body := formatFinishNotificationBody(child, n, m.lastTurnReply(child.ID, n.turnID))
	src := &protocol.AgentMessageSource{
		Kind:    protocol.AgentMessageKindNotification,
		AgentID: child.ID,
		Title:   child.Title,
		Event:   n.event,
		TurnID:  n.turnID,
	}
	_, _ = m.sendMessage(protocol.SendAgentMessageRequest{AgentID: caller.ID, Text: body}, src)
}

func formatFinishNotificationBody(child protocol.AgentSnapshot, n finishNotice, lastAssistant string) string {
	lastAssistant = cmp.Or(n.lastReply, lastAssistant)
	sections := []string{fmt.Sprintf("Agent %s (%s) %s.", child.ID, child.Title, n.reason)}
	if n.reason == "errored" && child.LastError != "" {
		sections = append(sections, "Error: "+child.LastError)
	}
	if n.pendingWork {
		sections = append(sections, "It still has queued messages. You will be notified again when it settles, errors, or needs permission.")
	}
	if n.followLimit {
		sections = append(sections, "Kaji stopped following it while it still had pending work. Check the agent with `get_agent_status`.")
	}
	if n.held != nil {
		sections = append(sections, n.held.Text()+". Messages sent to it wait until its limit is raised with `set_agent_limits`.")
	}
	if n.work != "" {
		sections = append(sections, n.work)
	}
	if n.permission != nil {
		payload := fmt.Sprintf("{\n  \"agentId\": %q,\n  \"requestId\": %q,\n  \"toolName\": %q", child.ID, n.permission.ID, n.permission.ToolName)
		if n.permission.Title != "" {
			payload += fmt.Sprintf(",\n  \"title\": %q", n.permission.Title)
		}
		if n.permission.Command != "" {
			payload += fmt.Sprintf(",\n  \"command\": %q", n.permission.Command)
		}
		if n.permission.FilePath != "" {
			payload += fmt.Sprintf(",\n  \"filePath\": %q", n.permission.FilePath)
		}
		payload += "\n}"
		sections = append(sections,
			"Respond with `respond_to_permission` using the `agentId` and `requestId` below.",
			"<permission-request>\n"+payload+"\n</permission-request>")
	}
	if n.reason != "needs permission" {
		last := strings.TrimSpace(lastAssistant)
		if last != "" {
			if r := []rune(last); len(r) > finishNotificationMessageLimit {
				omitted := len(r) - finishNotificationMessageLimit
				last = string(r[:finishNotificationMessageLimit]) + fmt.Sprintf("\n[truncated %d chars; use get_agent_activity for the full response]", omitted)
			}
			sections = append(sections, "<agent-response>\n"+last+"\n</agent-response>")
		}
	}
	return strings.Join(sections, "\n\n")
}
