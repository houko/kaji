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
	"github.com/yldm/kaji/internal/chatview"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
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
}

// ChatUXState holds the chat's per-agent composer drafts, the create-agent preferences and the chat display settings.
type ChatUXState struct {
	app *AppState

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

	pendingLink *core.Signal[*PromptLink]
	// suppressedPaste is a large paste attached as a file, whose text the composer's next edit must not insert.
	suppressedPaste string
	// removedAgentRefs are agents the user detached; their @agent mention does not attach them again while it stays in the draft.
	removedAgentRefs map[string]bool
	// remoteRefs are the agents of connected hosts the @ suggestions offer (see agent_refs.go).
	remoteRefs remoteAgentRefs

	store     *core.Persisted[map[string]ComposerDraftEntry]
	drafts    map[string]ComposerDraftEntry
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
		store:              core.NewPersisted(cx, "kaji.composerDrafts", map[string]ComposerDraftEntry{}, core.PersistOptions{}),
		Stash:              core.NewPersisted(cx, "kaji.promptStash", []PromptStashEntry(nil), core.PersistOptions{}),
		PendingReplacement: core.NewSignal[*DraftReplacement](cx, nil),
		pendingLink:        core.NewSignal[*PromptLink](cx, nil),
	}
	u.drafts = make(map[string]ComposerDraftEntry)
	u.removedAgentRefs = make(map[string]bool)
	for k, v := range core.Untracked(cx, u.store.Get) {
		if !v.empty() {
			u.drafts[k] = v
		}
	}
	if p := u.prefs(); p.Provider != "" {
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
			key = AgentDraftKey(s.SplitAgentID.Get())
		}
		text := s.SplitDraft.Get()
		atts := s.SplitAttachments.Get()
		if key != u.splitKey {
			u.splitKey = key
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

// prefs reads the create-agent preferences without tracking them. core.Persisted has no GetUntracked (https://github.com/nsgo-dev/nsgo/issues/2979).
func (u *ChatUXState) prefs() ComposerPreferences {
	return core.Untracked(u.app.Scope, u.Preferences.Get)
}

// draftKey names the composer on screen: the selected agent's, else the selected workspace's new-agent draft. It tracks the selection.
func (u *ChatUXState) draftKey() string {
	if id := u.app.SelectedAgentID.Get(); id != "" {
		return "agent:" + id
	}
	return "new:" + u.app.SelectedWorkspaceID.Get()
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
			snapshot := make(map[string]ComposerDraftEntry, len(u.drafts))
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

// AgentDraftKey is the key of an agent's composer.
func AgentDraftKey(agentID string) string { return "agent:" + agentID }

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
	pref := u.prefs().ProviderPreferences[provider]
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
		return ComposerPreferences{Provider: provider, ProviderPreferences: prefs}
	})
}

// RememberComposerSelection stores the composer's provider, model, mode and thinking level as the create-agent preferences while it composes a new agent; an existing agent's controls change that agent only.
func (s *AppState) RememberComposerSelection() {
	if s.SelectedAgentID.GetUntracked() != "" {
		return
	}
	s.Chat.remember(s.ComposerProvider.GetUntracked(), s.ComposerModel.GetUntracked(), s.ComposerMode.GetUntracked(), s.ComposerThinking.GetUntracked())
}

// dispatchPrompt sends text with attachments to the selected agent, or creates one with them; how says whether a new agent opens or starts in the background, and whether a running agent is steered (see composer_power.go). A send that fails puts the message back into the composer it came from, or offers to for a background start; restoreText false restores the attachments only, for prompts the app wrote itself.
func (s *AppState) dispatchPrompt(text string, attachments []protocol.AgentAttachment, restoreText bool, how sendMode) {
	if s.Client() == nil {
		s.NotifyError("Not connected to a daemon")
		return
	}
	key := s.Chat.ActiveDraftKey()
	wsID := s.SelectedWorkspaceID.GetUntracked()
	agentID := s.SelectedAgentID.GetUntracked()
	provider := s.ComposerProvider.GetUntracked()
	model := s.ComposerModel.GetUntracked()
	mode := s.ComposerMode.GetUntracked()
	thinking := s.ComposerThinking.GetUntracked()
	options := s.ComposerOptions.GetUntracked()
	fail := func(err error) {
		s.Scope.Post(func() {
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
				WorkspaceID: wsID,
				Config: protocol.AgentConfig{
					Provider:        provider,
					Model:           model,
					Mode:            mode,
					ThinkingOption:  thinking,
					ProviderOptions: options,
				},
				Prompt:         text,
				Attachments:    attachments,
				IdempotencyKey: newIdempotencyKey(protocol.CreationKindAgent),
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
		s.sendAgentMessage(agentID, text, attachments, fail)
	}()
}

// sendAgentMessage sends text with attachments to agentID, which queues it while it runs; fail gets the error of a send that did not arrive. It runs off the UI thread.
func (s *AppState) sendAgentMessage(agentID, text string, attachments []protocol.AgentAttachment, fail func(error)) {
	sendReq := protocol.SendAgentMessageRequest{
		AgentID:         agentID,
		Text:            text,
		Attachments:     attachments,
		ClientMessageID: newClientMessageID(),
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
	s.Chat.dropDraft(AgentDraftKey(agentID))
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
	if p := s.Chat.prefs(); p.Provider != "" {
		s.ComposerProvider.Set(p.Provider)
		s.Chat.applyProviderPreference(p.Provider)
	}
}

// EditQueuedMessage moves a queued message back into the agent's composer (Paseo composer/queue/actions.ts editQueuedMessage). Only the daemon can say it is still queued: a message already on its way stays sent.
func (s *AppState) EditQueuedMessage(agentID string, msg protocol.QueuedMessage) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		ag, err := cl.RemoveQueuedMessage(ctx, agentID, msg.ID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(locales.QueueAlreadySending(s.Scope))
				return
			}
			s.upsertAgent(ag)
			s.Chat.RestoreDraft(AgentDraftKey(agentID), msg.Text, msg.Attachments)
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
		attType := "uploaded_file"
		if strings.HasPrefix(mimeType, "image/") {
			attType = "image"
		}
		att := protocol.AgentAttachment{Type: attType, Name: name, MimeType: mimeType, Path: relUpload}
		if strings.HasPrefix(mimeType, "image/") && len(data) <= 512*1024 {
			att.Data = base64.StdEncoding.EncodeToString(data)
		}
		s.Scope.Post(func() {
			// The upload belongs to the composer it was attached in, even if the user switched agents meanwhile.
			s.Chat.appendAttachment(key, att)
		})
	}()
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
