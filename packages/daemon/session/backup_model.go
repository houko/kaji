//go:build !js

package session

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A turn whose model fails for good, because its quota is used up, the login is refused or the service stays down, goes on with the next of the configured backup models (after Alma's chat.fallbackModels). The session moves to that model through the ordinary provider switch and the turn runs again as the session's next one, ahead of the queue.

// backupAfterRetries is how often a passing failure is tried again while another model is still left to go on.
const backupAfterRetries = 3

// backupPrompt goes on with work another model left unfinished.
const backupPrompt = "The model that worked on this could not go on, and you take over. Continue where it left off, without repeating what is already done."

// backupState is what a session remembers while backup models go on with one piece of work. It is guarded by the session's mutex.
type backupState struct {
	// tried are the models that failed on it, the session's own first.
	tried []protocol.BackupModel
	// ownThinking and ownLimit belong to the session's own model; a limit is kept only when it has a reset to wait for.
	ownThinking string
	ownLimit    *protocol.SessionUsageLimit
	// goingOn is set from the failure of one model until the turn of the next one ends.
	goingOn bool
	// output records that any of the models got something done.
	output      bool
	prompt      string
	attachments []protocol.SessionAttachment
}

// backupPlan is the model a failed turn goes on with.
type backupPlan struct {
	to       protocol.BackupModel
	thinking string
	budget   int
	// back returns to the session's own model, which waits for its usage limit to reset, because no backup could go on.
	back bool
}

func currentModel(s *protocol.SessionSnapshot) protocol.BackupModel {
	return protocol.BackupModel{Provider: s.Provider, Model: s.Model}
}

// backupsLeftLocked returns the configured backups that have not failed on the running work. Caller holds la.mu.
func (la *liveSession) backupsLeftLocked(cfg protocol.DaemonConfig) []protocol.BackupModel {
	var left []protocol.BackupModel
	for _, b := range cfg.BackupModels {
		if b != currentModel(&la.snap) && !slices.Contains(la.backup.tried, b) {
			left = append(left, b)
		}
	}
	return left
}

// planBackup picks the model that goes on with turn turnID after it failed with err, or returns nil. It reads the provider catalogs, so it runs before the session is locked.
func (m *Manager) planBackup(la *liveSession, turnID string, err error) *backupPlan {
	cfg := m.limitConfig()
	if err == nil || len(cfg.BackupModels) == 0 || !modelFailed(err) {
		return nil
	}
	la.mu.Lock()
	snap, state := la.snap, la.backup
	left := la.backupsLeftLocked(cfg)
	blocked := la.rewinding || la.deleted || snap.Archived || snap.ActiveTurnID != turnID || la.stalledTurnID == turnID || snap.Labels[providerSwitchFromLabel] != ""
	la.mu.Unlock()
	if blocked {
		return nil
	}
	for _, b := range left {
		if thinking, ok := m.canTakeOver(b, snap); ok {
			return &backupPlan{to: b, thinking: thinking, budget: m.handoffBudgetTokens(b.Provider, b.Model)}
		}
	}
	if state.ownLimit != nil {
		own := state.tried[0]
		return &backupPlan{to: own, thinking: state.ownThinking, budget: m.handoffBudgetTokens(own.Provider, own.Model), back: true}
	}
	return nil
}

// canTakeOver reports whether b can run a turn of snap now, and the thinking option it runs with. Another provider is passed over when it cannot keep the session's permission mode, since what it does instead could allow more than the user chose, and so is an NSGo Bot, whose work is on a computer of its own.
func (m *Manager) canTakeOver(b protocol.BackupModel, snap protocol.SessionSnapshot) (thinking string, ok bool) {
	prov, ok := m.getRegistry().Get(b.Provider)
	if !ok {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), contextWindowLookupTimeout)
	defer cancel()
	entry := prov.Snapshot(ctx)
	if !entry.Enabled || entry.Status != protocol.ProviderStatusReady {
		return "", false
	}
	if b.Provider != snap.Provider {
		own, known := m.getRegistry().Get(snap.Provider)
		if entry.IsNSGoBot() || known && own.Snapshot(ctx).IsNSGoBot() || !keepsMode(entry.Modes, snap.Mode) {
			return "", false
		}
	}
	for _, md := range entry.Models {
		if b.Model == "" && !md.IsDefault || b.Model != "" && md.ID != b.Model && !slices.Contains(md.Aliases, b.Model) {
			continue
		}
		if slices.ContainsFunc(md.ThinkingOptions, func(o protocol.AgentSelectOption) bool { return o.ID == snap.ThinkingOption }) {
			return snap.ThinkingOption, true
		}
		return "", true
	}
	return "", b.Model == "" || !entry.ModelsComplete
}

// keepsMode reports whether a provider with these modes can run a session whose permission mode is mode. A session without one asks before it acts, which providers call by different names, such as OpenCode's "build". One that offers no such mode, only full access for example, would act without asking.
func keepsMode(modes []protocol.SessionMode, mode string) bool {
	if mode == "" || mode == protocol.SessionModeDefault {
		return protocol.ResolveSessionMode(modes, protocol.SessionModeDefault) != ""
	}
	return slices.ContainsFunc(modes, func(m protocol.SessionMode) bool { return m.ID == mode })
}

// modelFailed reports whether another model may succeed where this one ended with err.
func modelFailed(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, providers.ErrTurnDetached) || isContextWindowExceeded(err) || lostSession(err) {
		return false
	}
	text := err.Error()
	if _, limited := classifyUsageLimit(err, nil, time.Now()); limited || billingDepletionText.MatchString(text) {
		return true
	}
	return providers.IsPassingError(text) || providers.IsRefusedError(text)
}

// handOverLocked moves the session to plan.to and queues the work of the failed turn turnID as its next turn. from is the provider the session left, or "" when only the model changed. ok is false when the turn's prompt is not known, and nothing changed then. Caller holds la.mu and has applied the turn's result.
func (m *Manager) handOverLocked(la *liveSession, plan *backupPlan, in usageLimitInputs, turnID string, cause error) (from string, ok bool) {
	b := &la.backup
	if len(b.tried) == 0 {
		prompt, attachments, found := m.turnPrompt(la.snap.ID, turnID)
		if !found {
			return "", false
		}
		*b = backupState{prompt: prompt, attachments: attachments, ownThinking: la.snap.ThinkingOption}
		if lim := in.classifyLocked(la, turnID, cause, time.Now()); lim.WaitingForReset() {
			b.ownLimit = lim
		}
	}
	b.output = b.output || la.usage.output
	source := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindModelBackup, SessionID: la.snap.ID, TurnID: turnID, Handover: &protocol.ModelHandover{
		FromModel: la.snap.Model,
		ToModel:   plan.to.Model,
		Error:     clip(m.redactorFor(la.snap.WorkspaceID).Redact(strings.TrimSpace(cause.Error())), turnRetryErrorLimit),
	}, FromProvider: la.snap.Provider}
	from = m.moveToModelLocked(la, plan)
	msg := protocol.QueuedMessage{ID: "q-" + uuid.NewString()[:8], Text: b.prompt, Attachments: b.attachments, CreatedAt: time.Now().UTC(), Source: source}
	if b.output {
		msg.Text, msg.Attachments = backupPrompt, nil
	}
	la.snap.QueuedMessages = append([]protocol.QueuedMessage{msg}, la.snap.QueuedMessages...)
	return from, true
}

// goBackLocked returns the session to its own model, which goes on once its usage limit has reset. Caller holds la.mu.
func (m *Manager) goBackLocked(la *liveSession, plan *backupPlan) (from string) {
	lim := *la.backup.ownLimit
	if la.backup.output || la.usage.output {
		lim.Mode = protocol.UsageResumeContinue
	}
	from = m.moveToModelLocked(la, plan)
	la.snap.UsageLimit = &lim
	la.backup = backupState{}
	return from
}

// moveToModelLocked sets the session's model to plan.to and returns the provider it left, or "" when that stays the same.
func (m *Manager) moveToModelLocked(la *liveSession, plan *backupPlan) (from string) {
	la.backup.tried = append(la.backup.tried, currentModel(&la.snap))
	left := la.snap.Provider
	la.snap.Provider, la.snap.Model, la.snap.ThinkingOption = plan.to.Provider, plan.to.Model, plan.thinking
	log.Printf("session %s: %s failed for good, %s goes on", la.snap.ID, la.backup.tried[len(la.backup.tried)-1], plan.to)
	if left == plan.to.Provider {
		return ""
	}
	m.applyProviderSwitchLocked(la, left, plan.budget)
	return left
}

// handoverItem is the row recorded for a turn another model goes on with. It takes the place of the prompt, which the conversation already shows.
func handoverItem(item protocol.TimelineItem, src *protocol.SessionMessageSource, to protocol.BackupModel) protocol.TimelineItem {
	h := *src.Handover
	from := protocol.BackupModel{Provider: src.FromProvider, Model: h.FromModel}
	return protocol.TimelineItem{
		Type:          protocol.TimelineModelBackup,
		ID:            item.ID,
		TurnID:        item.TurnID,
		Text:          protocol.HandoverText(from, to, h.Error),
		FromProvider:  src.FromProvider,
		ToProvider:    to.Provider,
		Handover:      &h,
		CheckpointRef: item.CheckpointRef,
	}
}
