//go:build !js

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var errBackgroundWorkGone = errors.New("background work is no longer available to stop")

// DaemonBackgroundWork is background work owned by a daemon service (a heartbeat schedule, a pull request watch) rather than by the provider harness. It outlives provider sessions and is stopped through its own Stop callback.
type DaemonBackgroundWork struct {
	AgentID string
	// Namespace scopes the ID: "heartbeat" items are published as "heartbeat:<id>", anything else as "daemon:<namespace>:<id>".
	Namespace   string
	ID          string
	Kind        string
	Description string
	StartedAt   time.Time
	// Idle marks work that does not keep the agent busy, such as a heartbeat waiting for its next run.
	Idle bool
	Stop func(ctx context.Context) error
}

type daemonWork struct {
	item protocol.BackgroundWorkItem
	stop func(ctx context.Context) error
}

// backgroundWorkStore is the live per-agent background work inventory. Providers replace their whole contribution; daemon services publish individual items. The zero value is ready to use.
type backgroundWorkStore struct {
	mu       sync.Mutex
	provider map[string][]protocol.BackgroundWorkItem
	daemon   map[string]map[string]daemonWork
}

func isDaemonBackgroundWorkID(id string) bool {
	return strings.HasPrefix(id, protocol.BackgroundWorkHeartbeatPrefix) || strings.HasPrefix(id, protocol.BackgroundWorkDaemonPrefix)
}

func daemonBackgroundWorkID(namespace, id string) string {
	if namespace == "heartbeat" {
		return protocol.BackgroundWorkHeartbeatPrefix + id
	}
	return protocol.BackgroundWorkDaemonPrefix + namespace + ":" + id
}

// encodeProviderItemID keeps provider IDs out of the daemon-reserved namespaces.
func encodeProviderItemID(id string) string {
	if isDaemonBackgroundWorkID(id) || strings.HasPrefix(id, protocol.BackgroundWorkProviderEscapePrefix) {
		return protocol.BackgroundWorkProviderEscapePrefix + id
	}
	return id
}

func decodeProviderItemID(id string) string {
	return strings.TrimPrefix(id, protocol.BackgroundWorkProviderEscapePrefix)
}

// apply replaces the provider's items for agentID and reports whether the visible inventory changed. Items that persist keep their start time and stop token.
func (b *backgroundWorkStore) apply(agentID string, inputs []providers.BackgroundWorkInput, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	previous := b.provider[agentID]
	prevByID := make(map[string]protocol.BackgroundWorkItem, len(previous))
	for _, it := range previous {
		prevByID[it.ID] = it
	}
	seen := make(map[string]bool, len(inputs))
	next := make([]protocol.BackgroundWorkItem, 0, len(inputs))
	for _, in := range inputs {
		id := encodeProviderItemID(in.ID)
		if in.ID == "" || seen[id] {
			continue
		}
		seen[id] = true
		kind := in.Kind
		if kind == "" {
			kind = protocol.BackgroundWorkKindOther
		}
		item := protocol.BackgroundWorkItem{
			ID:          id,
			Kind:        kind,
			Description: strings.TrimSpace(in.Description),
			Command:     strings.TrimSpace(in.Command),
			StartedAt:   now,
		}
		prev, had := prevByID[id]
		if had {
			item.StartedAt = prev.StartedAt
		}
		if in.CanStop {
			item.CanStop = true
			item.StopToken = prev.StopToken
			if item.StopToken == "" {
				item.StopToken = uuid.NewString()
			}
		}
		next = append(next, item)
	}
	if sameBackgroundItems(previous, next) {
		return false
	}
	if b.provider == nil {
		b.provider = make(map[string][]protocol.BackgroundWorkItem)
	}
	if len(next) == 0 {
		delete(b.provider, agentID)
	} else {
		b.provider[agentID] = next
	}
	return true
}

func (b *backgroundWorkStore) setDaemon(w DaemonBackgroundWork) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	id := daemonBackgroundWorkID(w.Namespace, w.ID)
	if b.daemon == nil {
		b.daemon = make(map[string]map[string]daemonWork)
	}
	items := b.daemon[w.AgentID]
	if items == nil {
		items = make(map[string]daemonWork)
		b.daemon[w.AgentID] = items
	}
	prev, had := items[id]
	item := protocol.BackgroundWorkItem{
		ID:          id,
		Kind:        w.Kind,
		Description: w.Description,
		StartedAt:   w.StartedAt.UTC(),
		CanStop:     w.Stop != nil,
		Idle:        w.Idle,
	}
	if item.CanStop {
		item.StopToken = prev.item.StopToken
		if item.StopToken == "" {
			item.StopToken = uuid.NewString()
		}
	}
	items[id] = daemonWork{item: item, stop: w.Stop}
	return !had || !sameBackgroundItems([]protocol.BackgroundWorkItem{prev.item}, []protocol.BackgroundWorkItem{item})
}

func (b *backgroundWorkStore) removeDaemon(agentID, id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	items := b.daemon[agentID]
	if _, ok := items[id]; !ok {
		return false
	}
	delete(items, id)
	if len(items) == 0 {
		delete(b.daemon, agentID)
	}
	return true
}

func (b *backgroundWorkStore) list(agentID string) []protocol.BackgroundWorkItem {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := append([]protocol.BackgroundWorkItem(nil), b.provider[agentID]...)
	daemonItems := make([]protocol.BackgroundWorkItem, 0, len(b.daemon[agentID]))
	for _, w := range b.daemon[agentID] {
		daemonItems = append(daemonItems, w.item)
	}
	sort.Slice(daemonItems, func(i, j int) bool { return daemonItems[i].ID < daemonItems[j].ID })
	return append(out, daemonItems...)
}

func (b *backgroundWorkStore) authorizeProviderStop(agentID, itemID, token string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, it := range b.provider[agentID] {
		if it.ID == itemID && it.CanStop && it.StopToken == token && token != "" {
			return decodeProviderItemID(itemID), nil
		}
	}
	return "", errBackgroundWorkGone
}

func (b *backgroundWorkStore) daemonStopper(agentID, itemID, token string) (func(context.Context) error, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w, ok := b.daemon[agentID][itemID]
	if !ok || w.stop == nil || token == "" || w.item.StopToken != token {
		return nil, errBackgroundWorkGone
	}
	return w.stop, nil
}

// clearProvider drops the provider contribution, e.g. when the provider session is released.
func (b *backgroundWorkStore) clearProvider(agentID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.provider[agentID]; !ok {
		return false
	}
	delete(b.provider, agentID)
	return true
}

func (b *backgroundWorkStore) forget(agentID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.provider, agentID)
	delete(b.daemon, agentID)
}

func sameBackgroundItems(a, b []protocol.BackgroundWorkItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// backgroundWorkKeepsBusy reports whether any item counts as the agent still working.
func backgroundWorkKeepsBusy(items []protocol.BackgroundWorkItem) bool {
	for _, it := range items {
		if !it.Idle {
			return true
		}
	}
	return false
}

func (m *Manager) lookup(agentID string) (*liveAgent, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	la, ok := m.agents[agentID]
	return la, ok
}

// publishBackgroundWork copies the live inventory onto the agent snapshot and broadcasts it.
func (m *Manager) publishBackgroundWork(agentID string) {
	la, ok := m.lookup(agentID)
	if !ok {
		return
	}
	la.mu.Lock()
	// Read the inventory under the agent lock so concurrent publishers cannot write an older inventory over a newer one.
	items := m.bg.list(agentID)
	if la.deleted || sameBackgroundItems(la.snap.BackgroundWork, items) {
		la.mu.Unlock()
		return
	}
	la.snap.BackgroundWork = items
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
}

// ListBackgroundWork returns an agent's live background work inventory.
func (m *Manager) ListBackgroundWork(agentID string) ([]protocol.BackgroundWorkItem, error) {
	if _, ok := m.lookup(agentID); !ok {
		return nil, fmt.Errorf("agent %q not found", agentID)
	}
	return m.bg.list(agentID), nil
}

// StopBackgroundWork stops one item. The stop token must match the item's current token, so a client acting on a stale list cannot stop work it never saw.
func (m *Manager) StopBackgroundWork(ctx context.Context, req protocol.BackgroundWorkStopRequest) error {
	la, ok := m.lookup(req.AgentID)
	if !ok {
		return fmt.Errorf("agent %q not found", req.AgentID)
	}
	if isDaemonBackgroundWorkID(req.ItemID) {
		stop, err := m.bg.daemonStopper(req.AgentID, req.ItemID, req.StopToken)
		if err != nil {
			return err
		}
		if err := stop(ctx); err != nil {
			return err
		}
		if m.bg.removeDaemon(req.AgentID, req.ItemID) {
			m.publishBackgroundWork(req.AgentID)
		}
		return nil
	}
	providerItemID, err := m.bg.authorizeProviderStop(req.AgentID, req.ItemID, req.StopToken)
	if err != nil {
		return err
	}
	la.mu.Lock()
	providerID := la.snap.Provider
	la.mu.Unlock()
	prov, ok := m.getRegistry().Get(providerID)
	if !ok {
		return fmt.Errorf("provider %q unavailable", providerID)
	}
	stopper, ok := prov.(providers.BackgroundWorkStopper)
	if !ok {
		return fmt.Errorf("provider %q cannot stop background work", providerID)
	}
	return stopper.StopBackgroundWork(ctx, req.AgentID, providerItemID)
}

// SetDaemonBackgroundWork publishes (or refreshes) a daemon-owned background item on an agent.
func (m *Manager) SetDaemonBackgroundWork(w DaemonBackgroundWork) error {
	if _, ok := m.lookup(w.AgentID); !ok {
		return fmt.Errorf("agent %q not found", w.AgentID)
	}
	if w.Namespace == "" || w.ID == "" {
		return errors.New("daemon background work needs a namespace and an id")
	}
	if w.StartedAt.IsZero() {
		w.StartedAt = time.Now()
	}
	if m.bg.setDaemon(w) {
		m.publishBackgroundWork(w.AgentID)
	}
	return nil
}

// RemoveDaemonBackgroundWork withdraws a daemon-owned background item.
func (m *Manager) RemoveDaemonBackgroundWork(agentID, namespace, id string) {
	if m.bg.removeDaemon(agentID, daemonBackgroundWorkID(namespace, id)) {
		m.publishBackgroundWork(agentID)
	}
}

// agentReporter forwards a provider's agent-scoped background state into the manager. One is created per turn, but it only depends on the agent, so a long-lived provider session may keep using it after the turn ends.
type agentReporter struct {
	m        *Manager
	agentID  string
	provider string
}

func (r *agentReporter) OnBackgroundWork(items []providers.BackgroundWorkInput) {
	if r.m.bg.apply(r.agentID, items, time.Now().UTC()) {
		r.m.publishBackgroundWork(r.agentID)
	}
}

func (r *agentReporter) OnSubagent(ev providers.SubagentEvent) {
	r.m.applyProviderSubagent(r.agentID, r.provider, ev)
}

func (r *agentReporter) StartAutonomousTurn() (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	return r.m.startAutonomousTurn(r.agentID, "turn-"+uuid.NewString()[:8])
}

// ResumeAutonomousTurn implements providers.AutonomousTurnResumer.
func (r *agentReporter) ResumeAutonomousTurn(turnID string) (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	return r.m.resumeAutonomousTurn(r.agentID, turnID)
}

// startAutonomousTurn opens a turn the provider harness started on its own while the agent was idle.
func (m *Manager) startAutonomousTurn(agentID, turnID string) (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	la, ok := m.lookup(agentID)
	if !ok {
		return nil, nil, nil, false
	}
	la.mu.Lock()
	switch la.snap.Status {
	case protocol.AgentStatusRunning, protocol.AgentStatusInitializing, protocol.AgentStatusClosed:
		la.mu.Unlock()
		return nil, nil, nil, false
	}
	if la.deleted {
		la.mu.Unlock()
		return nil, nil, nil, false
	}
	la.beginTurnUsageLocked()
	la.beginGoalTurnLocked(turnID, nil)
	la.snap.Status = protocol.AgentStatusRunning
	la.snap.ActiveTurnID = turnID
	la.snap.WaitingOn = nil
	la.snap.TurnStartedAt = new(time.Now().UTC())
	la.snap.Doing = &protocol.AgentDoing{Kind: protocol.DoingThinking, Since: *la.snap.TurnStartedAt}
	la.snap.LastError = ""
	ctx, cancel := context.WithCancel(context.Background())
	la.cancelTurn = cancel
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()

	m.broadcastUpdate(snap)
	m.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTurnStarted,
		AgentID:   snap.ID,
		TurnID:    turnID,
		Reason:    "autonomous",
		Timestamp: time.Now().UTC(),
	})
	sink := m.newSink(la, snap, turnID)
	m.watchTurn(la, snap.ID, turnID, nil)
	// The provider's own turns run under the turn limits too, and their cost counts toward the agent's cap and budget.
	m.watchTurnLimits(la, snap, turnID, "", m.limitConfig())
	return ctx, sink, m.autonomousDone(la, snap, sink, cancel, time.Now()), true
}

// autonomousDone returns the callback that settles a turn the provider harness started on its own.
func (m *Manager) autonomousDone(la *liveAgent, snap protocol.AgentSnapshot, sink *managerSink, cancel context.CancelFunc, startedAt time.Time) func(providers.TurnResult, error) {
	var once sync.Once
	return func(res providers.TurnResult, turnErr error) {
		once.Do(func() {
			cancel()
			model := snap.Model
			if model == "" {
				model = snap.Provider
			}
			sink.finalize(time.Since(startedAt).Milliseconds(), model, res.Usage)
			m.finishTurn(la, sink.turnID, &res, turnErr)
		})
	}
}

// applyProviderSubagent records a provider subagent descriptor change or child timeline entry.
func (m *Manager) applyProviderSubagent(agentID, providerID string, ev providers.SubagentEvent) {
	if ev.ID == "" {
		return
	}
	la, ok := m.lookup(agentID)
	if !ok {
		return
	}
	switch ev.Type {
	case providers.SubagentUpsert:
		m.upsertProviderSubagent(la, providerID, ev)
	case providers.SubagentTimeline:
		if ev.Item == nil {
			return
		}
		// A child can stream frames before its descriptor is announced; give it a running placeholder so the transcript is reachable.
		if !m.upsertProviderSubagent(la, providerID, providers.SubagentEvent{Type: providers.SubagentUpsert, ID: ev.ID}) {
			return
		}
		row, err := m.store.UpsertProviderSubagentRow(agentID, ev.ID, *ev.Item)
		if err != nil {
			return
		}
		m.broadcastStream(protocol.AgentStreamEvent{
			Type:       protocol.StreamSubagentTimeline,
			AgentID:    agentID,
			SubagentID: ev.ID,
			Row:        &row,
			Timestamp:  row.Timestamp,
		})
	}
}

// upsertProviderSubagent merges a descriptor change and reports whether the parent is still live.
func (m *Manager) upsertProviderSubagent(la *liveAgent, providerID string, ev providers.SubagentEvent) bool {
	now := time.Now().UTC()
	la.mu.Lock()
	if la.deleted {
		la.mu.Unlock()
		return false
	}
	idx := -1
	for i := range la.snap.ProviderSubagents {
		if la.snap.ProviderSubagents[i].ID == ev.ID {
			idx = i
			break
		}
	}
	var prev protocol.ProviderSubagent
	if idx >= 0 {
		prev = la.snap.ProviderSubagents[idx]
	} else {
		prev = protocol.ProviderSubagent{
			ID:            ev.ID,
			ParentAgentID: la.snap.ID,
			Provider:      providerID,
			Status:        protocol.ProviderSubagentRunning,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
	}
	next := prev
	sticky := func(dst *string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*dst = v
		}
	}
	sticky(&next.Title, ev.Title)
	sticky(&next.Description, ev.Description)
	sticky(&next.ToolCallID, ev.ToolCallID)
	sticky(&next.Cwd, ev.Cwd)
	sticky(&next.Subtitle, ev.Subtitle)
	sticky(&next.ParentSubagentID, ev.ParentSubagentID)
	if ev.Status != "" {
		next.Status = ev.Status
	}
	next.Background = next.Background || ev.Background
	if idx >= 0 && next == prev {
		la.mu.Unlock()
		return true
	}
	next.UpdatedAt = now
	// Snapshots handed out before share the list, so it is replaced, not written to.
	subs := slices.Clone(la.snap.ProviderSubagents)
	if idx >= 0 {
		subs[idx] = next
	} else {
		subs = append(subs, next)
	}
	la.snap.ProviderSubagents = subs
	if next.Background && next.Status.Finished() && !prev.Status.Finished() && !runsSubagents(la.snap) {
		m.awaitOwnTurnLocked(la)
	}
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
	return true
}

// ListProviderSubagents returns the provider subagents under a parent, oldest first.
func (m *Manager) ListProviderSubagents(req protocol.ProviderSubagentListRequest) ([]protocol.ProviderSubagent, error) {
	snap, ok := m.Get(req.ParentAgentID)
	if !ok {
		return nil, fmt.Errorf("agent %q not found", req.ParentAgentID)
	}
	out := make([]protocol.ProviderSubagent, 0, len(snap.ProviderSubagents))
	for _, s := range snap.ProviderSubagents {
		if s.Dismissed && !req.IncludeDismissed {
			continue
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// FetchProviderSubagentTimeline pages a provider subagent's own transcript.
func (m *Manager) FetchProviderSubagentTimeline(req protocol.ProviderSubagentTimelineRequest) (protocol.ProviderSubagentTimelineResponse, error) {
	snap, ok := m.Get(req.ParentAgentID)
	if !ok {
		return protocol.ProviderSubagentTimelineResponse{}, fmt.Errorf("agent %q not found", req.ParentAgentID)
	}
	known := false
	for _, s := range snap.ProviderSubagents {
		if s.ID == req.SubagentID {
			known = true
			break
		}
	}
	if !known {
		return protocol.ProviderSubagentTimelineResponse{}, fmt.Errorf("subagent %q not found under agent %q", req.SubagentID, req.ParentAgentID)
	}
	rows, hasMore, last, err := m.store.FetchProviderSubagentTimeline(req.ParentAgentID, req.SubagentID, req.AfterSequence, req.Limit)
	if err != nil {
		return protocol.ProviderSubagentTimelineResponse{}, err
	}
	return protocol.ProviderSubagentTimelineResponse{
		ParentAgentID: req.ParentAgentID,
		SubagentID:    req.SubagentID,
		Rows:          rows,
		HasMore:       hasMore,
		LastSequence:  last,
	}, nil
}

// DismissProviderSubagents hides finished provider subagents from the parent's subagent track. A running subagent cannot be dismissed.
func (m *Manager) DismissProviderSubagents(req protocol.ProviderSubagentDismissRequest) (protocol.AgentSnapshot, error) {
	la, ok := m.lookup(req.ParentAgentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.ParentAgentID)
	}
	want := make(map[string]bool, len(req.SubagentIDs))
	for _, id := range req.SubagentIDs {
		want[id] = true
	}
	la.mu.Lock()
	changed := false
	// Snapshots handed out before share the list, so a copy takes its place once every ID is found.
	subs := slices.Clone(la.snap.ProviderSubagents)
	for i := range subs {
		s := &subs[i]
		if !want[s.ID] {
			continue
		}
		delete(want, s.ID)
		if !s.Status.Finished() {
			la.mu.Unlock()
			return protocol.AgentSnapshot{}, fmt.Errorf("subagent %q is still running", s.ID)
		}
		if !s.Dismissed {
			s.Dismissed = true
			changed = true
		}
	}
	for id := range want {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("subagent %q not found under agent %q", id, req.ParentAgentID)
	}
	if changed {
		la.snap.ProviderSubagents = subs
		if saved, err := m.store.SaveAgent(la.snap); err == nil {
			la.snap = saved
		}
	}
	snap := la.snap
	la.mu.Unlock()
	if changed {
		m.broadcastUpdate(snap)
	}
	return snap, nil
}

// Detach turns a Kaji child agent or a side chat into a standalone agent by clearing its parent link.
func (m *Manager) Detach(agentID string) (protocol.AgentSnapshot, error) {
	la, ok := m.lookup(agentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	if la.snap.ParentAgentID == "" {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q is not a subagent", agentID)
	}
	prev := la.snap.ParentAgentID
	la.snap.ParentAgentID = ""
	la.snap.SideChatOf = ""
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	if parent, ok := m.Get(prev); ok {
		// Parents render their subagent list from snapshots; nudge subscribers to refresh it.
		m.broadcastUpdate(parent)
	}
	return saved, nil
}

// isFinishedChild reports whether a Kaji child agent has no live work left, so archiving it loses nothing.
func isFinishedChild(a protocol.AgentSnapshot) bool {
	switch a.Status {
	case protocol.AgentStatusIdle, protocol.AgentStatusError, protocol.AgentStatusClosed:
	default:
		return false
	}
	return len(a.QueuedMessages) == 0 && a.WaitingOn == nil && !backgroundWorkKeepsBusy(a.BackgroundWork)
}

// ArchiveFinishedSubagents archives every finished Kaji child agent and dismisses every finished provider subagent of a parent. Side chats are the user's and stay.
func (m *Manager) ArchiveFinishedSubagents(parentAgentID string) (protocol.ArchiveFinishedSubagentsResponse, error) {
	parent, ok := m.Get(parentAgentID)
	if !ok {
		return protocol.ArchiveFinishedSubagentsResponse{}, fmt.Errorf("agent %q not found", parentAgentID)
	}
	resp := protocol.ArchiveFinishedSubagentsResponse{ParentAgentID: parentAgentID}
	children := m.List(parent.WorkspaceID, false)
	sort.Slice(children, func(i, j int) bool { return children[i].CreatedAt.Before(children[j].CreatedAt) })
	for _, child := range children {
		if child.ParentAgentID != parentAgentID || child.SideChatOf != "" || !isFinishedChild(child) {
			continue
		}
		if _, err := m.Archive(child.ID, true); err != nil {
			resp.Failures = append(resp.Failures, child.ID+": "+err.Error())
			continue
		}
		resp.ArchivedAgentIDs = append(resp.ArchivedAgentIDs, child.ID)
	}
	var finished []string
	for _, s := range parent.ProviderSubagents {
		if s.Status.Finished() && !s.Dismissed {
			finished = append(finished, s.ID)
		}
	}
	if len(finished) > 0 {
		if _, err := m.DismissProviderSubagents(protocol.ProviderSubagentDismissRequest{ParentAgentID: parentAgentID, SubagentIDs: finished}); err != nil {
			resp.Failures = append(resp.Failures, err.Error())
		} else {
			resp.DismissedSubagentIDs = finished
		}
	}
	return resp, nil
}

// releaseProviderSession closes the agent's long-lived provider session, if the provider keeps one, and drops the provider's background work.
func (m *Manager) releaseProviderSession(agentID, providerID string) {
	if prov, ok := m.getRegistry().Get(providerID); ok {
		if closer, ok := prov.(providers.SessionCloser); ok {
			closer.CloseSession(agentID)
		}
	}
	if m.bg.clearProvider(agentID) {
		m.publishBackgroundWork(agentID)
	}
}

// releaseIdleRuntime closes an archived agent's provider session unless a turn is still running.
func (m *Manager) releaseIdleRuntime(snap protocol.AgentSnapshot) {
	if !snap.Archived || snap.Status == protocol.AgentStatusRunning || snap.Status == protocol.AgentStatusInitializing {
		return
	}
	m.releaseProviderSession(snap.ID, snap.Provider)
}

// forgetAgentRuntime releases everything live about a deleted agent, including its provider subagent transcripts.
func (m *Manager) forgetAgentRuntime(agentID, providerID string) {
	if prov, ok := m.getRegistry().Get(providerID); ok {
		if closer, ok := prov.(providers.SessionCloser); ok {
			closer.CloseSession(agentID)
		}
	}
	m.bg.forget(agentID)
	_ = m.store.DeleteProviderSubagentRows(agentID)
}

// settleRecoveredRuntime clears live state that did not survive a daemon restart: the provider processes are gone, so their background work ended and their running subagents were lost. A session that goes on in a worker (live) keeps its subagents and reports its background work again. It returns whether the snapshot changed.
func settleRecoveredRuntime(a *protocol.AgentSnapshot, live bool) bool {
	changed := len(a.BackgroundWork) > 0
	a.BackgroundWork = nil
	if live {
		return changed
	}
	for i := range a.ProviderSubagents {
		if a.ProviderSubagents[i].Status == protocol.ProviderSubagentRunning {
			a.ProviderSubagents[i].Status = protocol.ProviderSubagentFailed
			changed = true
		}
	}
	return changed
}
