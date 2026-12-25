//go:build !js

package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// creationRejectedError marks a workspace provisioning failure that left nothing behind, so the same key may be retried cleanly.
type creationRejectedError struct{ err error }

func (e creationRejectedError) Error() string { return e.err.Error() }
func (e creationRejectedError) Unwrap() error { return e.err }

// creationKeyConflictError marks a key that an earlier, different request has used.
type creationKeyConflictError struct{ kind protocol.CreationKind }

func (e creationKeyConflictError) Error() string {
	return string(e.kind) + "_request_key_conflict"
}

// creationObserver receives every committed snapshot of one creation.
type creationObserver func(protocol.CreationSnapshot)

// creationInput describes one keyed creation. The service owns idempotency and milestones; the callbacks perform the work.
type creationInput struct {
	kind      protocol.CreationKind
	key       string
	request   any // fingerprinted to detect a key reused for a different request
	agentID   string
	hasAgent  bool
	hasPrompt bool

	// workspaceExists / agentExists report whether a resource with the claimed ID was registered.
	workspaceExists func(id string) bool
	agentExists     func(id string) bool

	provision   func(ctx context.Context, workspaceID string) (protocol.Workspace, error)
	createAgent func(agentID string, ws *protocol.Workspace) (protocol.AgentSnapshot, error)
	sendPrompt  func(ag protocol.AgentSnapshot, messageID string) (protocol.AgentSnapshot, error)
}

type creationRun struct {
	done   chan struct{}
	result protocol.CreationSnapshot
}

// creationService makes workspace/agent creation idempotent across socket drops and daemon restarts (port of Paseo server/creation CreationService). Receipts live in SQLite and record each milestone with a revision.
type creationService struct {
	store *store.Store

	// stopped ends when the daemon stops, and with it the worktrees being created.
	stopped context.Context
	stop    context.CancelFunc

	mu     sync.Mutex // admission: receipt read/claim and active-run registration
	active map[string]*creationRun

	obsMu     sync.Mutex
	observers map[string]map[uint64]creationObserver
	nextObs   uint64
}

func newCreationService(st *store.Store) *creationService {
	stopped, stop := context.WithCancel(context.Background())
	return &creationService{
		store:     st,
		stopped:   stopped,
		stop:      stop,
		active:    make(map[string]*creationRun),
		observers: make(map[string]map[uint64]creationObserver),
	}
}

func creationIdentity(kind protocol.CreationKind, key string) string {
	return digestJSON([]string{string(kind), key})
}

func digestJSON(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// promptMessageID derives the initial prompt's client message ID from the creation identity, so a resumed creation reuses the same message receipt.
func promptMessageID(identity string) string {
	return "creation-" + identity[:24]
}

// create admits a keyed creation and returns its terminal snapshot. A duplicate of a running creation waits for that run; a completed or unknown-outcome creation replays its snapshot.
func (c *creationService) create(ctx context.Context, in creationInput, observer creationObserver) (protocol.CreationSnapshot, error) {
	identity := creationIdentity(in.kind, in.key)
	if observer != nil {
		defer c.observe(identity, observer)()
	}

	c.mu.Lock()
	fp := digestJSON(in.request)
	rec, ok, err := c.store.GetCreationReceipt(identity)
	if err != nil {
		c.mu.Unlock()
		return protocol.CreationSnapshot{}, err
	}
	if ok && rec.Fingerprint != fp {
		c.mu.Unlock()
		return protocol.CreationSnapshot{}, creationKeyConflictError{in.kind}
	}
	if run := c.active[identity]; run != nil {
		c.mu.Unlock()
		notify(observer, rec.Snapshot)
		select {
		case <-run.done:
			return run.result, nil
		case <-ctx.Done():
			return protocol.CreationSnapshot{}, ctx.Err()
		}
	}
	if ok && (rec.Snapshot.Phase == protocol.CreationCompleted || rec.Snapshot.OutcomeUnknown) {
		c.mu.Unlock()
		notify(observer, rec.Snapshot)
		return rec.Snapshot, nil
	}
	if ok && rec.InFlight != "" {
		// The daemon stopped mid-stage; settle the receipt before deciding whether to resume.
		if err := c.settleInterrupted(identity, &rec, in.workspaceExists, in.agentExists); err != nil {
			c.mu.Unlock()
			return protocol.CreationSnapshot{}, err
		}
		if rec.Snapshot.OutcomeUnknown {
			c.mu.Unlock()
			notify(observer, rec.Snapshot)
			return rec.Snapshot, nil
		}
	}
	if !ok && in.agentID != "" && in.agentExists(in.agentID) {
		// A caller-chosen ID already taken by another agent is rejected before any receipt exists, so the key stays free.
		c.mu.Unlock()
		return protocol.CreationSnapshot{}, agent.ErrAgentIDConflict
	}
	if !ok {
		rec = store.CreationReceipt{Fingerprint: fp, Snapshot: initialCreationSnapshot(in)}
		// Persist the claimed IDs before any side effect, so a retry can only reuse them.
		if err := c.store.SaveCreationReceipt(identity, rec); err != nil {
			c.mu.Unlock()
			return protocol.CreationSnapshot{}, err
		}
	}
	if rec.Snapshot.Phase == protocol.CreationFailed {
		phase := protocol.CreationAccepted
		if rec.Snapshot.Workspace != nil {
			phase = protocol.CreationWorkspaceReady
		}
		if rec.Snapshot.Agent != nil {
			phase = protocol.CreationAgentReady
		}
		if err := c.publish(identity, &rec, func(s *protocol.CreationSnapshot) {
			s.Phase = phase
			s.Error = ""
			s.FailedStage = ""
			s.OutcomeUnknown = false
		}); err != nil {
			c.mu.Unlock()
			return protocol.CreationSnapshot{}, err
		}
	}
	run := &creationRun{done: make(chan struct{})}
	c.active[identity] = run
	c.mu.Unlock()
	notify(observer, rec.Snapshot)

	// The run outlives the requesting socket: a dropped client re-attaches by key.
	run.result = c.run(context.WithoutCancel(ctx), identity, &rec, in)
	c.mu.Lock()
	delete(c.active, identity)
	c.mu.Unlock()
	close(run.done)
	return run.result, nil
}

// creationStopGrace is how long a daemon that stops waits for the creations it cut short to clean up. The app kills a daemon that has not stopped after eight seconds.
const creationStopGrace = 4 * time.Second

// close stops the worktrees being created, which git would go on with after the daemon is gone, and waits until their receipts say that they may run again: the client resends its request to the next daemon.
func (c *creationService) close() {
	c.stop()
	c.mu.Lock()
	runs := slices.Collect(maps.Values(c.active))
	c.mu.Unlock()
	timeout := time.After(creationStopGrace)
	for _, run := range runs {
		select {
		case <-run.done:
		case <-timeout:
			return
		}
	}
}

// untilStopped is ctx, which also ends when the daemon stops. release frees it.
func (c *creationService) untilStopped(ctx context.Context) (_ context.Context, release func()) {
	ctx, cancel := context.WithCancel(ctx)
	detach := context.AfterFunc(c.stopped, cancel)
	return ctx, func() {
		detach()
		cancel()
	}
}

// subscribe returns the snapshot for a key (nil when unknown) and installs an observer for further milestones.
func (c *creationService) subscribe(kind protocol.CreationKind, key string, observer creationObserver, workspaceExists, agentExists func(string) bool) (*protocol.CreationSnapshot, func(), error) {
	identity := creationIdentity(kind, key)
	unsubscribe := c.observe(identity, observer)
	c.mu.Lock()
	defer c.mu.Unlock()
	rec, ok, err := c.store.GetCreationReceipt(identity)
	if err != nil {
		unsubscribe()
		return nil, nil, err
	}
	if !ok {
		return nil, unsubscribe, nil
	}
	// A non-terminal receipt with no live run was cut off by a daemon stop (mid-stage or between stages); settle it so followers do not wait forever.
	if !rec.Snapshot.Phase.Terminal() && c.active[identity] == nil {
		if err := c.settleInterrupted(identity, &rec, workspaceExists, agentExists); err != nil {
			unsubscribe()
			return nil, nil, err
		}
	}
	snap := rec.Snapshot
	return &snap, unsubscribe, nil
}

// settleInterrupted marks a receipt whose stage was cut off by a daemon stop as failed. The outcome is unknown when the stage may have left a resource behind; a prompt stage is always resumable because its message receipt dedupes the send.
func (c *creationService) settleInterrupted(identity string, rec *store.CreationReceipt, workspaceExists, agentExists func(string) bool) error {
	stage := rec.InFlight
	unknown := false
	switch stage {
	case protocol.CreationStageWorkspace:
		unknown = true
	case protocol.CreationStageAgent:
		unknown = rec.Snapshot.AgentID != "" && agentExists(rec.Snapshot.AgentID)
	}
	if !unknown {
		rec.InFlight = ""
	}
	return c.publish(identity, rec, func(s *protocol.CreationSnapshot) {
		s.Phase = protocol.CreationFailed
		s.Error = fmt.Sprintf("%s_request_interrupted", s.Kind)
		if unknown {
			s.Error = fmt.Sprintf("%s_request_outcome_unknown", s.Kind)
		}
		s.FailedStage = stage
		s.OutcomeUnknown = unknown
	})
}

func (c *creationService) run(ctx context.Context, identity string, rec *store.CreationReceipt, in creationInput) protocol.CreationSnapshot {
	err := c.runStages(ctx, identity, rec, in)
	if err == nil {
		return rec.Snapshot
	}
	stage := rec.InFlight
	if stage == "" {
		stage = protocol.CreationStageAgent
	}
	var rejected creationRejectedError
	unknown := false
	switch stage {
	case protocol.CreationStageWorkspace:
		unknown = !errors.As(err, &rejected) || (rec.Snapshot.WorkspaceID != "" && in.workspaceExists(rec.Snapshot.WorkspaceID))
	case protocol.CreationStageAgent:
		// An ID conflict means the existing agent belongs to someone else, so nothing of ours was left behind.
		unknown = !errors.Is(err, agent.ErrAgentIDConflict) && rec.Snapshot.AgentID != "" && in.agentExists(rec.Snapshot.AgentID)
	case protocol.CreationStagePrompt:
		unknown = errors.Is(err, agent.ErrRequestOutcomeUnknown)
	}
	// A rejected stage left nothing behind and may be retried under the same IDs; anything else needs reconciliation.
	if !unknown {
		rec.InFlight = ""
	}
	_ = c.publish(identity, rec, func(s *protocol.CreationSnapshot) {
		s.Phase = protocol.CreationFailed
		s.Error = err.Error()
		s.FailedStage = stage
		s.OutcomeUnknown = unknown
	})
	return rec.Snapshot
}

func (c *creationService) runStages(ctx context.Context, identity string, rec *store.CreationReceipt, in creationInput) error {
	if in.provision != nil && rec.Snapshot.Workspace == nil {
		if err := c.enter(identity, rec, protocol.CreationStageWorkspace); err != nil {
			return err
		}
		ws, err := in.provision(ctx, rec.Snapshot.WorkspaceID)
		if err != nil {
			return err
		}
		rec.InFlight = ""
		if err := c.publish(identity, rec, func(s *protocol.CreationSnapshot) {
			s.Phase = protocol.CreationWorkspaceReady
			s.Workspace = &ws
			s.WorkspaceID = ws.ID
		}); err != nil {
			return err
		}
	}
	if in.hasAgent && rec.Snapshot.Agent == nil {
		if err := c.enter(identity, rec, protocol.CreationStageAgent); err != nil {
			return err
		}
		ag, err := in.createAgent(rec.Snapshot.AgentID, rec.Snapshot.Workspace)
		if err != nil {
			return err
		}
		rec.InFlight = ""
		if err := c.publish(identity, rec, func(s *protocol.CreationSnapshot) {
			s.Phase = protocol.CreationAgentReady
			s.Agent = &ag
			if ag.WorkspaceID != "" {
				s.WorkspaceID = ag.WorkspaceID
			}
		}); err != nil {
			return err
		}
	}
	if in.hasPrompt && rec.Snapshot.Agent != nil && rec.Snapshot.Phase != protocol.CreationPromptStarted {
		if err := c.enter(identity, rec, protocol.CreationStagePrompt); err != nil {
			return err
		}
		ag, err := in.sendPrompt(*rec.Snapshot.Agent, promptMessageID(identity))
		if err != nil {
			return err
		}
		rec.InFlight = ""
		if err := c.publish(identity, rec, func(s *protocol.CreationSnapshot) {
			s.Phase = protocol.CreationPromptStarted
			s.Agent = &ag
		}); err != nil {
			return err
		}
	}
	rec.InFlight = ""
	return c.publish(identity, rec, func(s *protocol.CreationSnapshot) { s.Phase = protocol.CreationCompleted })
}

// enter persists the stage about to run, before its side effect starts.
func (c *creationService) enter(identity string, rec *store.CreationReceipt, stage protocol.CreationStage) error {
	rec.InFlight = stage
	return c.store.SaveCreationReceipt(identity, *rec)
}

func (c *creationService) publish(identity string, rec *store.CreationReceipt, update func(*protocol.CreationSnapshot)) error {
	update(&rec.Snapshot)
	rec.Snapshot.Revision++
	if err := c.store.SaveCreationReceipt(identity, *rec); err != nil {
		return err
	}
	snap := rec.Snapshot
	c.obsMu.Lock()
	list := make([]creationObserver, 0, len(c.observers[identity]))
	for _, o := range c.observers[identity] {
		list = append(list, o)
	}
	c.obsMu.Unlock()
	for _, o := range list {
		o(snap)
	}
	return nil
}

func (c *creationService) observe(identity string, o creationObserver) func() {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	c.nextObs++
	id := c.nextObs
	if c.observers[identity] == nil {
		c.observers[identity] = make(map[uint64]creationObserver)
	}
	c.observers[identity][id] = o
	var once sync.Once
	return func() {
		once.Do(func() {
			c.obsMu.Lock()
			defer c.obsMu.Unlock()
			delete(c.observers[identity], id)
			if len(c.observers[identity]) == 0 {
				delete(c.observers, identity)
			}
		})
	}
}

func notify(o creationObserver, snap protocol.CreationSnapshot) {
	if o != nil && snap.Kind != "" {
		o(snap)
	}
}

func initialCreationSnapshot(in creationInput) protocol.CreationSnapshot {
	snap := protocol.CreationSnapshot{
		Kind:           in.kind,
		IdempotencyKey: in.key,
		Phase:          protocol.CreationAccepted,
	}
	if in.kind == protocol.CreationKindWorkspace {
		snap.WorkspaceID = "ws-" + uuid.NewString()[:8]
	}
	if in.hasAgent {
		snap.AgentID = in.agentID
		if snap.AgentID == "" {
			snap.AgentID = "ag-" + uuid.NewString()[:8]
		}
	}
	return snap
}

// --- Daemon wiring ---

func (d *Daemon) creationService() *creationService {
	d.creationOnce.Do(func() { d.creation = newCreationService(d.store) })
	return d.creation
}

func (d *Daemon) workspaceExists(id string) bool {
	_, ok, _ := d.store.GetWorkspace(id)
	return ok
}

func (d *Daemon) agentExists(id string) bool {
	_, ok := d.agents.Get(id)
	return ok
}

// creationProgress returns an observer that streams creation updates to the requesting socket, or nil when the caller did not subscribe.
func (d *Daemon) creationProgress(client *wsClient, subscribe bool) creationObserver {
	if !subscribe {
		return nil
	}
	return func(snap protocol.CreationSnapshot) { d.sendCreationUpdate(client, snap) }
}

func (d *Daemon) sendCreationUpdate(client *wsClient, snap protocol.CreationSnapshot) {
	eventType := protocol.MsgAgentCreateUpdate
	if snap.Kind == protocol.CreationKindWorkspace {
		eventType = protocol.MsgWorkspaceCreateUpdate
	}
	raw, err := protocol.MarshalSessionPayload(snap)
	if err != nil {
		return
	}
	smBytes, err := json.Marshal(protocol.SessionMessage{Type: eventType, Data: raw})
	if err != nil {
		return
	}
	envBytes, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
	if err != nil {
		return
	}
	client.enqueue(websocket.MessageText, envBytes)
}

// createWorkspaceKeyed runs workspace.create.request through the creation service: workspace, then the optional initial agent, then its prompt.
func (d *Daemon) createWorkspaceKeyed(ctx context.Context, client *wsClient, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	return d.createGroupedWorkspace(ctx, client, req, req, "")
}

// createGroupedWorkspace is createWorkspaceKeyed for a workspace of an arena, or of none with an empty groupID. asked is the request as its key stands for it: a rerun has to repeat asked, while what else is in req may have changed.
func (d *Daemon) createGroupedWorkspace(ctx context.Context, client *wsClient, req, asked protocol.CreateWorkspaceRequest, groupID string) (protocol.CreateWorkspaceResponse, error) {
	key, err := protocol.NormalizeIdempotencyKey(req.IdempotencyKey)
	if err != nil {
		return protocol.CreateWorkspaceResponse{}, err
	}
	intent := asked
	intent.IdempotencyKey = ""
	intent.Subscribe = false
	intent.Reservation = ""
	prompt := strings.TrimSpace(req.InitialPrompt)
	hasAgent := req.InitialAgent != nil || prompt != ""
	in := creationInput{
		kind:            protocol.CreationKindWorkspace,
		key:             key,
		request:         intent,
		hasAgent:        hasAgent,
		hasPrompt:       prompt != "",
		workspaceExists: d.workspaceExists,
		agentExists:     d.agentExists,
		provision: func(ctx context.Context, workspaceID string) (protocol.Workspace, error) {
			if groupID != "" && req.CreateWorktree {
				entries, err := d.git.ListWorktrees(ctx, req.Cwd)
				if err != nil {
					return protocol.Workspace{}, creationRejectedError{err}
				}
				for _, entry := range entries {
					if entry.Branch == req.BranchName {
						return protocol.Workspace{}, creationRejectedError{fmt.Errorf("branch %s is already checked out", req.BranchName)}
					}
				}
			}
			return d.provisionWorkspaceInGroup(ctx, req, workspaceID, groupID)
		},
		createAgent: func(agentID string, ws *protocol.Workspace) (protocol.AgentSnapshot, error) {
			if ws == nil {
				return protocol.AgentSnapshot{}, errors.New("created workspace is missing")
			}
			cfg := protocol.AgentConfig{Provider: "demo"}
			if req.InitialAgent != nil {
				cfg = *req.InitialAgent
			}
			return d.agents.Create(protocol.CreateAgentRequest{
				AgentID:     agentID,
				WorkspaceID: ws.ID,
				Cwd:         ws.Cwd,
				Config:      cfg,
			})
		},
		sendPrompt: func(ag protocol.AgentSnapshot, messageID string) (protocol.AgentSnapshot, error) {
			return d.agents.SendMessage(protocol.SendAgentMessageRequest{
				AgentID: ag.ID,
				Text:    req.InitialPrompt, Attachments: req.InitialAttachments,
				ClientMessageID: messageID,
			})
		},
	}
	snap, err := d.creationService().create(ctx, in, d.creationProgress(client, req.Subscribe))
	if err != nil {
		return protocol.CreateWorkspaceResponse{}, err
	}
	if snap.Phase == protocol.CreationFailed {
		return protocol.CreateWorkspaceResponse{Creation: &snap}, errors.New(snap.Error)
	}
	resp := protocol.CreateWorkspaceResponse{Agent: snap.Agent, Creation: &snap}
	if snap.Workspace != nil {
		resp.Workspace = *snap.Workspace
	}
	return resp, nil
}

// createAgentKeyed runs create_agent_request through the creation service: the agent, then its initial prompt.
func (d *Daemon) createAgentKeyed(ctx context.Context, client *wsClient, req protocol.CreateAgentRequest) (protocol.AgentSnapshot, error) {
	key, err := protocol.NormalizeIdempotencyKey(req.IdempotencyKey)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	intent := req
	intent.IdempotencyKey = ""
	intent.Subscribe = false
	prompt := strings.TrimSpace(req.Prompt)
	in := creationInput{
		kind:            protocol.CreationKindAgent,
		key:             key,
		request:         intent,
		agentID:         strings.TrimSpace(req.AgentID),
		hasAgent:        true,
		hasPrompt:       prompt != "",
		workspaceExists: d.workspaceExists,
		agentExists:     d.agentExists,
		createAgent: func(agentID string, _ *protocol.Workspace) (protocol.AgentSnapshot, error) {
			create := req
			create.AgentID = agentID
			create.Prompt = ""
			create.Attachments = nil
			return d.agents.Create(create)
		},
		sendPrompt: func(ag protocol.AgentSnapshot, messageID string) (protocol.AgentSnapshot, error) {
			return d.agents.SendMessage(protocol.SendAgentMessageRequest{
				AgentID:         ag.ID,
				Text:            req.Prompt,
				Attachments:     req.Attachments,
				ClientMessageID: messageID,
			})
		},
	}
	snap, err := d.creationService().create(ctx, in, d.creationProgress(client, req.Subscribe))
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	if snap.Phase == protocol.CreationFailed || snap.Agent == nil {
		msg := snap.Error
		if msg == "" {
			msg = "agent_request_failed"
		}
		return protocol.AgentSnapshot{}, errors.New(msg)
	}
	return *snap.Agent, nil
}

// handleCreationSubscribe answers creation.subscribe.request and, unless subscribe is false, streams updates until the creation settles or the socket closes.
func (d *Daemon) handleCreationSubscribe(ctx context.Context, client *wsClient, sm protocol.SessionMessage) {
	var req protocol.CreationSubscribeRequest
	if err := json.Unmarshal(sm.Data, &req); err != nil {
		d.sendSessionReply(client, protocol.MsgCreationSubscribeResp, sm.RequestID, nil, err)
		return
	}
	key, err := protocol.NormalizeIdempotencyKey(req.IdempotencyKey)
	if err == nil && key == "" {
		err = errors.New("idempotencyKey is required")
	}
	if err == nil && req.Kind != protocol.CreationKindWorkspace && req.Kind != protocol.CreationKindAgent {
		err = fmt.Errorf("unknown creation kind %q", req.Kind)
	}
	if err != nil {
		d.sendSessionReply(client, protocol.MsgCreationSubscribeResp, sm.RequestID, nil, err)
		return
	}
	follow := req.Subscribe == nil || *req.Subscribe
	settled := make(chan struct{})
	var settleOnce sync.Once
	observer := func(snap protocol.CreationSnapshot) {
		if !follow {
			return
		}
		d.sendCreationUpdate(client, snap)
		if snap.Phase.Terminal() {
			settleOnce.Do(func() { close(settled) })
		}
	}
	snap, unsubscribe, err := d.creationService().subscribe(req.Kind, key, observer, d.workspaceExists, d.agentExists)
	if err != nil {
		d.sendSessionReply(client, protocol.MsgCreationSubscribeResp, sm.RequestID, nil, err)
		return
	}
	d.sendSessionReply(client, protocol.MsgCreationSubscribeResp, sm.RequestID, protocol.CreationSubscribeResponse{Snapshot: snap}, nil)
	if !follow || snap == nil || snap.Phase.Terminal() {
		unsubscribe()
		return
	}
	go func() {
		defer unsubscribe()
		select {
		case <-settled:
		case <-ctx.Done():
		}
	}()
}
