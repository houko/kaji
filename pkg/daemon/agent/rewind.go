//go:build !js

package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/daemon/providers"
	"github.com/yldm/kaji/pkg/protocol"
)

const (
	// maxChatHistoryContextChars caps the chat history a forked or rewound agent is seeded with, as Paseo's MAX_FORK_CONTEXT_CHARS does.
	maxChatHistoryContextChars  = 100_000
	maxChatHistoryMetadataChars = 1_000
	chatHistoryOmitted          = "[Earlier chat history omitted]\n"
	chatHistoryTruncated        = "\n[Message truncated]\n"
	maxToolSummaryChars         = 200

	// handoffPendingLabel marks an agent whose next turn must start a new provider session seeded with its chat history, so the handoff survives a daemon restart.
	handoffPendingLabel = "handoff_pending"

	rewindStopTimeout     = 10 * time.Second
	providerRewindTimeout = 90 * time.Second
)

// Rewind restores workspace files (mode "files" or "both") from the turn's git checkpoint and retires the conversation after ToSequence (mode "conversation" or "both"). Rewinding the conversation at a user prompt removes that prompt too, as Paseo does, so the provider and the timeline agree on where the conversation ends. The provider session is rewound natively when the provider supports it; otherwise the next turn starts a new provider session seeded with the remaining chat history.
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
	if mode != "conversation" && mode != "files" && mode != "both" {
		return protocol.AgentSnapshot{}, fmt.Errorf("unknown rewind mode %q", req.Mode)
	}
	rewindConversation := mode == "conversation" || mode == "both"

	la.mu.Lock()
	if la.rewinding {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, errors.New("a rewind of this agent is already in progress")
	}
	la.rewinding = true
	la.mu.Unlock()
	defer m.endRewind(la)

	if err := m.stopTurnForRewind(la); err != nil {
		return protocol.AgentSnapshot{}, err
	}

	rows, err := m.activeTimeline(req.AgentID)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	var target *protocol.TimelineRow
	for i := range rows {
		if rows[i].Sequence == req.ToSequence {
			target = &rows[i]
			break
		}
	}
	if target == nil && req.ToSequence > 0 {
		return protocol.AgentSnapshot{}, errors.New("rewind target is no longer in the active timeline")
	}

	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()

	var plan conversationCut
	if rewindConversation {
		cutSeq := req.ToSequence
		if target != nil && target.Item.Type == protocol.TimelineUserMessage {
			cutSeq = target.Sequence - 1
		}
		plan = planConversationCut(rows, cutSeq)
	}

	// The provider goes first: a refused or failed native rewind changes nothing, and Kaji then falls back to a seeded new session rather than leaving the provider remembering the removed turns.
	var nativeHandle *protocol.AgentPersistenceHandle
	native := false
	if rewindConversation && plan.native() && snap.Persistence != nil && plan.dropTurns > 0 {
		if prov, ok := m.getRegistry().Get(snap.Provider); ok {
			if rw, ok := prov.(providers.ConversationRewinder); ok {
				ctx, cancel := context.WithTimeout(context.Background(), providerRewindTimeout)
				handle, rerr := rw.RewindConversation(ctx, providers.RewindRequest{
					Cwd:        snap.Cwd,
					Model:      snap.Model,
					Session:    snap.Persistence,
					Mode:       mode,
					DropTurns:  plan.dropTurns,
					TargetText: plan.targetText,
				})
				cancel()
				switch {
				case rerr == nil && handle != nil:
					nativeHandle, native = handle, true
				case rerr != nil && !errors.Is(rerr, providers.ErrRewindUnsupported):
					log.Printf("agent %s: native %s rewind failed, seeding a new session instead: %v", snap.ID, snap.Provider, rerr)
				}
			}
		}
	}

	if mode == "files" || mode == "both" {
		if ref := checkpointForRewind(rows, req.ToSequence); ref != "" {
			if err := RestoreGitCheckpoint(snap.Cwd, ref); err != nil {
				return protocol.AgentSnapshot{}, err
			}
		}
	}

	if rewindConversation {
		if err := m.store.RetireTimelineAfter(req.AgentID, plan.cutSeq); err != nil {
			return protocol.AgentSnapshot{}, err
		}
	}

	la.mu.Lock()
	if rewindConversation {
		switch {
		case native:
			la.snap.Persistence = nativeHandle
		case plan.dropTurns > 0 || plan.partialTurn || plan.crossesSwitch:
			// The provider session still holds the removed turns: start over with what the timeline keeps.
			la.snap.Persistence = nil
			m.setPendingHandoffLocked(la, buildChatHistoryContext(plan.kept, chatHistoryRewound, "", ""))
		}
	}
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

// Fork clones an agent's active timeline up to AtSequence into a new independent agent. Its first turn starts a new provider session seeded with the copied chat history, so the fork continues the conversation it shows.
func (m *Manager) Fork(req protocol.ForkAgentRequest) (protocol.AgentSnapshot, error) {
	orig, ok := m.Get(req.AgentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	rows, err := m.activeTimeline(orig.ID)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	if req.AtSequence > 0 {
		found := false
		for _, r := range rows {
			if r.Sequence == req.AtSequence {
				found = true
				break
			}
		}
		if !found {
			return protocol.AgentSnapshot{}, errors.New("selected timeline position is no longer available")
		}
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
	var copied []protocol.TimelineRow
	for _, r := range rows {
		if req.AtSequence > 0 && r.Sequence > req.AtSequence {
			break
		}
		row, err := m.store.AppendTimelineRow(forked.ID, forked.Epoch, r.Item)
		if err != nil {
			return forked, err
		}
		copied = append(copied, row)
	}

	m.mu.RLock()
	la := m.agents[forked.ID]
	m.mu.RUnlock()
	la.mu.Lock()
	if len(copied) > 0 {
		la.snap.LastSequence = copied[len(copied)-1].Sequence
	}
	m.setPendingHandoffLocked(la, buildChatHistoryContext(copied, chatHistoryForked, orig.Title, orig.Cwd))
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return forked, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// conversationCut is what a conversation rewind removes, in the terms a provider session understands: whole user turns counted from the end.
type conversationCut struct {
	cutSeq int64
	kept   []protocol.TimelineRow
	// dropTurns counts the removed prompts that each started a provider turn (steered prompts join a running turn).
	dropTurns  int
	targetText string
	// partialTurn is set when the cut lands inside a turn, keeping its prompt but removing some of what followed. No provider can rewind to such a point.
	partialTurn bool
	// crossesSwitch is set when the removed rows include a provider switch, so they span more than the current provider session.
	crossesSwitch bool
}

func (c conversationCut) native() bool { return !c.partialTurn && !c.crossesSwitch }

func planConversationCut(rows []protocol.TimelineRow, cutSeq int64) conversationCut {
	plan := conversationCut{cutSeq: cutSeq}
	firstDropped := int64(-1)
	for _, r := range rows {
		if r.Sequence <= cutSeq {
			plan.kept = append(plan.kept, r)
			continue
		}
		switch r.Item.Type {
		case protocol.TimelineProviderSwitch:
			plan.crossesSwitch = true
		case protocol.TimelineUserMessage:
			if !isSteerRow(r.Item) {
				if firstDropped < 0 {
					firstDropped = r.Sequence
					plan.targetText = r.Item.Text
				}
				plan.dropTurns++
				continue
			}
		}
		if firstDropped < 0 && isTurnContent(r.Item.Type) {
			plan.partialTurn = true
		}
	}
	return plan
}

func isSteerRow(item protocol.TimelineItem) bool {
	return strings.HasPrefix(item.ID, "steer-")
}

// isTurnContent reports rows a provider produced or received within a turn, as opposed to Kaji's own notices.
func isTurnContent(t protocol.TimelineItemType) bool {
	switch t {
	case protocol.TimelineUserMessage, protocol.TimelineAssistantMessage, protocol.TimelineReasoning, protocol.TimelineToolCall:
		return true
	}
	return false
}

// checkpointForRewind picks the git checkpoint at or right after toSeq, or else the latest one before it.
func checkpointForRewind(rows []protocol.TimelineRow, toSeq int64) string {
	ref := ""
	for _, r := range rows {
		if r.Item.CheckpointRef == "" {
			continue
		}
		ref = r.Item.CheckpointRef
		if r.Sequence >= toSeq {
			break
		}
	}
	return ref
}

// activeTimeline returns every active timeline row of an agent, paging past the store's per-call limit.
func (m *Manager) activeTimeline(agentID string) ([]protocol.TimelineRow, error) {
	var out []protocol.TimelineRow
	var after int64
	for {
		rows, hasMore, _, err := m.store.FetchTimeline(agentID, after, 1000, false)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if !hasMore || len(rows) == 0 {
			return out, nil
		}
		after = rows[len(rows)-1].Sequence
	}
}

// stopTurnForRewind cancels a running turn and waits for it to settle, so its result cannot overwrite the rewound session handle.
func (m *Manager) stopTurnForRewind(la *liveAgent) error {
	la.mu.Lock()
	running := la.snap.Status == protocol.AgentStatusRunning || la.snap.Status == protocol.AgentStatusInitializing
	cancel := la.cancelTurn
	var done chan struct{}
	if running {
		done = make(chan struct{})
		la.finishChans = append(la.finishChans, done)
	}
	la.mu.Unlock()
	if !running {
		return nil
	}
	if cancel != nil {
		cancel()
	}
	select {
	case <-done:
		return nil
	case <-time.After(rewindStopTimeout):
		return errors.New("agent turn did not stop in time; try the rewind again")
	}
}

// endRewind lets prompts run again and starts the first one queued while the rewind was in progress.
func (m *Manager) endRewind(la *liveAgent) {
	la.mu.Lock()
	la.rewinding = false
	if la.snap.Status == protocol.AgentStatusRunning || la.snap.Status == protocol.AgentStatusInitializing || la.snap.Status == protocol.AgentStatusClosed || len(la.snap.QueuedMessages) == 0 {
		la.mu.Unlock()
		return
	}
	next := la.snap.QueuedMessages[0]
	la.snap.QueuedMessages = la.snap.QueuedMessages[1:]
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	snapID := la.snap.ID
	la.mu.Unlock()
	if _, err := m.SendMessage(protocol.SendAgentMessageRequest{AgentID: snapID, Text: next.Text, Attachments: next.Attachments}); err != nil {
		log.Printf("agent %s: send prompt queued during rewind: %v", snapID, err)
	}
}

// setPendingHandoffLocked seeds the agent's next turn with text and records that it must start a new provider session. The caller holds la.mu.
func (m *Manager) setPendingHandoffLocked(la *liveAgent, text string) {
	la.pendingHandoff = text
	// Snapshots handed out earlier share the Labels map and may be encoded concurrently, so change a copy.
	labels := maps.Clone(la.snap.Labels)
	if text == "" {
		if _, ok := labels[handoffPendingLabel]; !ok {
			return
		}
		delete(labels, handoffPendingLabel)
	} else {
		if labels == nil {
			labels = make(map[string]string)
		}
		labels[handoffPendingLabel] = "true"
	}
	la.snap.Labels = labels
}

// restorePendingHandoff rebuilds the chat-history handoff of an agent whose daemon restarted before its next turn ran.
func (m *Manager) restorePendingHandoff(la *liveAgent) {
	if la.snap.Labels[handoffPendingLabel] != "true" {
		return
	}
	rows, err := m.activeTimeline(la.snap.ID)
	if err != nil {
		return
	}
	la.pendingHandoff = buildChatHistoryContext(rows, chatHistoryRestored, "", "")
}

// settleHandoffLocked clears a handoff once a turn has delivered it, unless the turn failed before the provider kept a session. The caller holds la.mu.
func (m *Manager) settleHandoffLocked(la *liveAgent, res *providers.TurnResult, turnErr error) {
	used := la.handoffInFlight
	la.handoffInFlight = ""
	if used == "" || la.pendingHandoff != used {
		return
	}
	if turnErr != nil && (res == nil || res.Persistence == nil) {
		return
	}
	m.setPendingHandoffLocked(la, "")
}

type chatHistoryKind int

const (
	chatHistoryForked chatHistoryKind = iota
	chatHistoryRewound
	chatHistoryRestored
)

// buildChatHistoryContext formats timeline rows as the curated chat history Paseo's buildAgentForkContextAttachment gives a forked agent: user prompts, assistant replies and one-line tool summaries, newest kept when over the budget.
func buildChatHistoryContext(rows []protocol.TimelineRow, kind chatHistoryKind, sourceTitle, sourceCwd string) string {
	var entries []string
	for _, r := range rows {
		switch r.Item.Type {
		case protocol.TimelineUserMessage:
			if t := strings.TrimSpace(r.Item.Text); t != "" {
				entries = append(entries, "[User] "+t)
			}
		case protocol.TimelineAssistantMessage:
			if t := strings.TrimSpace(r.Item.Text); t != "" {
				entries = append(entries, "[Assistant] "+t)
			}
		case protocol.TimelineToolCall:
			entries = append(entries, formatToolEntry(r.Item))
		}
	}
	if len(entries) == 0 {
		return ""
	}
	header := chatHistoryHeader(kind, sourceTitle, sourceCwd)
	budget := maxChatHistoryContextChars - len(wrapChatHistory(header, ""))
	return wrapChatHistory(header, fitChatHistory(entries, budget)) + "\n\n"
}

func chatHistoryHeader(kind chatHistoryKind, sourceTitle, sourceCwd string) string {
	var lines []string
	switch kind {
	case chatHistoryForked:
		lines = append(lines, "Chat history from a previous Kaji agent.")
	case chatHistoryRewound:
		lines = append(lines, "Chat history of this conversation. It was rewound to this point; later turns were removed.")
	default:
		lines = append(lines, "Chat history of this conversation so far.")
	}
	if t := trimMetadata(sourceTitle); t != "" {
		lines = append(lines, "Source agent: "+t)
	}
	if c := trimMetadata(sourceCwd); c != "" {
		lines = append(lines, "Source directory: "+c)
	}
	return strings.Join(lines, "\n")
}

func wrapChatHistory(header, body string) string {
	return "<chat-history-summary>\n" + header + "\n\n" + body + "\n</chat-history-summary>"
}

func trimMetadata(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxChatHistoryMetadataChars {
		s = truncateRunes(s, maxChatHistoryMetadataChars)
	}
	return s
}

func formatToolEntry(item protocol.TimelineItem) string {
	name := item.ToolName
	if name == "" {
		name = "Tool"
	}
	summary := ""
	if item.Detail != nil {
		switch {
		case item.Detail.Command != "":
			summary = item.Detail.Command
		case item.Detail.FilePath != "":
			summary = item.Detail.FilePath
		}
	}
	summary = strings.Join(strings.Fields(summary), " ")
	if len(summary) > maxToolSummaryChars {
		summary = truncateRunes(summary, maxToolSummaryChars-3) + "..."
	}
	if summary == "" {
		return "[" + name + "]"
	}
	return "[" + name + "] " + summary
}

// fitChatHistory keeps the newest entries that fit the budget, marking what was omitted; a single newest entry larger than the budget keeps its head and tail.
func fitChatHistory(entries []string, budget int) string {
	total := -1
	for _, e := range entries {
		total += len(e) + 1
	}
	if total <= budget {
		return strings.Join(entries, "\n")
	}
	remaining := budget - len(chatHistoryOmitted)
	var selected []string
	for i := len(entries) - 1; i >= 0; i-- {
		size := len(entries[i])
		if len(selected) > 0 {
			size++
		}
		if size > remaining {
			if len(selected) == 0 {
				available := remaining - len(chatHistoryTruncated)
				head := (available + 1) / 2
				text := entries[i]
				selected = append(selected, truncateRunes(text, head)+chatHistoryTruncated+tailRunes(text, available-head))
			}
			break
		}
		selected = append(selected, entries[i])
		remaining -= size
	}
	for i, j := 0, len(selected)-1; i < j; i, j = i+1, j-1 {
		selected[i], selected[j] = selected[j], selected[i]
	}
	return chatHistoryOmitted + strings.Join(selected, "\n")
}

// truncateRunes returns at most n bytes of s, cut on a rune boundary.
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !isRuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// tailRunes returns at most the last n bytes of s, cut on a rune boundary.
func tailRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	start := len(s) - n
	for start < len(s) && !isRuneStart(s[start]) {
		start++
	}
	return s[start:]
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }
