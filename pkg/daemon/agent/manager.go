//go:build !js

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm/kaji/pkg/daemon/providers"
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
)

// Listener receives real-time agent lifecycle updates and stream events.
type Listener struct {
	OnAgentUpdate func(snap protocol.AgentSnapshot)
	OnStreamEvent func(ev protocol.AgentStreamEvent)
	OnDeleted     func(agentID string)
	// OnAttention hears an agent finish, fail or start waiting for permission, after the matching OnAgentUpdate.
	OnAttention func(sig AttentionSignal)
}

type liveAgent struct {
	mu                  sync.Mutex
	snap                protocol.AgentSnapshot
	systemPrompt        string
	pendingHandoff      string
	dispatchAfterCancel bool
	cancelTurn          context.CancelFunc
	steerCh             chan string
	permWaiters         map[string]chan protocol.PermissionResponseRequest
	questionWaiters     map[string]chan protocol.QuestionAnswerRequest
	finishChans         []chan struct{}
	alwaysAllow         map[string]bool
	createEnv           map[string]string // agent.create.before env, used by the first launch only
	opened              bool
}

// Manager owns the lifecycle state machine, timeline persistence, permission prompts,
// prompt queues, and event fan-out for all coding agents on the daemon.
type Manager struct {
	mu        sync.RWMutex
	store     *store.Store
	registry  *providers.Registry
	agents    map[string]*liveAgent
	listeners map[string]Listener
	lifecycle LifecycleHooks
}

func NewManager(st *store.Store, reg *providers.Registry) (*Manager, error) {
	m := &Manager{
		store:     st,
		registry:  reg,
		agents:    make(map[string]*liveAgent),
		listeners: make(map[string]Listener),
		receipts:  newMessageReceipts(),
	}
	existing, err := st.ListAgents("", true)
	if err != nil {
		return nil, err
	}
	for _, a := range existing {
		// Any agent left "running" or "initializing" before a daemon restart settles to idle.
		if a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing {
			a.Status = protocol.AgentStatusIdle
			a.ActiveTurnID = ""
			a.PendingPermissions = nil
			a, _ = st.SaveAgent(a)
		}
		if settleRecoveredRuntime(&a) {
			a, _ = st.SaveAgent(a)
		}
		m.agents[a.ID] = &liveAgent{
			snap:            a,
			permWaiters:     make(map[string]chan protocol.PermissionResponseRequest),
			questionWaiters: make(map[string]chan protocol.QuestionAnswerRequest),
			alwaysAllow:     make(map[string]bool),
		}
	}
	if err := m.loadOrchestration(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) Subscribe(id string, l Listener) func() {
	m.mu.Lock()
	m.listeners[id] = l
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.listeners, id)
		m.mu.Unlock()
	}
}

func (m *Manager) broadcastUpdate(snap protocol.AgentSnapshot) {
	m.mu.RLock()
	ls := make([]Listener, 0, len(m.listeners))
	for _, l := range m.listeners {
		if l.OnAgentUpdate != nil {
			ls = append(ls, l)
		}
	}
	m.mu.RUnlock()
	for _, l := range ls {
		l.OnAgentUpdate(snap)
	}
}

func (m *Manager) broadcastStream(ev protocol.AgentStreamEvent) {
	m.mu.RLock()
	ls := make([]Listener, 0, len(m.listeners))
	for _, l := range m.listeners {
		if l.OnStreamEvent != nil {
			ls = append(ls, l)
		}
	}
	m.mu.RUnlock()
	for _, l := range ls {
		l.OnStreamEvent(ev)
	}
}

func (m *Manager) broadcastDeleted(agentID string) {
	m.mu.RLock()
	ls := make([]Listener, 0, len(m.listeners))
	for _, l := range m.listeners {
		if l.OnDeleted != nil {
			ls = append(ls, l)
		}
	}
	m.mu.RUnlock()
	for _, l := range ls {
		l.OnDeleted(agentID)
	}
}

func (m *Manager) List(workspaceID string, includeArchived bool) []protocol.AgentSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.AgentSnapshot
	for _, la := range m.agents {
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

func (m *Manager) Get(id string) (protocol.AgentSnapshot, bool) {
	m.mu.RLock()
	la, ok := m.agents[id]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, false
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

// Create registers a new managed agent and optionally launches its first turn asynchronously.
func (m *Manager) Create(req protocol.CreateAgentRequest) (protocol.AgentSnapshot, error) {
	hooks := m.lifecycleHooks()
	var createEnv map[string]string
	if hooks != nil {
		env, err := hooks.BeforeCreate(context.Background(), &req)
		if err != nil {
			return protocol.AgentSnapshot{}, err
		}
		createEnv = env
	}
	providerID := req.Config.Provider
	if providerID == "" {
		providerID = "demo"
	}
	if _, ok := m.getRegistry().Get(providerID); !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("unknown provider %q", providerID)
	}
	title := strings.TrimSpace(req.Config.Title)
	if title == "" {
		title = deriveAgentTitle(req.Prompt)
	}
	mode := req.Config.Mode
	if mode == "" {
		mode = "default"
	}
	agentID := strings.TrimSpace(req.AgentID)
	if agentID == "" {
		agentID = "ag-" + uuid.NewString()[:8]
	} else {
		// Serialize creates claiming the same caller-chosen ID, so two concurrent requests cannot both pass the existence check.
		unlock := m.receipts.lock(agentID, "\x00create")
		defer unlock()
		if _, exists := m.Get(agentID); exists {
			return protocol.AgentSnapshot{}, ErrAgentIDConflict
		}
	}
	snap := protocol.AgentSnapshot{
		ID:             agentID,
		WorkspaceID:    req.WorkspaceID,
		Cwd:            req.Cwd,
		Title:          title,
		Provider:       providerID,
		Model:          req.Config.Model,
		Mode:           mode,
		ThinkingOption: req.Config.ThinkingOption,
		Status:         protocol.AgentStatusIdle,
		ParentAgentID:  req.Config.ParentAgentID,
		Persistence:    req.ResumeFrom,
		Labels:         req.Config.Labels,
		Epoch:          1,
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	}
	snap.ProviderOptions = req.Config.ProviderOptions
	saved, err := m.store.SaveAgent(snap)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	if err := m.saveLaunchConfig(saved.ID, req.Config); err != nil {
		return protocol.AgentSnapshot{}, err
	}
	la := &liveAgent{
		snap:            saved,
		systemPrompt:    req.Config.SystemPrompt,
		env:             copyStringMap(req.Config.Env),
		permWaiters:     make(map[string]chan protocol.PermissionResponseRequest),
		questionWaiters: make(map[string]chan protocol.QuestionAnswerRequest),
		alwaysAllow:     make(map[string]bool),
		createEnv:       createEnv,
	}
	m.mu.Lock()
	m.agents[saved.ID] = la
	m.mu.Unlock()

	// When importing/resuming a historical provider session, hydrate its full disk transcript
	// into the agent's SQLite timeline so users immediately see past messages & tool calls.
	if req.ResumeFrom != nil && req.ResumeFrom.SessionID != "" {
		if prov, ok := m.getRegistry().Get(providerID); ok {
			if hr, ok := prov.(providers.HistoryReader); ok {
				hctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				histItems, herr := hr.ReadSessionHistory(hctx, req.ResumeFrom.SessionID, req.Cwd)
				cancel()
				if herr == nil && len(histItems) > 0 {
					for _, item := range histItems {
						if row, err := m.store.AppendTimelineRow(saved.ID, saved.Epoch, item); err == nil {
							saved.LastSequence = row.Sequence
						}
					}
					if updated, err := m.store.SaveAgent(saved); err == nil {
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
	if hooks != nil {
		hooks.AfterCreate(saved)
	}

	if strings.TrimSpace(req.Prompt) != "" {
		if _, err := m.SendMessage(protocol.SendAgentMessageRequest{
			AgentID:     saved.ID,
			Text:        req.Prompt,
			Attachments: req.Attachments,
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

// SendMessage appends a user prompt to the timeline and starts a turn, or queues it if running. A ClientMessageID makes the send idempotent and becomes the user row ID.
func (m *Manager) SendMessage(req protocol.SendAgentMessageRequest) (protocol.AgentSnapshot, error) {
	if messageID := protocol.NormalizeClientMessageID(req.ClientMessageID); messageID != "" {
		return m.sendWithReceipt(req, messageID)
	}
	return m.deliverMessage(req, "")
}

// deliverMessage records and dispatches one prompt; userMessageID, when set, is used as the user row ID (and kept on the queued entry until dispatch).
func (m *Manager) deliverMessage(req protocol.SendAgentMessageRequest, userMessageID string) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[req.AgentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}

	la.mu.Lock()
	if la.snap.Status == protocol.AgentStatusClosed {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, errors.New("agent is closed")
	}
	if la.snap.Status == protocol.AgentStatusRunning || la.snap.Status == protocol.AgentStatusInitializing {
		la.snap.QueuedMessages = append(la.snap.QueuedMessages, protocol.QueuedMessage{
			ID:              "q-" + uuid.NewString()[:8],
			Text:            req.Text,
			Attachments:     req.Attachments,
			CreatedAt:       time.Now().UTC(),
			ClientMessageID: userMessageID,
		})
		saved, _ := m.store.SaveAgent(la.snap)
		la.snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(saved)
		return saved, nil
	}

	if src == nil && la.snap.Title == "New agent" && strings.TrimSpace(req.Text) != "" {
		la.snap.Title = deriveAgentTitle(req.Text)
	}
	turnID := "turn-" + uuid.NewString()[:8]
	la.snap.Status = protocol.AgentStatusRunning
	la.snap.ActiveTurnID = turnID
	la.snap.LastError = ""
	la.snap.AttentionRequired = false
	la.snap.AttentionReason = ""
	la.snap.AttentionTimestamp = nil
	ctx, cancel := context.WithCancel(context.Background())
	la.cancelTurn = cancel
	snap := la.snap
	la.mu.Unlock()

	cpRef := CaptureGitCheckpoint(snap.Cwd)
	if userMessageID == "" {
		userMessageID = "msg-" + uuid.NewString()[:8]
	}
	userRow, err := m.store.AppendTimelineRow(snap.ID, snap.Epoch, protocol.TimelineItem{
		Type:          protocol.TimelineUserMessage,
		ID:            userMessageID,
		TurnID:        turnID,
		Text:          req.Text,
		Attachments:   req.Attachments,
		CheckpointRef: cpRef,
	}
	prompt := req.Text
	if src != nil {
		item = sourcedMessageItem(item, src)
		prompt = formatAgentMessage(item.ID, src, req.Text)
	}
	userRow, err := m.store.AppendTimelineRow(snap.ID, snap.Epoch, item)
	if err == nil {
		la.mu.Lock()
		la.snap.LastSequence = userRow.Sequence
		saved, _ := m.store.SaveAgent(la.snap)
		la.snap = saved
		snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(snap)
		m.broadcastStream(protocol.AgentStreamEvent{
			Type:      protocol.StreamTimeline,
			AgentID:   snap.ID,
			TurnID:    turnID,
			Row:       &userRow,
			Timestamp: userRow.Timestamp,
		})
	}

	go m.executeTurn(ctx, la, turnID, prompt, req.Attachments)
	return snap, nil
}

// Steer sends a live mid-turn steering instruction to a running agent (e.g. Codex turn/steer).
// If the agent is currently idle, it falls back cleanly to SendMessage.
func (m *Manager) Steer(agentID, text string) (protocol.AgentSnapshot, error) {
	return m.steer(agentID, text, nil)
}

func (m *Manager) steer(agentID, text string, src *protocol.AgentMessageSource) (protocol.AgentSnapshot, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return protocol.AgentSnapshot{}, errors.New("steer text is required")
	}
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	running := la.snap.Status == protocol.AgentStatusRunning && la.steerCh != nil
	ch := la.steerCh
	snap := la.snap
	la.mu.Unlock()

	if !running {
		return m.sendMessage(protocol.SendAgentMessageRequest{
			AgentID: agentID,
			Text:    text,
		}, src)
	}

	// Record the mid-turn steering prompt in the agent timeline and deliver non-blockingly.
	item := protocol.TimelineItem{
		Type:   protocol.TimelineUserMessage,
		ID:     "steer-" + uuid.NewString()[:8],
		TurnID: snap.ActiveTurnID,
		Text:   "[Steer] " + text,
	}
	if src != nil {
		item.Text = text
		item = sourcedMessageItem(item, src)
		text = formatAgentMessage(item.ID, src, text)
	}
	if row, err := m.store.AppendTimelineRow(snap.ID, snap.Epoch, item); err == nil {
		la.mu.Lock()
		la.snap.LastSequence = row.Sequence
		saved, _ := m.store.SaveAgent(la.snap)
		la.snap = saved
		snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(snap)
		m.broadcastStream(protocol.AgentStreamEvent{
			Type:      protocol.StreamTimeline,
			AgentID:   snap.ID,
			TurnID:    snap.ActiveTurnID,
			Row:       &row,
			Timestamp: row.Timestamp,
		})
	}
	select {
	case ch <- text:
	default:
	}
	return snap, nil
}

func (m *Manager) executeTurn(ctx context.Context, la *liveAgent, turnID, prompt string, attachments []protocol.AgentAttachment) {
	la.mu.Lock()
	snap := la.snap
	sysPrompt := la.systemPrompt
	turnEnv := la.env
	handoff := la.pendingHandoff
	la.pendingHandoff = ""
	la.mu.Unlock()

	effectivePrompt := prompt
	if handoff != "" {
		effectivePrompt = handoff + prompt
	}

	m.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTurnStarted,
		AgentID:   snap.ID,
		TurnID:    turnID,
		Timestamp: time.Now().UTC(),
	})

	prov, ok := m.getRegistry().Get(snap.Provider)
	if !ok {
		m.finishTurn(la, turnID, nil, fmt.Errorf("provider %q unavailable", snap.Provider))
		return
	}

	sink := &managerSink{
		mgr:     m,
		la:      la,
		agentID: snap.ID,
		epoch:   snap.Epoch,
		turnID:  turnID,
		tools:   make(map[string]*protocol.TimelineRow),
	}

	steerCh := make(chan string, 8)
	la.mu.Lock()
	la.steerCh = steerCh
	la.mu.Unlock()
	defer func() {
		la.mu.Lock()
		if la.steerCh == steerCh {
			la.steerCh = nil
		}
		la.mu.Unlock()
	}()

	turnReq := providers.TurnRequest{
		AgentID:        snap.ID,
		TurnID:         turnID,
		Cwd:            snap.Cwd,
		Prompt:         effectivePrompt,
		Attachments:    attachments,
		Model:          snap.Model,
		Mode:           snap.Mode,
		ThinkingOption: snap.ThinkingOption,
		SystemPrompt:   sysPrompt,
		McpServers:     m.turnMcpServers(snap),
		Env:            turnEnv(snap),
		Resume:         snap.Persistence,
		SteerCh:        steerCh,
		Options:        snap.ProviderOptions,
		AskPermission: func(pctx context.Context, permReq protocol.AgentPermissionRequest) (protocol.PermissionDecision, error) {
			resp, err := m.requestPermission(pctx, la, permReq)
			return resp.Decision, err
		},
		AskPermissionResponse: func(pctx context.Context, permReq protocol.AgentPermissionRequest) (protocol.PermissionResponseRequest, error) {
			return m.requestPermission(pctx, la, permReq)
		},
		Env: turnEnv,
		AskQuestion: func(qctx context.Context, qReq protocol.AgentQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			return m.requestQuestion(qctx, la, qReq)
		},
		Background: &agentReporter{m: m, agentID: snap.ID, provider: snap.Provider},
	}

	launch, lerr := m.openLaunch(ctx, la, snap, prov)
	if lerr != nil {
		m.finishTurn(la, turnID, nil, lerr)
		return
	}
	applyOpenLaunch(&turnReq, launch)
	hooks := m.lifecycleHooks()
	if hooks != nil {
		hooks.TurnStarted(snap, turnID)
	}

	startedAt := time.Now()
	res, err := prov.RunTurn(ctx, turnReq, sink)
	modelUsed := snap.Model
	if modelUsed == "" {
		modelUsed = snap.Provider
	}
	sink.finalize(time.Since(startedAt).Milliseconds(), modelUsed, res.Usage)
	m.finishTurn(la, turnID, &res, err)
	if hooks != nil {
		final, _ := m.Get(snap.ID)
		hooks.TurnFinished(final, turnID, turnOutcome(err))
	}
}

func (m *Manager) requestQuestion(ctx context.Context, la *liveAgent, req protocol.AgentQuestionRequest) (protocol.QuestionAnswerRequest, error) {
	if req.ID == "" {
		req.ID = "qst-" + uuid.NewString()[:8]
	}
	if req.AgentID == "" {
		req.AgentID = la.snap.ID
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
	saved, _ := m.store.SaveAgent(la.snap)
	la.snap = saved
	la.mu.Unlock()

	m.broadcastUpdate(saved)
	if !hadPending {
		m.broadcastAttention(AttentionSignal{Agent: saved, Reason: protocol.AttentionPermission})
	}
	m.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamQuestionRequested,
		AgentID:   saved.ID,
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

func (m *Manager) clearPendingQuestion(la *liveAgent, qID string) {
	la.mu.Lock()
	delete(la.questionWaiters, qID)
	next := la.snap.PendingQuestions[:0]
	for _, q := range la.snap.PendingQuestions {
		if q.ID != qID {
			next = append(next, q)
		}
	}
	la.snap.PendingQuestions = next
	if len(next) == 0 && len(la.snap.PendingPermissions) == 0 {
		la.snap.AttentionRequired = false
		la.snap.AttentionReason = ""
		la.snap.AttentionTimestamp = nil
	}
	saved, _ := m.store.SaveAgent(la.snap)
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
}

// ResolveQuestion delivers the user's structured question or plan approval answer to a paused turn.
func (m *Manager) ResolveQuestion(req protocol.QuestionAnswerRequest) error {
	m.mu.RLock()
	la, ok := m.agents[req.AgentID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("agent %q not found", req.AgentID)
	}
	la.mu.Lock()
	ch, ok := la.questionWaiters[req.QuestionID]
	la.mu.Unlock()
	if !ok {
		return fmt.Errorf("question %q not pending", req.QuestionID)
	}
	m.clearPendingQuestion(la, req.QuestionID)
	m.broadcastStream(protocol.AgentStreamEvent{
		Type:    protocol.StreamQuestionResolved,
		AgentID: req.AgentID,
		Question: &protocol.AgentQuestionRequest{
			ID:       req.QuestionID,
			AgentID:  req.AgentID,
			Resolved: true,
		},
		Timestamp: time.Now().UTC(),
	})
	select {
	case ch <- req:
	default:
	}
	return nil
}

func (m *Manager) requestPermission(ctx context.Context, la *liveAgent, req protocol.AgentPermissionRequest) (protocol.PermissionResponseRequest, error) {
	if req.ID == "" {
		req.ID = "perm-" + uuid.NewString()[:8]
	}
	if req.AgentID == "" {
		req.AgentID = la.snap.ID
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = time.Now().UTC()
	}
	la.mu.Lock()
	if la.alwaysAllow[req.ToolName] {
		la.mu.Unlock()
		return protocol.PermissionResponseRequest{AgentID: req.AgentID, PermissionID: req.ID, Decision: protocol.PermissionAllowAlways}, nil
	}
	ch := make(chan protocol.PermissionResponseRequest, 1)
	la.permWaiters[req.ID] = ch
	hadPending := len(la.snap.PendingPermissions) > 0 || len(la.snap.PendingQuestions) > 0
	la.snap.PendingPermissions = append(la.snap.PendingPermissions, req)
	la.snap.AttentionRequired = true
	la.snap.AttentionReason = "permission:" + req.ToolName
	la.snap.AttentionTimestamp = nil
	saved, _ := m.store.SaveAgent(la.snap)
	la.snap = saved
	la.mu.Unlock()

	m.broadcastUpdate(saved)
	if !hadPending {
		m.broadcastAttention(AttentionSignal{Agent: saved, Reason: protocol.AttentionPermission})
	}
	m.broadcastStream(protocol.AgentStreamEvent{
		Type:       protocol.StreamPermissionRequested,
		AgentID:    saved.ID,
		Permission: &req,
		Timestamp:  time.Now().UTC(),
	})
	m.notifyFinishPermission(saved, req)

	select {
	case <-ctx.Done():
		m.clearPendingPermission(la, req.ID, "canceled")
		return protocol.PermissionResponseRequest{AgentID: req.AgentID, PermissionID: req.ID, Decision: protocol.PermissionDeny}, ctx.Err()
	case resp := <-ch:
		if resp.Decision == protocol.PermissionAllowAlways {
			la.mu.Lock()
			la.alwaysAllow[req.ToolName] = true
			la.mu.Unlock()
		}
		return resp, nil
	}
}

func (m *Manager) clearPendingPermission(la *liveAgent, permID, decision string) {
	la.mu.Lock()
	delete(la.permWaiters, permID)
	next := la.snap.PendingPermissions[:0]
	for _, p := range la.snap.PendingPermissions {
		if p.ID != permID {
			next = append(next, p)
		}
	}
	la.snap.PendingPermissions = next
	if len(next) == 0 && len(la.snap.PendingQuestions) == 0 {
		la.snap.AttentionRequired = false
		la.snap.AttentionReason = ""
		la.snap.AttentionTimestamp = nil
	}
	saved, _ := m.store.SaveAgent(la.snap)
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
}

// ResolvePermission delivers the user's permission decision to a paused turn.
func (m *Manager) ResolvePermission(req protocol.PermissionResponseRequest) error {
	m.mu.RLock()
	la, ok := m.agents[req.AgentID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("agent %q not found", req.AgentID)
	}
	la.mu.Lock()
	ch, ok := la.permWaiters[req.PermissionID]
	la.mu.Unlock()
	if !ok {
		return fmt.Errorf("permission %q not pending", req.PermissionID)
	}
	m.clearPendingPermission(la, req.PermissionID, string(req.Decision))
	m.broadcastStream(protocol.AgentStreamEvent{
		Type:    protocol.StreamPermissionResolved,
		AgentID: req.AgentID,
		Permission: &protocol.AgentPermissionRequest{
			ID:       req.PermissionID,
			AgentID:  req.AgentID,
			Resolved: true,
			Decision: string(req.Decision),
		},
		Timestamp: time.Now().UTC(),
	})
	select {
	case ch <- req:
	default:
	}
	if req.Interrupt && req.Decision == protocol.PermissionDeny {
		return m.Abort(req.AgentID)
	}
	return nil
}

func (m *Manager) finishTurn(la *liveAgent, turnID string, res *providers.TurnResult, turnErr error) {
	var nextQueued *protocol.QueuedMessage

	la.mu.Lock()
	la.cancelTurn = nil
	la.snap.ActiveTurnID = ""
	la.snap.PendingPermissions = nil
	la.snap.PendingQuestions = nil
	if res != nil {
		if res.Persistence != nil {
			la.snap.Persistence = res.Persistence
		}
		if res.Usage != nil {
			la.snap.Usage = res.Usage
		}
	}
	switch {
	case errors.Is(turnErr, context.Canceled):
		la.snap.Status = protocol.AgentStatusIdle
		if la.dispatchAfterCancel && len(la.snap.QueuedMessages) > 0 {
			q := la.snap.QueuedMessages[0]
			la.snap.QueuedMessages = la.snap.QueuedMessages[1:]
			nextQueued = &q
		}
		la.dispatchAfterCancel = false
	case turnErr != nil:
		la.snap.Status = protocol.AgentStatusError
		la.snap.LastError = turnErr.Error()
		la.dispatchAfterCancel = false
	default:
		la.snap.Status = protocol.AgentStatusIdle
		la.snap.LastError = ""
		la.dispatchAfterCancel = false
		if len(la.snap.QueuedMessages) > 0 {
			q := la.snap.QueuedMessages[0]
			la.snap.QueuedMessages = la.snap.QueuedMessages[1:]
			nextQueued = &q
		}
	}
	failed := turnErr != nil && !errors.Is(turnErr, context.Canceled)
	attention := settleAttention(&la.snap, failed, nextQueued != nil, time.Now().UTC())
	saved, _ := m.store.SaveAgent(la.snap)
	la.snap = saved
	waiters := la.finishChans
	la.finishChans = nil
	la.mu.Unlock()

	if turnErr != nil && !errors.Is(turnErr, context.Canceled) {
		errRow, err := m.store.AppendTimelineRow(saved.ID, saved.Epoch, protocol.TimelineItem{
			Type:   protocol.TimelineError,
			TurnID: turnID,
			Text:   turnErr.Error(),
		})
		if err == nil {
			m.broadcastStream(protocol.AgentStreamEvent{
				Type:      protocol.StreamTimeline,
				AgentID:   saved.ID,
				TurnID:    turnID,
				Row:       &errRow,
				Timestamp: errRow.Timestamp,
			})
		}
		m.broadcastStream(protocol.AgentStreamEvent{
			Type:      protocol.StreamTurnFailed,
			AgentID:   saved.ID,
			TurnID:    turnID,
			Error:     turnErr.Error(),
			Timestamp: time.Now().UTC(),
		})
	} else if errors.Is(turnErr, context.Canceled) {
		m.broadcastStream(protocol.AgentStreamEvent{
			Type:      protocol.StreamTurnCanceled,
			AgentID:   saved.ID,
			TurnID:    turnID,
			Timestamp: time.Now().UTC(),
		})
	} else {
		var u *protocol.AgentUsage
		if res != nil {
			u = res.Usage
		}
		m.broadcastStream(protocol.AgentStreamEvent{
			Type:      protocol.StreamTurnCompleted,
			AgentID:   saved.ID,
			TurnID:    turnID,
			Usage:     u,
			Timestamp: time.Now().UTC(),
		})
	}

	m.broadcastUpdate(saved)
	if attention != "" {
		m.broadcastAttention(AttentionSignal{Agent: saved, Reason: attention, UnreadSince: saved.AttentionTimestamp})
	}
	for _, ch := range waiters {
		close(ch)
	}
	m.notifyFinishSettled(saved, turnID, turnErr, nextQueued != nil)

	if nextQueued != nil {
		// The queued prompt already holds its delivery receipt, so dispatch it directly.
		_, _ = m.deliverMessage(protocol.SendAgentMessageRequest{
			AgentID:     saved.ID,
			Text:        nextQueued.Text,
			Attachments: nextQueued.Attachments,
		}, nextQueued.ClientMessageID)
	}
}

// Abort cancels a running turn.
func (m *Manager) Abort(agentID string) error {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	cancel := la.cancelTurn
	la.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// Update modifies title, provider, model, mode, or thinking option on an agent.
func (m *Manager) Update(req protocol.UpdateAgentRequest) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[req.AgentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	la.mu.Lock()
	oldProvider := la.snap.Provider
	if req.Title != "" {
		la.snap.Title = req.Title
	}
	if req.Provider != "" && req.Provider != oldProvider {
		if _, exists := m.getRegistry().Get(req.Provider); !exists {
			la.mu.Unlock()
			return protocol.AgentSnapshot{}, fmt.Errorf("unknown provider %q", req.Provider)
		}
		la.snap.Provider = req.Provider
		la.snap.Persistence = nil
	}
	if req.Model != "" {
		la.snap.Model = req.Model
	}
	if req.Mode != "" {
		la.snap.Mode = req.Mode
	}
	if req.ThinkingOption != "" {
		la.snap.ThinkingOption = req.ThinkingOption
	}
	if req.ProviderOptions != nil {
		la.snap.ProviderOptions = patchProviderOptions(la.snap.ProviderOptions, req.ProviderOptions)
	}
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	if req.Provider != "" && req.Provider != oldProvider {
		m.releaseProviderSession(saved.ID, oldProvider)
		handoff := m.buildProviderSwitchHandoff(saved.ID)
		if handoff != "" {
			la.mu.Lock()
			la.pendingHandoff = handoff
			la.mu.Unlock()
		}
		row, rerr := m.store.AppendTimelineRow(saved.ID, saved.Epoch, protocol.TimelineItem{
			Type:         protocol.TimelineProviderSwitch,
			FromProvider: oldProvider,
			ToProvider:   req.Provider,
			Text:         fmt.Sprintf("Switched provider from %s to %s (chat history handed off)", oldProvider, req.Provider),
		})
		if rerr == nil {
			m.broadcastStream(protocol.AgentStreamEvent{
				Type:      protocol.StreamTimeline,
				AgentID:   saved.ID,
				Row:       &row,
				Timestamp: row.Timestamp,
			})
		}
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// Rewind restores workspace files (mode="files"|"both") from the turn's git checkpoint
// and/or retires timeline entries after ToSequence (mode="conversation"|"both").
func (m *Manager) Rewind(req protocol.RewindAgentRequest) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[req.AgentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		if req.RewindFiles {
			mode = "both"
		} else {
			mode = "conversation"
		}
	}

	if mode == "files" || mode == "both" {
		rows, _, _, err := m.store.FetchTimeline(req.AgentID, 0, 2000, false)
		if err != nil {
			return protocol.AgentSnapshot{}, err
		}
		checkpointRef := ""
		// Find the checkpoint at or immediately after ToSequence (or the latest user row <= ToSequence).
		for _, r := range rows {
			if r.Item.CheckpointRef != "" {
				if r.Sequence == req.ToSequence || r.Sequence > req.ToSequence {
					checkpointRef = r.Item.CheckpointRef
					break
				}
				checkpointRef = r.Item.CheckpointRef
			}
		}
		la.mu.Lock()
		cwd := la.snap.Cwd
		la.mu.Unlock()
		if checkpointRef != "" {
			if err := RestoreGitCheckpoint(cwd, checkpointRef); err != nil {
				return protocol.AgentSnapshot{}, err
			}
		}
	}

	if mode == "conversation" || mode == "both" {
		if err := m.store.RetireTimelineAfter(req.AgentID, req.ToSequence); err != nil {
			return protocol.AgentSnapshot{}, err
		}
	}
	la.mu.Lock()
	la.snap.Epoch++
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// Fork clones an agent's active timeline up to atSequence into a new independent agent.
func (m *Manager) Fork(req protocol.ForkAgentRequest) (protocol.AgentSnapshot, error) {
	orig, ok := m.Get(req.AgentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	title := req.Title
	if title == "" {
		title = orig.Title + " (fork)"
	}
	forked, err := m.Create(protocol.CreateAgentRequest{
		WorkspaceID: orig.WorkspaceID,
		Cwd:         orig.Cwd,
		Config: protocol.AgentConfig{
			Provider:       orig.Provider,
			Model:          orig.Model,
			Mode:           orig.Mode,
			ThinkingOption: orig.ThinkingOption,
			Title:          title,
			ParentAgentID:  orig.ID,
		},
	})
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	rows, _, _, err := m.store.FetchTimeline(orig.ID, 0, 1000, false)
	if err == nil {
		for _, r := range rows {
			if req.AtSequence > 0 && r.Sequence > req.AtSequence {
				break
			}
			_, _ = m.store.AppendTimelineRow(forked.ID, 1, r.Item)
		}
	}
	return forked, nil
}

func (m *Manager) Archive(agentID string, archived bool) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	la.snap.Archived = archived
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	if h := m.lifecycleHooks(); h != nil && archived {
		h.Archived(saved)
	}
	return saved, nil
}

func (m *Manager) Delete(agentID string) error {
	m.releaseOrchestration(agentID)
	_ = m.Abort(agentID)
	if la, ok := m.lookup(agentID); ok {
		la.mu.Lock()
		la.deleted = true
		providerID := la.snap.Provider
		la.mu.Unlock()
		m.forgetAgentRuntime(agentID, providerID)
	}
	m.mu.Lock()
	delete(m.agents, agentID)
	m.mu.Unlock()
	if err := m.store.DeleteAgent(agentID); err != nil {
		return err
	}
	m.broadcastDeleted(agentID)
	return nil
}

// WaitForFinish blocks until an agent settles out of running/initializing or ctx expires.
func (m *Manager) WaitForFinish(ctx context.Context, agentID string) (protocol.WaitForFinishResponse, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.WaitForFinishResponse{}, fmt.Errorf("agent %q not found", agentID)
	}

	la.mu.Lock()
	if la.snap.Status != protocol.AgentStatusRunning && la.snap.Status != protocol.AgentStatusInitializing {
		snap := la.snap
		la.mu.Unlock()
		return protocol.WaitForFinishResponse{Agent: snap, LastMessage: m.lastAssistantText(agentID)}, nil
	}
	ch := make(chan struct{})
	la.finishChans = append(la.finishChans, ch)
	la.mu.Unlock()

	select {
	case <-ctx.Done():
		snap, _ := m.Get(agentID)
		return protocol.WaitForFinishResponse{Agent: snap, TimedOut: true}, nil
	case <-ch:
		snap, _ := m.Get(agentID)
		return protocol.WaitForFinishResponse{Agent: snap, LastMessage: m.lastAssistantText(agentID)}, nil
	}
}

func (m *Manager) lastAssistantText(agentID string) string {
	rows, err := m.store.FetchTimelineTail(agentID, 500)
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

func (m *Manager) FetchTimeline(req protocol.FetchTimelineRequest) (protocol.FetchTimelineResponse, error) {
	rows, hasMore, lastSeq, err := m.store.FetchTimeline(req.AgentID, req.AfterSequence, req.Limit, req.IncludeRetired)
	if err != nil {
		return protocol.FetchTimelineResponse{}, err
	}
	epoch := 1
	if snap, ok := m.Get(req.AgentID); ok {
		epoch = snap.Epoch
	}
	return protocol.FetchTimelineResponse{
		AgentID:      req.AgentID,
		Epoch:        epoch,
		Rows:         rows,
		HasMore:      hasMore,
		LastSequence: lastSeq,
	}, nil
}

// managerSink persists and streams incremental provider output.
type managerSink struct {
	mu           sync.Mutex
	mgr          *Manager
	la           *liveAgent
	agentID      string
	epoch        int
	turnID       string
	reasoningRow *protocol.TimelineRow
	assistantRow *protocol.TimelineRow
	tools        map[string]*protocol.TimelineRow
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
	if s.reasoningRow == nil {
		row, err := s.mgr.store.AppendTimelineRow(s.agentID, s.epoch, protocol.TimelineItem{
			Type:      protocol.TimelineReasoning,
			ID:        "rsn-" + uuid.NewString()[:8],
			TurnID:    s.turnID,
			Text:      text,
			Streaming: true,
		})
		if err != nil {
			return
		}
		s.reasoningRow = &row
		s.updateLastSeq(row.Sequence)
	} else {
		s.reasoningRow.Item.Text += text
		_ = s.mgr.store.UpdateTimelineRow(*s.reasoningRow)
	}
	rowCopy := *s.reasoningRow
	s.mgr.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   s.agentID,
		TurnID:    s.turnID,
		Row:       &rowCopy,
		Delta:     text,
		Timestamp: time.Now().UTC(),
	})
}

func (s *managerSink) OnAssistantDelta(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.assistantRow == nil {
		row, err := s.mgr.store.AppendTimelineRow(s.agentID, s.epoch, protocol.TimelineItem{
			Type:      protocol.TimelineAssistantMessage,
			ID:        "asst-" + uuid.NewString()[:8],
			TurnID:    s.turnID,
			Text:      text,
			Streaming: true,
		})
		if err != nil {
			return
		}
		s.assistantRow = &row
		s.updateLastSeq(row.Sequence)
	} else {
		s.assistantRow.Item.Text += text
		_ = s.mgr.store.UpdateTimelineRow(*s.assistantRow)
	}
	rowCopy := *s.assistantRow
	s.mgr.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   s.agentID,
		TurnID:    s.turnID,
		Row:       &rowCopy,
		Delta:     text,
		Timestamp: time.Now().UTC(),
	})
}

func (s *managerSink) OnToolCallStart(callID, name string, detail *protocol.ToolCallDetail) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Reset assistant row so prose after a tool call begins a fresh message block.
	if s.assistantRow != nil {
		s.assistantRow.Item.Streaming = false
		_ = s.mgr.store.UpdateTimelineRow(*s.assistantRow)
		s.assistantRow = nil
	}
	row, err := s.mgr.store.AppendTimelineRow(s.agentID, s.epoch, protocol.TimelineItem{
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
	s.updateLastSeq(row.Sequence)
	rowCopy := row
	s.mgr.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   s.agentID,
		TurnID:    s.turnID,
		Row:       &rowCopy,
		Timestamp: row.Timestamp,
	})
}

func (s *managerSink) OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.tools[callID]
	if !ok {
		return
	}
	row.Item.ToolStatus = status
	if detail != nil {
		if row.Item.Detail != nil && detail.Type == protocol.ToolDetailPlainText {
			row.Item.Detail.Output = detail.Output
		} else {
			row.Item.Detail = detail
		}
	}
	_ = s.mgr.store.UpdateTimelineRow(*row)
	rowCopy := *row
	s.mgr.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   s.agentID,
		TurnID:    s.turnID,
		Row:       &rowCopy,
		Timestamp: time.Now().UTC(),
	})
}

func (s *managerSink) OnTodos(todos []protocol.TodoItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := s.mgr.store.AppendTimelineRow(s.agentID, s.epoch, protocol.TimelineItem{
		Type:   protocol.TimelineTodo,
		TurnID: s.turnID,
		Todos:  todos,
	})
	if err != nil {
		return
	}
	s.updateLastSeq(row.Sequence)
	s.mgr.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   s.agentID,
		TurnID:    s.turnID,
		Row:       &row,
		Timestamp: row.Timestamp,
	})
}

func (s *managerSink) OnNotice(severity, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := s.mgr.store.AppendTimelineRow(s.agentID, s.epoch, protocol.TimelineItem{
		Type:     protocol.TimelineNotification,
		TurnID:   s.turnID,
		Severity: severity,
		Text:     text,
	})
	if err != nil {
		return
	}
	s.updateLastSeq(row.Sequence)
	s.mgr.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   s.agentID,
		TurnID:    s.turnID,
		Row:       &row,
		Timestamp: row.Timestamp,
	})
}

func (s *managerSink) OnUsage(usage protocol.AgentUsage) {
	s.la.mu.Lock()
	s.la.snap.Usage = &usage
	s.la.mu.Unlock()
}

func (s *managerSink) finalize(durationMs int64, model string, usage *protocol.AgentUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reasoningRow != nil && s.reasoningRow.Item.Streaming {
		s.reasoningRow.Item.Streaming = false
		_ = s.mgr.store.UpdateTimelineRow(*s.reasoningRow)
	}
	if s.assistantRow != nil {
		s.assistantRow.Item.Streaming = false
		s.assistantRow.Item.TurnDurationMs = durationMs
		s.assistantRow.Item.TurnModel = model
		if usage != nil {
			uCopy := *usage
			s.assistantRow.Item.TurnUsage = &uCopy
		}
		_ = s.mgr.store.UpdateTimelineRow(*s.assistantRow)
		rowCopy := *s.assistantRow
		s.mgr.broadcastStream(protocol.AgentStreamEvent{
			Type:      protocol.StreamTimeline,
			AgentID:   s.agentID,
			TurnID:    s.turnID,
			Row:       &rowCopy,
			Timestamp: time.Now().UTC(),
		})
	}
}

func deriveAgentTitle(prompt string) string {
	p := strings.TrimSpace(prompt)
	if p == "" {
		return "New agent"
	}
	if nl := strings.IndexByte(p, '\n'); nl >= 0 {
		p = p[:nl]
	}
	runes := []rune(p)
	if len(runes) > 48 {
		return string(runes[:48]) + "…"
	}
	return p
}
