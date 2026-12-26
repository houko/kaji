//go:build !js

package session

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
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

// KajiMCPServerName is the MCP server name under which the daemon's own tools are injected into sessions.
const KajiMCPServerName = "kaji"

// KajiMCPPath is the daemon HTTP path serving the session-facing MCP tools.
const KajiMCPPath = "/mcp/sessions"

// Environment variables exported to every provider process so tools and the CLI know which session is calling.
const (
	EnvSessionID   = "KAJI_SESSION_ID"
	EnvSessionCwd  = "KAJI_SESSION_CWD"
	EnvWorkspaceID = "KAJI_WORKSPACE_ID"
)

// FollowLimit is how long a child with pending work is followed before its last reply is reported.
const FollowLimit = 24 * time.Hour

// ownTurnGrace is how long a session has to start a turn of its own after its last background subagent ended. Without one its followers are told that it finished.
const ownTurnGrace = 2 * time.Minute

const finishNotificationMessageLimit = 4000

// RuntimeTools configures how the daemon offers its own MCP tools to the sessions it launches.
type RuntimeTools struct {
	// MCPURL is the absolute URL of the daemon's session MCP endpoint; empty disables injection.
	MCPURL string
	// Enabled decides whether a session of providerID receives the Kaji tools; sessionOptIn is the session's own InjectKajiTools flag.
	Enabled func(providerID string, sessionOptIn bool) bool
	// AskTimeout returns how long an ask_parent question waits for a reply; nil or a non-positive duration waits indefinitely.
	AskTimeout func() time.Duration
}

// DeliveryReceipt describes what happened to a message delivered to a session.
type DeliveryReceipt struct {
	Session  protocol.SessionSnapshot `json:"session"`
	Behavior string                   `json:"activeTurnBehavior"`
	Running  bool                     `json:"running"`
	Guidance string                   `json:"guidance"`
	// QueuedMessageID is the queue entry a session sender's message waits in; empty when it started a turn or joined the running one.
	QueuedMessageID string `json:"queuedMessageId,omitempty"`
	// PendingFromSender lists the sender's other messages still waiting in the recipient's queue.
	PendingFromSender []QueueEntry `json:"pendingFromSender,omitempty"`
}

type orchestration struct {
	mu           sync.RWMutex
	secret       []byte
	tools        RuntimeTools
	launch       map[string]store.SessionLaunchConfig
	subs         map[string]store.FinishSubscription
	subsByChild  map[string][]string
	subsByCaller map[string][]string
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
	// retryDelay is the constant swarmRetryDelay, shorter in tests.
	retryDelay time.Duration
	// budgetCheck is the constant swarmBudgetCheck and budgetMinute a minute of a swarm's budget, shorter in tests.
	budgetCheck, budgetMinute time.Duration
	// questions holds open ask_parent questions by ID; questionTimers their deadlines.
	questions      map[string]store.ParentQuestion
	questionTimers map[string]*time.Timer
	// waitsForLock returns the lock whose queue a session waits in.
	waitsForLock func(sessionID string) (string, bool)
	// waitCheckInterval is the constant of that name, shorter in tests.
	waitCheckInterval time.Duration
	// cutMu is held while the callers of cut sessions are told, so none is told twice; cutTold is set once that was done for all of them. It is locked before every other lock.
	cutMu   sync.Mutex
	cutTold bool
}

func newOrchestration() *orchestration {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		panic(fmt.Sprintf("session token secret: %v", err))
	}
	return &orchestration{
		secret:       secret,
		launch:       make(map[string]store.SessionLaunchConfig),
		subs:         make(map[string]store.FinishSubscription),
		subsByChild:  make(map[string][]string),
		subsByCaller: make(map[string][]string),
		timers:       make(map[string]*time.Timer),
		followLimit:  FollowLimit,
		following:    make(map[string]bool),
		swarms:       make(map[string]store.Swarm),
		remotePoll:   remotePollInterval,
		retryDelay:   swarmRetryDelay,

		ownTurnGrace:      ownTurnGrace,
		waitCheckInterval: waitCheckInterval,

		questions:      make(map[string]store.ParentQuestion),
		questionTimers: make(map[string]*time.Timer),
	}
}

// loadOrchestration restores launch configs (system prompts survive a restart), finish subscriptions and open ask_parent questions.
func (m *Manager) loadOrchestration() error {
	m.mu.RLock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	for _, id := range ids {
		cfg, ok, err := m.store.GetSessionLaunchConfig(id)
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
		la := m.sessions[id]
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
		if m.Gone(sub.CallerSessionID) || (sub.Remote == nil && sub.Queued == nil && m.Gone(sub.ChildSessionID)) {
			_ = m.store.DeleteFinishSubscription(sub.ID)
			continue
		}
		if _, ok := m.Get(sub.CallerSessionID); !ok {
			continue
		}
		if _, ok := m.Get(sub.ChildSessionID); !ok && sub.Remote == nil && sub.Queued == nil {
			continue
		}
		m.orch.mu.Lock()
		m.orch.putSubLocked(sub)
		m.orch.mu.Unlock()
		if sub.FollowingSince != nil {
			m.armFollowLimit(sub)
			// What the child went on with may have ended with the previous daemon.
			time.AfterFunc(m.orch.ownTurnGrace, func() { m.reportSettled(sub.ChildSessionID) })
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

// SetLockWaits tells the manager which sessions wait for a lock, and for which one. The end of such a session's turn is not the end of its work.
func (m *Manager) SetLockWaits(waits func(sessionID string) (string, bool)) {
	m.orch.mu.Lock()
	m.orch.waitsForLock = waits
	m.orch.mu.Unlock()
}

func (m *Manager) waitsForLock(sessionID string) bool {
	_, waits := m.lockWait(sessionID)
	return waits
}

func (m *Manager) lockWait(sessionID string) (name string, waits bool) {
	m.orch.mu.Lock()
	lookup := m.orch.waitsForLock
	m.orch.mu.Unlock()
	if lookup == nil {
		return "", false
	}
	return lookup(sessionID)
}

// inLaterTurn reports whether the session already runs a turn after turnID.
func (m *Manager) inLaterTurn(sessionID, turnID string) bool {
	snap, ok := m.Get(sessionID)
	return ok && snap.Status == protocol.SessionStatusRunning && snap.ActiveTurnID != "" && snap.ActiveTurnID != turnID
}

// NotifyLock sends a session the marked message that it got or lost the lock called name; event is one of the SessionNotificationLock events.
func (m *Manager) NotifyLock(sessionID, event, name, text string) error {
	_, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text}, &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindLock, Title: name, Event: event})
	return err
}

// SetSessionTokenKey derives the sessions' MCP tokens from key, a secret that stays the same across daemon restarts, so a session that outlives the daemon keeps its access. Without it the tokens of one daemon process stop working when it ends.
func (m *Manager) SetSessionTokenKey(key []byte) {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("kaji session mcp token"))
	m.orch.mu.Lock()
	m.orch.secret = mac.Sum(nil)
	m.orch.mu.Unlock()
}

// SessionToken returns the capability token a session presents to the daemon's MCP endpoint.
func (m *Manager) SessionToken(sessionID string) string {
	m.orch.mu.Lock()
	secret := m.orch.secret
	m.orch.mu.Unlock()
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(sessionID))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifySessionToken reports whether token authenticates sessionID and the session still exists.
func (m *Manager) VerifySessionToken(sessionID, token string) bool {
	if sessionID == "" || token == "" {
		return false
	}
	if !hmac.Equal([]byte(m.SessionToken(sessionID)), []byte(token)) {
		return false
	}
	_, ok := m.Get(sessionID)
	return ok
}

func (m *Manager) saveLaunchConfig(sessionID string, cfg protocol.SessionConfig) error {
	launch := store.SessionLaunchConfig{
		SystemPrompt:    cfg.SystemPrompt,
		McpServers:      cfg.McpServers,
		InjectKajiTools: cfg.InjectKajiTools,
	}
	if launch.SystemPrompt == "" && len(launch.McpServers) == 0 && !launch.InjectKajiTools {
		return nil
	}
	if err := m.store.SaveSessionLaunchConfig(sessionID, launch); err != nil {
		return err
	}
	m.orch.mu.Lock()
	m.orch.launch[sessionID] = launch
	m.orch.mu.Unlock()
	return nil
}

// SetSharedMcpServers installs the MCP servers a workspace's sessions get besides those of their own configuration.
func (m *Manager) SetSharedMcpServers(fn func(workspaceID, sessionID string) map[string]protocol.McpServerConfig) {
	m.sharedMcp.Store(&fn)
}

// turnMcpServers merges the shared MCP servers, those of the session's configuration and the daemon's own server. A server the user configured for the session wins over one of the same name.
func (m *Manager) turnMcpServers(snap protocol.SessionSnapshot) map[string]protocol.McpServerConfig {
	m.orch.mu.Lock()
	launch := m.orch.launch[snap.ID]
	tools := m.orch.tools
	m.orch.mu.Unlock()

	out := make(map[string]protocol.McpServerConfig, len(launch.McpServers)+1)
	// Nobody chose the shared servers for this session, so an agent that takes none simply goes without.
	if shared := m.sharedMcp.Load(); shared != nil && m.providerTakesMcp(snap.Provider) {
		maps.Copy(out, (*shared)(snap.WorkspaceID, snap.ID))
	}
	for name, cfg := range launch.McpServers {
		out[name] = cfg
	}
	if _, taken := out[KajiMCPServerName]; !taken && tools.MCPURL != "" && m.providerTakesMcp(snap.Provider) {
		if tools.Enabled == nil || tools.Enabled(snap.Provider, launch.InjectKajiTools) {
			out[KajiMCPServerName] = protocol.McpServerConfig{
				Type:    "http",
				URL:     tools.MCPURL + "?callerSessionId=" + url.QueryEscape(snap.ID),
				Headers: map[string]string{"Authorization": "Bearer " + m.SessionToken(snap.ID)},
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// KajiToolsOffered reports whether turns of a session of providerID receive the daemon's own MCP server, applying the same checks as turnMcpServers. sessionID names an existing session whose InjectKajiTools opt-in counts; "" stands for a session about to be created without one.
func (m *Manager) KajiToolsOffered(providerID, sessionID string) bool {
	m.orch.mu.Lock()
	launch := m.orch.launch[sessionID]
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

// SetWorktreeEnv installs what sessions learn about the worktree of their workspace, such as the port that is its own; other workspaces have nothing to tell.
func (m *Manager) SetWorktreeEnv(fn func(workspaceID string) map[string]string) {
	m.worktreeEnv.Store(&fn)
}

// SetWorkspaceFolders installs what tells sessions of the further folders of their workspace.
func (m *Manager) SetWorkspaceFolders(fn func(workspaceID string) []string) {
	m.workspaceFolders.Store(&fn)
}

// foldersOf are the further folders of a session's workspace that its provider is to work in.
func (m *Manager) foldersOf(snap protocol.SessionSnapshot) []string {
	fn := m.workspaceFolders.Load()
	if fn == nil || snap.WorkspaceID == "" {
		return nil
	}
	return (*fn)(snap.WorkspaceID)
}

// withWorktreeEnv layers the session's configured environment over that of its worktree, as a workspace's own variables do for its scripts.
func (m *Manager) withWorktreeEnv(workspaceID string, configured map[string]string) map[string]string {
	fn := m.worktreeEnv.Load()
	if fn == nil || workspaceID == "" {
		return configured
	}
	return mergeTurnEnv((*fn)(workspaceID), configured)
}

// turnEnv is the per-session environment exported to provider processes.
func turnEnv(snap protocol.SessionSnapshot) map[string]string {
	env := map[string]string{
		EnvSessionID:  snap.ID,
		EnvSessionCwd: snap.Cwd,
	}
	if snap.WorkspaceID != "" {
		env[EnvWorkspaceID] = snap.WorkspaceID
	}
	return env
}

// mergeTurnEnv layers the Kaji identity variables over the session's configured environment so a user-supplied env can never spoof KAJI_SESSION_ID and friends.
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

// resolveCreateCaller makes a session created by another session its subagent and places it in the caller's workspace unless a workspace is given.
func (m *Manager) resolveCreateCaller(req protocol.CreateSessionRequest) (protocol.CreateSessionRequest, error) {
	if req.CallerSessionID != "" {
		caller, ok := m.Get(req.CallerSessionID)
		if !ok {
			return req, fmt.Errorf("caller session %q not found", req.CallerSessionID)
		}
		if req.Config.ParentSessionID == "" {
			req.Config.ParentSessionID = caller.ID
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

// inheritFromCaller fills in what a session leaves out of a request for a child, after applyProfile had its say. Without a provider the child runs what its caller runs, or the model the user chose for such sessions when it names no model either. A request that names a provider or model gets that provider's own defaults for the rest, since models and thinking levels belong to a provider. A child in the caller's project also follows the task rules the caller was given.
func (m *Manager) inheritFromCaller(req *protocol.CreateSessionRequest) {
	caller, ok := m.Get(req.CallerSessionID)
	if !ok {
		return
	}
	cfg := &req.Config
	if cfg.Provider == "" {
		run := protocol.ChildSessionModel{Provider: caller.Provider, Model: caller.Model, ThinkingOption: caller.ThinkingOption}
		if chosen := m.limitConfig().ChildSessionModel; cfg.Model == "" && m.providerReady(chosen.Provider) {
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

// providerReady reports whether a session can run on a provider now: it is known, switched on and installed.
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

// SendMessage delivers a prompt to a session, honoring SourceSessionID, ActiveTurnBehavior and NotifyOnFinish.
func (m *Manager) SendMessage(req protocol.SendSessionMessageRequest) (protocol.SessionSnapshot, error) {
	receipt, err := m.Deliver(req)
	return receipt.Session, err
}

// Deliver sends a prompt and reports, for session senders, what happens to it and how to change that.
func (m *Manager) Deliver(req protocol.SendSessionMessageRequest) (DeliveryReceipt, error) {
	target, ok := m.Get(req.SessionID)
	if !ok {
		return DeliveryReceipt{}, fmt.Errorf("session %q not found", req.SessionID)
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
	var src *protocol.SessionMessageSource
	if req.SourceSessionID != "" {
		if req.SourceSessionID == req.SessionID {
			return DeliveryReceipt{}, errors.New("a session cannot send a message to itself")
		}
		sender, ok := m.Get(req.SourceSessionID)
		if !ok {
			return DeliveryReceipt{}, fmt.Errorf("source session %q not found", req.SourceSessionID)
		}
		src = &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage, SessionID: sender.ID, Title: sender.Title}
		m.markReported(sender, target.ID)
	}

	running := target.Status == protocol.SessionStatusRunning || target.Status == protocol.SessionStatusInitializing
	canSteer := m.providerCanSteer(target.Provider)
	receipt := DeliveryReceipt{Behavior: behavior, Running: running, Guidance: describeSessionMessage(behavior, running, canSteer)}
	var (
		snap protocol.SessionSnapshot
		err  error
	)
	snap, err = m.withReceipt(req, func(messageID string) (protocol.SessionSnapshot, error) {
		switch {
		case running && behavior == protocol.ActiveTurnSteer && canSteer:
			return m.steer(req, messageID, src)
		case running && behavior != protocol.ActiveTurnQueue:
			return m.interruptWith(req, messageID, src)
		}
		return m.deliverMessage(req, messageID, src)
	})
	receipt.Session = snap
	if err == nil && src != nil {
		// Each delivery allocates its own src, and a queued entry keeps that pointer, so pointer identity finds this message's entry.
		for _, q := range snap.QueuedMessages {
			if q.Source == src {
				receipt.QueuedMessageID = q.ID
				if behavior == protocol.ActiveTurnSteer && canSteer {
					// The running turn had no room for the message or was just ending.
					receipt.Guidance = describeSessionMessage(protocol.ActiveTurnQueue, running, canSteer)
				}
				break
			}
		}
		receipt.PendingFromSender = pendingFrom(snap, src.SessionID, receipt.QueuedMessageID)
		if n := len(receipt.PendingFromSender); n > 0 {
			receipt.Guidance += fmt.Sprintf(" You have %d other message(s) still waiting in this session's queue (pendingFromSender). If this message corrects or extends them, fix the queue with update_queued_message, merge_queued_messages or remove_queued_message so the session reads one current order instead of a correction.", n)
		}
	}
	return receipt, err
}

// interruptWith puts the message at the front of the queue and cancels the running turn, which then dispatches it.
func (m *Manager) interruptWith(req protocol.SendSessionMessageRequest, messageID string, src *protocol.SessionMessageSource) (protocol.SessionSnapshot, error) {
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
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
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
		m.followMessage(req, src)
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	cancel()
	return saved, nil
}

// describeSessionMessage tells the sender, at admission, what happens to its message and how to change it.
func describeSessionMessage(behavior string, running, canSteer bool) string {
	const doNotRepeat = "The follow-up carries this message ahead of it, so do not send this message again."
	if !running {
		return "The session is idle, so your message starts a turn now."
	}
	switch behavior {
	case protocol.ActiveTurnInterrupt:
		return "Interrupting the running turn. A new turn starts with your message."
	case protocol.ActiveTurnSteer:
		if canSteer {
			return "Steering the running turn. The session reads your message at its next step and keeps working."
		}
		return "This session's provider cannot steer, so your message interrupts the running turn. A new turn starts with your message."
	}
	waiting := "Queued, not delivered yet. The session is working and reads your message when its current turn ends."
	if canSteer {
		return waiting + ` If the message cannot wait, send a short follow-up with activeTurnBehavior "steer" (it joins the running turn) or "interrupt" (it stops the turn and starts a new one). ` + doNotRepeat
	}
	return waiting + ` If the message cannot wait, send a short follow-up with activeTurnBehavior "interrupt" (it stops the turn and starts a new one). This session's provider cannot steer, so "steer" also stops the turn. ` + doNotRepeat
}

// Timeline tool names for marked messages; clients render them as completed tool calls with the sender as label.
var notificationToolNames = map[string]string{
	protocol.SessionNotificationFinished:           "session_finished",
	protocol.SessionNotificationErrored:            "session_errored",
	protocol.SessionNotificationPermissionRequired: "session_needs_permission",
	protocol.SessionNotificationClosed:             "session_closed",
	protocol.SessionNotificationLockGranted:        "lock_granted",
	protocol.SessionNotificationLockLost:           "lock_lost",
	protocol.SessionNotificationChecksFailed:       "checks_failed",
	protocol.SessionNotificationChecksGivenUp:      "checks_given_up",
}

// Timeline tool names for the other marked message kinds.
var sourcedKindToolNames = map[string]string{
	protocol.SessionMessageKindQuestion: "session_question",
	protocol.SessionMessageKindReply:    "session_reply",
	protocol.SessionMessageKindPlugin:   "plugin_continue",
}

// sessionMessageCallPrefix starts the call ID of every row sourcedMessageItem makes.
const sessionMessageCallPrefix = "kaji-session-message:"

// daemonSourceAttr is the attribute that names what a message of the daemon itself is about, or "" for one that has a session or a plugin as its source.
func daemonSourceAttr(src *protocol.SessionMessageSource) string {
	switch src.Kind {
	case protocol.SessionMessageKindLock:
		return "lock"
	case protocol.SessionMessageKindChecks:
		return "change-request"
	}
	return ""
}

// sourcedMessageItem turns a prompt row into the completed tool-call row clients show for a message from another session or the daemon.
func sourcedMessageItem(item protocol.TimelineItem, src *protocol.SessionMessageSource) protocol.TimelineItem {
	name := "session_message"
	if src.Kind == protocol.SessionMessageKindNotification || daemonSourceAttr(src) != "" {
		if n, ok := notificationToolNames[src.Event]; ok {
			name = n
		}
	} else if n, ok := sourcedKindToolNames[src.Kind]; ok {
		name = n
	}
	label := src.Title
	if label == "" {
		label = src.SessionID
	}
	detailType := protocol.ToolDetailSubAgent
	if daemonSourceAttr(src) != "" {
		detailType = protocol.ToolDetailPlainText
	}
	return protocol.TimelineItem{
		Type:          protocol.TimelineToolCall,
		ID:            item.ID,
		TurnID:        item.TurnID,
		CallID:        sessionMessageCallPrefix + item.ID,
		ToolName:      name,
		ToolStatus:    protocol.ToolCallCompleted,
		Attachments:   item.Attachments,
		CheckpointRef: item.CheckpointRef,
		Detail: &protocol.ToolCallDetail{
			Type:        detailType,
			SubAgentID:  src.SessionID,
			Description: label,
			Output:      item.Text,
		},
	}
}

// formatSessionMessage appends a marker naming the sender to the text a provider receives. The marker follows the body so the first character stays the sender's (providers read slash commands there), and `length` bounds the body so marker syntax inside it cannot split it.
func formatSessionMessage(id string, src *protocol.SessionMessageSource, text string) string {
	text = strings.TrimLeft(text, " \t\r\n")
	attrs := [][2]string{{"kind", src.Kind}, {"message-id", id}}
	if attr := daemonSourceAttr(src); attr != "" {
		attrs = append(attrs, [2]string{attr, src.Title})
	} else {
		attrs = append(attrs, [2]string{"source-session-id", src.SessionID})
		if src.Title != "" {
			attrs = append(attrs, [2]string{"source-session-title", src.Title})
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

// splitSessionMessage returns the body and the message-id of a text formatSessionMessage made. For any other text id is empty.
func splitSessionMessage(text string) (body, id string) {
	at := strings.LastIndex(text, "\n\n<kaji-message ")
	if at < 0 {
		return text, ""
	}
	_, id, _ = strings.Cut(text[at:], ` message-id="`)
	id, _, _ = strings.Cut(id, `"`)
	return text[:at], id
}

var xmlAttrReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func escapeXMLAttr(s string) string {
	return xmlAttrReplacer.Replace(s)
}

func addSubID(m map[string][]string, key, id string) {
	ids := m[key]
	for _, existing := range ids {
		if existing == id {
			return
		}
	}
	m[key] = append(ids, id)
}

func removeSubID(m map[string][]string, key, id string) {
	ids := m[key]
	for i, existing := range ids {
		if existing == id {
			ids[i] = ids[len(ids)-1]
			ids[len(ids)-1] = ""
			ids = ids[:len(ids)-1]
			if len(ids) == 0 {
				delete(m, key)
			} else {
				m[key] = ids
			}
			return
		}
	}
}

func (o *orchestration) putSubLocked(sub store.FinishSubscription) {
	if prev, ok := o.subs[sub.ID]; ok {
		if prev.ChildSessionID != sub.ChildSessionID {
			removeSubID(o.subsByChild, prev.ChildSessionID, sub.ID)
		}
		if prev.CallerSessionID != sub.CallerSessionID {
			removeSubID(o.subsByCaller, prev.CallerSessionID, sub.ID)
		}
	}
	o.subs[sub.ID] = sub
	addSubID(o.subsByChild, sub.ChildSessionID, sub.ID)
	addSubID(o.subsByCaller, sub.CallerSessionID, sub.ID)
}

func (o *orchestration) deleteSubLocked(id string) {
	sub, ok := o.subs[id]
	if !ok {
		return
	}
	delete(o.subs, id)
	removeSubID(o.subsByChild, sub.ChildSessionID, id)
	removeSubID(o.subsByCaller, sub.CallerSessionID, id)
}

// ---- finish subscriptions ----

// SubscribeFinish records that caller wants a message when child finishes, errors, needs permission or is closed, and returns the subscription ID. It replaces an earlier subscription for the same pair, except that a swarm worker keeps the one with its task.
func (m *Manager) SubscribeFinish(callerID, childID string) string {
	if callerID == "" || childID == "" || callerID == childID {
		return ""
	}
	groupID := ""
	m.orch.mu.Lock()
	ids := m.orch.subsByChild[childID]
	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		sub := m.orch.subs[id]
		if sub.CallerSessionID == callerID && !sub.Done && cmp.Or(sub.Queued, sub.Task) != nil {
			sub.FollowingSince, sub.ReportedTurnID = nil, ""
			m.stopFollowTimerLocked(id)
			m.orch.putSubLocked(sub)
			m.orch.mu.Unlock()
			_ = m.store.SaveFinishSubscription(sub)
			return id
		}
		if sub.CallerSessionID == callerID {
			// More work for a gathered child keeps its group waiting for it.
			groupID = sub.GroupID
			m.orch.deleteSubLocked(id)
			m.stopFollowTimerLocked(id)
			_ = m.store.DeleteFinishSubscription(id)
			ids = m.orch.subsByChild[childID]
			if i > len(ids) {
				i = len(ids)
			}
		}
	}
	sub := store.FinishSubscription{
		ID:              "fs-" + uuid.NewString()[:8],
		CallerSessionID: callerID,
		ChildSessionID:  childID,
		GroupID:         groupID,
		CreatedAt:       time.Now().UTC(),
	}
	m.orch.putSubLocked(sub)
	m.orch.mu.Unlock()
	_ = m.store.SaveFinishSubscription(sub)
	return sub.ID
}

// followMessage subscribes the sender of a message that asked for it. It runs under the recipient's lock as the message joins its work: before that the end of an earlier turn would use the subscription up, and later the message's own turn could already be over.
func (m *Manager) followMessage(req protocol.SendSessionMessageRequest, src *protocol.SessionMessageSource) {
	if src != nil && req.NotifyOnFinish {
		m.SubscribeFinish(src.SessionID, req.SessionID)
	}
}

// FinishSubscriptions lists the subscriptions where sessionID is the caller.
func (m *Manager) FinishSubscriptions(callerID string) []store.FinishSubscription {
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	ids := m.orch.subsByCaller[callerID]
	if len(ids) == 0 {
		return nil
	}
	out := make([]store.FinishSubscription, 0, len(ids))
	for _, id := range ids {
		out = append(out, m.orch.subs[id])
	}
	return out
}

func (m *Manager) subsForChild(childID string) []store.FinishSubscription {
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	ids := m.orch.subsByChild[childID]
	if len(ids) == 0 {
		return nil
	}
	var out []store.FinishSubscription
	for _, id := range ids {
		sub := m.orch.subs[id]
		if !sub.Done {
			if out == nil {
				out = make([]store.FinishSubscription, 0, len(ids))
			}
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
	groupID, childID := m.orch.subs[id].GroupID, m.orch.subs[id].ChildSessionID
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
		if sub.ChildSessionID == childID && !sub.Done {
			m.NoteSwarmTask(sub, protocol.SwarmTaskCanceled, "The session that started it stopped it.")
			m.dropSubscription(sub.ID)
		}
	}
}

// AbortFor is Abort on behalf of callerID, which needs no message about the end it causes. Stopping a session between two turns does not end its work, so the caller keeps following that one.
func (m *Manager) AbortFor(callerID, sessionID string) error {
	waits := slices.ContainsFunc(m.subsForChild(sessionID), func(s store.FinishSubscription) bool { return s.Queued != nil })
	if snap, ok := m.Get(sessionID); ok && callerID != "" && (snap.ActiveTurnID != "" || waits) {
		m.UnsubscribeFinish(callerID, sessionID)
	}
	return m.Abort(sessionID)
}

// WaitForSession is WaitForFinish on behalf of callerID, which is not told again about the end it waited for, even if the message about it is already queued. A caller that stopped waiting before the end, or whose turn is over, never saw the result and still gets the message.
func (m *Manager) WaitForSession(ctx context.Context, callerID, sessionID string) (protocol.WaitForFinishResponse, error) {
	before, _ := m.Get(callerID)
	res, turnID, err := m.waitForFinish(ctx, sessionID)
	if err != nil || turnID == "" || ctx.Err() != nil {
		return res, err
	}
	if now, _ := m.Get(callerID); now.ActiveTurnID == "" || now.ActiveTurnID != before.ActiveTurnID {
		return res, nil
	}
	m.markTurnReported(sessionID, callerID, turnID)
	m.withdrawTurnNotice(callerID, sessionID, turnID)
	return res, nil
}

// withdrawTurnNotice takes the message about the end of childID's turn turnID off the caller's queue, if it still waits there unchanged.
func (m *Manager) withdrawTurnNotice(callerID, childID, turnID string) {
	m.withdrawNotice(callerID, childID, func(src protocol.SessionMessageSource) bool { return src.TurnID == turnID })
}

// withdrawPermissionNotice takes the message about a permission request of childID off every queue it still waits in unchanged. The callers are not looked up by their subscriptions, as one that stopped the child has none any more.
func (m *Manager) withdrawPermissionNotice(childID, requestID string) {
	for _, s := range m.List("", false) {
		if len(s.QueuedMessages) > 0 {
			m.withdrawNotice(s.ID, childID, func(src protocol.SessionMessageSource) bool { return src.RequestID == requestID })
		}
	}
}

// withdrawNotice takes the notices about childID that match off the caller's queue.
func (m *Manager) withdrawNotice(callerID, childID string, match func(protocol.SessionMessageSource) bool) {
	_, _ = m.editQueue(callerID, func(snap protocol.SessionSnapshot) ([]protocol.QueuedMessage, error) {
		next := slices.DeleteFunc(slices.Clone(snap.QueuedMessages), func(q protocol.QueuedMessage) bool {
			return q.Source != nil && q.Source.Kind == protocol.SessionMessageKindNotification && q.Source.SessionID == childID && match(*q.Source)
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
func (m *Manager) markReported(child protocol.SessionSnapshot, callerID string) {
	if child.ActiveTurnID != "" {
		m.markTurnReported(child.ID, callerID, child.ActiveTurnID)
	}
}

// markTurnReported notes that callerID knows how childID's turn turnID ended or will hear it from the child.
func (m *Manager) markTurnReported(childID, callerID, turnID string) {
	m.orch.mu.Lock()
	var changed []store.FinishSubscription
	for _, id := range m.orch.subsByChild[childID] {
		sub := m.orch.subs[id]
		if sub.CallerSessionID == callerID {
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
	permission  *protocol.SessionPermissionRequest
	// held is the cost cap or budget that keeps the child from taking another turn.
	held *protocol.TurnLimit
	// budget is the limit of its swarm that stopped the child or kept it from starting.
	budget *protocol.TurnLimit
	// lastReply is the last response of a child on another host, whose timeline is not here.
	lastReply string
	// work says where the commits of a swarm worker are.
	work string
	// retries is how often the child went on after an error before this one.
	retries int
	// wait leaves the notice in the caller's queue instead of starting a turn with it.
	wait bool
}

// notifyFinishSettled runs when a child's turn ends. Each turn end reports at once; when queued work will start the child's next turn, the notice says so and the subscription follows the child until it settles or FollowLimit passes. followers are the subscriptions there were as the child read as settled: whoever saw that and gave the child more work subscribed to the end of that work, not to this one.
func (m *Manager) notifyFinishSettled(child protocol.SessionSnapshot, followers []store.FinishSubscription, turnID string, turnErr error, pendingWork bool) {
	if !pendingWork {
		m.releaseSwarmWorker(child)
	}
	for _, sub := range m.subsForChild(child.ID) {
		if !slices.ContainsFunc(followers, func(f store.FinishSubscription) bool { return f.ID == sub.ID }) {
			continue
		}
		if sub.Queued != nil {
			// It waits for its next attempt; the turn that ended was none of its work.
			continue
		}
		stop, _ := m.swarmStop(sub.GroupID)
		switch {
		case errors.Is(turnErr, context.Canceled) && (pendingWork || (sub.Task != nil && m.inLaterTurn(child.ID, turnID))):
			// The turn was replaced by other work (an interrupt); keep watching silently.
			m.startFollowing(sub)
		case turnErr != nil && stop != nil:
			// However the turn ended, the worker does not go on.
			m.endSubscription(sub, child, budgetNotice(stop), turnID)
		case errors.Is(turnErr, context.Canceled) && m.requeuePaused(sub, turnID), turnErr != nil && !errors.Is(turnErr, context.Canceled) && m.retryWorker(sub, child, turnID, turnErr):
			// The worker goes on later, so its end is no news yet.
		case errors.Is(turnErr, context.Canceled):
			m.endSubscription(sub, child, finishNotice{reason: "was canceled", event: protocol.SessionNotificationErrored}, turnID)
		case turnErr != nil:
			m.endSubscription(sub, child, finishNotice{reason: "errored", event: protocol.SessionNotificationErrored}, turnID)
		case heldAt(child, turnID) != nil:
			// The child stopped for its cost cap or budget; its next turn waits until the limit is raised.
			held := heldAt(child, turnID)
			m.endSubscription(sub, child, finishNotice{reason: heldReason(held), event: protocol.SessionNotificationFinished, held: held}, turnID)
		case pendingWork:
			m.startFollowing(sub)
			if sub.GroupID == "" {
				m.deliverTurnNotice(sub, child, finishNotice{reason: "finished", turnID: turnID, event: protocol.SessionNotificationFinished, pendingWork: true})
			}
		case m.waitsForLock(child.ID) || m.hasBackgroundSubagents(child.ID) || m.inLaterTurn(child.ID, turnID):
			// The child ended its turn to wait for a lock or for its own background subagents, which start its next one or already did; keep watching silently.
			m.startFollowing(sub)
		default:
			m.endSubscription(sub, child, finishNotice{reason: "finished", event: protocol.SessionNotificationFinished}, turnID)
		}
	}
}

// runsSubagents reports whether subagents of the provider's own still work after the turn that started them. The caller holds the session's lock.
func runsSubagents(snap protocol.SessionSnapshot) bool {
	return slices.ContainsFunc(snap.ProviderSubagents, func(s protocol.ProviderSubagent) bool {
		return s.Background && !s.Status.Finished()
	})
}

func (m *Manager) hasBackgroundSubagents(sessionID string) bool {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return runsSubagents(la.snap)
}

// awaitOwnTurnLocked runs when a session's last background subagent ended. The provider usually starts a turn about that, whose end reports the session; followers of a session that stays idle are told after ownTurnGrace. The caller holds la.mu.
func (m *Manager) awaitOwnTurnLocked(la *liveSession) {
	if la.subagentsDone != nil {
		la.subagentsDone.Stop()
	}
	sessionID := la.snap.ID
	la.subagentsDone = time.AfterFunc(m.orch.ownTurnGrace, func() { m.reportSettled(sessionID) })
}

// reportSettled tells the callers that follow a session after a finished turn that it is done, unless something still keeps it going.
func (m *Manager) reportSettled(sessionID string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	la.mu.Lock()
	child := la.snap
	goesOn := child.ActiveTurnID != "" || child.Status == protocol.SessionStatusInitializing || la.handover != nil || len(child.QueuedMessages) > 0 || runsSubagents(child)
	la.mu.Unlock()
	if goesOn || m.waitsForLock(sessionID) {
		return
	}
	for _, sub := range m.subsForChild(sessionID) {
		if sub.FollowingSince != nil {
			m.endSubscription(sub, child, finishNotice{reason: "finished", event: protocol.SessionNotificationFinished}, "")
		}
	}
}

func heldReason(held *protocol.TurnLimit) string {
	if held.Kind == protocol.LimitCostCap {
		return "stopped: it reached its cost cap"
	}
	return "stopped: it used up its budget"
}

// heldAt returns the cost cap or budget that the child's turn turnID ended in, or nil.
func heldAt(child protocol.SessionSnapshot, turnID string) *protocol.TurnLimit {
	if child.Limits == nil || !child.Limits.Stop.Holds() || child.Limits.Stop.TurnID != turnID {
		return nil
	}
	return child.Limits.Stop
}

// notifyFinishPermission reports a permission request; the subscription stays so the caller still hears how the child ends. The answer may come meanwhile: clearPendingPermission ends the request before it looks for the notices, so one of the two sides always takes them back.
func (m *Manager) notifyFinishPermission(child protocol.SessionSnapshot, req protocol.SessionPermissionRequest) {
	for _, sub := range m.subsForChild(child.ID) {
		if !m.permissionPending(child.ID, req.ID) {
			break
		}
		r := req
		m.deliverNotice(sub, child, finishNotice{reason: "needs permission", event: protocol.SessionNotificationPermissionRequired, permission: &r})
	}
	if !m.permissionPending(child.ID, req.ID) {
		m.withdrawPermissionNotice(child.ID, req.ID)
	}
}

func (m *Manager) permissionPending(sessionID, requestID string) bool {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return slices.ContainsFunc(la.snap.PendingPermissions, func(p protocol.SessionPermissionRequest) bool { return p.ID == requestID })
}

// reportCutChildren tells the callers of the sessions whose turn the end of a daemon cut off, as no turn end will do it. A caller whose own turn was cut as well goes on only when the user says so, so it finds the message in its queue. A session whose worker lives is left to reportCutChild.
func (m *Manager) reportCutChildren() {
	m.orch.cutMu.Lock()
	defer m.orch.cutMu.Unlock()
	m.orch.cutTold = true
	m.orch.mu.RLock()
	subs := make([]store.FinishSubscription, 0, len(m.orch.subs))
	for _, sub := range m.orch.subs {
		if !sub.Done {
			subs = append(subs, sub)
		}
	}
	m.orch.mu.RUnlock()
	slices.SortFunc(subs, func(a, b store.FinishSubscription) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, sub := range subs {
		m.reportCut(sub)
	}
}

// reportCutChild is reportCutChildren for a session whose worker outlived the daemon without the turn, once the worker's past events are applied. Before that they could still have started another turn.
func (m *Manager) reportCutChild(sessionID string) {
	m.orch.cutMu.Lock()
	defer m.orch.cutMu.Unlock()
	if !m.orch.cutTold {
		return
	}
	for _, sub := range m.subsForChild(sessionID) {
		m.reportCut(sub)
	}
}

// reportCut ends a subscription whose child was cut off. A child on another host is none of these, and restoreWorker settles the workers of a swarm. The caller holds orch.cutMu.
func (m *Manager) reportCut(sub store.FinishSubscription) {
	if sub.Remote != nil || sub.Queued != nil || sub.Task != nil {
		return
	}
	cut, now := m.cutByExit(sub.ChildSessionID)
	child, _ := m.Get(sub.ChildSessionID)
	// Messages behind a turn that an earlier daemon settled may be held for a restart and start any moment.
	if !cut || !now && len(child.QueuedMessages) > 0 || m.isReattaching(sub.ChildSessionID) {
		return
	}
	callerCut, _ := m.cutByExit(sub.CallerSessionID)
	// Without the turn: what the child told its caller during it was not its end.
	m.endSubscription(sub, child, finishNotice{reason: "was interrupted: " + protocol.TurnCutByExitText, event: protocol.SessionNotificationErrored, wait: callerCut}, "")
}

func (m *Manager) isReattaching(sessionID string) bool {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return la.reattaching
}

// cutByExit reports whether the last thing a session did was a turn that the end of a daemon cut off, with nothing going on from there, and whether that was the daemon right before this one.
func (m *Manager) cutByExit(sessionID string) (cut, now bool) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false, false
	}
	la.mu.Lock()
	cutTurnID := la.cutTurnID
	goesOn := la.snap.Status != protocol.SessionStatusIdle || la.handover != nil || runsSubagents(la.snap)
	la.mu.Unlock()
	if goesOn || m.waitsForLock(sessionID) {
		return false, false
	}
	rows, _, err := m.store.FetchTimelineTail(sessionID, 1, false)
	if err != nil || len(rows) == 0 || rows[0].Item.Interrupted != protocol.TurnInterruptedDaemonExit {
		return false, false
	}
	return true, rows[0].Item.TurnID == cutTurnID
}

// releaseOrchestration runs before a session is deleted: callers following it hear it was closed, children waiting on its answer are released, and its own subscriptions, questions and launch config go away.
func (m *Manager) releaseOrchestration(sessionID string) {
	if child, ok := m.Get(sessionID); ok {
		m.notifyFinishClosed(child)
	}
	m.closeParentQuestions(sessionID)
	for _, sub := range m.FinishSubscriptions(sessionID) {
		m.forgetSubscription(sub.ID)
		m.forgetSwarm(sub.GroupID)
	}
	m.orch.mu.Lock()
	delete(m.orch.launch, sessionID)
	m.orch.mu.Unlock()
	_ = m.store.DeleteSessionLaunchConfig(sessionID)
}

// notifyFinishClosed tells every caller following child that it was closed (deleted or archived) and ends those subscriptions.
func (m *Manager) notifyFinishClosed(child protocol.SessionSnapshot) {
	for _, sub := range m.subsForChild(child.ID) {
		m.endSubscription(sub, child, finishNotice{reason: "was closed", event: protocol.SessionNotificationClosed}, "")
	}
}

func (m *Manager) startFollowing(sub store.FinishSubscription) {
	if sub.Pausing != nil {
		// The turn that was to stop is over, and the worker has something else to go on with.
		m.keepSwarmWorker(sub.ChildSessionID)
	}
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
	if !ok || sub.FollowingSince == nil {
		return
	}
	child, ok := m.Get(sub.ChildSessionID)
	if !ok {
		m.dropSubscription(subID)
		return
	}
	m.endSubscription(sub, child, finishNotice{reason: "finished", event: protocol.SessionNotificationFinished, followLimit: true}, "")
}

// deliverTurnNotice is deliverNotice for the end of a turn, which a caller that already knows of it is not told. The caller may learn of it from a wait that returns meanwhile: it marks the turn before it looks for the notice, so one of the two sides always takes the notice back.
func (m *Manager) deliverTurnNotice(sub store.FinishSubscription, child protocol.SessionSnapshot, n finishNotice) {
	if m.turnReported(sub.ID, n.turnID) {
		return
	}
	m.deliverNotice(sub, child, n)
	if m.turnReported(sub.ID, n.turnID) {
		m.withdrawTurnNotice(sub.CallerSessionID, child.ID, n.turnID)
	}
}

// deliverNotice queues a marked notification on the caller. A caller that is gone, closed or archived silently ends the subscription.
func (m *Manager) deliverNotice(sub store.FinishSubscription, child protocol.SessionSnapshot, n finishNotice) {
	caller, ok := m.Get(sub.CallerSessionID)
	if !ok || caller.Archived || caller.Status == protocol.SessionStatusClosed {
		m.dropSubscription(sub.ID)
		return
	}
	body := formatFinishNotificationBody(child, n, m.lastTurnReply(child.ID, n.turnID))
	src := &protocol.SessionMessageSource{
		Kind:      protocol.SessionMessageKindNotification,
		SessionID: child.ID,
		Title:     child.Title,
		Event:     n.event,
		TurnID:    n.turnID,
	}
	if n.permission != nil {
		src.RequestID = n.permission.ID
	}
	m.tellCaller(caller.ID, body, src, n.wait)
}

// tellCaller sends a session a notice. With wait it starts no turn: the notice stays in the queue behind the next one.
func (m *Manager) tellCaller(callerID, text string, src *protocol.SessionMessageSource, wait bool) {
	if !wait {
		_, _ = m.sendMessage(protocol.SendSessionMessageRequest{SessionID: callerID, Text: text}, src)
		return
	}
	_, _ = m.editQueue(callerID, func(snap protocol.SessionSnapshot) ([]protocol.QueuedMessage, error) {
		return append(slices.Clone(snap.QueuedMessages), protocol.QueuedMessage{ID: "q-" + uuid.NewString()[:8], Text: text, CreatedAt: time.Now().UTC(), Source: src}), nil
	})
}

func formatFinishNotificationBody(child protocol.SessionSnapshot, n finishNotice, lastAssistant string) string {
	lastAssistant = cmp.Or(n.lastReply, lastAssistant)
	sections := []string{fmt.Sprintf("Session %s (%s) %s.", child.ID, child.Title, n.reason)}
	if n.reason == "errored" && child.LastError != "" {
		sections = append(sections, "Error: "+child.LastError)
	}
	if n.retries > 0 {
		sections = append(sections, fmt.Sprintf("Kaji tried it %d times.", n.retries+1))
	}
	if n.pendingWork {
		sections = append(sections, "It still has queued messages. You will be notified again when it settles, errors, or needs permission.")
	}
	if n.followLimit {
		sections = append(sections, "Kaji stopped following it while it still had pending work. Check the session with `get_session_status`.")
	}
	if n.held != nil {
		sections = append(sections, n.held.Text()+". Messages sent to it wait until its limit is raised with `set_session_limits`.")
	}
	if n.work != "" {
		sections = append(sections, n.work)
		if n.budget != nil {
			sections = append(sections, "What it had not committed is still in its worktree.")
		}
	}
	if n.permission != nil {
		payload := fmt.Sprintf("{\n  \"sessionId\": %q,\n  \"requestId\": %q,\n  \"toolName\": %q", child.ID, n.permission.ID, n.permission.ToolName)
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
			"Respond with `respond_to_permission` using the `sessionId` and `requestId` below.",
			"<permission-request>\n"+payload+"\n</permission-request>")
	}
	if n.reason != "needs permission" {
		last := strings.TrimSpace(lastAssistant)
		if last != "" {
			if r := []rune(last); len(r) > finishNotificationMessageLimit {
				omitted := len(r) - finishNotificationMessageLimit
				last = string(r[:finishNotificationMessageLimit]) + fmt.Sprintf("\n[truncated %d chars; use get_session_activity for the full response]", omitted)
			}
			sections = append(sections, "<session-response>\n"+last+"\n</session-response>")
		}
	}
	return strings.Join(sections, "\n\n")
}
