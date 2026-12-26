//go:build !js

package session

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
	SessionID string
	// Namespace scopes the ID: "heartbeat" items are published as "heartbeat:<id>", anything else as "daemon:<namespace>:<id>".
	Namespace   string
	ID          string
	Kind        string
	Description string
	StartedAt   time.Time
	// Idle marks work that does not keep the session busy, such as a heartbeat waiting for its next run.
	Idle bool
	Stop func(ctx context.Context) error
}

type daemonWork struct {
	item protocol.BackgroundWorkItem
	stop func(ctx context.Context) error
}

// backgroundWorkStore is the live per-session background work inventory. Providers replace their whole contribution; daemon services publish individual items. The zero value is ready to use.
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

// apply replaces the provider's items for sessionID and reports whether the visible inventory changed. Items that persist keep their start time and stop token.
func (b *backgroundWorkStore) apply(sessionID string, inputs []providers.BackgroundWorkInput, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	previous := b.provider[sessionID]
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
		delete(b.provider, sessionID)
	} else {
		b.provider[sessionID] = next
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
	items := b.daemon[w.SessionID]
	if items == nil {
		items = make(map[string]daemonWork)
		b.daemon[w.SessionID] = items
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

func (b *backgroundWorkStore) removeDaemon(sessionID, id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	items := b.daemon[sessionID]
	if _, ok := items[id]; !ok {
		return false
	}
	delete(items, id)
	if len(items) == 0 {
		delete(b.daemon, sessionID)
	}
	return true
}

func (b *backgroundWorkStore) list(sessionID string) []protocol.BackgroundWorkItem {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := append([]protocol.BackgroundWorkItem(nil), b.provider[sessionID]...)
	daemonItems := make([]protocol.BackgroundWorkItem, 0, len(b.daemon[sessionID]))
	for _, w := range b.daemon[sessionID] {
		daemonItems = append(daemonItems, w.item)
	}
	sort.Slice(daemonItems, func(i, j int) bool { return daemonItems[i].ID < daemonItems[j].ID })
	return append(out, daemonItems...)
}

func (b *backgroundWorkStore) authorizeProviderStop(sessionID, itemID, token string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, it := range b.provider[sessionID] {
		if it.ID == itemID && it.CanStop && it.StopToken == token && token != "" {
			return decodeProviderItemID(itemID), nil
		}
	}
	return "", errBackgroundWorkGone
}

func (b *backgroundWorkStore) daemonStopper(sessionID, itemID, token string) (func(context.Context) error, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w, ok := b.daemon[sessionID][itemID]
	if !ok || w.stop == nil || token == "" || w.item.StopToken != token {
		return nil, errBackgroundWorkGone
	}
	return w.stop, nil
}

// clearProvider drops the provider contribution, e.g. when the provider session is released.
func (b *backgroundWorkStore) clearProvider(sessionID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.provider[sessionID]; !ok {
		return false
	}
	delete(b.provider, sessionID)
	return true
}

func (b *backgroundWorkStore) forget(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.provider, sessionID)
	delete(b.daemon, sessionID)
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

// backgroundWorkKeepsBusy reports whether any item counts as the session still working.
func backgroundWorkKeepsBusy(items []protocol.BackgroundWorkItem) bool {
	for _, it := range items {
		if !it.Idle {
			return true
		}
	}
	return false
}

func (m *Manager) lookup(sessionID string) (*liveSession, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	la, ok := m.sessions[sessionID]
	return la, ok
}

// publishBackgroundWork copies the live inventory onto the session snapshot and broadcasts it.
func (m *Manager) publishBackgroundWork(sessionID string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	la.mu.Lock()
	// Read the inventory under the session lock so concurrent publishers cannot write an older inventory over a newer one.
	items := m.bg.list(sessionID)
	if la.deleted || sameBackgroundItems(la.snap.BackgroundWork, items) {
		la.mu.Unlock()
		return
	}
	la.snap.BackgroundWork = items
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
}

// ListBackgroundWork returns a session's live background work inventory.
func (m *Manager) ListBackgroundWork(sessionID string) ([]protocol.BackgroundWorkItem, error) {
	if _, ok := m.lookup(sessionID); !ok {
		return nil, fmt.Errorf("session %q not found", sessionID)
	}
	return m.bg.list(sessionID), nil
}

// StopBackgroundWork stops one item. The stop token must match the item's current token, so a client acting on a stale list cannot stop work it never saw.
func (m *Manager) StopBackgroundWork(ctx context.Context, req protocol.BackgroundWorkStopRequest) error {
	la, ok := m.lookup(req.SessionID)
	if !ok {
		return fmt.Errorf("session %q not found", req.SessionID)
	}
	if isDaemonBackgroundWorkID(req.ItemID) {
		stop, err := m.bg.daemonStopper(req.SessionID, req.ItemID, req.StopToken)
		if err != nil {
			return err
		}
		if err := stop(ctx); err != nil {
			return err
		}
		if m.bg.removeDaemon(req.SessionID, req.ItemID) {
			m.publishBackgroundWork(req.SessionID)
		}
		return nil
	}
	providerItemID, err := m.bg.authorizeProviderStop(req.SessionID, req.ItemID, req.StopToken)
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
	return stopper.StopBackgroundWork(ctx, req.SessionID, providerItemID)
}

// SetDaemonBackgroundWork publishes (or refreshes) a daemon-owned background item on a session.
func (m *Manager) SetDaemonBackgroundWork(w DaemonBackgroundWork) error {
	if _, ok := m.lookup(w.SessionID); !ok {
		return fmt.Errorf("session %q not found", w.SessionID)
	}
	if w.Namespace == "" || w.ID == "" {
		return errors.New("daemon background work needs a namespace and an id")
	}
	if w.StartedAt.IsZero() {
		w.StartedAt = time.Now()
	}
	if m.bg.setDaemon(w) {
		m.publishBackgroundWork(w.SessionID)
	}
	return nil
}

// RemoveDaemonBackgroundWork withdraws a daemon-owned background item.
func (m *Manager) RemoveDaemonBackgroundWork(sessionID, namespace, id string) {
	if m.bg.removeDaemon(sessionID, daemonBackgroundWorkID(namespace, id)) {
		m.publishBackgroundWork(sessionID)
	}
}

// sessionReporter forwards a provider's session-scoped background state into the manager. One is created per turn, but it only depends on the session, so a long-lived provider session may keep using it after the turn ends.
type sessionReporter struct {
	m         *Manager
	sessionID string
	provider  string
}

func (r *sessionReporter) OnBackgroundWork(items []providers.BackgroundWorkInput) {
	if r.m.bg.apply(r.sessionID, items, time.Now().UTC()) {
		r.m.publishBackgroundWork(r.sessionID)
	}
}

func (r *sessionReporter) OnSubagent(ev providers.SubagentEvent) {
	r.m.applyProviderSubagent(r.sessionID, r.provider, ev)
}

func (r *sessionReporter) StartAutonomousTurn() (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	return r.m.startAutonomousTurn(r.sessionID, "turn-"+uuid.NewString()[:8])
}

// ResumeAutonomousTurn implements providers.AutonomousTurnResumer.
func (r *sessionReporter) ResumeAutonomousTurn(turnID string) (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	return r.m.resumeAutonomousTurn(r.sessionID, turnID)
}

// startAutonomousTurn opens a turn the provider harness started on its own while the session was idle.
func (m *Manager) startAutonomousTurn(sessionID, turnID string) (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return nil, nil, nil, false
	}
	la.mu.Lock()
	switch la.snap.Status {
	case protocol.SessionStatusRunning, protocol.SessionStatusInitializing, protocol.SessionStatusClosed:
		la.mu.Unlock()
		return nil, nil, nil, false
	}
	if la.deleted {
		la.mu.Unlock()
		return nil, nil, nil, false
	}
	la.beginTurnUsageLocked()
	la.beginGoalTurnLocked(turnID, nil)
	la.snap.Status = protocol.SessionStatusRunning
	la.snap.ActiveTurnID = turnID
	la.snap.WaitingOn = nil
	la.snap.TurnStartedAt = new(time.Now().UTC())
	la.snap.LastError = ""
	ctx, cancel := context.WithCancel(context.Background())
	la.cancelTurn = cancel
	m.swarmTurnBegan(sessionID)
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()

	m.broadcastUpdate(snap)
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTurnStarted,
		SessionID: snap.ID,
		TurnID:    turnID,
		Reason:    "autonomous",
		Timestamp: time.Now().UTC(),
	})
	sink := m.newSink(la, snap, turnID)
	m.watchTurn(la, snap.ID, turnID, nil)
	// The provider's own turns run under the turn limits too, and their cost counts toward the session's cap and budget.
	m.watchTurnLimits(la, snap, turnID, "", m.limitConfig())
	return ctx, sink, m.autonomousDone(la, snap, sink, cancel, time.Now()), true
}

// autonomousDone returns the callback that settles a turn the provider harness started on its own.
func (m *Manager) autonomousDone(la *liveSession, snap protocol.SessionSnapshot, sink *managerSink, cancel context.CancelFunc, startedAt time.Time) func(providers.TurnResult, error) {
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
func (m *Manager) applyProviderSubagent(sessionID, providerID string, ev providers.SubagentEvent) {
	if ev.ID == "" {
		return
	}
	la, ok := m.lookup(sessionID)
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
		row, err := m.store.UpsertProviderSubagentRow(sessionID, ev.ID, *ev.Item)
		if err != nil {
			return
		}
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:       protocol.StreamSubagentTimeline,
			SessionID:  sessionID,
			SubagentID: ev.ID,
			Row:        &row,
			Timestamp:  row.Timestamp,
		})
	}
}

// upsertProviderSubagent merges a descriptor change and reports whether the parent is still live.
func (m *Manager) upsertProviderSubagent(la *liveSession, providerID string, ev providers.SubagentEvent) bool {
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
			ID:              ev.ID,
			ParentSessionID: la.snap.ID,
			Provider:        providerID,
			Status:          protocol.ProviderSubagentRunning,
			CreatedAt:       now,
			UpdatedAt:       now,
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
	saved, err := m.store.SaveSession(la.snap)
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
	snap, ok := m.Get(req.ParentSessionID)
	if !ok {
		return nil, fmt.Errorf("session %q not found", req.ParentSessionID)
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
	snap, ok := m.Get(req.ParentSessionID)
	if !ok {
		return protocol.ProviderSubagentTimelineResponse{}, fmt.Errorf("session %q not found", req.ParentSessionID)
	}
	known := false
	for _, s := range snap.ProviderSubagents {
		if s.ID == req.SubagentID {
			known = true
			break
		}
	}
	if !known {
		return protocol.ProviderSubagentTimelineResponse{}, fmt.Errorf("subagent %q not found under session %q", req.SubagentID, req.ParentSessionID)
	}
	rows, hasMore, last, err := m.store.FetchProviderSubagentTimeline(req.ParentSessionID, req.SubagentID, req.AfterSequence, req.Limit)
	if err != nil {
		return protocol.ProviderSubagentTimelineResponse{}, err
	}
	if n := rowsInPage(rows, false); n < len(rows) {
		rows, hasMore = rows[:n], true
	}
	return protocol.ProviderSubagentTimelineResponse{
		ParentSessionID: req.ParentSessionID,
		SubagentID:      req.SubagentID,
		Rows:            rows,
		HasMore:         hasMore,
		LastSequence:    last,
	}, nil
}

// DismissProviderSubagents hides finished provider subagents from the parent's subagent track. A running subagent cannot be dismissed.
func (m *Manager) DismissProviderSubagents(req protocol.ProviderSubagentDismissRequest) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(req.ParentSessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.ParentSessionID)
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
			return protocol.SessionSnapshot{}, fmt.Errorf("subagent %q is still running", s.ID)
		}
		if !s.Dismissed {
			s.Dismissed = true
			changed = true
		}
	}
	for id := range want {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("subagent %q not found under session %q", id, req.ParentSessionID)
	}
	if changed {
		la.snap.ProviderSubagents = subs
		if saved, err := m.store.SaveSession(la.snap); err == nil {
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

// Detach turns a Kaji child session or a side chat into a standalone session by clearing its parent link.
func (m *Manager) Detach(sessionID string) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	if la.snap.ParentSessionID == "" {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q is not a subagent", sessionID)
	}
	prev := la.snap.ParentSessionID
	la.snap.ParentSessionID = ""
	// The switch that lets a side chat work belongs to side chats, so the session would be held to reading for good.
	la.snap.SideChatOf, la.snap.ReadOnly = "", false
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	if parent, ok := m.Get(prev); ok {
		// Parents render their subagent list from snapshots; nudge subscribers to refresh it.
		m.broadcastUpdate(parent)
	}
	return saved, nil
}

// isFinishedChild reports whether a Kaji child session has no live work left, so archiving it loses nothing.
func isFinishedChild(a protocol.SessionSnapshot) bool {
	switch a.Status {
	case protocol.SessionStatusIdle, protocol.SessionStatusError, protocol.SessionStatusClosed:
	default:
		return false
	}
	return len(a.QueuedMessages) == 0 && a.WaitingOn == nil && !backgroundWorkKeepsBusy(a.BackgroundWork)
}

// ArchiveFinishedSubagents archives every finished Kaji child session and dismisses every finished provider subagent of a parent. Side chats are the user's and stay.
func (m *Manager) ArchiveFinishedSubagents(parentSessionID string) (protocol.ArchiveFinishedSubagentsResponse, error) {
	parent, ok := m.Get(parentSessionID)
	if !ok {
		return protocol.ArchiveFinishedSubagentsResponse{}, fmt.Errorf("session %q not found", parentSessionID)
	}
	resp := protocol.ArchiveFinishedSubagentsResponse{ParentSessionID: parentSessionID}
	children := m.List(parent.WorkspaceID, false)
	sort.Slice(children, func(i, j int) bool { return children[i].CreatedAt.Before(children[j].CreatedAt) })
	for _, child := range children {
		if child.ParentSessionID != parentSessionID || child.SideChatOf != "" || !isFinishedChild(child) {
			continue
		}
		if _, err := m.Archive(child.ID, true); err != nil {
			resp.Failures = append(resp.Failures, child.ID+": "+err.Error())
			continue
		}
		resp.ArchivedSessionIDs = append(resp.ArchivedSessionIDs, child.ID)
	}
	var finished []string
	for _, s := range parent.ProviderSubagents {
		if s.Status.Finished() && !s.Dismissed {
			finished = append(finished, s.ID)
		}
	}
	if len(finished) > 0 {
		if _, err := m.DismissProviderSubagents(protocol.ProviderSubagentDismissRequest{ParentSessionID: parentSessionID, SubagentIDs: finished}); err != nil {
			resp.Failures = append(resp.Failures, err.Error())
		} else {
			resp.DismissedSubagentIDs = finished
		}
	}
	return resp, nil
}

// releaseProviderSession closes the session's long-lived provider session, if the provider keeps one, and drops the provider's background work.
func (m *Manager) releaseProviderSession(sessionID, providerID string) {
	if prov, ok := m.getRegistry().Get(providerID); ok {
		if closer, ok := prov.(providers.SessionCloser); ok {
			closer.CloseSession(sessionID)
		}
	}
	if m.bg.clearProvider(sessionID) {
		m.publishBackgroundWork(sessionID)
	}
}

// releaseIdleRuntime closes an archived session's provider session unless a turn is still running.
func (m *Manager) releaseIdleRuntime(snap protocol.SessionSnapshot) {
	if !snap.Archived || snap.Status == protocol.SessionStatusRunning || snap.Status == protocol.SessionStatusInitializing {
		return
	}
	m.releaseProviderSession(snap.ID, snap.Provider)
}

// forgetSessionRuntime releases everything live about a deleted session, including its provider subagent transcripts.
func (m *Manager) forgetSessionRuntime(sessionID, providerID string) {
	if prov, ok := m.getRegistry().Get(providerID); ok {
		if closer, ok := prov.(providers.SessionCloser); ok {
			closer.CloseSession(sessionID)
		}
	}
	m.bg.forget(sessionID)
	_ = m.store.DeleteProviderSubagentRows(sessionID)
}

// settleRecoveredRuntime clears live state that did not survive a daemon restart: the provider processes are gone, so their background work ended and their running subagents were lost. A session that goes on in a worker (live) keeps its subagents and reports its background work again. It returns whether the snapshot changed.
func settleRecoveredRuntime(a *protocol.SessionSnapshot, live bool) bool {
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
