package state

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// FileUploadMaxBytes is the largest file the app uploads as a prompt attachment (Paseo attachments/upload-limit.ts).
const FileUploadMaxBytes = 50 * 1024 * 1024

// draftPersistDelay batches composer keystrokes into one storage write.
const draftPersistDelay = 400 * time.Millisecond

// ComposerDraftEntry is one composer's unsent text and attachments.
type ComposerDraftEntry struct {
	Text        string                       `json:"text,omitempty"`
	Attachments []protocol.SessionAttachment `json:"attachments,omitempty"`
}

func (e ComposerDraftEntry) empty() bool {
	return e.Text == "" && len(e.Attachments) == 0
}

type ComposerPreferences = protocol.SessionPreferences

// ChatUXState holds the chat's per-session composer drafts, the create-session preferences and the chat display settings.
type ChatUXState struct {
	queueMoving *core.Signal[map[string]bool]
	recovered   *core.Persisted[map[string][]ComposerDraftEntry]
	// QueueJoined is the chat pane (ChatPaneMain or ChatPaneSplit) whose draft a queued message was just taken into for editing; its composer takes the focus and clears it.
	QueueJoined *core.Signal[string]
	Disclosure  *core.Signal[map[string]bool]
	app         *AppState

	// Display is the chat display (chatview.Display): full, collapseToolCalls or collapseTurns.
	Display *core.Persisted[string]
	// Width is how wide a conversation and its composer grow, one of the ChatWidth values.
	Width *core.Persisted[string]
	// OutlineEnabled shows the prompt outline rail beside the conversation.
	OutlineEnabled *core.Persisted[bool]
	// Preferences are the create-session preferences.
	Preferences      *core.Signal[ComposerPreferences]
	confirmed        ComposerPreferences
	pending          []protocol.SessionPreferenceChange
	preferenceClient *client.Client
	// Stash holds composer content set aside with composer.stash, newest first (see composer_power.go).
	Stash *core.Persisted[[]PromptStashEntry]
	// Read is how far the user has read each conversation.
	Read *ReadMarks
	// PendingReplacement is content waiting for the user to confirm it replaces a composer's draft.
	PendingReplacement *core.Signal[*DraftReplacement]
	// edits are the sent messages being changed, by the composer they are changed in.
	edits *core.Persisted[map[string]MessageEdit]
	// PendingResend is a message waiting for the user to confirm that it replaces an earlier one.
	PendingResend *core.Signal[*MessageResend]
	// resending names the composers whose session goes back to an earlier message now.
	resending map[string]bool
	// ConfigOpen shows the main composer's session configuration menu: provider, model, mode, thinking, the provider's options and profile (session.config).
	ConfigOpen *core.Signal[bool]

	pendingLink *core.Signal[*PromptLink]
	// uploads are the files on their way into a draft, which its message waits for.
	uploads *core.Signal[[]ComposerUpload]
	// suppressedPaste is a large paste attached as a file, whose text the composer's next edit must not insert.
	suppressedPaste string
	// removedSessionRefs are sessions the user detached; their @session mention does not attach them again while it stays in the draft.
	removedSessionRefs map[string]bool
	// remoteRefs are the sessions of connected hosts the @ suggestions offer (see session_refs.go).
	remoteRefs remoteSessionRefs

	// store is shared by the windows of the app, each of which has its own ChatUXState: drafts are what this one changed since it last wrote, and unsaved the keys of those, which drafts lacks for one that is empty now (see kept).
	store   *core.Persisted[map[string]ComposerDraftEntry]
	drafts  map[string]ComposerDraftEntry
	unsaved map[string]bool
	// legacy holds drafts stored before drafts were kept per host, by their unscoped key; the first host that shows that composer claims one (see claimLegacy).
	legacy    map[string]ComposerDraftEntry
	activeKey string
	// splitKey is the key of the split pane's composer, "" while the split shows no session.
	splitKey       string
	persistPending bool
}

func newChatUXState(cx *core.Scope, s *AppState) *ChatUXState {
	u := &ChatUXState{
		app:                s,
		Display:            core.NewPersisted(cx, "kaji.chatDisplay", string(chatview.DisplayCollapseTurns), core.PersistOptions{}),
		Width:              core.NewPersisted(cx, "kaji.chatWidth", ChatWidthStandard, core.PersistOptions{}),
		OutlineEnabled:     core.NewPersisted(cx, "kaji.chatOutline", true, core.PersistOptions{}),
		Preferences:        core.NewSignalFunc(cx, ComposerPreferences{}, nil),
		queueMoving:        core.NewSignalFunc(cx, map[string]bool{}, nil),
		recovered:          core.NewPersisted(cx, "kaji.queue.recovered", map[string][]ComposerDraftEntry{}, core.PersistOptions{}),
		QueueJoined:        core.NewSignal(cx, ""),
		Disclosure:         core.NewSignalFunc(cx, map[string]bool{}, nil),
		store:              core.NewPersisted(cx, "kaji.composerDrafts", map[string]ComposerDraftEntry{}, core.PersistOptions{}),
		Read:               newReadMarks(cx, s),
		Stash:              core.NewPersisted(cx, "kaji.promptStash", []PromptStashEntry(nil), core.PersistOptions{}),
		PendingReplacement: core.NewSignal[*DraftReplacement](cx, nil),
		edits:              core.NewPersisted(cx, "kaji.messageEdits", map[string]MessageEdit{}, core.PersistOptions{}),
		PendingResend:      core.NewSignal[*MessageResend](cx, nil),
		resending:          make(map[string]bool),
		ConfigOpen:         core.NewSignal(cx, false),
		pendingLink:        core.NewSignal[*PromptLink](cx, nil),
		uploads:            core.NewSignalFunc(cx, []ComposerUpload(nil), nil),
	}
	u.drafts = make(map[string]ComposerDraftEntry)
	u.unsaved = make(map[string]bool)
	u.legacy = make(map[string]ComposerDraftEntry)
	u.removedSessionRefs = make(map[string]bool)
	for k, v := range core.Untracked(cx, u.store.Get) {
		if !v.empty() && isLegacyDraftKey(k) {
			u.legacy[k] = v
		}
	}
	// Each session, and each workspace's new-session draft, keeps its own text and attachments: switching swaps the composer's content, and every edit is stored under the composer it was made in.
	cx.Effect(func() {
		key := u.draftKey()
		text := s.ComposerDraft.Get()
		atts := s.PendingAttachments.Get()
		if key != u.activeKey {
			u.activeKey = key
			u.claimLegacy(key)
			e := u.kept(key)
			s.ComposerDraft.Set(e.Text)
			if len(e.Attachments) > 0 || len(atts) > 0 {
				var nextAtts []protocol.SessionAttachment
				if len(e.Attachments) > 0 {
					nextAtts = append([]protocol.SessionAttachment(nil), e.Attachments...)
				}
				s.PendingAttachments.Set(nextAtts)
			}
			return
		}
		u.put(key, ComposerDraftEntry{Text: text, Attachments: atts})
	})
	// The split pane's composer keeps the draft of the session it shows in the same store, so a session's draft follows it between the main view and the split.
	cx.Effect(func() {
		key := ""
		if s.SplitPane.Get() == PaneSessionChat && s.SplitSessionID.Get() != "" {
			key = hostDraftKey(s.ActiveHostID.Get(), "session:"+s.SplitSessionID.Get())
		}
		text := s.SplitDraft.Get()
		atts := s.SplitAttachments.Get()
		if key != u.splitKey {
			u.splitKey = key
			if key != "" {
				u.claimLegacy(key)
			}
			e := u.kept(key)
			s.SplitDraft.Set(e.Text)
			s.SplitAttachments.Set(append([]protocol.SessionAttachment(nil), e.Attachments...))
			return
		}
		if key != "" {
			u.put(key, ComposerDraftEntry{Text: text, Attachments: atts})
		}
	})
	return u
}

// live returns the signals a composer on screen edits key's draft in: the main composer's, the split composer's, or nil for a stored draft.
func (u *ChatUXState) live(key string) (*core.Signal[string], *core.Signal[[]protocol.SessionAttachment]) {
	switch {
	case key == u.activeKey:
		return u.app.ComposerDraft, u.app.PendingAttachments
	case key != "" && key == u.splitKey:
		return u.app.SplitDraft, u.app.SplitAttachments
	}
	return nil, nil
}

// draftKey names the composer on screen: the selected session's, else the selected workspace's new-session draft, on the active host. It tracks the selection and the host.
func (u *ChatUXState) draftKey() string {
	host := u.app.ActiveHostID.Get()
	if id := u.app.SelectedSessionID.Get(); id != "" {
		return host + "/session:" + id
	}
	return host + "/new:" + u.app.SelectedWorkspaceID.Get()
}

// hostDraftKey scopes a composer key to the host its session or workspace lives on, as Alma keeps drafts per computer: sessions and workspaces of two hosts never share a draft.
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
	return strings.HasPrefix(key, "session:") || strings.HasPrefix(key, "new:")
}

// claimLegacy moves a draft stored before drafts were kept per host to key. Session and workspace IDs are unique, so the first host that shows the composer is the one it was written on; drafts no host claims stay stored as they were.
func (u *ChatUXState) claimLegacy(key string) {
	legacyKey := unscopedDraftKey(key)
	e, ok := u.legacy[legacyKey]
	if !ok {
		return
	}
	delete(u.legacy, legacyKey)
	if _, still := u.store.GetUntracked()[legacyKey]; !still {
		// Another window claimed it.
		return
	}
	if u.kept(key).empty() {
		u.drafts[key] = e
		u.schedulePersist(key)
	}
	u.schedulePersist(legacyKey)
}

// kept is the draft a composer that is not on screen in this window has: the one written here when that is not stored yet, else the stored one, which another window may have changed.
func (u *ChatUXState) kept(key string) ComposerDraftEntry {
	if u.unsaved[key] {
		return u.drafts[key]
	}
	return u.store.GetUntracked()[key]
}

func (u *ChatUXState) put(key string, e ComposerDraftEntry) {
	// A composer that only shows its draft writes nothing, which could bring back one that another window sent meanwhile.
	if cur := u.kept(key); cur.Text == e.Text && slices.Equal(cur.Attachments, e.Attachments) {
		return
	}
	if e.empty() {
		delete(u.drafts, key)
	} else {
		u.drafts[key] = ComposerDraftEntry{Text: e.Text, Attachments: append([]protocol.SessionAttachment(nil), e.Attachments...)}
	}
	u.schedulePersist(key)
}

func (u *ChatUXState) schedulePersist(key string) {
	u.unsaved[key] = true
	if u.persistPending {
		return
	}
	u.persistPending = true
	time.AfterFunc(draftPersistDelay, func() {
		u.app.Scope.Post(func() {
			u.persistPending = false
			if err := u.store.Update(func(stored map[string]ComposerDraftEntry) map[string]ComposerDraftEntry {
				return withChanges(stored, u.drafts, u.unsaved)
			}); err == nil {
				clear(u.drafts)
				clear(u.unsaved)
			}
		})
	})
}

// withChanges is stored with the entries of the changed keys as they are in mine, or without them where mine has none.
func withChanges[V any](stored, mine map[string]V, changed map[string]bool) map[string]V {
	next := make(map[string]V, len(stored)+len(changed))
	maps.Copy(next, stored)
	for k := range changed {
		if v, ok := mine[k]; ok {
			next[k] = v
		} else {
			delete(next, k)
		}
	}
	return next
}

// Draft returns the stored draft of a composer key, the live one for a composer on screen.
func (u *ChatUXState) Draft(key string) ComposerDraftEntry {
	if text, atts := u.live(key); text != nil {
		return ComposerDraftEntry{Text: text.GetUntracked(), Attachments: atts.GetUntracked()}
	}
	return u.kept(key)
}

// ActiveDraftKey is the key of the composer on screen.
func (u *ChatUXState) ActiveDraftKey() string { return u.activeKey }

// SessionDraftKey is the key of a session's composer on the active host.
func (u *ChatUXState) SessionDraftKey(sessionID string) string {
	return hostDraftKey(u.app.ActiveHostID.GetUntracked(), "session:"+sessionID)
}

// NewSessionDraftKey is the key of a workspace's new-session composer on the active host.
func (u *ChatUXState) NewSessionDraftKey(workspaceID string) string {
	return hostDraftKey(u.app.ActiveHostID.GetUntracked(), "new:"+workspaceID)
}

// RestoreDraft puts a message that did not reach its session, or was withdrawn to be edited, back into the composer it was sent from, ahead of anything typed there since, so nothing is lost.
func (u *ChatUXState) RestoreDraft(key, text string, atts []protocol.SessionAttachment) {
	cur := u.Draft(key)
	next := ComposerDraftEntry{Text: text}
	if strings.TrimSpace(cur.Text) != "" {
		if strings.TrimSpace(text) == "" {
			next.Text = cur.Text
		} else {
			next.Text = text + "\n\n" + cur.Text
		}
	}
	next.Attachments = append([]protocol.SessionAttachment(nil), atts...)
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
func (u *ChatUXState) appendAttachment(key string, att protocol.SessionAttachment) {
	if _, atts := u.live(key); atts != nil {
		atts.Set(append(append([]protocol.SessionAttachment(nil), atts.GetUntracked()...), att))
		return
	}
	e := u.kept(key)
	e.Attachments = append(append([]protocol.SessionAttachment(nil), e.Attachments...), att)
	u.put(key, e)
}

// ComposerUpload is a file on its way into the workspace for a composer's draft, or one that did not arrive and waits to be sent again or removed.
type ComposerUpload struct {
	ID   string
	Name string
	// Preview is a picture's bytes, nil for other files and for one still read from the disk.
	Preview []byte
	// Error says why the file did not arrive, "" while it is on its way.
	Error string
	key   string
	// again uploads the file once more.
	again func()
}

// Uploads are the files that have not arrived in the draft of the composer on screen (tracked).
func (u *ChatUXState) Uploads() []ComposerUpload {
	all := u.uploads.Get()
	if len(all) == 0 {
		return nil
	}
	return u.filterUploads(all, u.draftKey())
}

// SessionUploads are the files that have not arrived in the draft of a session's composer (tracked).
func (u *ChatUXState) SessionUploads(sessionID string) []ComposerUpload {
	all := u.uploads.Get()
	if len(all) == 0 {
		return nil
	}
	return u.filterUploads(all, hostDraftKey(u.app.ActiveHostID.Get(), "session:"+sessionID))
}

func (u *ChatUXState) filterUploads(all []ComposerUpload, key string) []ComposerUpload {
	var out []ComposerUpload
	for i := range all {
		if all[i].key == key {
			out = append(out, all[i])
		}
	}
	return out
}

// CancelUpload takes back a file that has not arrived in a draft. It reports whether there was one.
func (u *ChatUXState) CancelUpload(id string) bool {
	cur := u.uploads.GetUntracked()
	next := slices.DeleteFunc(slices.Clone(cur), func(up ComposerUpload) bool { return up.ID == id })
	if len(next) == len(cur) {
		return false
	}
	u.uploads.Set(next)
	return true
}

// RetryUpload sends a file that did not arrive once more.
func (u *ChatUXState) RetryUpload(id string) {
	if up, ok := u.upload(id); ok && up.Error != "" {
		up.again()
	}
}

func (u *ChatUXState) upload(id string) (ComposerUpload, bool) {
	list := u.uploads.GetUntracked()
	if i := slices.IndexFunc(list, func(up ComposerUpload) bool { return up.ID == id }); i >= 0 {
		return list[i], true
	}
	return ComposerUpload{}, false
}

// putUpload adds up, or changes it where it stands.
func (u *ChatUXState) putUpload(up ComposerUpload) {
	next := slices.Clone(u.uploads.GetUntracked())
	if i := slices.IndexFunc(next, func(o ComposerUpload) bool { return o.ID == up.ID }); i >= 0 {
		next[i] = up
	} else {
		next = append(next, up)
	}
	u.uploads.Set(next)
}

// waitsForUpload reports whether a file has not arrived in draft key, and says so: a message sent now would go without it. One that failed holds the message back until the user sends it again or removes it.
func (u *ChatUXState) waitsForUpload(key string) bool {
	waits := false
	for _, up := range u.uploads.GetUntracked() {
		if up.key != key {
			continue
		}
		if up.Error != "" {
			u.app.NotifyError(locales.ComposerAttachmentMissing(u.app.Scope, up.Name))
			return true
		}
		waits = true
	}
	if waits {
		u.app.NotifyInfo(locales.ComposerAttachmentUploading(u.app.Scope))
	}
	return waits
}

// dropDraft forgets a composer that is gone, as an archived session's.
func (u *ChatUXState) dropDraft(key string) {
	u.setEdit(key, nil)
	u.put(key, ComposerDraftEntry{})
	cur := u.uploads.GetUntracked()
	if len(cur) == 0 {
		return
	}
	next := slices.DeleteFunc(slices.Clone(cur), func(up ComposerUpload) bool { return up.key == key })
	if len(next) != len(cur) {
		u.uploads.Set(next)
	}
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

// remember stores a selection as the create-session preferences.
func (u *ChatUXState) remember(provider, model, mode, thinking string) {
	if provider == "" {
		return
	}
	change := protocol.SessionPreferenceChange{Provider: provider, Mode: mode, Thinking: thinking}
	if model != "" {
		change.Model = &model
	}
	u.changePreferences(change)
}

// RememberComposerSelection stores the composer's provider, model, mode and thinking level as the create-session preferences while it composes a new session; an existing session's controls change that session only.
func (s *AppState) RememberComposerSelection() {
	if s.SelectedSessionID.GetUntracked() != "" {
		return
	}
	s.Chat.remember(s.ComposerProvider.GetUntracked(), s.ComposerModel.GetUntracked(), s.ComposerMode.GetUntracked(), s.ComposerThinking.GetUntracked())
}

// dispatchPrompt sends text with attachments to the selected session, or creates one with them; how says whether a new session opens or starts in the background, and whether a running session is steered (see composer_power.go). A send that fails puts the message back into the composer it came from, or offers to for a background start; restoreText false restores the attachments only, for prompts the app wrote itself. A message written while the host is disconnected, or whose send was cut off by a dropped connection, waits in the host's outbox under the same ID until the host connects again.
func (s *AppState) dispatchPrompt(text string, attachments []protocol.SessionAttachment, restoreText bool, how sendMode) {
	key := s.Chat.ActiveDraftKey()
	host := s.ActiveHostID.GetUntracked()
	wsID := s.SelectedWorkspaceID.GetUntracked()
	sessionID := s.SelectedSessionID.GetUntracked()
	if how == sendToNew {
		if a := s.sessionUntracked(sessionID); a != nil {
			s.composeLike(*a)
		}
		sessionID = ""
		key = s.Chat.NewSessionDraftKey(wsID)
	}
	provider := s.ComposerProvider.GetUntracked()
	model := s.ComposerModel.GetUntracked()
	mode := s.ComposerMode.GetUntracked()
	thinking := s.ComposerThinking.GetUntracked()
	options := s.ComposerOptions.GetUntracked()
	config := protocol.SessionConfig{
		Provider:        provider,
		Model:           model,
		Mode:            mode,
		ThinkingOption:  thinking,
		ProviderOptions: options,
	}
	// One ID per message, made before the first attempt, so the outbox resends it as the same message.
	messageID := newClientMessageID()
	if sessionID == "" {
		messageID = newIdempotencyKey(protocol.CreationKindSession)
		config.Rules = s.taskRules(s.projectForTask(wsID, ""))
		config.ProfileID = s.SelectedProfileID.GetUntracked()
	}
	outboxEntry := func() OutboxEntry {
		e := OutboxEntry{ID: messageID, SessionID: sessionID, Text: text, Attachments: attachments}
		if sessionID == "" {
			cfg := config
			e.WorkspaceID, e.Config = wsID, &cfg
		}
		return e
	}
	if s.Client() == nil {
		if sessionID == "" && wsID == "" {
			s.NotifyError(locales.DaemonNotConnected(s.Scope))
			return
		}
		s.Outbox.Enqueue(host, outboxEntry())
		return
	}
	// A message to a session that still has messages waiting goes out behind them, so the session gets them in the order they were written.
	if sessionID != "" && how != sendSteer && s.Outbox.waitingFor(host, sessionID) {
		s.Outbox.Enqueue(host, outboxEntry())
		return
	}
	fail := func(err error) {
		s.Scope.Post(func() {
			if outboxRetryable(err) {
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
		if sessionID == "" {
			createReq := protocol.CreateSessionRequest{
				WorkspaceID:    wsID,
				Config:         config,
				Prompt:         text,
				Attachments:    attachments,
				IdempotencyKey: messageID,
			}
			var ag protocol.SessionSnapshot
			err := s.callAcrossReconnect(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				var err error
				ag, err = createSession(ctx, cl, createReq)
				return err
			})
			if err != nil {
				fail(err)
				return
			}
			s.Scope.Post(func() {
				if s.ActiveHostID.GetUntracked() != host {
					return
				}
				s.Chat.remember(provider, model, mode, thinking)
				s.upsertSession(ag)
				// The new session opens where its draft was. A conversation opened meanwhile stays.
				open := s.SelectedSessionID.GetUntracked()
				if how == sendBackground || s.SelectedWorkspaceID.GetUntracked() != wsID || open != "" && open != ag.ID {
					s.notifyBackgroundStart(ag)
					return
				}
				s.SelectSession(ag.ID)
			})
			return
		}
		if how == sendSteer {
			s.steerPrompt(sessionID, text, messageID, fail)
			return
		}
		s.sendSessionMessage(sessionID, text, attachments, messageID, fail)
	}()
}

// sendSessionMessage sends text with attachments to sessionID, which queues it while it runs; fail gets the error of a send that did not arrive. It runs off the UI thread.
func (s *AppState) sendSessionMessage(sessionID, text string, attachments []protocol.SessionAttachment, messageID string, fail func(error)) {
	sendReq := protocol.SendSessionMessageRequest{
		SessionID:       sessionID,
		Text:            text,
		Attachments:     attachments,
		ClientMessageID: messageID,
	}
	var ag protocol.SessionSnapshot
	err := s.callAcrossReconnect(30*time.Second, func(ctx context.Context, cl *client.Client) error {
		var err error
		ag, err = cl.SendMessage(ctx, sendReq)
		return err
	})
	if err != nil {
		fail(err)
		return
	}
	s.Scope.Post(func() { s.upsertSession(ag) })
}

// ArchiveSession archives a session (Paseo /exit) and moves the selection to another session of its workspace, else to a new-session draft.
func (s *AppState) ArchiveSession(sessionID string) {
	cl := s.Client()
	if cl == nil || sessionID == "" {
		return
	}
	var target protocol.SessionSnapshot
	for _, a := range s.Sessions.GetUntracked() {
		if a.ID == sessionID {
			target = a
			break
		}
	}
	if s.SelectedSessionID.GetUntracked() == sessionID {
		next := ""
		for _, a := range s.Sessions.GetUntracked() {
			if a.ID != sessionID && a.WorkspaceID == target.WorkspaceID && !a.Archived && a.ParentSessionID == "" {
				next = a.ID
				break
			}
		}
		if next != "" {
			s.SelectSession(next)
		} else {
			s.SelectedSessionID.Set("")
		}
	}
	draft, read := s.Chat.SessionDraftKey(sessionID), s.Chat.Read.key(sessionID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.ArchiveSession(ctx, sessionID, true)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.Chat.dropDraft(draft)
			s.Chat.Read.forget(read)
			s.upsertSession(snap)
			s.NotifyInfo(locales.SessionArchivedToast(s.Scope, nonEmptyString(snap.Title, target.Title)))
		})
	}()
}

// ReplaceSessionWithDraft archives a session and opens a fresh new-session draft with its provider, model, mode and thinking level (Paseo /clear and buildDraftAgentSetup).
func (s *AppState) ReplaceSessionWithDraft(sessionID string) {
	var ag *protocol.SessionSnapshot
	for _, a := range s.Sessions.GetUntracked() {
		if a.ID == sessionID {
			cp := a
			ag = &cp
			break
		}
	}
	if ag == nil {
		return
	}
	s.SelectedSessionID.Set("")
	s.ArchiveSession(sessionID)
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
	if slices.ContainsFunc(s.Profiles.GetUntracked(), func(p protocol.SessionProfile) bool { return p.ID == ag.ProfileID }) {
		s.SelectedProfileID.Set(ag.ProfileID)
	}
}

// composeLike sets the composer up as session a is, also where a leaves the choice to its provider. What the composer last held can be another session's.
func (s *AppState) composeLike(a protocol.SessionSnapshot) {
	profile := ""
	if slices.ContainsFunc(s.Profiles.GetUntracked(), func(p protocol.SessionProfile) bool { return p.ID == a.ProfileID }) {
		profile = a.ProfileID
	}
	s.Scope.Batch(func() {
		s.ComposerProvider.Set(a.Provider)
		s.ComposerModel.Set(a.Model)
		s.ComposerMode.Set(a.Mode)
		s.ComposerThinking.Set(a.ThinkingOption)
		s.ComposerOptions.Set(a.ProviderOptions)
		s.SelectedProfileID.Set(profile)
	})
}

// StartNewSessionDraft opens the selected workspace's new-session draft with the create-session preferences.
func (s *AppState) StartNewSessionDraft() {
	s.SelectedSessionID.Set("")
	s.SelectedProfileID.Set("")
	if p := s.Chat.Preferences.GetUntracked(); p.Provider != "" {
		s.ComposerProvider.Set(p.Provider)
		s.Chat.applyProviderPreference(p.Provider)
	}
}

// NewSessionProvider is the provider a new session starts with: the create-session preference while the host offers it ready, else the host's first ready provider other than the demo, else the demo. Before the host has listed its providers the preference stands.
func NewSessionProvider(prefs ComposerPreferences, providers []protocol.ProviderSnapshotEntry) string {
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

// DefaultNewSessionProvider is the provider a new workspace's session starts with (see NewSessionProvider).
func (s *AppState) DefaultNewSessionProvider() string {
	return NewSessionProvider(s.Chat.Preferences.GetUntracked(), s.Providers.GetUntracked())
}

// NewSessionConfig is the configuration of a new session of provider: the model, mode and thinking level last used with it, the provider's defaults where none was.
func (s *AppState) NewSessionConfig(provider string) protocol.SessionConfig {
	pref := s.Chat.Preferences.GetUntracked().ProviderPreferences[provider]
	return protocol.SessionConfig{Provider: provider, Model: pref.Model, Mode: pref.Mode, ThinkingOption: pref.ThinkingByModel[pref.Model]}
}

// projectPrefKeys are the keys a per-project preference of the folder at dir is stored under on the active host: the root of the known project holding it, then the folder itself, so every folder of a project shares the project's last choice and a folder not yet known as a project keeps its own.
func (s *AppState) projectPrefKeys(dir string) []string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	dir = filepath.Clean(dir)
	root := ""
	for _, p := range s.Projects.GetUntracked() {
		pp := filepath.Clean(p.Path)
		if p.Path != "" && len(pp) > len(root) && (dir == pp || strings.HasPrefix(dir, strings.TrimSuffix(pp, string(filepath.Separator))+string(filepath.Separator))) {
			root = pp
		}
	}
	if root == "" || root == dir {
		return []string{dir}
	}
	return []string{root, dir}
}

// ProjectWorktreePreference reports whether the last workspace created for the project of folder dir got its own worktree; a project without one created yet starts without, and so does one outside Git, where the daemon refuses a worktree and some screens hide the switch.
func (s *AppState) ProjectWorktreePreference(dir string) bool {
	if slices.ContainsFunc(s.Projects.GetUntracked(), func(p protocol.Project) bool {
		return !p.IsGitRepo && filepath.Clean(p.Path) == filepath.Clean(dir)
	}) {
		return false
	}
	stored := s.Chat.Preferences.GetUntracked().WorktreeByProject
	for _, k := range s.projectPrefKeys(dir) {
		if v, ok := stored[k]; ok {
			return v
		}
	}
	return false
}

// RememberProjectWorktree stores whether a workspace created for the project of folder dir got its own worktree, next to the create-session preferences.
func (s *AppState) RememberProjectWorktree(dir string, worktree bool) {
	keys := s.projectPrefKeys(dir)
	if len(keys) == 0 {
		return
	}
	choices := make(map[string]bool, len(keys))
	for _, key := range keys {
		choices[key] = worktree
	}
	s.Chat.changePreferences(protocol.SessionPreferenceChange{WorktreeByProject: choices})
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
	s.uploadAttachment(key, cwd, name, mimeType, data, "")
}

// uploadAttachment is attachBytesTo; local, when set, is the file to read data from.
func (s *AppState) uploadAttachment(key, cwd, name, mimeType string, data []byte, local string) {
	if cwd == "" || name == "" {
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
	up := ComposerUpload{ID: uuid.NewString(), Name: name, key: key}
	if strings.HasPrefix(mimeType, "image/") && len(data) > 0 {
		up.Preview = data
	}
	up.again = func() {
		up.Error = ""
		cl := s.Client()
		if cl == nil {
			up.Error = locales.DaemonNotConnected(s.Scope)
			s.NotifyError(up.Error)
			s.Chat.putUpload(up)
			return
		}
		s.Chat.putUpload(up)
		go func() {
			relUpload := protocol.AttachmentUploadPath(name)
			var err error
			sent := data
			if local != "" {
				sent, err = os.ReadFile(local)
			}
			if err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				err = cl.UploadFile(ctx, cwd, relUpload, mimeType, sent)
			}
			att := attachmentFor(name, mimeType, relUpload, sent)
			s.Scope.Post(func() {
				if _, ok := s.Chat.upload(up.ID); !ok {
					return
				}
				if err != nil {
					up.Error = err.Error()
					s.NotifyError(locales.ComposerAttachmentFailed(s.Scope, name, up.Error))
					s.Chat.putUpload(up)
					return
				}
				s.Chat.CancelUpload(up.ID)
				// The upload belongs to the composer it was attached in, even if the user switched sessions meanwhile.
				s.Chat.appendAttachment(key, att)
			})
		}()
	}
	up.again()
}

// attachmentFor describes a file uploaded to relUpload as a prompt attachment; a small image also carries its bytes for the chat's preview.
func attachmentFor(name, mimeType, relUpload string, data []byte) protocol.SessionAttachment {
	attType := "uploaded_file"
	if strings.HasPrefix(mimeType, "image/") {
		attType = "image"
	}
	att := protocol.SessionAttachment{Type: attType, Name: name, MimeType: mimeType, Path: relUpload}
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
