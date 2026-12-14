package state

import (
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/chatview"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

// FileUploadMaxBytes is the largest file the app uploads as a prompt attachment (Paseo attachments/upload-limit.ts).
const FileUploadMaxBytes = 50 * 1024 * 1024

// draftPersistDelay batches composer keystrokes into one storage write.
const draftPersistDelay = 400 * time.Millisecond

// ComposerDraftEntry is one composer's unsent text and attachments.
type ComposerDraftEntry struct {
	Text        string                     `json:"text,omitempty"`
	Attachments []protocol.AgentAttachment `json:"attachments,omitempty"`
}

func (e ComposerDraftEntry) empty() bool {
	return e.Text == "" && len(e.Attachments) == 0
}

// ProviderPreference is what the composer last used with a provider (Paseo create-agent-preferences ProviderPreferences).
type ProviderPreference struct {
	Model           string            `json:"model,omitempty"`
	Mode            string            `json:"mode,omitempty"`
	ThinkingByModel map[string]string `json:"thinkingByModel,omitempty"`
}

// ComposerPreferences remember the last provider and, per provider, its model, mode and thinking level for new agents.
type ComposerPreferences struct {
	Provider            string                        `json:"provider,omitempty"`
	ProviderPreferences map[string]ProviderPreference `json:"providerPreferences,omitempty"`
	// WorktreeByProject remembers, per project, whether the last workspace created there got its own worktree; keys are a host and a project path (see projectPrefKeys).
	WorktreeByProject map[string]bool `json:"worktreeByProject,omitempty"`
}

// ChatUXState holds the chat's per-agent composer drafts, the create-agent preferences and the chat display settings.
type ChatUXState struct {
	recovered  *core.Persisted[map[string][]ComposerDraftEntry]
	Disclosure *core.Signal[map[string]bool]
	app        *AppState

	// Display is the chat display (chatview.Display): full, collapseToolCalls or collapseTurns.
	Display *core.Persisted[string]
	// OutlineEnabled shows the prompt outline rail beside the conversation.
	OutlineEnabled *core.Persisted[bool]
	// Preferences are the create-agent preferences.
	Preferences *core.Persisted[ComposerPreferences]
	// Stash holds composer content set aside with composer.stash, newest first (see composer_power.go).
	Stash *core.Persisted[[]PromptStashEntry]
	// PendingReplacement is content waiting for the user to confirm it replaces a composer's draft.
	PendingReplacement *core.Signal[*DraftReplacement]
	// ConfigOpen shows the main composer's agent configuration menu: provider, model, mode, thinking, the provider's options and profile (agent.config).
	ConfigOpen *core.Signal[bool]

	pendingLink *core.Signal[*PromptLink]
	// suppressedPaste is a large paste attached as a file, whose text the composer's next edit must not insert.
	suppressedPaste string
	// removedAgentRefs are agents the user detached; their @agent mention does not attach them again while it stays in the draft.
	removedAgentRefs map[string]bool
	// remoteRefs are the agents of connected hosts the @ suggestions offer (see agent_refs.go).
	remoteRefs remoteAgentRefs

	store  *core.Persisted[map[string]ComposerDraftEntry]
	drafts map[string]ComposerDraftEntry
	// legacy holds drafts stored before drafts were kept per host, by their unscoped key; the first host that shows that composer claims one (see claimLegacy).
	legacy    map[string]ComposerDraftEntry
	activeKey string
	// splitKey is the key of the split pane's composer, "" while the split shows no agent.
	splitKey       string
	persistPending bool
}

func newChatUXState(cx *core.Scope, s *AppState) *ChatUXState {
	u := &ChatUXState{
		app:                s,
		Display:            core.NewPersisted(cx, "kaji.chatDisplay", string(chatview.DisplayCollapseTurns), core.PersistOptions{}),
		OutlineEnabled:     core.NewPersisted(cx, "kaji.chatOutline", true, core.PersistOptions{}),
		Preferences:        core.NewPersisted(cx, "kaji.composerPreferences", ComposerPreferences{}, core.PersistOptions{}),
		recovered:          core.NewPersisted(cx, "kaji.queue.recovered", map[string][]ComposerDraftEntry{}, core.PersistOptions{}),
		Disclosure:         core.NewSignalFunc(cx, map[string]bool{}, nil),
		store:              core.NewPersisted(cx, "kaji.composerDrafts", map[string]ComposerDraftEntry{}, core.PersistOptions{}),
		Stash:              core.NewPersisted(cx, "kaji.promptStash", []PromptStashEntry(nil), core.PersistOptions{}),
		PendingReplacement: core.NewSignal[*DraftReplacement](cx, nil),
		ConfigOpen:         core.NewSignal(cx, false),
		pendingLink:        core.NewSignal[*PromptLink](cx, nil),
	}
	u.drafts = make(map[string]ComposerDraftEntry)
	u.legacy = make(map[string]ComposerDraftEntry)
	u.removedAgentRefs = make(map[string]bool)
	for k, v := range core.Untracked(cx, u.store.Get) {
		if v.empty() {
			continue
		}
		if isLegacyDraftKey(k) {
			u.legacy[k] = v
		} else {
			u.drafts[k] = v
		}
	}
	if p := u.Preferences.GetUntracked(); p.Provider != "" {
		s.ComposerProvider.Set(p.Provider)
		u.applyProviderPreference(p.Provider)
	}
	// Each agent, and each workspace's new-agent draft, keeps its own text and attachments: switching swaps the composer's content, and every edit is stored under the composer it was made in.
	cx.Effect(func() {
		key := u.draftKey()
		text := s.ComposerDraft.Get()
		atts := s.PendingAttachments.Get()
		if key != u.activeKey {
			u.activeKey = key
			u.claimLegacy(key)
			e := u.drafts[key]
			s.ComposerDraft.Set(e.Text)
			s.PendingAttachments.Set(append([]protocol.AgentAttachment(nil), e.Attachments...))
			return
		}
		u.put(key, ComposerDraftEntry{Text: text, Attachments: atts})
	})
	// The split pane's composer keeps the draft of the agent it shows in the same store, so an agent's draft follows it between the main view and the split.
	cx.Effect(func() {
		key := ""
		if s.SplitPane.Get() == PaneAgentChat && s.SplitAgentID.Get() != "" {
			key = hostDraftKey(s.ActiveHostID.Get(), "agent:"+s.SplitAgentID.Get())
		}
		text := s.SplitDraft.Get()
		atts := s.SplitAttachments.Get()
		if key != u.splitKey {
			u.splitKey = key
			if key != "" {
				u.claimLegacy(key)
			}
			e := u.drafts[key]
			s.SplitDraft.Set(e.Text)
			s.SplitAttachments.Set(append([]protocol.AgentAttachment(nil), e.Attachments...))
			return
		}
		if key != "" {
			u.put(key, ComposerDraftEntry{Text: text, Attachments: atts})
		}
	})
	return u
}

// live returns the signals a composer on screen edits key's draft in: the main composer's, the split composer's, or nil for a stored draft.
func (u *ChatUXState) live(key string) (*core.Signal[string], *core.Signal[[]protocol.AgentAttachment]) {
	switch {
	case key == u.activeKey:
		return u.app.ComposerDraft, u.app.PendingAttachments
	case key != "" && key == u.splitKey:
		return u.app.SplitDraft, u.app.SplitAttachments
	}
	return nil, nil
}

// draftKey names the composer on screen: the selected agent's, else the selected workspace's new-agent draft, on the active host. It tracks the selection and the host.
func (u *ChatUXState) draftKey() string {
	host := u.app.ActiveHostID.Get()
	if id := u.app.SelectedAgentID.Get(); id != "" {
		return hostDraftKey(host, "agent:"+id)
	}
	return hostDraftKey(host, "new:"+u.app.SelectedWorkspaceID.Get())
}

// hostDraftKey scopes a composer key to the host its agent or workspace lives on, as Alma keeps drafts per computer: agents and workspaces of two hosts never share a draft.
func hostDraftKey(hostID, key string) string { return hostID + "/" + key }

// unscopedDraftKey is a composer key without its host.
func unscopedDraftKey(key string) string {
	if i := strings.LastIndex(key, "/"); i >= 0 {
		return key[i+1:]
	}
	return key
}

// isLegacyDraftKey reports a key stored before drafts were kept per host.
func isLegacyDraftKey(key string) bool {
	return strings.HasPrefix(key, "agent:") || strings.HasPrefix(key, "new:")
}

// claimLegacy moves a draft stored before drafts were kept per host to key. Agent and workspace IDs are unique, so the first host that shows the composer is the one it was written on; drafts no host claims stay stored as they were.
func (u *ChatUXState) claimLegacy(key string) {
	legacyKey := unscopedDraftKey(key)
	e, ok := u.legacy[legacyKey]
	if !ok {
		return
	}
	delete(u.legacy, legacyKey)
	if _, has := u.drafts[key]; !has {
		u.drafts[key] = e
	}
	u.schedulePersist()
}

func (u *ChatUXState) put(key string, e ComposerDraftEntry) {
	if e.empty() {
		if _, ok := u.drafts[key]; !ok {
			return
		}
		delete(u.drafts, key)
	} else {
		u.drafts[key] = ComposerDraftEntry{Text: e.Text, Attachments: append([]protocol.AgentAttachment(nil), e.Attachments...)}
	}
	u.schedulePersist()
}

func (u *ChatUXState) schedulePersist() {
	if u.persistPending {
		return
	}
	u.persistPending = true
	time.AfterFunc(draftPersistDelay, func() {
		u.app.Scope.Post(func() {
			u.persistPending = false
			snapshot := make(map[string]ComposerDraftEntry, len(u.drafts)+len(u.legacy))
			for k, v := range u.legacy {
				snapshot[k] = v
			}
			for k, v := range u.drafts {
				snapshot[k] = v
			}
			_ = u.store.Set(snapshot)
		})
	})
}

// Draft returns the stored draft of a composer key, the live one for a composer on screen.
func (u *ChatUXState) Draft(key string) ComposerDraftEntry {
	if text, atts := u.live(key); text != nil {
		return ComposerDraftEntry{Text: text.GetUntracked(), Attachments: atts.GetUntracked()}
	}
	return u.drafts[key]
}

// ActiveDraftKey is the key of the composer on screen.
func (u *ChatUXState) ActiveDraftKey() string { return u.activeKey }

// AgentDraftKey is the key of an agent's composer on the active host.
func (u *ChatUXState) AgentDraftKey(agentID string) string {
	return hostDraftKey(u.app.ActiveHostID.GetUntracked(), "agent:"+agentID)
}

// NewAgentDraftKey is the key of a workspace's new-agent composer on the active host.
func (u *ChatUXState) NewAgentDraftKey(workspaceID string) string {
	return hostDraftKey(u.app.ActiveHostID.GetUntracked(), "new:"+workspaceID)
}

// RestoreDraft puts a message that did not reach its agent back into the composer it was sent from, ahead of anything typed there since, so a failed send loses nothing.
func (u *ChatUXState) RestoreDraft(key, text string, atts []protocol.AgentAttachment) {
	cur := u.Draft(key)
	next := ComposerDraftEntry{Text: text}
	if strings.TrimSpace(cur.Text) != "" {
		if strings.TrimSpace(text) == "" {
			next.Text = cur.Text
		} else {
			next.Text = text + "\n\n" + cur.Text
		}
	}
	next.Attachments = append([]protocol.AgentAttachment(nil), atts...)
	for _, a := range cur.Attachments {
		dup := false
		for _, b := range atts {
			if a.Path == b.Path && a.Name == b.Name && a.Data == b.Data {
				dup = true
				break
			}
		}
		if !dup {
			next.Attachments = append(next.Attachments, a)
		}
	}
	if text, atts := u.live(key); text != nil {
		text.Set(next.Text)
		atts.Set(next.Attachments)
		return
	}
	u.put(key, next)
}

// appendAttachment adds an attachment to a composer's draft.
func (u *ChatUXState) appendAttachment(key string, att protocol.AgentAttachment) {
	if _, atts := u.live(key); atts != nil {
		atts.Set(append(append([]protocol.AgentAttachment(nil), atts.GetUntracked()...), att))
		return
	}
	e := u.drafts[key]
	e.Attachments = append(append([]protocol.AgentAttachment(nil), e.Attachments...), att)
	u.put(key, e)
}

// dropDraft forgets a composer that is gone, as an archived agent's.
func (u *ChatUXState) dropDraft(key string) {
	u.put(key, ComposerDraftEntry{})
}

// applyProviderPreference selects the model, mode and thinking level last used with provider, else the provider's first model.
func (u *ChatUXState) applyProviderPreference(provider string) {
	s := u.app
	pref := u.Preferences.GetUntracked().ProviderPreferences[provider]
	model := pref.Model
	if model == "" {
		for _, p := range s.Providers.GetUntracked() {
			if p.Provider == provider && len(p.Models) > 0 {
				model = p.Models[0].ID
				break
			}
		}
	}
	if model != "" {
		s.ComposerModel.Set(model)
	}
	if pref.Mode != "" {
		s.ComposerMode.Set(pref.Mode)
	}
	if t := pref.ThinkingByModel[model]; t != "" {
		s.ComposerThinking.Set(t)
	}
}

// remember stores a selection as the create-agent preferences.
func (u *ChatUXState) remember(provider, model, mode, thinking string) {
	if provider == "" {
		return
	}
	_ = u.Preferences.Update(func(p ComposerPreferences) ComposerPreferences {
		prefs := make(map[string]ProviderPreference, len(p.ProviderPreferences)+1)
		for k, v := range p.ProviderPreferences {
			prefs[k] = v
		}
		pp := prefs[provider]
		if model != "" {
			pp.Model = model
		}
		if mode != "" {
			pp.Mode = mode
		}
		if model != "" && thinking != "" {
			byModel := make(map[string]string, len(pp.ThinkingByModel)+1)
			for k, v := range pp.ThinkingByModel {
				byModel[k] = v
			}
			byModel[model] = thinking
			pp.ThinkingByModel = byModel
		}
		prefs[provider] = pp
		return ComposerPreferences{Provider: provider, ProviderPreferences: prefs, WorktreeByProject: p.WorktreeByProject}
	})
}

// RememberComposerSelection stores the composer's provider, model, mode and thinking level as the create-agent preferences while it composes a new agent; an existing agent's controls change that agent only.
func (s *AppState) RememberComposerSelection() {
	if s.SelectedAgentID.GetUntracked() != "" {
		return
	}
	s.Chat.remember(s.ComposerProvider.GetUntracked(), s.ComposerModel.GetUntracked(), s.ComposerMode.GetUntracked(), s.ComposerThinking.GetUntracked())
}

// dispatchPrompt sends text with attachments to the selected agent, or creates one with them; how says whether a new agent opens or starts in the background, and whether a running agent is steered (see composer_power.go). A send that fails puts the message back into the composer it came from, or offers to for a background start; restoreText false restores the attachments only, for prompts the app wrote itself. A message written while the host is disconnected, or whose send was cut off by a dropped connection, waits in the host's outbox under the same ID until the host connects again.
func (s *AppState) dispatchPrompt(text string, attachments []protocol.AgentAttachment, restoreText bool, how sendMode) {
	key := s.Chat.ActiveDraftKey()
	host := s.ActiveHostID.GetUntracked()
	wsID := s.SelectedWorkspaceID.GetUntracked()
	agentID := s.SelectedAgentID.GetUntracked()
	provider := s.ComposerProvider.GetUntracked()
	model := s.ComposerModel.GetUntracked()
	mode := s.ComposerMode.GetUntracked()
	thinking := s.ComposerThinking.GetUntracked()
	options := s.ComposerOptions.GetUntracked()
	config := protocol.AgentConfig{
		Provider:        provider,
		Model:           model,
		Mode:            mode,
		ThinkingOption:  thinking,
		ProviderOptions: options,
	}
	// One ID per message, made before the first attempt, so the outbox resends it as the same message.
	messageID := newClientMessageID()
	if agentID == "" {
		messageID = newIdempotencyKey(protocol.CreationKindAgent)
		config.Rules = s.taskRules(s.projectForTask(wsID, ""))
	}
	outboxEntry := func() OutboxEntry {
		e := OutboxEntry{ID: messageID, AgentID: agentID, Text: text, Attachments: attachments}
		if agentID == "" {
			cfg := config
			e.WorkspaceID, e.Config = wsID, &cfg
		}
		return e
	}
	if s.Client() == nil {
		if agentID == "" && wsID == "" {
			s.NotifyError(locales.DaemonNotConnected(s.Scope))
			return
		}
		s.Outbox.Enqueue(host, outboxEntry())
		return
	}
	// A message to an agent that still has messages waiting goes out behind them, so the agent gets them in the order they were written.
	if agentID != "" && how != sendSteer && s.Outbox.waitingFor(host, agentID) {
		s.Outbox.Enqueue(host, outboxEntry())
		return
	}
	fail := func(err error) {
		s.Scope.Post(func() {
			if outboxRetryable(err) && how != sendSteer {
				s.Outbox.Enqueue(host, outboxEntry())
				return
			}
			restored := ""
			if restoreText {
				restored = text
			}
			if how == sendBackground {
				// The user already moved on to the next draft, so the prompt comes back only when asked for.
				s.notifyRestorablePrompt(err, key, restored, attachments)
				return
			}
			s.NotifyError(err.Error())
			if restored != "" || len(attachments) > 0 {
				s.Chat.RestoreDraft(key, restored, attachments)
			}
		})
	}
	go func() {
		if agentID == "" {
			createReq := protocol.CreateAgentRequest{
				WorkspaceID:    wsID,
				Config:         config,
				Prompt:         text,
				Attachments:    attachments,
				IdempotencyKey: messageID,
			}
			var ag protocol.AgentSnapshot
			err := s.callAcrossReconnect(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				var err error
				ag, err = cl.CreateAgent(ctx, createReq)
				return err
			})
			if err != nil {
				fail(err)
				return
			}
			s.Scope.Post(func() {
				s.Chat.remember(provider, model, mode, thinking)
				s.upsertAgent(ag)
				if how == sendBackground {
					s.notifyBackgroundStart(ag)
					return
				}
				s.SelectAgent(ag.ID)
			})
			return
		}
		if how == sendSteer {
			s.steerPrompt(agentID, text, fail)
			return
		}
		s.sendAgentMessage(agentID, text, attachments, messageID, fail)
	}()
}

// sendAgentMessage sends text with attachments to agentID, which queues it while it runs; fail gets the error of a send that did not arrive. It runs off the UI thread.
func (s *AppState) sendAgentMessage(agentID, text string, attachments []protocol.AgentAttachment, messageID string, fail func(error)) {
	sendReq := protocol.SendAgentMessageRequest{
		AgentID:         agentID,
		Text:            text,
		Attachments:     attachments,
		ClientMessageID: messageID,
	}
	var ag protocol.AgentSnapshot
	err := s.callAcrossReconnect(30*time.Second, func(ctx context.Context, cl *client.Client) error {
		var err error
		ag, err = cl.SendMessage(ctx, sendReq)
		return err
	})
	if err != nil {
		fail(err)
		return
	}
	s.Scope.Post(func() { s.upsertAgent(ag) })
}

// ArchiveAgent archives an agent (Paseo /exit) and moves the selection to another agent of its workspace, else to a new-agent draft.
func (s *AppState) ArchiveAgent(agentID string) {
	cl := s.Client()
	if cl == nil || agentID == "" {
		return
	}
	var target protocol.AgentSnapshot
	for _, a := range s.Agents.GetUntracked() {
		if a.ID == agentID {
			target = a
			break
		}
	}
	if s.SelectedAgentID.GetUntracked() == agentID {
		next := ""
		for _, a := range s.Agents.GetUntracked() {
			if a.ID != agentID && a.WorkspaceID == target.WorkspaceID && !a.Archived && a.ParentAgentID == "" {
				next = a.ID
				break
			}
		}
		if next != "" {
			s.SelectAgent(next)
		} else {
			s.SelectedAgentID.Set("")
		}
	}
	s.Chat.dropDraft(s.Chat.AgentDraftKey(agentID))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.ArchiveAgent(ctx, agentID, true)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertAgent(snap)
			s.NotifyInfo(locales.AgentArchivedToast(s.Scope, nonEmptyString(snap.Title, target.Title)))
		})
	}()
}

// ReplaceAgentWithDraft archives an agent and opens a fresh new-agent draft with its provider, model, mode and thinking level (Paseo /clear and buildDraftAgentSetup).
func (s *AppState) ReplaceAgentWithDraft(agentID string) {
	var ag *protocol.AgentSnapshot
	for _, a := range s.Agents.GetUntracked() {
		if a.ID == agentID {
			cp := a
			ag = &cp
			break
		}
	}
	if ag == nil {
		return
	}
	s.SelectedAgentID.Set("")
	s.ArchiveAgent(agentID)
	s.ComposerProvider.Set(ag.Provider)
	if ag.Model != "" {
		s.ComposerModel.Set(ag.Model)
	}
	if ag.Mode != "" {
		s.ComposerMode.Set(ag.Mode)
	}
	if ag.ThinkingOption != "" {
		s.ComposerThinking.Set(ag.ThinkingOption)
	}
}

// StartNewAgentDraft opens the selected workspace's new-agent draft with the create-agent preferences.
func (s *AppState) StartNewAgentDraft() {
	s.SelectedAgentID.Set("")
	if p := s.Chat.Preferences.GetUntracked(); p.Provider != "" {
		s.ComposerProvider.Set(p.Provider)
		s.Chat.applyProviderPreference(p.Provider)
	}
}

// NewAgentProvider is the provider a new agent starts with: the create-agent preference while the host offers it ready, else the host's first ready provider other than the demo, else the demo. Before the host has listed its providers the preference stands.
func NewAgentProvider(prefs ComposerPreferences, providers []protocol.ProviderSnapshotEntry) string {
	ready := func(p protocol.ProviderSnapshotEntry) bool {
		return p.Enabled && p.Status == protocol.ProviderStatusReady
	}
	if prefs.Provider != "" {
		if len(providers) == 0 {
			return prefs.Provider
		}
		for _, p := range providers {
			if p.Provider == prefs.Provider && ready(p) {
				return p.Provider
			}
		}
	}
	for _, p := range providers {
		if p.Provider != "demo" && ready(p) {
			return p.Provider
		}
	}
	return "demo"
}

// DefaultNewAgentProvider is the provider a new workspace's agent starts with (see NewAgentProvider).
func (s *AppState) DefaultNewAgentProvider() string {
	return NewAgentProvider(s.Chat.Preferences.GetUntracked(), s.Providers.GetUntracked())
}

// NewAgentConfig is the configuration of a new agent of provider: the model, mode and thinking level last used with it, the provider's defaults where none was.
func (s *AppState) NewAgentConfig(provider string) protocol.AgentConfig {
	pref := s.Chat.Preferences.GetUntracked().ProviderPreferences[provider]
	return protocol.AgentConfig{Provider: provider, Model: pref.Model, Mode: pref.Mode, ThinkingOption: pref.ThinkingByModel[pref.Model]}
}

// projectPrefKeys are the keys a per-project preference of the folder at dir is stored under on the active host: the root of the known project holding it, then the folder itself, so every folder of a project shares the project's last choice and a folder not yet known as a project keeps its own.
func (s *AppState) projectPrefKeys(dir string) []string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	dir = filepath.Clean(dir)
	host := s.ActiveHostID.GetUntracked()
	root := ""
	for _, p := range s.Projects.GetUntracked() {
		pp := filepath.Clean(p.Path)
		if p.Path != "" && len(pp) > len(root) && (dir == pp || strings.HasPrefix(dir, strings.TrimSuffix(pp, string(filepath.Separator))+string(filepath.Separator))) {
			root = pp
		}
	}
	if root == "" || root == dir {
		return []string{hostDraftKey(host, dir)}
	}
	return []string{hostDraftKey(host, root), hostDraftKey(host, dir)}
}

// ProjectWorktreePreference reports whether the last workspace created for the project of folder dir got its own worktree; a project without one created yet starts without.
func (s *AppState) ProjectWorktreePreference(dir string) bool {
	stored := s.Chat.Preferences.GetUntracked().WorktreeByProject
	for _, k := range s.projectPrefKeys(dir) {
		if v, ok := stored[k]; ok {
			return v
		}
	}
	return false
}

// RememberProjectWorktree stores whether a workspace created for the project of folder dir got its own worktree, next to the create-agent preferences.
func (s *AppState) RememberProjectWorktree(dir string, worktree bool) {
	keys := s.projectPrefKeys(dir)
	if len(keys) == 0 {
		return
	}
	_ = s.Chat.Preferences.Update(func(p ComposerPreferences) ComposerPreferences {
		byProject := make(map[string]bool, len(p.WorktreeByProject)+len(keys))
		for k, v := range p.WorktreeByProject {
			byProject[k] = v
		}
		for _, k := range keys {
			byProject[k] = worktree
		}
		p.WorktreeByProject = byProject
		return p
	})
}

// EditQueuedMessage moves a queued message back into the agent's composer (Paseo composer/queue/actions.ts editQueuedMessage). Only the daemon can say it is still queued: a message already on its way stays sent.
func (s *AppState) EditQueuedMessage(agentID string, msg protocol.QueuedMessage) {
	cl := s.Client()
	if cl == nil {
		return
	}
	key := s.Chat.AgentDraftKey(agentID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		ag, err := cl.RemoveQueuedMessage(ctx, agentID, msg.ID)
		s.Scope.Post(func() {
			if err != nil {
				if s.Client() != cl {
					return
				}
				if strings.Contains(err.Error(), "queued message") && strings.Contains(err.Error(), "not found") {
					s.Toasts.Show(ui.ToastContent{Title: locales.QueueLeft(s.Scope), Action: locales.QueueCopyAsNew(s.Scope), OnAction: func() { s.Chat.recoverQueued(key, msg) }})
				} else {
					s.NotifyError(err.Error())
				}
				return
			}
			if s.Client() == cl {
				s.upsertAgent(ag)
			}
			s.Chat.recoverQueued(key, msg)
		})
	}()
}

// AttachPasted attaches the files a paste into the composer carries: images and files copied as data, files copied by URL, and text too large for the draft.
func (s *AppState) AttachPasted(p core.PasteEvent) {
	if s.attachLargePaste(p) {
		return
	}
	for _, f := range p.Files {
		if len(f.Data) == 0 {
			continue
		}
		s.AttachBytes(pastedFileName(f), f.MIME, f.Data)
	}
	for _, u := range p.URIs {
		if f, err := core.FileFromURL(u); err == nil && f.Path != "" {
			s.AttachLocalFile(f.Path)
		}
	}
}

// pastedFileName names a pasted file: its own name, else a unique one with the extension its type usually has.
func pastedFileName(f core.PastedFile) string {
	if f.Name != "" {
		return f.Name
	}
	ext := ".bin"
	if exts, _ := mime.ExtensionsByType(f.MIME); len(exts) > 0 {
		ext = exts[0]
	}
	// ExtensionsByType sorts its result, so a JPEG would get ".jfif" or ".jpe"; name the common image types as they are usually written.
	switch f.MIME {
	case "image/png":
		ext = ".png"
	case "image/jpeg":
		ext = ".jpg"
	}
	return "pasted-" + uuid.NewString()[:8] + ext
}

// AttachBytes uploads data into the workspace and queues it as a prompt attachment of the composer on screen.
func (s *AppState) AttachBytes(name, mimeType string, data []byte) {
	if ws := s.SelectedWorkspace(); ws != nil {
		s.attachBytesTo(s.Chat.ActiveDraftKey(), ws.Cwd, name, mimeType, data)
	}
}

// attachBytesTo uploads data into directory cwd and queues it as a prompt attachment of composer key.
func (s *AppState) attachBytesTo(key, cwd, name, mimeType string, data []byte) {
	cl := s.Client()
	if cl == nil || cwd == "" || name == "" {
		return
	}
	if len(data) > FileUploadMaxBytes {
		s.NotifyError(locales.ComposerAttachmentTooLarge(s.Scope, name, formatMegabytes(FileUploadMaxBytes)))
		return
	}
	if mimeType == "" {
		mimeType = mime.TypeByExtension(filepath.Ext(name))
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	go func() {
		relUpload := protocol.AttachmentUploadPath(name)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := cl.UploadFile(ctx, cwd, relUpload, mimeType, data); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		att := attachmentFor(name, mimeType, relUpload, data)
		s.Scope.Post(func() {
			// The upload belongs to the composer it was attached in, even if the user switched agents meanwhile.
			s.Chat.appendAttachment(key, att)
		})
	}()
}

// attachmentFor describes a file uploaded to relUpload as a prompt attachment; a small image also carries its bytes for the chat's preview.
func attachmentFor(name, mimeType, relUpload string, data []byte) protocol.AgentAttachment {
	attType := "uploaded_file"
	if strings.HasPrefix(mimeType, "image/") {
		attType = "image"
	}
	att := protocol.AgentAttachment{Type: attType, Name: name, MimeType: mimeType, Path: relUpload}
	if strings.HasPrefix(mimeType, "image/") && len(data) <= 512*1024 {
		att.Data = base64.StdEncoding.EncodeToString(data)
	}
	return att
}

// checkUploadSize reports a file too large to attach.
func (s *AppState) checkUploadSize(absPath string) bool {
	st, err := os.Stat(absPath)
	if err != nil {
		s.NotifyError(err.Error())
		return false
	}
	if st.Size() > FileUploadMaxBytes {
		s.NotifyError(locales.ComposerAttachmentTooLarge(s.Scope, filepath.Base(absPath), formatMegabytes(FileUploadMaxBytes)))
		return false
	}
	return true
}

func formatMegabytes(n int) string {
	return fmt.Sprintf("%d MB", n/(1024*1024))
}

func nonEmptyString(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
