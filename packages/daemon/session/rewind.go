//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	maxChatHistoryMetadataChars = 1_000
	chatHistoryTruncated        = "\n[Message truncated]\n"
	maxToolSummaryChars         = 200

	// handoffPendingLabel marks a session whose next turn is seeded with its chat history, so the handoff survives a daemon restart. "true" means a new provider session gets the whole conversation; a resumedHandoffPrefix value means a resumed parked session gets what it missed.
	handoffPendingLabel = "handoff_pending"

	rewindStopTimeout     = 10 * time.Second
	providerRewindTimeout = 90 * time.Second
)

// Rewind restores workspace files (mode "files" or "both") from the turn's git checkpoint and retires the conversation after ToSequence (mode "conversation" or "both"). Rewinding the conversation at a user prompt removes that prompt too, as Paseo does, so the provider and the timeline agree on where the conversation ends. The provider session is rewound natively when the provider supports it; otherwise the next turn starts a new provider session seeded with the remaining chat history.
func (m *Manager) Rewind(req protocol.RewindSessionRequest) (protocol.SessionSnapshot, error) {
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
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
		return protocol.SessionSnapshot{}, fmt.Errorf("unknown rewind mode %q", req.Mode)
	}
	rewindConversation := mode == "conversation" || mode == "both"

	// A rewind that cannot be done is refused before it stops the running turn or touches the queue.
	if _, _, _, err := m.rewindTarget(req, mode); err != nil {
		return protocol.SessionSnapshot{}, err
	}

	la.mu.Lock()
	if la.rewinding {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errors.New("a rewind of this session is already in progress")
	}
	if err := movePromptErrLocked(la); err != nil {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, err
	}
	la.rewinding = true
	la.mu.Unlock()
	defer m.endRewind(la)

	if err := m.stopTurnForRewind(la); err != nil {
		return protocol.SessionSnapshot{}, err
	}

	// The stopped turn may have added rows since the first look.
	rows, target, checkpoint, err := m.rewindTarget(req, mode)
	if err != nil {
		return protocol.SessionSnapshot{}, err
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
	var nativeHandle *protocol.SessionPersistenceHandle
	native := false
	if rewindConversation && plan.native() && snap.Persistence != nil && plan.dropTurns > 0 {
		if prov, ok := m.getRegistry().Get(snap.Provider); ok {
			if rw, ok := prov.(providers.ConversationRewinder); ok {
				ctx, cancel := context.WithTimeout(context.Background(), providerRewindTimeout)
				handle, rerr := rw.RewindConversation(ctx, providers.RewindRequest{
					Cwd:             snap.Cwd,
					Model:           snap.Model,
					ProviderSession: snap.Persistence,
					Mode:            mode,
					DropTurns:       plan.dropTurns,
					TargetText:      plan.targetText,
				})
				cancel()
				switch {
				case rerr == nil && handle != nil:
					nativeHandle, native = handle, true
				case rerr != nil && !errors.Is(rerr, providers.ErrRewindUnsupported):
					log.Printf("session %s: native %s rewind failed, seeding a new session instead: %v", snap.ID, snap.Provider, rerr)
				}
			}
		}
	}

	if checkpoint != "" {
		if err := RestoreGitCheckpoint(snap.Cwd, checkpoint); err != nil {
			return protocol.SessionSnapshot{}, err
		}
	}

	budget := 0
	if rewindConversation {
		if err := m.store.RetireTimelineAfter(req.SessionID, plan.cutSeq); err != nil {
			return protocol.SessionSnapshot{}, err
		}
		// Parked sessions of other providers that saw the removed rows can no longer be resumed.
		if err := m.store.DiscardParkedSessionsAfter(req.SessionID, plan.cutSeq); err != nil {
			return protocol.SessionSnapshot{}, err
		}
		budget = m.handoffBudgetTokens(snap.Provider, snap.Model)
	}

	la.mu.Lock()
	if rewindConversation {
		// The stopped turn is no longer part of the conversation.
		la.lastTurnCanceled = false
		if plan.dropTurns > 0 || plan.partialTurn {
			// The turn that hit a usage limit was the last one, so nothing is left to continue at the reset.
			la.snap.UsageLimit = nil
			la.usage.settle(false)
			if la.snap.Goal != nil && la.snap.Goal.Status == protocol.GoalUsageLimited {
				pauseGoalLocked(&la.snap)
			}
		}
		switch {
		case native:
			la.snap.Persistence = nativeHandle
		case plan.dropTurns > 0 || plan.partialTurn || plan.crossesSwitch:
			// The provider session still holds the removed turns: start over with what the timeline keeps.
			la.snap.Persistence = nil
			m.setPendingHandoffLocked(la, chatHistoryHandoff(la.snap.ID, budget, plan.kept, chatHistoryRewound, 0, "", ""))
		}
	}
	la.snap.Epoch++
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// rewindTarget finds what a rewind goes back to: the active timeline, the row at the requested position (nil for the start of the conversation) and, unless only the conversation is rewound, the file checkpoint to restore.
func (m *Manager) rewindTarget(req protocol.RewindSessionRequest, mode string) (rows []protocol.TimelineRow, target *protocol.TimelineRow, checkpoint string, err error) {
	if rows, err = m.activeTimeline(req.SessionID); err != nil {
		return nil, nil, "", err
	}
	for i := range rows {
		if rows[i].Sequence == req.ToSequence {
			target = &rows[i]
			break
		}
	}
	if target == nil && req.ToSequence > 0 {
		return nil, nil, "", errors.New("rewind target is no longer in the active timeline")
	}
	if mode != "conversation" {
		if target != nil && isSteerRow(target.Item) {
			// Checkpoints are taken when a turn starts, so none holds the files as they were when this message arrived.
			start := int64(0)
			for _, r := range rows {
				if r.Sequence >= target.Sequence {
					break
				}
				if opensTurn(r.Item) {
					start = r.Sequence
				}
			}
			return nil, nil, "", &filesUnavailableError{protocol.RewindInsideTurn, fmt.Sprintf("files can only go back to the start of a turn, and this message was sent into a running one: rewind to the prompt that started it, at position %d, or rewind only the conversation", start)}
		}
		if checkpoint = checkpointForRewind(rows, req.ToSequence); checkpoint == "" {
			return nil, nil, "", &filesUnavailableError{protocol.RewindNoCheckpoint, "there is no file checkpoint to restore: Kaji takes one when a turn starts in a Git repository, and has none for this point"}
		}
	}
	return rows, target, checkpoint, nil
}

// filesUnavailableError refuses to rewind files, with the reason a RewindPreview gives for it.
type filesUnavailableError struct{ reason, message string }

func (e *filesUnavailableError) Error() string { return e.message }

// RewindPreview says what rewinding the files of a session would do to them, or why they cannot go back.
func (m *Manager) RewindPreview(req protocol.RewindPreviewRequest) (protocol.RewindPreview, error) {
	snap, ok := m.Get(req.SessionID)
	if !ok {
		return protocol.RewindPreview{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	_, _, checkpoint, err := m.rewindTarget(protocol.RewindSessionRequest{SessionID: req.SessionID, ToSequence: req.ToSequence}, "files")
	if e, ok := errors.AsType[*filesUnavailableError](err); ok {
		return protocol.RewindPreview{Unavailable: e.reason}, nil
	}
	if err != nil {
		return protocol.RewindPreview{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	preview, ok, err := git.RestorePreview(ctx, snap.Cwd, checkpoint)
	if err != nil {
		return protocol.RewindPreview{}, err
	}
	if !ok {
		return protocol.RewindPreview{Unavailable: protocol.RewindNoCheckpoint}, nil
	}
	return preview, nil
}

// Fork clones a session's active timeline up to AtSequence into a new independent session. Its first turn starts a new provider session seeded with the copied chat history, so the fork continues the conversation it shows.
func (m *Manager) Fork(req protocol.ForkSessionRequest) (protocol.SessionSnapshot, error) {
	orig, ok := m.Get(req.SessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	if req.AtSequence > 0 {
		found, err := m.store.HasActiveTimelineRow(orig.ID, req.AtSequence)
		if err != nil {
			return protocol.SessionSnapshot{}, err
		}
		if !found {
			return protocol.SessionSnapshot{}, errors.New("selected timeline position is no longer available")
		}
	}
	title, titleSource := req.Title, protocol.TitleSourceUser
	if title == "" {
		// A fork named after its original is the user's only if the original's title was.
		title, titleSource = orig.Title+" (fork)", orig.TitleSource
	}
	forked, err := m.create(protocol.CreateSessionRequest{
		WorkspaceID: orig.WorkspaceID,
		Cwd:         orig.Cwd,
		Config: protocol.SessionConfig{
			Provider:        orig.Provider,
			Model:           orig.Model,
			Mode:            orig.Mode,
			ThinkingOption:  orig.ThinkingOption,
			Title:           title,
			TitleSource:     titleSource,
			ParentSessionID: orig.ID,
			Rules:           orig.Rules,
		},
	}, "", false)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	clonedCount, err := m.store.CloneTimeline(orig.ID, forked.ID, req.AtSequence)
	if err != nil {
		return forked, err
	}
	if orig.ActiveTurnID != "" {
		// The copied turn does not go on in the fork.
		m.settleOpenRows(forked.ID, orig.ActiveTurnID)
	}
	if clonedCount > 0 && strings.TrimSpace(forked.Cwd) != "" {
		if checkpoints, err := m.store.ListTimelineCheckpoints(forked.ID); err == nil && len(checkpoints) > 0 {
			pinForkedCheckpointRefs(forked.Cwd, forked.ID, checkpoints)
		}
	}

	hasHandoff := false
	if clonedCount > 0 {
		if ok, err := m.store.HasHandoffableTimelineRow(forked.ID); err == nil {
			hasHandoff = ok
		}
	}

	m.mu.RLock()
	la := m.sessions[forked.ID]
	m.mu.RUnlock()
	la.mu.Lock()
	if clonedCount > 0 {
		la.snap.LastSequence = int64(clonedCount)
	}
	if hasHandoff {
		m.setLazyForkHandoffLocked(la, int64(clonedCount), orig.Title, orig.Cwd)
	}
	saved, err := m.store.SaveSession(la.snap)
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
	// dropTurns counts the removed rows that each started a provider turn (steered prompts join a running turn).
	dropTurns  int
	targetText string
	// partialTurn is set when the cut lands inside a turn, keeping its prompt but removing some of what followed. No provider can rewind to such a point.
	partialTurn bool
	// crossesSwitch is set when the removed rows include a provider switch, so they span more than the current provider session.
	crossesSwitch bool
	// inexact is set when the provider session cannot be cut there by counting turns: a removed prompt was sent more than once or never arrived, or the first removed one also brought the earlier conversation to the provider session.
	inexact bool
}

func (c conversationCut) native() bool { return !c.partialTurn && !c.crossesSwitch && !c.inexact }

func planConversationCut(rows []protocol.TimelineRow, cutSeq int64) conversationCut {
	plan := conversationCut{cutSeq: cutSeq}
	firstDropped := int64(-1)
	// seeds is set while the next turn brings the earlier conversation to the provider session.
	seeds := false
	for _, r := range rows {
		if r.Sequence <= cutSeq {
			plan.kept = append(plan.kept, r)
			seeds = !opensTurn(r.Item) && (seeds || startsProviderSession(r.Item))
			continue
		}
		plan.crossesSwitch = plan.crossesSwitch || startsProviderSession(r.Item)
		if firstDropped < 0 && r.Item.Type == protocol.TimelineUserMessage && !isSteerRow(r.Item) {
			firstDropped = r.Sequence
			plan.targetText = r.Item.Text
			plan.inexact = seeds
		}
		if firstDropped < 0 {
			plan.partialTurn = plan.partialTurn || isTurnContent(r.Item.Type)
			continue
		}
		if opensTurn(r.Item) {
			plan.dropTurns++
		}
		if r.Item.Retry != nil || r.Item.Type == protocol.TimelinePromptCanceled {
			plan.inexact = true
		}
	}
	return plan
}

// startsProviderSession reports whether the turns after a row run in another provider session than those before it, which gets the conversation so far with its first prompt.
func startsProviderSession(item protocol.TimelineItem) bool {
	switch item.Type {
	case protocol.TimelineProviderSwitch:
		return true
	case protocol.TimelineModelBackup:
		return item.FromProvider != item.ToProvider
	case protocol.TimelineCompaction:
		return item.Compaction != nil && item.Compaction.Trigger == protocol.CompactionHandoff
	}
	return false
}

func isSteerRow(item protocol.TimelineItem) bool {
	return strings.HasPrefix(item.ID, "steer-")
}

// isTurnContent reports rows a provider produced or received within a turn, as opposed to Kaji's own notices.
func isTurnContent(t protocol.TimelineItemType) bool {
	switch t {
	case protocol.TimelineUserMessage, protocol.TimelineAssistantMessage, protocol.TimelineReasoning, protocol.TimelineToolCall, protocol.TimelineUsageResumed, protocol.TimelineModelBackup, protocol.TimelineGoalTurn:
		return true
	}
	return false
}

// opensTurn reports whether a row is the prompt that started a turn, which carries the turn's start checkpoint when there is one.
func opensTurn(item protocol.TimelineItem) bool {
	switch item.Type {
	case protocol.TimelineUserMessage, protocol.TimelineUsageResumed, protocol.TimelineModelBackup, protocol.TimelineGoalTurn:
		return !isSteerRow(item)
	case protocol.TimelineToolCall:
		return strings.HasPrefix(item.CallID, sessionMessageCallPrefix) && !isSteerRow(item)
	}
	return false
}

// checkpointForRewind picks the git checkpoint holding the files as they were at toSeq: the one of the turn that starts there or next, or inside the last turn the one that turn started with. It returns "" when that turn has none, because the checkpoint of any other turn holds other files.
func checkpointForRewind(rows []protocol.TimelineRow, toSeq int64) string {
	ref := ""
	for _, r := range rows {
		if !opensTurn(r.Item) {
			continue
		}
		ref = r.Item.CheckpointRef
		if r.Sequence >= toSeq {
			break
		}
	}
	return ref
}

// activeTimeline returns every active timeline row of a session, paging past the store's per-call limit.
func (m *Manager) activeTimeline(sessionID string) ([]protocol.TimelineRow, error) {
	return m.activeTimelineUpTo(sessionID, 0)
}

// activeTimelineUpTo returns active timeline rows of sessionID with seq <= maxSeq (or all when maxSeq <= 0).
func (m *Manager) activeTimelineUpTo(sessionID string, maxSeq int64) ([]protocol.TimelineRow, error) {
	var out []protocol.TimelineRow
	var after int64
	for {
		rows, hasMore, _, err := m.store.FetchTimeline(sessionID, after, 1000, false)
		if err != nil {
			return nil, err
		}
		if maxSeq > 0 {
			for _, r := range rows {
				if r.Sequence > maxSeq {
					return out, nil
				}
				out = append(out, r)
			}
		} else {
			out = append(out, rows...)
		}
		if !hasMore || len(rows) == 0 {
			return out, nil
		}
		after = rows[len(rows)-1].Sequence
	}
}

// stopTurnForRewind cancels a running turn and waits for it to settle, so its result cannot overwrite the rewound session handle.
func (m *Manager) stopTurnForRewind(la *liveSession) error {
	la.mu.Lock()
	running := la.snap.Status == protocol.SessionStatusRunning || la.snap.Status == protocol.SessionStatusInitializing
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
		return errors.New("session turn did not stop in time; try the rewind again")
	}
}

// endRewind lets prompts run again and starts the first one queued while the rewind was in progress.
func (m *Manager) endRewind(la *liveSession) {
	la.mu.Lock()
	la.rewinding = false
	if la.snap.Status == protocol.SessionStatusRunning || la.snap.Status == protocol.SessionStatusInitializing || la.snap.Status == protocol.SessionStatusClosed || len(la.snap.QueuedMessages) == 0 {
		la.mu.Unlock()
		return
	}
	if m.turnHold.Load() {
		// A restart hold keeps the queue, in order, for the end of the hold.
		m.noteHeld(la.snap.ID)
		la.mu.Unlock()
		return
	}
	next := la.takeQueuedLocked()
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	snapID := la.snap.ID
	defer la.beginHandoverLocked()()
	la.mu.Unlock()
	// The message already holds its delivery receipt, so it is dispatched directly.
	if _, err := m.deliverPrompt(protocol.SendSessionMessageRequest{
		SessionID:        snapID,
		Text:             next.Text,
		Attachments:      next.Attachments,
		TurnStallMinutes: next.TurnStallMinutes,
	}, next.ClientMessageID, next.Source, true); err != nil {
		log.Printf("session %s: send message queued during rewind: %v", snapID, err)
	}
}

// setPendingHandoffLocked seeds the session's next turn with text and records that it must start a new provider session. The caller holds la.mu.
func (m *Manager) setPendingHandoffLocked(la *liveSession, text string) {
	m.setHandoffLocked(la, text, "true")
}

// setResumedHandoffLocked seeds the next turn of a resumed parked session, which saw the timeline up to sinceSeq, with text. The caller holds la.mu.
func (m *Manager) setResumedHandoffLocked(la *liveSession, text string, sinceSeq int64) {
	m.setHandoffLocked(la, text, resumedHandoffPrefix+strconv.FormatInt(sinceSeq, 10))
}

// forkHandoffMeta holds the metadata needed to build a forked session's chat-history handoff lazily on its first turn.
type forkHandoffMeta struct {
	maxSeq      int64
	sourceTitle string
	sourceCwd   string
}

// setLazyForkHandoffLocked marks a newly forked session as having a pending handoff without eagerly decoding its timeline. The caller holds la.mu.
func (m *Manager) setLazyForkHandoffLocked(la *liveSession, maxSeq int64, sourceTitle, sourceCwd string) {
	la.pendingHandoff = ""
	la.lazyForkHandoff = &forkHandoffMeta{
		maxSeq:      maxSeq,
		sourceTitle: sourceTitle,
		sourceCwd:   sourceCwd,
	}
	labels := maps.Clone(la.snap.Labels)
	if labels == nil {
		labels = make(map[string]string)
	}
	labels[handoffPendingLabel] = "true"
	la.snap.Labels = labels
}

func (m *Manager) setHandoffLocked(la *liveSession, text, labelValue string) {
	la.pendingHandoff = text
	la.lazyForkHandoff = nil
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
		labels[handoffPendingLabel] = labelValue
	}
	la.snap.Labels = labels
}

// restorePendingHandoff rebuilds the chat-history handoff of a session whose daemon restarted before its next turn ran; a side chat's unsent seed is rebuilt from its parent.
func (m *Manager) restorePendingHandoff(la *liveSession) {
	if la.lazyForkHandoff != nil {
		return
	}
	value := la.snap.Labels[handoffPendingLabel]
	if value == "" {
		return
	}
	if value == sideChatSeedPending {
		m.restoreSideChatSeed(la)
		return
	}
	rows, err := m.activeTimeline(la.snap.ID)
	if err != nil {
		return
	}
	budget := m.handoffBudgetTokens(la.snap.Provider, la.snap.Model)
	if seq, ok := resumedHandoffSeq(la.snap.Labels); ok {
		m.setResumedHandoffLocked(la, chatHistoryHandoff(la.snap.ID, budget, rows, chatHistoryResumed, seq, "", ""), seq)
		return
	}
	m.setPendingHandoffLocked(la, chatHistoryHandoff(la.snap.ID, budget, rows, chatHistoryRestored, 0, "", ""))
}

// settleHandoffLocked clears a handoff once a turn has delivered it, unless the turn failed before the provider kept a session. The caller holds la.mu.
func (m *Manager) settleHandoffLocked(la *liveSession, res *providers.TurnResult, turnErr error) {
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
	chatHistorySwitched
	chatHistoryResumed
	chatHistoryContinued
	chatHistoryCompacted
	chatHistoryLost
)

func chatHistoryHeader(kind chatHistoryKind, sourceTitle, sourceCwd string) string {
	var lines []string
	switch kind {
	case chatHistoryForked:
		lines = append(lines, "Chat history from a previous Kaji session.")
	case chatHistoryRewound:
		lines = append(lines, "Chat history of this conversation. It was rewound to this point; later turns were removed.")
	case chatHistorySwitched:
		lines = append(lines, "Chat history of this conversation so far. Another coding agent worked on it until now; continue where it left off.")
	case chatHistoryResumed:
		lines = append(lines, "What happened in this conversation since you last worked on it, while another coding agent continued it.")
	case chatHistoryContinued:
		lines = append(lines, "Chat history of this conversation so far. It moved here from another Kaji host together with its uncommitted code; continue where it left off.")
	case chatHistoryCompacted:
		lines = append(lines, "Chat history of this conversation so far. Its previous session grew too long for the context window, so this new session starts from this history; continue where it left off.")
	case chatHistoryLost:
		lines = append(lines, "Chat history of this conversation so far. Its previous session is no longer available, so this new session starts from this history; continue where it left off.")
	default:
		lines = append(lines, "Chat history of this conversation so far.")
	}
	if t := trimMetadata(sourceTitle); t != "" {
		lines = append(lines, "Source session: "+t)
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
	summary = collapseSpaces(summary)
	if len(summary) > maxToolSummaryChars {
		summary = truncateRunes(summary, maxToolSummaryChars-3) + "..."
	}
	if summary == "" {
		return "[" + name + "]"
	}
	return "[" + name + "] " + summary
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
