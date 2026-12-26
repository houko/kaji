//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/session/autoreview"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Listener receives real-time session lifecycle updates and stream events.
type Listener struct {
	OnSessionUpdate func(snap protocol.SessionSnapshot)
	OnStreamEvent   func(ev protocol.SessionStreamEvent)
	OnDeleted       func(sessionID string)
	// OnAttention hears a session finish, fail or start waiting for permission, after the matching OnSessionUpdate.
	OnAttention func(sig AttentionSignal)
	// OnTurnSettled hears every turn end, after the matching OnSessionUpdate (see turn_settled.go).
	OnTurnSettled func(TurnSettled)
	// OnSwarm hears of every entry of the swarm log, and with stop once of the budget that ends a swarm. The caller can hold the lock of a session, so it must not look at sessions.
	OnSwarm func(ev protocol.SwarmEvent, stop *protocol.TurnLimit)
}

type liveSession struct {
	mu                  sync.Mutex
	snap                protocol.SessionSnapshot
	systemPrompt        string
	pendingHandoff      string
	lazyForkHandoff     *forkHandoffMeta
	handoffInFlight     string
	rewinding           bool
	dispatchAfterCancel bool
	cancelTurn          context.CancelFunc
	steerCh             chan string
	permWaiters         map[string]chan protocol.PermissionResponseRequest
	questionWaiters     map[string]chan protocol.QuestionAnswerRequest
	finishChans         []chan struct{}
	// handover is open while a message taken from the queue has not started its turn yet: the session already reads as idle although that work is still to come. Waiters hold on until it closes.
	handover chan struct{}
	// withdrawn holds, by ID, a channel for every queued message that was withdrawn or whose sender waits for it; withdrawing the message closes it.
	withdrawn map[string]chan struct{}
	env       map[string]string
	// deleted stops late provider callbacks (background work, subagents) from writing a deleted session back to the store.
	deleted   bool
	createEnv map[string]string // session.create.before env, used by the first launch only
	opened    bool
	// stalledTurnID and stallErr mark the turn the stall watchdog, the repeat guard or a turn limit stopped, so it settles with that error however the provider returns.
	stalledTurnID string
	stallErr      error
	// retrying is set while the running turn waits to be tried again (see turn_retry.go).
	retrying bool
	// usage tracks the running turn's usage-limit evidence and the armed continuation at reset (see usage_limit.go).
	usage usageLimitState
	// backup tracks the models that failed on the running work (see backup_model.go).
	backup backupState
	// goal tracks the running turn's goal progress evidence (see goal.go).
	goal goalRun
	// turnCP is the running turn's start checkpoint (see turn_checkpoint.go).
	turnCP *turnCheckpoint
	// autoReviewNoticed is set once this session showed the auto review unavailable notice; choosing auto mode again clears it (see auto_review.go).
	autoReviewNoticed bool
	// moving holds prompts off while another host imports the session (see session_move.go).
	moving bool
	// compact tracks the prompt resent after a context window overflow (see compaction.go).
	compact compactionState
	// folderSeq counts the calls that may tell the folder the session works in, and folderSetBy is the last one that did (see work_folder.go).
	folderSeq, folderSetBy int
	// limits tracks the provider's cost counter and a "Continue once" waiver (see limits.go).
	limits limitState
	// lastTurnID is the turn that settled last, scheduleRun the schedule run whose prompt already started a turn, and continueGuard the session.turn.after loop guard (see plugin_turn_hooks.go).
	lastTurnID    string
	scheduleRun   string
	continueGuard pluginContinueGuard
	// lastTurnCanceled is set when lastTurnID was stopped.
	lastTurnCanceled bool
	// stoppedTurnID is the turn Abort was called on, and cutTurnID the latest turn that ended before it was done (see turn_end.go).
	stoppedTurnID, cutTurnID string
	// subagentsDone reports the session's end to its followers when no turn follows its last background subagent (see awaitOwnTurnLocked).
	subagentsDone *time.Timer
	// waitCheck looks again at what the session waits for (see waiting.go).
	waitCheck *time.Timer
	// laterTimer looks for messages whose time has come, and sendingLater is set while such a look sends them (see later.go).
	laterTimer   *time.Timer
	sendingLater bool
	// titleTried is set once this daemon run tried to generate the session's title after a turn (see titles.go).
	titleTried bool
	// turnsSinceTitle counts the turns since the title was last written or looked at, and titleReported is set once the provider named the session itself.
	turnsSinceTitle int
	titleReported   bool
	// recapTried is the end of the timeline this daemon run last tried to write a recap for (see recap.go).
	recapTried timelineEnd
	// reattaching is set after a daemon restart until everything the agent's worker did meanwhile is applied; prompts wait in the queue until then, and reattachHeld records that one did (see reattach.go).
	reattaching  bool
	reattachHeld bool
	// turnStartedAt is when the latest turn started (zero until one starts in this daemon), so a finished notification can tell whether the workspace status changed during it (see mute.go).
	turnStartedAt time.Time
	// sink is the one of the latest turn; it can hold text that is not saved yet (see stream_text.go).
	sink *managerSink
	// steered are the messages put into steerCh, which is nil while the running turn takes none.
	steered []steeredMessage
	// steerRowMu is held while a steered message is sent to the clients, so its row cannot be taken back before they have it. It is locked before mu.
	steerRowMu sync.Mutex
}

// Manager owns the lifecycle state machine, timeline persistence, permission prompts,
// prompt queues, and event fan-out for all coding agents on the daemon.
type Manager struct {
	mu           sync.RWMutex
	store        *store.Store
	registry     *providers.Registry
	sessions     map[string]*liveSession
	listeners    map[string]Listener
	listenerSnap atomic.Pointer[listenerSnapshot]
	receipts     *messageReceipts
	orch         *orchestration
	profiles     *profiles.Manager
	bg           backgroundWorkStore
	lifecycle    LifecycleHooks
	// usageObserver receives account usage providers observe mid-turn (see usage_observer.go).
	usageObserver usageObserverFunc
	// handoffBudget reads the configured chat-history handoff budget (see provider_switch.go). It is atomic because it is read while session locks are held.
	handoffBudget atomic.Pointer[func() int]
	// stall aborts running turns that stop making progress (see stall.go).
	stall turnStallWatch
	// limits stops turns at their time and cost limits and holds sessions at their cost cap or budget (see limits.go).
	limits turnLimitWatch
	// usageWindows and autoResumeDefault feed usage-limit recovery (see usage_limit.go).
	usageWindows      func(provider string) []protocol.UsageMetric
	autoResumeDefault func() bool
	// autoReviewer is the model reviewer of the auto permission mode (see auto_review.go). It is atomic because it is read while a turn waits on a permission.
	autoReviewer atomic.Pointer[autoreview.Generator]
	// titleGen writes session titles after the first turn and on regenerate (see titles.go).
	titleGen atomic.Pointer[TitleGenerator]
	// titlesFollow says whether the titles of long sessions are looked at again as the conversation goes on.
	titlesFollow atomic.Pointer[func() bool]
	// recaps writes the recaps of sessions the user comes back to (see recap.go).
	recaps atomic.Pointer[recapWriter]
	// secrets supplies workspace secrets for provider env and output redaction (see secrets.go).
	secrets atomic.Pointer[SecretSource]
	// worktreeEnv supplies the port and paths of a workspace's worktree for provider env (see SetWorktreeEnv).
	worktreeEnv atomic.Pointer[func(workspaceID string) map[string]string]
	// sharedMcp supplies the MCP servers all sessions of a workspace get (see SetSharedMcpServers).
	sharedMcp atomic.Pointer[func(workspaceID, sessionID string) map[string]protocol.McpServerConfig]
	// worktrees lists the worktrees of a repository (see work_folder.go).
	worktrees atomic.Pointer[func(ctx context.Context, cwd string) ([]protocol.WorktreeEntry, error)]
	// reading serves read_session and references to sessions on connected hosts (see read_session.go).
	reading sessionReading
	// timelineViews caches rendered read/activity lines per session, validated by headSeq/epoch (see timeline_view.go).
	timelineViews timelineViewCache
	// turnHold keeps new turns from starting while the daemon settles for a restart (see restart_hold.go).
	turnHold atomic.Bool
	// autoCompactDefault reads the daemon's auto-compact setting (see compaction.go).
	autoCompactDefault func() protocol.AutoCompactConfig
	// checkpoints are the turn checkpoints being taken (see turn_checkpoint.go).
	checkpoints *checkpointWork
	// unreadable maps each session whose record could not be read when the manager was made to its workspace. Such a session exists although nothing here lists it.
	unreadable map[string]string
	// cutTurns are the sessions whose turn ended with the previous daemon and is not continued (see TakeCutTurns).
	cutTurns []protocol.SessionSnapshot
	// activityLinger is how long a turn still shows what its last tool call did (see live_activity.go).
	activityLinger time.Duration
	// retryWait is the pause before the attempt-th try of a failed turn; tests shorten turnRetryWait.
	retryWait func(attempt int) time.Duration
}

func NewManager(st *store.Store, reg *providers.Registry) (*Manager, error) {
	m := &Manager{
		store:     st,
		registry:  reg,
		sessions:  make(map[string]*liveSession),
		listeners: make(map[string]Listener),
		receipts:  newMessageReceipts(),
		orch:      newOrchestration(),
		profiles:  profiles.NewManager(st),

		checkpoints: newCheckpointWork(),
		unreadable:  make(map[string]string),

		activityLinger: activityLinger,
		retryWait:      turnRetryWait,
	}
	existing, unreadable, err := st.ScanSessions("", true)
	if err != nil {
		return nil, err
	}
	for _, a := range unreadable {
		m.unreadable[a.ID] = a.ParentID
	}
	for _, a := range existing {
		if a.Finish == nil && a.LastSequence > 0 && !a.Archived && protocol.SessionStateFinished(protocol.SessionHookState(a)) {
			// The daemon that saved it did not note when it finished; its last change is the closest there is.
			a.Finish = &protocol.SessionFinish{At: a.UpdatedAt}
		}
		live, resumes := m.survivingSession(&a)
		cutTurnID := ""
		// A turn that goes on reports its calls again.
		a.Activity = ""
		if a.WorkFolder != "" {
			if _, err := os.Stat(a.WorkFolder); os.IsNotExist(err) {
				a.WorkFolder = ""
			}
		}
		// Any session left "running" or "initializing" before a daemon restart settles to idle, unless its turn goes on in a worker.
		if resumes {
			a.PendingPermissions = nil
			a.PendingQuestions = nil
			a, _ = st.SaveSession(a)
		} else if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
			cutTurnID = a.ActiveTurnID
			m.settleCutTurn(&a)
			a, _ = st.SaveSession(a)
			if a.Labels[resumeOnStartupLabel] != "true" && a.Labels["kaji.bot_role"] != "studio" {
				m.cutTurns = append(m.cutTurns, a)
			}
		}
		if settleRecoveredRuntime(&a, live) {
			a, _ = st.SaveSession(a)
		}
		// The restart cut the goal's turn short without a verdict, so the goal waits for the user to resume it; a goal waiting for its usage limit keeps waiting.
		if !resumes && a.Goal != nil && a.Goal.Status == protocol.GoalActive && pauseGoalLocked(&a) {
			a, _ = st.SaveSession(a)
		}
		// A permission request ends with the daemon that asked it, and a turn that goes on asks again.
		if n := len(a.QueuedMessages); n > 0 {
			a.QueuedMessages = slices.DeleteFunc(a.QueuedMessages, func(q protocol.QueuedMessage) bool { return q.Source != nil && q.Source.RequestID != "" })
			if len(a.QueuedMessages) < n {
				a, _ = st.SaveSession(a)
			}
		}
		la := &liveSession{
			snap:            a,
			cutTurnID:       cutTurnID,
			permWaiters:     make(map[string]chan protocol.PermissionResponseRequest),
			questionWaiters: make(map[string]chan protocol.QuestionAnswerRequest),
			scheduleRun:     a.Labels[protocol.LabelScheduleRun],
			reattaching:     live,
		}
		if a.Usage != nil && (live || (a.Persistence != nil && m.keepsSessionCost(a.Provider))) {
			// The session's cost counter goes on where it was.
			la.limits.lastCost = a.Usage.TotalCostUSD
		}
		m.restorePendingHandoff(la)
		if resumes {
			la.handoffInFlight = la.pendingHandoff
		} else {
			m.restoreStagedSwitch(la)
		}
		m.sessions[a.ID] = la
	}
	if err := m.loadOrchestration(); err != nil {
		return nil, err
	}
	m.rearmUsageResumes()
	m.rearmLater()
	m.resumeWaits()
	return m, nil
}

// Gone reports that sessionID does not exist, neither among the sessions nor as one whose record cannot be read, so what belongs to it can be cleaned up.
func (m *Manager) Gone(sessionID string) bool {
	if _, ok := m.lookup(sessionID); ok {
		return false
	}
	_, unreadable := m.unreadable[sessionID]
	return !unreadable
}

// HasUnreadable reports whether a workspace has a session whose record cannot be read.
func (m *Manager) HasUnreadable(workspaceID string) bool {
	for _, id := range m.unreadable {
		if id == workspaceID {
			return true
		}
	}
	return false
}

type listenerSnapshot struct {
	onUpdate      []func(protocol.SessionSnapshot)
	onStream      []func(protocol.SessionStreamEvent)
	onDeleted     []func(string)
	onAttention   []func(AttentionSignal)
	onTurnSettled []func(TurnSettled)
	onSwarm       []func(protocol.SwarmEvent, *protocol.TurnLimit)
}

func (m *Manager) rebuildListenerSnapshotLocked() {
	snap := &listenerSnapshot{}
	for _, l := range m.listeners {
		if l.OnSessionUpdate != nil {
			snap.onUpdate = append(snap.onUpdate, l.OnSessionUpdate)
		}
		if l.OnStreamEvent != nil {
			snap.onStream = append(snap.onStream, l.OnStreamEvent)
		}
		if l.OnDeleted != nil {
			snap.onDeleted = append(snap.onDeleted, l.OnDeleted)
		}
		if l.OnAttention != nil {
			snap.onAttention = append(snap.onAttention, l.OnAttention)
		}
		if l.OnTurnSettled != nil {
			snap.onTurnSettled = append(snap.onTurnSettled, l.OnTurnSettled)
		}
		if l.OnSwarm != nil {
			snap.onSwarm = append(snap.onSwarm, l.OnSwarm)
		}
	}
	m.listenerSnap.Store(snap)
}

func (m *Manager) Subscribe(id string, l Listener) func() {
	m.mu.Lock()
	m.listeners[id] = l
	m.rebuildListenerSnapshotLocked()
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.listeners, id)
		m.rebuildListenerSnapshotLocked()
		m.mu.Unlock()
	}
}

func (m *Manager) broadcastUpdate(snap protocol.SessionSnapshot) {
	ls := m.listenerSnap.Load()
	if ls == nil || len(ls.onUpdate) == 0 {
		return
	}
	for _, fn := range ls.onUpdate {
		fn(snap)
	}
}

func (m *Manager) broadcastStream(ev protocol.SessionStreamEvent) {
	m.noteTurnProgress(ev.SessionID)
	ls := m.listenerSnap.Load()
	if ls == nil || len(ls.onStream) == 0 {
		return
	}
	if ev.Row != nil {
		// The sink keeps the full streaming text in memory; subscribers get the same bounded row the store holds.
		ev.Row = protocol.BoundTimelineRowPtr(ev.Row)
	}
	for _, fn := range ls.onStream {
		fn(ev)
	}
}

func (m *Manager) broadcastDeleted(sessionID string) {
	ls := m.listenerSnap.Load()
	if ls == nil || len(ls.onDeleted) == 0 {
		return
	}
	for _, fn := range ls.onDeleted {
		fn(sessionID)
	}
}

func (m *Manager) List(workspaceID string, includeArchived bool) []protocol.SessionSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.SessionSnapshot
	for _, la := range m.sessions {
		la.mu.Lock()
		s := la.snap
		la.mu.Unlock()
		if workspaceID != "" && s.WorkspaceID != workspaceID {
			continue
		}
		if !includeArchived && s.Archived {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (m *Manager) Get(id string) (protocol.SessionSnapshot, bool) {
	m.mu.RLock()
	la, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return la.snap, true
}

// SetProviders atomically swaps the active provider registry (e.g. after config reload).
func (m *Manager) SetProviders(reg *providers.Registry) {
	m.mu.Lock()
	m.registry = reg
	m.mu.Unlock()
}

func (m *Manager) getRegistry() *providers.Registry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.registry
}

// Create registers a new managed session and optionally launches its first turn asynchronously. A directory that does not exist is refused, except for an imported session, whose conversation outlives its directory.
func (m *Manager) Create(req protocol.CreateSessionRequest) (protocol.SessionSnapshot, error) {
	if req.Cwd != "" && req.ResumeFrom == nil {
		if info, err := os.Stat(req.Cwd); err != nil {
			return protocol.SessionSnapshot{}, fmt.Errorf("directory %q does not exist", req.Cwd)
		} else if !info.IsDir() {
			return protocol.SessionSnapshot{}, fmt.Errorf("%q is not a directory", req.Cwd)
		}
	}
	return m.create(req, "", true)
}

// create is Create; sideChatOf, when set, marks the session as a side chat of that session from its first broadcast on. withStoredRules adds the rules this host keeps, which a session that goes on with another one's conversation has not been told.
func (m *Manager) create(req protocol.CreateSessionRequest, sideChatOf string, withStoredRules bool) (protocol.SessionSnapshot, error) {
	req, err := m.resolveCreateCaller(req)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	profile, err := m.applyProfile(&req)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.inheritFromCaller(&req)
	if req.Config.NoRules {
		req.Config.Rules = nil
	} else if withStoredRules {
		if err := m.addStoredRules(&req); err != nil {
			return protocol.SessionSnapshot{}, err
		}
	}
	hooks := m.lifecycleHooks()
	var createEnv map[string]string
	if hooks != nil {
		env, err := hooks.BeforeCreate(context.Background(), &req)
		if err != nil {
			return protocol.SessionSnapshot{}, err
		}
		createEnv = env
	}
	for _, rule := range req.Config.Rules {
		if strings.TrimSpace(rule.Body) == "" || rule.Version < 1 {
			return protocol.SessionSnapshot{}, errors.New("invalid task rule")
		}
		req.Config.SystemPrompt = strings.TrimSpace(req.Config.SystemPrompt + "\n\n" + ruleBlock(rule))
	}
	providerID := req.Config.Provider
	if providerID == "" {
		return protocol.SessionSnapshot{}, ErrNoProvider
	}
	limits, err := createLimits(req, m.limitConfig())
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if _, ok := m.getRegistry().Get(providerID); !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("unknown provider %q", providerID)
	}
	title := strings.TrimSpace(req.Config.Title)
	if title == "" {
		title = protocol.DeriveSessionTitle(req.Prompt)
	}
	mode := req.Config.Mode
	if mode == "" {
		mode = "default"
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		sessionID = "se-" + uuid.NewString()[:8]
	} else {
		// Serialize creates claiming the same caller-chosen ID, so two concurrent requests cannot both pass the existence check.
		unlock := m.receipts.lock(sessionID, "\x00create")
		defer unlock()
		if _, exists := m.Get(sessionID); exists {
			return protocol.SessionSnapshot{}, ErrSessionIDConflict
		}
	}
	snap := protocol.SessionSnapshot{
		ID:              sessionID,
		WorkspaceID:     req.WorkspaceID,
		Cwd:             req.Cwd,
		Title:           title,
		TitleSource:     titleSourceFor(req.Config),
		Provider:        providerID,
		Model:           req.Config.Model,
		Mode:            mode,
		ThinkingOption:  req.Config.ThinkingOption,
		Status:          protocol.SessionStatusIdle,
		ParentSessionID: req.Config.ParentSessionID,
		Persistence:     req.ResumeFrom,
		Labels:          req.Config.Labels,
		Rules:           append([]protocol.AppliedRule(nil), req.Config.Rules...),
		ProfileID:       profile.ID,
		ProfileName:     profile.Name,
		Epoch:           1,
		CreatedAt:       time.Now().UTC(),
		UpdatedAt:       time.Now().UTC(),
		SideChatOf:      sideChatOf,
		Limits:          limits,
	}
	snap.ProviderOptions = req.Config.ProviderOptions
	saved, err := m.store.SaveSession(snap)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if err := m.saveLaunchConfig(saved.ID, req.Config); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	la := &liveSession{
		snap:            saved,
		systemPrompt:    req.Config.SystemPrompt,
		env:             copyStringMap(req.Config.Env),
		permWaiters:     make(map[string]chan protocol.PermissionResponseRequest),
		questionWaiters: make(map[string]chan protocol.QuestionAnswerRequest),
		createEnv:       createEnv,
	}
	m.mu.Lock()
	m.sessions[saved.ID] = la
	m.mu.Unlock()

	// When importing/resuming a historical provider session, hydrate its full disk transcript
	// into the session's SQLite timeline so users immediately see past messages & tool calls.
	if req.ResumeFrom != nil && req.ResumeFrom.ProviderSessionID != "" {
		if prov, ok := m.getRegistry().Get(providerID); ok {
			if hr, ok := prov.(providers.HistoryReader); ok {
				hctx, cancel := context.WithTimeout(context.Background(), historyReadTimeout)
				histItems, herr := hr.ReadSessionHistory(hctx, req.ResumeFrom.ProviderSessionID, req.Cwd)
				cancel()
				if herr != nil {
					log.Printf("session %s: read history of %s session %s: %v", saved.ID, providerID, req.ResumeFrom.ProviderSessionID, herr)
				}
				if herr == nil && len(histItems) > 0 {
					if rows, err := m.store.AppendTimelineRows(saved.ID, saved.Epoch, histItems); err == nil && len(rows) > 0 {
						saved.LastSequence = rows[len(rows)-1].Sequence
					} else if err != nil {
						for _, item := range histItems {
							if row, aerr := m.store.AppendTimelineRow(saved.ID, saved.Epoch, item); aerr == nil {
								saved.LastSequence = row.Sequence
							}
						}
					}
					if updated, err := m.store.SaveSession(saved); err == nil {
						saved = updated
						la.mu.Lock()
						la.snap = saved
						la.mu.Unlock()
					}
				}
			}
		}
	}

	m.broadcastUpdate(saved)
	subID := ""
	if req.NotifyOnFinish && req.CallerSessionID != "" {
		subID = m.SubscribeFinish(req.CallerSessionID, saved.ID)
	}
	if hooks != nil {
		hooks.AfterCreate(saved)
	}

	if strings.TrimSpace(req.Prompt) != "" {
		if _, err := m.SendMessage(protocol.SendSessionMessageRequest{
			SessionID:        saved.ID,
			Text:             req.Prompt,
			Attachments:      req.Attachments,
			TurnStallMinutes: req.TurnStallMinutes,
		}); err != nil {
			if subID != "" {
				m.dropSubscription(subID)
			}
			return saved, err
		}
		saved, _ = m.Get(saved.ID)
	}
	return saved, nil
}

// sendMessage delivers a prompt without the queue/steer/interrupt routing of Deliver. A ClientMessageID makes the send idempotent and becomes the user row ID; a non-nil src marks a prompt sent by another session or by the daemon.
func (m *Manager) sendMessage(req protocol.SendSessionMessageRequest, src *protocol.SessionMessageSource) (protocol.SessionSnapshot, error) {
	return m.withReceipt(req, func(messageID string) (protocol.SessionSnapshot, error) {
		return m.deliverMessage(req, messageID, src)
	})
}

// deliverMessage records and dispatches one prompt, or queues it if the session is running; userMessageID, when set, is used as the user row ID (and kept on the queued entry until dispatch). A non-nil src marks a prompt sent by another session or by the daemon.
func (m *Manager) deliverMessage(req protocol.SendSessionMessageRequest, userMessageID string, src *protocol.SessionMessageSource) (protocol.SessionSnapshot, error) {
	return m.deliverPrompt(req, userMessageID, src, false)
}

// deliverPrompt is deliverMessage; queued marks a prompt taken off the session's queue, which session.turn.before reports as such.
func (m *Manager) deliverPrompt(req protocol.SendSessionMessageRequest, userMessageID string, src *protocol.SessionMessageSource, queued bool) (protocol.SessionSnapshot, error) {
	req.Attachments = m.resolveContextAttachments(req.SessionID, req.Attachments)
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	if req.TurnStallMinutes != nil {
		if err := protocol.ValidateTurnStallMinutes(*req.TurnStallMinutes); err != nil {
			return protocol.SessionSnapshot{}, err
		}
	}
	limitCfg := m.limitConfig()

	la.mu.Lock()
	if la.snap.Status == protocol.SessionStatusClosed {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errors.New("session is closed")
	}
	if err := movePromptErrLocked(la); err != nil {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, err
	}
	if src != nil && src.Kind == protocol.SessionMessageKindGoal && !la.goalTurnReadyLocked() {
		// The goal was paused or cleared, or other work started, after continueGoal checked; that work's end sends the goal turn instead.
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	if m.swarmGoOnStale(req.SessionID, userMessageID, src, queued) {
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	if src != nil && src.Kind == protocol.SessionMessageKindPlugin {
		// The session may have taken other work since the plugin asked to continue it.
		if reason := la.pluginContinueBlockedLocked(src.Title); reason != "" {
			la.mu.Unlock()
			return protocol.SessionSnapshot{}, fmt.Errorf("plugin %s cannot continue the session: %s", src.Title, reason)
		}
	}
	if src != nil && src.Kind == protocol.SessionMessageKindChecks && (!la.checksReadyLocked() || m.turnsHeldLocked(la) || la.limitHoldLocked(limitCfg) != nil) {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errChecksNotReady
	}
	la.continueGuard.observe(src)
	held := m.turnsHeldLocked(la)
	if held && src != nil && src.Kind == protocol.SessionMessageKindGoal {
		// The goal turn is not queued as a prompt: the end of the hold continues the goal, and a restart pauses it.
		m.noteHeldLocked(la)
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	limitHold := la.limitHoldLocked(limitCfg)
	if limitHold != nil && src != nil && src.Kind == protocol.SessionMessageKindGoal {
		// A goal turn is not queued behind a cost cap or budget; the goal continues once the limit is raised. A cap lowered in settings holds the goal without a turn ending in it, so the stop is recorded here then.
		stop := holdTurnLocked(la, limitHold, "")
		if stop == nil {
			snap := la.snap
			la.mu.Unlock()
			return snap, nil
		}
		markHeldAttention(&la.snap, time.Now().UTC())
		saved, _ := m.store.SaveSession(la.snap)
		la.snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(saved)
		m.recordLimitRow(la, limitStopItem(*stop))
		return saved, nil
	}
	m.followMessage(req, src)
	// A message withdraws a move the session proposed.
	la.snap.MoveProposal = nil
	if f := la.snap.Finish; la.snap.Archived && f != nil && f.AutoArchived {
		// The daemon archived the session because it was finished, which it no longer is.
		la.snap.Archived = false
		defer m.archiveSideChats(protocol.SessionSnapshot{ID: la.snap.ID})
	}
	// A prompt sent while a rewind is in progress waits in the queue, so it runs against the rewound session; so does one sent while a restart hold is in effect, or to a session held at its cost cap or budget until the limit is raised.
	busy := la.rewinding || la.snap.Status == protocol.SessionStatusRunning || la.snap.Status == protocol.SessionStatusInitializing
	if held || busy || limitHold != nil {
		if held && !busy {
			// Only a prompt the hold kept from starting is recorded; one queued behind a running turn or a rewind is recorded when that ends under the hold (finishTurn, endRewind).
			m.noteHeldLocked(la)
		}
		queuedMessage := protocol.QueuedMessage{
			ID:               "q-" + uuid.NewString()[:8],
			Text:             req.Text,
			Attachments:      req.Attachments,
			CreatedAt:        time.Now().UTC(),
			ClientMessageID:  userMessageID,
			Source:           src,
			TurnStallMinutes: req.TurnStallMinutes,
			Spoken:           req.Spoken,
		}
		if isCompactionSource(src) {
			// A compaction runs right after the running turn, ahead of queued prompts, and once however often it is asked for; one already running answers the request.
			if !strings.HasPrefix(la.snap.ActiveTurnID, compactTurnPrefix) && (len(la.snap.QueuedMessages) == 0 || !isCompactionSource(la.snap.QueuedMessages[0].Source)) {
				la.snap.QueuedMessages = append([]protocol.QueuedMessage{queuedMessage}, la.snap.QueuedMessages...)
			}
		} else if queued {
			// It was taken from the front of the queue and could not start after all.
			la.queueFirstLocked(queuedMessage)
		} else {
			la.snap.QueuedMessages = append(la.snap.QueuedMessages, queuedMessage)
		}
		var stop *protocol.TurnLimit
		if limitHold != nil && !busy {
			if stop = holdTurnLocked(la, limitHold, ""); stop != nil {
				markHeldAttention(&la.snap, time.Now().UTC())
			}
		}
		saved, _ := m.store.SaveSession(la.snap)
		la.snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(saved)
		if stop != nil {
			m.recordLimitRow(la, limitStopItem(*stop))
		}
		return saved, nil
	}

	if isCompactionSource(src) {
		return m.startCompactionLocked(la, req.Text, src.Event)
	}

	if src == nil && protocol.IsDefaultSessionTitle(la.snap.Title) && !la.snap.UserTitled() {
		la.snap.Title = promptTitle(req.Text, req.Attachments)
	}
	turnID := "turn-" + uuid.NewString()[:8]
	if la.compact.resendPending {
		la.compact.retryTurnID = turnID
		la.compact.resendPending = false
	}
	la.compact.settles = nil
	if src == nil || src.Kind != protocol.SessionMessageKindModelBackup {
		la.backup = backupState{}
	}
	budgetNote, waive := la.beginTurnLimitsLocked()
	source := la.turnSourceLocked(src, queued)
	la.beginTurnUsageLocked()
	goalRow := la.beginGoalTurnLocked(turnID, src)
	la.snap.Status = protocol.SessionStatusRunning
	la.snap.ActiveTurnID = turnID
	la.snap.WaitingOn = nil
	la.snap.TurnStartedAt = new(time.Now().UTC())
	la.snap.LastError = ""
	la.resumeProgressLocked(src, req.Text)
	if preview := protocol.PreviewText(req.Text); src == nil && preview != "" {
		la.snap.LastUserText = preview
	}
	la.snap.AttentionRequired = false
	la.snap.AttentionReason = ""
	la.snap.AttentionTimestamp = nil
	ctx, cancel := context.WithCancel(context.Background())
	la.cancelTurn = cancel
	snap := la.snap
	m.swarmTurnBegan(snap.ID)
	la.mu.Unlock()

	cpRef := m.beginTurnCheckpoint(la, snap.ID, snap.Cwd, turnID)
	if userMessageID == "" {
		userMessageID = "msg-" + uuid.NewString()[:8]
	}
	item := protocol.TimelineItem{
		Type:          protocol.TimelineUserMessage,
		ID:            userMessageID,
		TurnID:        turnID,
		Text:          req.Text,
		Attachments:   req.Attachments,
		CheckpointRef: cpRef,
	}
	in := turnInput{text: req.Text, attachments: req.Attachments, source: source}
	switch {
	case src != nil && src.Kind == protocol.SessionMessageKindUsageResume:
		item = usageResumedItem(item)
	case src != nil && src.Kind == protocol.SessionMessageKindGoal:
		item = goalTurnItem(item, goalRow)
		in = goalTurnInput(in, req.Text)
	case src != nil && src.Kind == protocol.SessionMessageKindPlugin:
		item = sourcedMessageItem(item, src)
	case src != nil && src.Kind == protocol.SessionMessageKindModelBackup && src.Handover != nil:
		item = handoverItem(item, src, currentModel(&snap))
		if goalRow != nil {
			in = goalTurnInput(in, req.Text)
		}
	case src != nil && src.Kind == protocol.SessionMessageKindCompactRetry:
		// The prompt whose turn overflowed the context window is sent again as it was.
	case src != nil:
		item = sourcedMessageItem(item, src)
		messageID := item.ID
		in.frame = func(text string) string { return formatSessionMessage(messageID, src, text) }
	}
	if req.Spoken {
		in.text = spokenPrompt(in.text)
	}
	if budgetNote != "" {
		// The note reaches the model only; the conversation shows the prompt as sent.
		in.text += "\n\n" + budgetNote
	}
	userRow, err := m.store.AppendTimelineRow(snap.ID, snap.Epoch, item)
	if err == nil {
		m.notePromptRow(la, userRow)
		la.mu.Lock()
		la.snap.LastSequence = userRow.Sequence
		saved, _ := m.store.SaveSession(la.snap)
		la.snap = saved
		snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(snap)
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: snap.ID,
			TurnID:    turnID,
			Row:       &userRow,
			Timestamp: userRow.Timestamp,
		})
	}

	m.watchTurn(la, snap.ID, turnID, req.TurnStallMinutes)
	m.watchTurnLimits(la, snap, turnID, waive, limitCfg)
	go m.executeTurn(ctx, la, turnID, in)
	return snap, nil
}

// Steer sends a live mid-turn steering instruction to a running session (e.g. Codex turn/steer). A message the running turn cannot take waits first in the queue. If the session is currently idle, it falls back cleanly to SendMessage. A ClientMessageID makes the steer idempotent.
func (m *Manager) Steer(req protocol.SteerSessionRequest) (protocol.SessionSnapshot, error) {
	msg := protocol.SendSessionMessageRequest{SessionID: req.SessionID, Text: req.Text, ClientMessageID: req.ClientMessageID}
	return m.withReceipt(msg, func(messageID string) (protocol.SessionSnapshot, error) { return m.steer(msg, messageID, nil) })
}

// steer is Steer for a whole request, without the receipt. A messageID names the message wherever it ends up: its row, its place in the queue or its own turn. The stall limit applies when the message waits in the queue. A running turn takes text only, so a message with attachments always waits.
func (m *Manager) steer(req protocol.SendSessionMessageRequest, messageID string, src *protocol.SessionMessageSource) (protocol.SessionSnapshot, error) {
	sessionID, text := req.SessionID, strings.TrimSpace(req.Text)
	if text == "" && len(req.Attachments) == 0 {
		return protocol.SessionSnapshot{}, errors.New("steer text is required")
	}
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.steerRowMu.Lock()
	la.mu.Lock()
	if la.snap.Status != protocol.SessionStatusRunning && la.snap.Status != protocol.SessionStatusInitializing {
		la.mu.Unlock()
		la.steerRowMu.Unlock()
		req.Text = text
		return m.deliverMessage(req, messageID, src)
	}
	defer la.steerRowMu.Unlock()

	m.followMessage(req, src)
	la.snap.MoveProposal = nil
	la.resumeProgressLocked(src, text)
	msg := protocol.QueuedMessage{
		ID:               "q-" + uuid.NewString()[:8],
		Text:             text,
		Attachments:      req.Attachments,
		CreatedAt:        time.Now().UTC(),
		ClientMessageID:  messageID,
		Source:           src,
		TurnStallMinutes: req.TurnStallMinutes,
		Spoken:           req.Spoken,
	}
	if la.steerCh == nil || len(la.steerCh) == cap(la.steerCh) || len(req.Attachments) > 0 {
		la.queueFirstLocked(msg)
		saved, _ := m.store.SaveSession(la.snap)
		la.snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(saved)
		return saved, nil
	}

	// The lock is held until the message is in the channel, so the turn cannot end in between, and only this function writes to it, so there is room.
	item := protocol.TimelineItem{
		Type:   protocol.TimelineUserMessage,
		ID:     "steer-" + cmp.Or(messageID, uuid.NewString()[:8]),
		TurnID: la.snap.ActiveTurnID,
		Text:   steerRowPrefix + text,
	}
	if src != nil {
		item.Text = text
		item = sourcedMessageItem(item, src)
		text = formatSessionMessage(item.ID, src, text)
	}
	if req.Spoken {
		text = spokenPrompt(text)
	}
	row, err := m.store.AppendTimelineRow(la.snap.ID, la.snap.Epoch, item)
	if err == nil {
		la.snap.LastSequence = row.Sequence
		saved, _ := m.store.SaveSession(la.snap)
		la.snap = saved
	}
	la.steered = append(la.steered, steeredMessage{sent: text, msg: msg, row: row})
	la.steerCh <- text
	snap := la.snap
	la.mu.Unlock()
	if err == nil {
		m.broadcastUpdate(snap)
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: snap.ID,
			TurnID:    snap.ActiveTurnID,
			Row:       &row,
			Timestamp: row.Timestamp,
		})
	}
	return snap, nil
}

func (m *Manager) executeTurn(ctx context.Context, la *liveSession, turnID string, in turnInput) {
	hooks := m.lifecycleHooks()
	prompt, ok := m.hookTurnPrompt(ctx, la, turnID, in, hooks)
	if !ok {
		return
	}
	la.mu.Lock()
	la.turnStartedAt = time.Now().UTC()
	snap := la.snap
	sysPrompt := la.systemPrompt
	sessionEnv := la.env
	handoff := la.pendingHandoff
	lazyFork := la.lazyForkHandoff
	if handoff != "" {
		// The handoff stays pending until finishTurn sees the provider took it.
		la.handoffInFlight = handoff
	}
	la.mu.Unlock()

	if handoff == "" && lazyFork != nil {
		if rows, err := m.activeTimelineUpTo(snap.ID, lazyFork.maxSeq); err == nil {
			budget := m.handoffBudgetTokens(snap.Provider, snap.Model)
			built := chatHistoryHandoff(snap.ID, budget, rows, chatHistoryForked, 0, lazyFork.sourceTitle, lazyFork.sourceCwd)
			la.mu.Lock()
			if la.lazyForkHandoff == lazyFork {
				la.lazyForkHandoff = nil
				la.pendingHandoff = built
				la.handoffInFlight = built
				handoff = built
				if built == "" {
					m.setPendingHandoffLocked(la, "")
				}
			}
			la.mu.Unlock()
		}
	}

	effectivePrompt := prompt
	if handoff != "" {
		effectivePrompt = handoff + prompt
	}

	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTurnStarted,
		SessionID: snap.ID,
		TurnID:    turnID,
		Timestamp: time.Now().UTC(),
	})

	prov, ok := m.getRegistry().Get(snap.Provider)
	if !ok {
		m.finishTurn(la, turnID, nil, fmt.Errorf("provider %q unavailable", snap.Provider))
		return
	}

	sink := m.newSink(la, snap, turnID)

	steerCh, stopSteering := m.openSteering(la, snap.Provider, nil)
	defer stopSteering()

	turnReq := m.turnRequest(la, snap, sysPrompt, sessionEnv, turnID, sink)
	turnReq.Prompt = effectivePrompt
	turnReq.Attachments = in.attachments
	turnReq.SteerCh = steerCh

	launch, lerr := m.openLaunch(ctx, la, snap, prov)
	if lerr != nil {
		m.finishTurn(la, turnID, nil, lerr)
		return
	}
	applyOpenLaunch(&turnReq, launch)

	startedAt := time.Now()
	res, err := m.runProviderTurn(ctx, la, prov, turnReq, sink)
	m.endTurn(la, snap, sink, startedAt, res, err, hooks)
}

// openSteering lets messages reach the running turn of providerID through the returned channel until stop is called; the channel is nil when the provider takes none. rows are the ones a resumed turn already has.
func (m *Manager) openSteering(la *liveSession, providerID string, rows []protocol.TimelineRow) (ch <-chan string, stop func()) {
	if !m.providerCanSteer(providerID) {
		return nil, func() {}
	}
	var steered []steeredMessage
	for _, r := range rows {
		if !isSteerRow(r.Item) {
			continue
		}
		if text, ok := strings.CutPrefix(r.Item.Text, steerRowPrefix); ok {
			steered = append(steered, steeredMessage{sent: text, msg: protocol.QueuedMessage{Text: text, CreatedAt: r.Timestamp}, row: r})
		} else if d := r.Item.Detail; d != nil {
			// The row may hold a shortened body, so the texts stay empty and requeueSteersLocked reads them from the message itself.
			src := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage, SessionID: d.SubAgentID, Title: d.Description}
			if src.Title == src.SessionID {
				src.Title = ""
			}
			steered = append(steered, steeredMessage{msg: protocol.QueuedMessage{CreatedAt: r.Timestamp, Source: src}, row: r})
		}
	}
	steerCh := make(chan string, 8)
	la.mu.Lock()
	la.steerCh = steerCh
	la.steered = steered
	la.mu.Unlock()
	return steerCh, func() {
		la.mu.Lock()
		if la.steerCh == steerCh {
			la.steerCh = nil
		}
		la.mu.Unlock()
	}
}

// spokenPrompt tells the agent that the user said text in a voice call, which reads its answer aloud. The words stay first, and the timeline shows them alone.
func spokenPrompt(text string) string {
	return text + "\n\n" + providers.VoiceCallTag + "The user said this in a voice call and hears your reply read aloud. The words come from speech recognition, so names may be misspelled; ask when the meaning is unclear. Answer in the user's language, in one to three short spoken sentences, without markdown, code, lists or links. Before longer work say in one sentence what you will do, and say the result when it is done.</kaji-voice-call>"
}

// steerRowPrefix starts the timeline text of a message the user sent into a running turn.
const steerRowPrefix = "[Steer] "

// steeredMessage is a message handed to the running turn: the text the provider got, the message to queue again when it did not take it, and the row that shows it. The texts are empty for another session's message to a turn that outlived a daemon restart; its row ID identifies it.
type steeredMessage struct {
	sent string
	msg  protocol.QueuedMessage
	row  protocol.TimelineRow
}

// queueFirstLocked puts msgs ahead of the queued prompts, but behind a compaction with the prompt it sends again, and behind the message the turn was interrupted for. Caller holds la.mu.
func (la *liveSession) queueFirstLocked(msgs ...protocol.QueuedMessage) {
	q := la.snap.QueuedMessages
	at := 0
	for at < len(q) && q[at].Source != nil && (q[at].Source.Kind == protocol.SessionMessageKindCompaction || q[at].Source.Kind == protocol.SessionMessageKindCompactRetry || q[at].Source.Kind == protocol.SessionMessageKindModelBackup) {
		at++
	}
	if at == 0 && len(q) > 0 && la.dispatchAfterCancel {
		at = 1
	}
	la.snap.QueuedMessages = slices.Concat(q[:at], msgs, q[at:])
}

// closeSteeringLocked ends the steering of the running turn and returns the messages nobody read. Caller holds la.mu.
func (la *liveSession) closeSteeringLocked() (unread []string) {
	ch := la.steerCh
	la.steerCh = nil
	for {
		select {
		case text := <-ch:
			unread = append(unread, text)
		default:
			return unread
		}
	}
}

// requeueSteersLocked queues messages that did not reach their turn ahead of the other prompts and retires the rows that showed them as delivered. The caller holds la.mu, saves la.snap, and broadcasts the returned rows once it released the lock.
func (m *Manager) requeueSteersLocked(la *liveSession, undelivered []string) (retired []protocol.TimelineRow) {
	var msgs []protocol.QueuedMessage
	for _, text := range undelivered {
		msg := protocol.QueuedMessage{Text: text, CreatedAt: time.Now().UTC()}
		body, rowID := splitSessionMessage(text)
		if i := slices.IndexFunc(la.steered, func(s steeredMessage) bool {
			return s.sent == text || s.sent == "" && s.row.Item.ID == rowID
		}); i >= 0 {
			row := la.steered[i].row
			msg = la.steered[i].msg
			if msg.Text == "" {
				msg.Text = body
			}
			la.steered = slices.Delete(la.steered, i, i+1)
			if row.Sequence > 0 && m.store.RetireTimelineRow(la.snap.ID, row.Sequence) == nil {
				m.invalidateTimelineView(la.snap.ID)
				row.Retired = true
				retired = append(retired, row)
			}
		}
		msg.ID = "q-" + uuid.NewString()[:8]
		msgs = append(msgs, msg)
	}
	if len(msgs) > 0 {
		la.queueFirstLocked(msgs...)
	}
	return retired
}

func (m *Manager) broadcastRetired(la *liveSession, rows []protocol.TimelineRow) {
	if len(rows) == 0 {
		return
	}
	la.steerRowMu.Lock()
	defer la.steerRowMu.Unlock()
	for _, row := range rows {
		m.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: row.SessionID, TurnID: row.Item.TurnID, Row: &row, Timestamp: time.Now().UTC()})
	}
}

// requeueLateSteers queues the messages in undelivered of a turn that does not settle here: it goes on without this daemon, or it was settled before its provider returned.
func (m *Manager) requeueLateSteers(la *liveSession, undelivered []string) {
	if len(undelivered) == 0 {
		return
	}
	la.mu.Lock()
	if la.deleted {
		la.mu.Unlock()
		return
	}
	retired := m.requeueSteersLocked(la, undelivered)
	saved, _ := m.store.SaveSession(la.snap)
	la.snap = saved
	la.mu.Unlock()
	m.broadcastRetired(la, retired)
	m.broadcastUpdate(saved)
}

// newSink returns the sink that stores and streams the output of turn turnID.
func (m *Manager) newSink(la *liveSession, snap protocol.SessionSnapshot, turnID string) *managerSink {
	s := &managerSink{
		mgr:       m,
		la:        la,
		sessionID: snap.ID,
		epoch:     snap.Epoch,
		turnID:    turnID,
		tools:     make(map[string]*protocol.TimelineRow),
		red:       m.redactorFor(snap.WorkspaceID),
		repeat:    repeatGuard{max: m.limitConfig().TurnRepeatCalls},
	}
	if turnID != "" {
		la.mu.Lock()
		la.sink = s
		la.mu.Unlock()
	}
	return s
}

// endTurn settles a turn its provider returned from.
func (m *Manager) endTurn(la *liveSession, snap protocol.SessionSnapshot, sink *managerSink, startedAt time.Time, res providers.TurnResult, err error, hooks LifecycleHooks) {
	turnID := sink.turnID
	if errors.Is(err, providers.ErrTurnDetached) {
		sink.leave()
		la.mu.Lock()
		unread := la.closeSteeringLocked()
		la.mu.Unlock()
		m.requeueLateSteers(la, append(res.Undelivered, unread...))
		m.leaveTurn(snap.ID, turnID)
		return
	}
	sink.finalize(time.Since(startedAt).Milliseconds(), cmp.Or(res.Model, snap.Model, snap.Provider), res.Usage)
	m.finishTurn(la, turnID, &res, err)
	res.Settled()
	if hooks != nil {
		final, _ := m.Get(snap.ID)
		hooks.TurnFinished(final, turnID, turnOutcome(turnErrAfterStall(la, turnID, err)))
	}
}

// turnRequest builds the provider request of turn turnID from the session's settings, with permission and question prompts routed through sink; the caller adds the prompt.
func (m *Manager) turnRequest(la *liveSession, snap protocol.SessionSnapshot, sysPrompt string, sessionEnv map[string]string, turnID string, sink *managerSink) providers.TurnRequest {
	req := providers.TurnRequest{
		SessionID:      snap.ID,
		TurnID:         turnID,
		Cwd:            snap.Cwd,
		Model:          snap.Model,
		Mode:           snap.Mode,
		ThinkingOption: snap.ThinkingOption,
		SystemPrompt:   sysPrompt,
		McpServers:     m.turnMcpServers(snap),
		Env:            mergeTurnEnv(m.withSecretEnv(snap.WorkspaceID, m.withWorktreeEnv(snap.WorkspaceID, sessionEnv)), turnEnv(snap)),
		Resume:         snap.Persistence,
		Options:        snap.ProviderOptions,
		Background:     &sessionReporter{m: m, sessionID: snap.ID, provider: snap.Provider},
		// Studio stops its assignments when the daemon restarts, so their turns must not go on without it.
		Detachable: snap.Labels["kaji.bot_role"] != "studio",
	}
	// Ephemeral read-only Look Around scans run unattended and must never block waiting
	// for interactive permission or question clicks on a hidden session.
	if snap.Labels != nil && snap.Labels["kaji.bot_role"] == "look_around" {
		const denyMsg = "Look Around is strictly read-only; propose actions via bot_suggest instead."
		req.AskPermission = func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			return protocol.PermissionDeny, nil
		}
		req.AskPermissionResponse = func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
			return protocol.PermissionResponseRequest{Decision: protocol.PermissionDeny, Message: denyMsg}, nil
		}
		return req
	}
	req.AskPermission = func(pctx context.Context, permReq protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		resp, err := m.requestPermission(pctx, la, sink, permReq)
		return resp.Decision, err
	}
	req.AskPermissionResponse = func(pctx context.Context, permReq protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
		return m.requestPermission(pctx, la, sink, permReq)
	}
	req.AskQuestion = func(qctx context.Context, qReq protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
		sink.passOnText(true)
		return m.requestQuestion(qctx, la, qReq)
	}
	return req
}

func (m *Manager) requestQuestion(ctx context.Context, la *liveSession, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
	if req.ID == "" {
		req.ID = "qst-" + uuid.NewString()[:8]
	}
	if req.SessionID == "" {
		req.SessionID = la.snap.ID
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = time.Now().UTC()
	}
	la.mu.Lock()
	if la.questionWaiters == nil {
		la.questionWaiters = make(map[string]chan protocol.QuestionAnswerRequest)
	}
	ch := make(chan protocol.QuestionAnswerRequest, 1)
	la.questionWaiters[req.ID] = ch
	hadPending := len(la.snap.PendingPermissions) > 0 || len(la.snap.PendingQuestions) > 0
	la.snap.PendingQuestions = append(la.snap.PendingQuestions, req)
	la.snap.AttentionRequired = true
	la.snap.AttentionReason = "question:" + req.Kind
	la.snap.AttentionTimestamp = nil
	saved, _ := m.store.SaveSession(la.snap)
	la.snap = saved
	la.mu.Unlock()

	m.broadcastUpdate(saved)
	if !hadPending {
		m.broadcastAttention(AttentionSignal{Session: saved, Reason: protocol.AttentionPermission})
	}
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamQuestionRequested,
		SessionID: saved.ID,
		Question:  &req,
		Timestamp: time.Now().UTC(),
	})

	select {
	case <-ctx.Done():
		m.clearPendingQuestion(la, req.ID)
		return protocol.QuestionAnswerRequest{}, ctx.Err()
	case ans := <-ch:
		return ans, nil
	}
}

func (m *Manager) clearPendingQuestion(la *liveSession, qID string) {
	la.mu.Lock()
	delete(la.questionWaiters, qID)
	// Snapshots handed out earlier share the slice.
	next := slices.DeleteFunc(slices.Clone(la.snap.PendingQuestions), func(q protocol.SessionQuestionRequest) bool { return q.ID == qID })
	if len(next) == len(la.snap.PendingQuestions) {
		// The end of its turn already settled it, and the attention is that turn's now.
		la.mu.Unlock()
		return
	}
	la.snap.PendingQuestions = next
	if len(next) == 0 && len(la.snap.PendingPermissions) == 0 {
		la.snap.AttentionRequired = false
		la.snap.AttentionReason = ""
		la.snap.AttentionTimestamp = nil
	}
	saved, _ := m.store.SaveSession(la.snap)
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
}

// ResolveQuestion delivers the user's structured question or plan approval answer to a paused turn.
func (m *Manager) ResolveQuestion(req protocol.QuestionAnswerRequest) error {
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("session %q not found", req.SessionID)
	}
	la.mu.Lock()
	ch, ok := la.questionWaiters[req.QuestionID]
	cwd := la.snap.Cwd
	la.mu.Unlock()
	if !ok {
		return fmt.Errorf("question %q not pending", req.QuestionID)
	}
	req, err := foldQuestionAttachments(req, cwd)
	if err != nil {
		return err
	}
	m.clearPendingQuestion(la, req.QuestionID)
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamQuestionResolved,
		SessionID: req.SessionID,
		Question: &protocol.SessionQuestionRequest{
			ID:        req.QuestionID,
			SessionID: req.SessionID,
			Resolved:  true,
		},
		Timestamp: time.Now().UTC(),
	})
	select {
	case ch <- req:
	default:
	}
	return nil
}

func (m *Manager) requestPermission(ctx context.Context, la *liveSession, sink *managerSink, req protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
	if req.ID == "" {
		req.ID = "perm-" + uuid.NewString()[:8]
	}
	if req.SessionID == "" {
		req.SessionID = la.snap.ID
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = time.Now().UTC()
	}
	sink.passOnText(true)
	// The provider keeps its own copy of the call; the card, the push, the stored snapshot and the auto reviewer get it with secrets masked.
	req = sink.redactPermission(req)
	la.mu.Lock()
	auto := la.snap.Mode == protocol.SessionModeAuto
	rules, cwd := la.snap.PermissionRules, la.snap.Cwd
	la.mu.Unlock()
	grant := grantOf(rules, req, cwd)
	if !auto && grant == commandGranted {
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionAllowOnce}, nil
	}
	if !auto && grant == toolGranted {
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionAllowAlways}, nil
	}
	// Plugins see only the requests that would otherwise reach auto mode's review or the user.
	if resp, done := m.pluginPermissionDecision(ctx, la, sink, req); done {
		return resp, nil
	}
	if err := ctx.Err(); err != nil {
		// The turn ended while plugins answered; nobody is left to review the request or answer a card.
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionDeny}, err
	}
	if auto {
		// Auto mode classifies before "allow always" applies, so one allow-always on a shell tool cannot switch off review of every later command.
		resp, review, done := m.autoReviewPermission(ctx, la, sink, req, grant)
		if done {
			return resp, nil
		}
		if err := ctx.Err(); err != nil {
			// The turn ended while the reviewer ran; nobody is left to answer a card.
			return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionDeny}, err
		}
		req.AutoReview = review
	}
	req.AlwaysRules = autoreview.CommandRules(req, cwd)
	la.mu.Lock()
	ch := make(chan protocol.PermissionResponseRequest, 1)
	la.permWaiters[req.ID] = ch
	hadPending := len(la.snap.PendingPermissions) > 0 || len(la.snap.PendingQuestions) > 0
	la.snap.PendingPermissions = append(la.snap.PendingPermissions, req)
	la.snap.AttentionRequired = true
	la.snap.AttentionReason = "permission:" + req.ToolName
	la.snap.AttentionTimestamp = nil
	saved, _ := m.store.SaveSession(la.snap)
	la.snap = saved
	la.mu.Unlock()

	m.broadcastUpdate(saved)
	if !hadPending {
		m.broadcastAttention(AttentionSignal{Session: saved, Reason: protocol.AttentionPermission})
	}
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:       protocol.StreamPermissionRequested,
		SessionID:  saved.ID,
		Permission: &req,
		Timestamp:  time.Now().UTC(),
	})
	m.notifyFinishPermission(saved, req)

	select {
	case <-ctx.Done():
		m.clearPendingPermission(la, req.ID, "canceled")
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionDeny}, ctx.Err()
	case resp := <-ch:
		if resp.Decision == protocol.PermissionAllowAlways {
			resp.Decision = m.addPermissionRules(la, req, resp.Scope)
		}
		return resp, nil
	}
}

func (m *Manager) clearPendingPermission(la *liveSession, permID, decision string) {
	la.mu.Lock()
	delete(la.permWaiters, permID)
	// Snapshots handed out earlier share the slice.
	next := slices.DeleteFunc(slices.Clone(la.snap.PendingPermissions), func(p protocol.SessionPermissionRequest) bool { return p.ID == permID })
	if len(next) == len(la.snap.PendingPermissions) {
		// The end of its turn already settled it, and the attention is that turn's now.
		la.mu.Unlock()
		return
	}
	la.snap.PendingPermissions = next
	if len(next) == 0 && len(la.snap.PendingQuestions) == 0 {
		la.snap.AttentionRequired = false
		la.snap.AttentionReason = ""
		la.snap.AttentionTimestamp = nil
	}
	saved, _ := m.store.SaveSession(la.snap)
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
	m.withdrawPermissionNotice(saved.ID, permID)
}

// ResolvePermission delivers the user's permission decision to a paused turn.
func (m *Manager) ResolvePermission(req protocol.PermissionResponseRequest) error {
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("session %q not found", req.SessionID)
	}
	la.mu.Lock()
	ch, ok := la.permWaiters[req.PermissionID]
	la.mu.Unlock()
	if !ok {
		return fmt.Errorf("permission %q not pending", req.PermissionID)
	}
	m.clearPendingPermission(la, req.PermissionID, string(req.Decision))
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamPermissionResolved,
		SessionID: req.SessionID,
		Permission: &protocol.SessionPermissionRequest{
			ID:        req.PermissionID,
			SessionID: req.SessionID,
			Resolved:  true,
			Decision:  string(req.Decision),
		},
		Timestamp: time.Now().UTC(),
	})
	select {
	case ch <- req:
	default:
	}
	if req.Interrupt && req.Decision == protocol.PermissionDeny {
		return m.Abort(req.SessionID)
	}
	return nil
}

func (m *Manager) finishTurn(la *liveSession, turnID string, res *providers.TurnResult, turnErr error) {
	var nextQueued *protocol.QueuedMessage
	// queue is the queue nextQueued was taken from.
	var queue []protocol.QueuedMessage
	limitInputs := m.usageLimitInputs()
	limitCfg := m.limitConfig()
	compactIn := m.compactionInputs()
	// The end checkpoint is taken before the session reads as idle, so a queued prompt's next turn cannot start in between.
	m.settleTurnCheckpoint(la, turnID)
	waits := m.turnWaits(la, turnErr)
	backup := m.planBackup(la, turnID, turnErr)

	la.mu.Lock()
	if la.snap.ActiveTurnID != turnID {
		// The stall watchdog already settled this turn; the provider returned after its session was closed.
		la.mu.Unlock()
		if res != nil {
			m.requeueLateSteers(la, res.Undelivered)
		}
		return
	}
	stalled := la.stalledTurnID == turnID
	if stalled {
		turnErr = la.stallErr
	}
	m.recordUsageLocked(la, turnID, res)
	cut := turnErr != nil
	if cut {
		la.cutTurnID = turnID
	}
	stopped := errors.Is(turnErr, context.Canceled) && la.stoppedTurnID == turnID && !la.dispatchAfterCancel && !la.deleted
	startedAt := la.snap.TurnStartedAt
	la.cancelTurn = nil
	la.lastTurnID = turnID
	la.lastTurnCanceled = errors.Is(turnErr, context.Canceled)
	la.compact.finishedLast = false
	la.snap.ActiveTurnID = ""
	la.snap.TurnStartedAt = nil
	la.snap.Activity = ""
	la.snap.PendingPermissions = nil
	la.snap.PendingQuestions = nil
	if preview := m.lastAssistantPreview(la.snap.ID); preview != "" {
		la.snap.LastAssistantText = preview
	}
	if res != nil {
		if res.Persistence != nil {
			la.snap.Persistence = res.Persistence
		}
		if res.Usage != nil {
			la.snap.Usage = res.Usage
		}
	}
	m.settleHandoffLocked(la, res, turnErr)
	m.leaveLostSessionLocked(la, turnErr)
	var undelivered []string
	if res != nil {
		undelivered = res.Undelivered
	}
	retired := m.requeueSteersLocked(la, append(undelivered, la.closeSteeringLocked()...))
	// A provider switch requested during the turn takes effect now that the turn is over.
	switchFrom := takeStagedSwitchLocked(la)
	switchResumed := false
	if switchFrom != "" {
		switchResumed = m.applyProviderSwitchLocked(la, switchFrom, m.handoffBudgetTokens(la.snap.Provider, la.snap.Model))
	}
	// A restart hold leaves the queue waiting for the end of the hold; the session is recorded only where the queue would have run now, so a failed turn keeps its queue as it does without a hold.
	held := m.turnsHeldLocked(la)
	if !stalled && turnErr != nil && m.queueOverflowCompactionLocked(la, compactIn, turnID, turnErr) {
		// The context window overflowed: the queued compaction runs next and the prompt is sent again after it, so the turn settles as handed over rather than failed.
		turnErr = nil
		backup = nil
	}
	backupFrom, handedOver := "", false
	if backup != nil && !backup.back {
		if backupFrom, handedOver = m.handOverLocked(la, backup, limitInputs, turnID, turnErr); handedOver {
			turnErr = nil
		}
	}
	switch {
	case errors.Is(turnErr, context.Canceled):
		la.snap.Status = protocol.SessionStatusIdle
		if la.dispatchAfterCancel && !la.rewinding && len(la.snap.QueuedMessages) > 0 {
			if held {
				m.noteHeldLocked(la)
			} else {
				queue = la.snap.QueuedMessages
				nextQueued = new(la.takeQueuedLocked())
			}
		}
		la.dispatchAfterCancel = false
	case turnErr != nil:
		la.snap.Status = protocol.SessionStatusError
		la.snap.LastError = m.redactorFor(la.snap.WorkspaceID).Redact(turnErr.Error())
		la.dispatchAfterCancel = false
		if backup != nil && backup.back {
			backupFrom = m.goBackLocked(la, backup)
		} else {
			la.snap.UsageLimit = limitInputs.classifyLocked(la, turnID, turnErr, time.Now())
		}
		if la.snap.UsageLimit.WaitingForReset() {
			m.armUsageResumeLocked(la)
		}
	default:
		la.snap.Status = protocol.SessionStatusIdle
		la.snap.LastError = ""
		la.dispatchAfterCancel = false
		if !handedOver && compactIn.autoCompactLocked(la) {
			la.snap.QueuedMessages = append([]protocol.QueuedMessage{compactionQueued(la.snap.ID, protocol.CompactionAuto, compactIn.def.Instructions)}, la.snap.QueuedMessages...)
		}
		if !la.rewinding && len(la.snap.QueuedMessages) > 0 {
			if held {
				m.noteHeldLocked(la)
			} else {
				queue = la.snap.QueuedMessages
				nextQueued = new(la.takeQueuedLocked())
			}
		}
	}
	if handedOver {
		la.backup.goingOn = true
	} else {
		// The work is over, so a failure of a later turn is not one of the same work.
		la.backup = backupState{}
	}
	heldStop := m.settleTurnLimitsLocked(la, turnID, res, turnErr, limitCfg)
	limitHeld := la.snap.Limits != nil && la.snap.Limits.Stop.Holds()
	if limitHeld && nextQueued != nil {
		// The cost cap or budget holds the next turn, so the queue stays as it was until the limit is raised.
		la.snap.QueuedMessages = queue
		nextQueued = nil
	}
	failed := turnErr != nil && !errors.Is(turnErr, context.Canceled)
	goalFires, goalAchieved := false, (*protocol.TimelineGoal)(nil)
	if !handedOver {
		// A goal turn another model goes on with is not over yet.
		goalFires, goalAchieved = m.settleGoalLocked(la, turnID, res, turnErr, nextQueued != nil)
	}
	if limitHeld {
		goalFires = false
	}
	continues := nextQueued != nil || goalFires
	if nextQueued != nil && la.snap.Labels[protocol.LabelScheduleSilent] != "" {
		// A message that arrived during a silent scheduled run means someone is engaging with the session, so the round is no longer quiet.
		la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{protocol.LabelScheduleSilent: ""})
	}
	if continues || limitHeld || turnErr != nil {
		waits = turnWait{}
	}
	m.startWaitLocked(la, waits)
	attention := settleAttention(&la.snap, failed, continues || waits.on != nil, time.Now().UTC())
	if heldStop != nil {
		markHeldAttention(&la.snap, time.Now().UTC())
		if attention == "" {
			attention = protocol.AttentionFinished
		}
	}
	saved, _ := m.store.SaveSession(la.snap)
	la.snap = saved
	waiters := la.finishChans
	la.finishChans = nil
	followers := m.subsForChild(saved.ID)
	settled := TurnSettled{Session: saved, TurnID: turnID, Failed: failed, Canceled: errors.Is(turnErr, context.Canceled), Continues: continues}
	if res != nil && res.Usage != nil {
		usage := *res.Usage
		settled.Usage = &usage
	}
	if nextQueued != nil && isCompactionSource(nextQueued.Source) {
		la.compact.settles = &settled
	}
	delivered := func() {}
	if nextQueued != nil {
		delivered = la.beginHandoverLocked()
	}
	la.mu.Unlock()
	m.settleTurnWatch(saved.ID, turnID)
	if cut {
		m.settleOpenRows(saved.ID, turnID)
	}

	m.broadcastRetired(la, retired)
	if turnErr != nil && !errors.Is(turnErr, context.Canceled) {
		red := m.redactorFor(saved.WorkspaceID)
		errItem := turnErrorItem(turnID, turnErr)
		errItem.Text = red.Redact(errItem.Text)
		errRow, err := m.store.AppendTimelineRow(saved.ID, saved.Epoch, errItem)
		if err == nil {
			m.broadcastStream(protocol.SessionStreamEvent{
				Type:      protocol.StreamTimeline,
				SessionID: saved.ID,
				TurnID:    turnID,
				Row:       &errRow,
				Timestamp: errRow.Timestamp,
			})
		}
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTurnFailed,
			SessionID: saved.ID,
			TurnID:    turnID,
			Error:     red.Redact(turnErr.Error()),
			Timestamp: time.Now().UTC(),
		})
	} else if errors.Is(turnErr, context.Canceled) {
		if stopped {
			m.recordStopped(saved, turnID, startedAt)
		}
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTurnCanceled,
			SessionID: saved.ID,
			TurnID:    turnID,
			Timestamp: time.Now().UTC(),
		})
	} else {
		var u *protocol.SessionUsage
		if res != nil {
			u = res.Usage
		}
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTurnCompleted,
			SessionID: saved.ID,
			TurnID:    turnID,
			Usage:     u,
			Timestamp: time.Now().UTC(),
		})
	}
	if heldStop != nil {
		m.recordLimitRow(la, limitStopItem(*heldStop))
	}
	if switchFrom != "" {
		m.finishProviderSwitch(saved, switchFrom, switchResumed)
	}
	if backupFrom != "" {
		m.releaseProviderSession(saved.ID, backupFrom)
	}
	if goalAchieved != nil {
		m.recordGoalAchieved(saved, turnID, goalAchieved)
	}

	m.broadcastUpdate(saved)
	if attention != "" {
		m.broadcastAttention(AttentionSignal{Session: saved, Reason: attention, UnreadSince: saved.AttentionTimestamp})
	}
	for _, ch := range waiters {
		close(ch)
	}
	m.notifyFinishSettled(saved, followers, turnID, turnErr, continues)
	m.broadcastTurnSettled(settled)
	if turnErr == nil {
		m.scheduleAutoTitle(saved)
	}

	if goalFires && nextQueued == nil {
		m.continueGoal(saved.ID)
	}
	if nextQueued != nil {
		// The queued prompt already holds its delivery receipt, so dispatch it directly.
		_, _ = m.deliverPrompt(protocol.SendSessionMessageRequest{
			SessionID:        saved.ID,
			Text:             nextQueued.Text,
			Attachments:      nextQueued.Attachments,
			TurnStallMinutes: nextQueued.TurnStallMinutes,
			Spoken:           nextQueued.Spoken,
		}, nextQueued.ClientMessageID, nextQueued.Source, true)
		delivered()
	}
}

// beginHandoverLocked marks a message as taken from the queue but not started; the returned func ends that once the message was delivered. The caller holds la.mu.
func (la *liveSession) beginHandoverLocked() func() {
	ch := make(chan struct{})
	la.handover = ch
	return func() {
		la.mu.Lock()
		if la.handover == ch {
			la.handover = nil
		}
		la.mu.Unlock()
		close(ch)
	}
}

// Abort cancels a running turn.
func (m *Manager) Abort(sessionID string) error {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	cancel := la.cancelTurn
	if cancel != nil {
		la.stoppedTurnID = la.snap.ActiveTurnID
		// Whoever stops a worker means it, also when the scheduler was about to pause it only.
		m.keepSwarmWorker(sessionID)
	}
	la.mu.Unlock()
	if cancel != nil {
		cancel()
		return nil
	}
	m.cancelWaitingWorker(sessionID)
	// Stopping a session that waits for its usage limit to reset cancels the continuation, and stopping a session pauses its goal.
	m.cancelUsageResume(la)
	m.pauseGoal(la)
	return nil
}

// Update modifies title, provider, model, mode, or thinking option on a session.
func (m *Manager) Update(req protocol.UpdateSessionRequest) (protocol.SessionSnapshot, error) {
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	// The handoff budget reads the provider catalog and a title reset reads the first prompt, so both are looked up before the session is locked.
	current, _ := m.Get(req.SessionID)
	resetTitle := ""
	if req.ResetTitle {
		prompt, _, err := m.store.FirstExchange(req.SessionID)
		if err != nil {
			return protocol.SessionSnapshot{}, err
		}
		resetTitle = protocol.DeriveSessionTitle(prompt)
	}
	budget := 0
	if req.Provider != "" && req.Provider != current.Provider {
		if _, exists := m.getRegistry().Get(req.Provider); !exists {
			return protocol.SessionSnapshot{}, fmt.Errorf("unknown provider %q", req.Provider)
		}
		budget = m.handoffBudgetTokens(req.Provider, req.Model)
	}
	la.mu.Lock()
	oldProvider, oldModel := la.snap.Provider, la.snap.Model
	switch {
	case req.ResetTitle:
		la.snap.Title = resetTitle
		la.snap.TitleSource = protocol.TitleSourceAuto
		// The derived title is Kaji's again, so the next turn may generate a better one.
		la.titleTried = false
	case req.Title != "":
		la.snap.Title = req.Title
		la.snap.TitleSource = protocol.TitleSourceUser
	}
	// A switch made while a turn runs waits for the turn to end (see finishTurn); an idle session switches now.
	switchNow := false
	if req.Provider != "" && req.Provider != oldProvider {
		la.snap.Provider = req.Provider
		// Models and thinking levels belong to a provider, so the new one starts on its own defaults unless the request names others.
		la.snap.Model, la.snap.ThinkingOption = "", ""
		if la.cancelTurn != nil {
			stageProviderSwitchLocked(la, oldProvider)
		} else {
			switchNow = true
		}
	}
	if req.Model != "" {
		la.snap.Model = req.Model
	}
	if la.snap.Provider != oldProvider || la.snap.Model != oldModel {
		// The limit belonged to the previous model's account window.
		la.snap.UsageLimit = nil
		la.backup = backupState{}
		la.usage.settle(false)
	}
	if req.Mode != "" {
		if req.Mode != la.snap.Mode {
			la.autoReviewNoticed = false
		}
		la.snap.Mode = req.Mode
	}
	if req.ThinkingOption != "" {
		la.snap.ThinkingOption = req.ThinkingOption
	}
	if req.ProviderOptions != nil {
		la.snap.ProviderOptions = patchProviderOptions(la.snap.ProviderOptions, req.ProviderOptions)
	}
	if len(req.Labels) > 0 {
		la.snap.Labels = mergeLabels(la.snap.Labels, req.Labels)
	}
	resumed := false
	if switchNow {
		resumed = m.applyProviderSwitchLocked(la, oldProvider, budget)
	}
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if switchNow {
		m.finishProviderSwitch(saved, oldProvider, resumed)
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

func (m *Manager) Archive(sessionID string, archived bool) (protocol.SessionSnapshot, error) {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	la.snap.Archived = archived
	if archived {
		la.snap.WaitingOn = nil
		la.cancelUsageResumeLocked()
		pauseGoalLocked(&la.snap)
	}
	m.armLaterLocked(la, 0)
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.afterArchiveChange(saved)
	return saved, nil
}

// afterArchiveChange broadcasts a session whose archived flag was just saved and, when it was archived, settles its orchestration and runs the archive hooks. Its side chats follow it into or out of the archive.
func (m *Manager) afterArchiveChange(saved protocol.SessionSnapshot) {
	m.broadcastUpdate(saved)
	if saved.Archived {
		m.notifyFinishClosed(saved)
		m.closeParentQuestions(saved.ID)
	}
	m.releaseIdleRuntime(saved)
	if h := m.lifecycleHooks(); h != nil && saved.Archived {
		h.Archived(saved)
	}
	m.archiveSideChats(saved)
}

// Delete removes a session with its side chats, timeline and checkpoints.
func (m *Manager) Delete(sessionID string) error {
	m.deleteSideChats(sessionID)
	m.releaseOrchestration(sessionID)
	_ = m.Abort(sessionID)
	cwd := ""
	if la, ok := m.lookup(sessionID); ok {
		la.mu.Lock()
		la.deleted = true
		la.usage.settle(false)
		m.armLaterLocked(la, 0)
		providerID := la.snap.Provider
		cwd = la.snap.Cwd
		la.mu.Unlock()
		m.forgetSessionRuntime(sessionID, providerID)
	} else if snap, ok, _ := m.store.GetSession(sessionID); ok {
		cwd = snap.Cwd
	}
	m.mu.Lock()
	delete(m.sessions, sessionID)
	m.mu.Unlock()
	if err := m.store.DeleteSession(sessionID); err != nil {
		return err
	}
	m.invalidateTimelineView(sessionID)
	deleteGitCheckpoints(cwd, sessionID)
	m.broadcastDeleted(sessionID)
	return nil
}

// WaitForFinish blocks until a session settles out of running/initializing or ctx expires. A session about to start a queued message counts as running.
func (m *Manager) WaitForFinish(ctx context.Context, sessionID string) (protocol.WaitForFinishResponse, error) {
	res, _, err := m.waitForFinish(ctx, sessionID)
	return res, err
}

// WaitForQueuedMessage is WaitForFinish for the sender of a message that waits in the session's queue: it also ends once that message is withdrawn, or at once when it already was.
func (m *Manager) WaitForQueuedMessage(ctx context.Context, sessionID, messageID string) (protocol.WaitForFinishResponse, error) {
	la, ok := m.lookup(sessionID)
	if messageID == "" || !ok {
		return m.WaitForFinish(ctx, sessionID)
	}
	la.mu.Lock()
	withdrawn, noted := la.withdrawn[messageID]
	if !noted && queueIndex(la.snap.QueuedMessages, messageID) >= 0 {
		withdrawn = la.withdrawnLocked(messageID)
	}
	la.mu.Unlock()
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Without a channel the message left the queue to run, and receiving from nil blocks until the wait is over.
	go func() {
		select {
		case <-withdrawn:
			cancel()
		case <-wctx.Done():
		}
	}()
	res, err := m.WaitForFinish(wctx, sessionID)
	select {
	case <-withdrawn:
		snap, _ := m.Get(sessionID)
		return protocol.WaitForFinishResponse{Session: snap, Withdrawn: true}, nil
	default:
		return res, err
	}
}

// waitForFinish is WaitForFinish that also names the turn whose end it returned: "" when the wait timed out or that turn was stopped. A turn that overflowed the context window ends once its prompt, sent again after the compaction, is answered, and one whose model failed ends with the backup model that goes on.
func (m *Manager) waitForFinish(ctx context.Context, sessionID string) (protocol.WaitForFinishResponse, string, error) {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.WaitForFinishResponse{}, "", fmt.Errorf("session %q not found", sessionID)
	}
	for {
		la.mu.Lock()
		// ended is closed by the end of the running turn, or once a message taken from the queue started its own.
		var ended chan struct{}
		running := la.snap.Status == protocol.SessionStatusRunning || la.snap.Status == protocol.SessionStatusInitializing
		if running {
			ended = make(chan struct{})
			la.finishChans = append(la.finishChans, ended)
		} else {
			ended = la.handover
		}
		la.mu.Unlock()
		if ended != nil {
			select {
			case <-ctx.Done():
				snap, _ := m.Get(sessionID)
				return protocol.WaitForFinishResponse{Session: snap, TimedOut: true}, "", nil
			case <-ended:
			}
			if !running {
				continue
			}
		}
		la.mu.Lock()
		if running && (la.compact.resending(la.snap.ActiveTurnID) || la.backup.goingOn) {
			la.mu.Unlock()
			continue
		}
		// The turn is read before its reply, so the reply is never older than the turn.
		snap, turnID, canceled := la.snap, la.lastTurnID, la.lastTurnCanceled
		compacted := la.compact.finishedLast
		la.mu.Unlock()
		if canceled && compacted {
			// The stopped turn is over and done with: what ended last is the compaction asked for after it, which has no reply.
			return protocol.WaitForFinishResponse{Session: snap}, "", nil
		}
		res := protocol.WaitForFinishResponse{Session: snap, LastMessage: m.lastTurnReply(sessionID, turnID), Canceled: canceled}
		if canceled {
			turnID = ""
		}
		return res, turnID, nil
	}
}

// lastTurnReply is the reply of the session's turn turnID, or of its latest turn when turnID is "" or no longer in the conversation: the newest assistant text since the last prompt someone sent, and "" when that prompt got none. Turns the daemon starts by itself, such as a goal turn or a notice, still belong to that prompt.
func (m *Manager) lastTurnReply(sessionID, turnID string) string {
	rows, _, err := m.store.FetchTimelineTail(sessionID, 500, false)
	if err != nil {
		return ""
	}
	end := len(rows)
	for i := len(rows) - 1; turnID != "" && i >= 0; i-- {
		if rows[i].Item.TurnID == turnID {
			end = i + 1
			break
		}
	}
	for i := end - 1; i >= 0; i-- {
		item := rows[i].Item
		if item.Type == protocol.TimelineAssistantMessage {
			return item.Text
		}
		if !opensTurn(item) {
			continue
		}
		if item.Type == protocol.TimelineUserMessage || item.ToolName == "session_message" || item.ToolName == "session_question" || item.ToolName == "session_reply" {
			return ""
		}
	}
	return ""
}

// lastAssistantText is the session's newest assistant text, whichever turn it belongs to.
func (m *Manager) lastAssistantText(sessionID string) string {
	rows, _, err := m.store.FetchTimelineTail(sessionID, 500, false)
	if err != nil {
		return ""
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineAssistantMessage {
			return rows[i].Item.Text
		}
	}
	return ""
}

// lastAssistantPreview is the latest assistant reply as plain inbox preview text (protocol.PreviewText of its markdown stripped).
func (m *Manager) lastAssistantPreview(sessionID string) string {
	reply := m.LastReply(sessionID)
	if reply == "" {
		return ""
	}
	return protocol.PreviewText(protocol.PlainMarkdown(reply))
}

// LastReply is the session's latest assistant reply as markdown, joining the consecutive chunks a provider may stream it in.
func (m *Manager) LastReply(sessionID string) string {
	rows, _, err := m.store.FetchTimelineTail(sessionID, 200, false)
	if err != nil {
		return ""
	}
	end := -1
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineAssistantMessage {
			end = i
			break
		}
	}
	if end < 0 {
		return ""
	}
	start := end
	for start > 0 && rows[start-1].Item.Type == protocol.TimelineAssistantMessage {
		start--
	}
	var b strings.Builder
	for _, r := range rows[start : end+1] {
		b.WriteString(r.Item.Text)
	}
	return b.String()
}

func (m *Manager) FetchTimeline(req protocol.FetchTimelineRequest) (protocol.FetchTimelineResponse, error) {
	m.saveText(req.SessionID)
	if req.Direction != "" {
		return m.fetchTimelinePage(req)
	}
	rows, hasMore, lastSeq, err := m.store.FetchTimeline(req.SessionID, req.AfterSequence, req.Limit, req.IncludeRetired)
	if err != nil {
		return protocol.FetchTimelineResponse{}, err
	}
	boundTimelineRows(rows)
	if n := rowsInPage(rows, false); n < len(rows) {
		rows, hasMore = rows[:n], true
	}
	epoch := 1
	if snap, ok := m.Get(req.SessionID); ok {
		epoch = snap.Epoch
	}
	return protocol.FetchTimelineResponse{
		SessionID:    req.SessionID,
		Epoch:        epoch,
		Rows:         rows,
		HasMore:      hasMore,
		LastSequence: lastSeq,
	}, nil
}

// managerSink persists and streams incremental provider output.
type managerSink struct {
	mu            sync.Mutex
	mgr           *Manager
	la            *liveSession
	sessionID     string
	epoch         int
	turnID        string
	reasoningText streamedText
	assistantText streamedText
	// textTimer passes on the text that is held back (see stream_text.go), and over is set once the turn ended or was left to another daemon.
	textTimer   *time.Timer
	timerActive bool
	timerDue    time.Time
	over        bool
	tools       map[string]*protocol.TimelineRow
	// doing is what each running tool call does, and lingerTimer clears the activity a while after the last one (see live_activity.go).
	doing       map[string]protocol.ActivityKind
	lingerTimer *time.Timer
	// repeat finds a turn stuck on one tool call.
	repeat repeatGuard
	// earlier holds the rows a turn taken up again after a daemon restart already has, indexed for O(1) FIFO matching (see reattach.go).
	earlier *earlierRows
	// shownLen is the byte length of the text those rows had, by sequence.
	shownLen map[int64]int
	// red masks the workspace's secrets before anything is stored or broadcast; the streams hold back streamed text that could be the start of a value (see secrets.go).
	red             *secrets.Redactor
	reasoningStream *secrets.Stream
	assistantStream *secrets.Stream
	// outputMarked and toolUseMarked avoid re-locking la.mu on every streamed delta/tool call.
	outputMarked  atomic.Bool
	toolUseMarked atomic.Bool
	// tryOutput and tryProgress record that the current try of the turn produced anything, and that it finished a tool call (see turn_retry.go).
	tryOutput, tryProgress atomic.Bool
}

func (s *managerSink) updateLastSeq(seq int64) {
	s.la.mu.Lock()
	if seq > s.la.snap.LastSequence {
		s.la.snap.LastSequence = seq
	}
	s.la.mu.Unlock()
}

func (s *managerSink) OnReasoningDelta(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.red != nil {
		text = s.reasoning().Write(text)
	}
	s.appendReasoningLocked(text)
}

// appendReasoningLocked adds redacted reasoning text to the turn's reasoning row.
func (s *managerSink) appendReasoningLocked(text string) {
	s.appendTextLocked(&s.reasoningText, protocol.TimelineReasoning, "rsn-", text)
}

func (s *managerSink) OnAssistantDelta(text string) {
	s.markOutput()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.red != nil {
		text = s.assistant().Write(text)
	}
	s.appendAssistantLocked(text)
}

// appendAssistantLocked adds redacted reply text to the current assistant row, opening one when there is none.
func (s *managerSink) appendAssistantLocked(text string) {
	s.appendTextLocked(&s.assistantText, protocol.TimelineAssistantMessage, "asst-", text)
}

func (s *managerSink) OnToolCallStart(callID, name string, detail *protocol.ToolCallDetail) {
	s.markOutput()
	s.markToolUse()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushSecretBuffersLocked()
	// Assistant row is immediately persisted below with Streaming=false; skip redundant intermediate save.
	s.passOnTextWithSaveLocked(true, true, s.assistantText.row == nil)
	detail = s.red.RedactDetail(detail)
	// Reset assistant row so prose after a tool call begins a fresh message block.
	if row := s.assistantText.row; row != nil {
		s.assistantText.syncRowText()
		row.Item.Streaming = false
		_ = s.mgr.store.UpdateTimelineRow(*row)
		s.mgr.invalidateTimelineView(s.sessionID)
		s.assistantText = streamedText{}
	}
	row, err := s.addRowLocked(protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ID:         callID,
		TurnID:     s.turnID,
		CallID:     callID,
		ToolName:   name,
		ToolStatus: protocol.ToolCallRunning,
		Detail:     detail,
	})
	if err != nil {
		return
	}
	s.tools[callID] = &row
	s.repeat.started(callID, detail, time.Now())
	s.updateLastSeq(row.Sequence)
	rowCopy := row
	s.mgr.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: s.sessionID,
		TurnID:    s.turnID,
		Row:       &rowCopy,
		Timestamp: row.Timestamp,
	})
	s.noteCallLocked(row.Item)
}

func (s *managerSink) OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.tools[callID]
	if !ok || unfinishedTool(status) && s.turnCut() {
		return
	}
	finished := isFinished(status) && !isFinished(row.Item.ToolStatus)
	row.Item.ToolStatus = status
	detail = s.red.RedactDetail(detail)
	if status == protocol.ToolCallCompleted || status == protocol.ToolCallFailed {
		s.tryProgress.Store(true)
	}
	s.repeat.input(callID, detail)
	if finished && s.repeat.finished(callID, row.Item.ToolName, status, detail, time.Now()) {
		// Stopping waits for the provider, which calls this from its own stream.
		go s.mgr.stopRepeatingTurn(s.la, s.sessionID, s.turnID, protocol.TurnRepeat{Tool: clip(row.Item.ToolName, repeatToolTextLimit), Calls: s.repeat.run})
	}
	if detail != nil {
		if row.Item.Detail != nil && detail.Type == protocol.ToolDetailPlainText {
			row.Item.Detail.Output = detail.Output
		} else {
			row.Item.Detail = detail
		}
	}
	_ = s.mgr.store.UpdateTimelineRow(*row)
	s.mgr.invalidateTimelineView(s.sessionID)
	rowCopy := *row
	s.mgr.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: s.sessionID,
		TurnID:    s.turnID,
		Row:       &rowCopy,
		Timestamp: time.Now().UTC(),
	})
	s.noteCallLocked(row.Item)
	s.mgr.followFolder(s.la, row.Item)
}

// turnCut reports whether the sink's turn was stopped or failed, after which a provider can still pass on what its harness sent late.
func (s *managerSink) turnCut() bool {
	s.la.mu.Lock()
	defer s.la.mu.Unlock()
	return s.turnID != "" && s.la.cutTurnID == s.turnID
}

func (s *managerSink) OnTodos(todos []protocol.TodoItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passOnTextLocked(true)
	todos = s.redactTodos(todos)
	row, err := s.addRowLocked(protocol.TimelineItem{
		Type:   protocol.TimelineTodo,
		TurnID: s.turnID,
		Todos:  todos,
	})
	if err != nil {
		return
	}
	s.mgr.noteTodos(s.la, s.turnID, todos)
	s.updateLastSeq(row.Sequence)
	s.mgr.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: s.sessionID,
		TurnID:    s.turnID,
		Row:       &row,
		Timestamp: row.Timestamp,
	})
}

func (s *managerSink) OnNotice(severity, text string) {
	s.notice(protocol.TimelineItem{Severity: severity, Text: s.red.Redact(text)})
}

// notice adds a notification row with the severity, text and details of item.
func (s *managerSink) notice(item protocol.TimelineItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passOnTextLocked(true)
	item.Type, item.TurnID = cmp.Or(item.Type, protocol.TimelineNotification), s.turnID
	row, err := s.addRowLocked(item)
	if err != nil {
		return
	}
	s.updateLastSeq(row.Sequence)
	s.mgr.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: s.sessionID,
		TurnID:    s.turnID,
		Row:       &row,
		Timestamp: row.Timestamp,
	})
}

func (s *managerSink) finalize(durationMs int64, model string, usage *protocol.SessionUsage) {
	s.mgr.turnLimitsReturned(s.sessionID, s.turnID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushSecretBuffersLocked()
	// Both streaming reasoning and assistant rows are persisted below with Streaming=false;
	// flush unsent deltas and timers without writing and FTS-indexing the same full text twice.
	saveReasoning := !(s.reasoningText.row != nil && s.reasoningText.row.Item.Streaming)
	s.passOnTextWithSaveLocked(true, saveReasoning, s.assistantText.row == nil)
	s.over = true
	if row := s.reasoningText.row; row != nil && row.Item.Streaming {
		s.reasoningText.syncRowText()
		s.reasoningText.unsaved = false
		row.Item.Streaming = false
		_ = s.mgr.store.UpdateTimelineRow(*row)
		s.mgr.invalidateTimelineView(s.sessionID)
		rowCopy := *row
		s.mgr.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: s.sessionID,
			TurnID:    s.turnID,
			Row:       &rowCopy,
			Timestamp: time.Now().UTC(),
		})
	}
	s.la.mu.Lock()
	if s.la.sink == s {
		s.la.sink = nil
	}
	s.la.mu.Unlock()
	if row := s.assistantText.row; row != nil {
		s.assistantText.syncRowText()
		s.assistantText.unsaved = false
		row.Item.Streaming = false
		row.Item.TurnDurationMs = durationMs
		row.Item.TurnModel = model
		if usage != nil {
			uCopy := *usage
			row.Item.TurnUsage = &uCopy
		}
		_ = s.mgr.store.UpdateTimelineRow(*row)
		s.mgr.invalidateTimelineView(s.sessionID)
		rowCopy := *row
		s.mgr.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: s.sessionID,
			TurnID:    s.turnID,
			Row:       &rowCopy,
			Timestamp: time.Now().UTC(),
		})
	}
}
