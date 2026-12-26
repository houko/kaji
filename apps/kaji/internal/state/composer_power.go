package state

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Composer power tools ported from T3 Code: the prompt stash (promptStashStore.ts, useComposerStash.ts), the alternate sends (composer-logic.ts composer.sendBackground, composer.sendAndNewThread, composer.sendAlternate), large pastes (docs/user/composer.md "Limits and large pastes"), cited response excerpts (AssistantSelectionToolbar.tsx) and session references (ThreadLinkPicker.tsx).

const (
	// PromptStashMax is how many prompts the stash holds; a full stash refuses another rather than drop one (T3 Code MAX_STASH_ENTRIES).
	PromptStashMax = 100
	// LargePasteBytes is the size from which a pasted text becomes a file attachment instead of draft text.
	LargePasteBytes = 32 * 1024
	// ComposerMessageMaxChars is the message length past which a paste also becomes a file attachment.
	ComposerMessageMaxChars = 120_000
)

// PromptStashEntry is composer content set aside with composer.stash.
type PromptStashEntry struct {
	ID          string                       `json:"id"`
	CreatedAt   time.Time                    `json:"createdAt"`
	Text        string                       `json:"text,omitempty"`
	Attachments []protocol.SessionAttachment `json:"attachments,omitempty"`
}

// DraftReplacement is content waiting for the user to confirm it replaces the non-empty draft of the composer Key, from a stash entry (StashID) or a prompt link.
type DraftReplacement struct {
	Key     string
	Entry   ComposerDraftEntry
	StashID string
}

type sendMode int

const (
	// sendForeground sends to the session on screen, or creates one and opens it.
	sendForeground sendMode = iota
	// sendBackground creates and starts a session while the composer stays on a fresh new-session draft.
	sendBackground
	// sendAndNew sends to the session on screen, then opens a new-session draft.
	sendAndNew
	// sendToNew creates a session beside the one on screen, set up like it, and opens it.
	sendToNew
	// sendSteer joins the running turn instead of queuing behind it.
	sendSteer
)

func uiWarning(msg string) ui.ToastContent {
	return ui.ToastContent{Title: msg, Type: ui.ToastWarning}
}

// --- Prompt stash ---

// StashEntries returns the stashed prompts, newest first (tracked).
func (u *ChatUXState) StashEntries() []PromptStashEntry { return u.Stash.Get() }

func (u *ChatUXState) stashUntracked() []PromptStashEntry {
	return core.Untracked(u.app.Scope, u.Stash.Get)
}

// StashComposer moves the composer's text and attachments into the stash and clears the composer. It reports whether anything was stashed.
func (u *ChatUXState) StashComposer() bool {
	return u.stash(u.activeKey, u.app.ComposerDraft, u.app.PendingAttachments)
}

// StashSplitComposer sets the split composer's content aside, as StashComposer does the main composer's.
func (u *ChatUXState) StashSplitComposer() bool {
	return u.stash(u.splitKey, u.app.SplitDraft, u.app.SplitAttachments)
}

func (u *ChatUXState) stash(key string, draft *core.Signal[string], attachments *core.Signal[[]protocol.SessionAttachment]) bool {
	s := u.app
	text := draft.GetUntracked()
	atts := attachments.GetUntracked()
	// A file on its way would come into the emptied composer instead of the stash.
	if strings.TrimSpace(text) == "" && len(atts) == 0 || u.waitsForUpload(key) {
		return false
	}
	entries := u.stashUntracked()
	if len(entries) >= PromptStashMax {
		s.NotifyError(locales.ComposerStashFull(s.Scope, strconv.Itoa(PromptStashMax)))
		return false
	}
	e := PromptStashEntry{ID: uuid.NewString(), CreatedAt: time.Now().UTC(), Text: text, Attachments: append([]protocol.SessionAttachment(nil), atts...)}
	if err := u.Stash.Set(append([]PromptStashEntry{e}, entries...)); err != nil {
		// A stash that was not written must not take the composer's content.
		s.NotifyError(err.Error())
		return false
	}
	draft.Set("")
	attachments.Set(nil)
	u.endEdit(key)
	return true
}

// RestoreStash puts a stashed prompt into the composer on screen and takes it out of the stash, asking first when the composer holds a draft.
func (u *ChatUXState) RestoreStash(id string) {
	for _, e := range u.stashUntracked() {
		if e.ID == id {
			u.OfferDraft(u.activeKey, ComposerDraftEntry{Text: e.Text, Attachments: e.Attachments}, id)
			return
		}
	}
}

// DeleteStash drops a stashed prompt.
func (u *ChatUXState) DeleteStash(id string) {
	_ = u.Stash.Update(func(cur []PromptStashEntry) []PromptStashEntry {
		return slices.DeleteFunc(slices.Clone(cur), func(e PromptStashEntry) bool { return e.ID == id })
	})
}

// PromptStashSnippet is a stashed prompt's first line, shortened for the stash list; "" when it holds attachments only.
func PromptStashSnippet(e PromptStashEntry) string {
	for _, line := range strings.Split(e.Text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return clipRunes(line, 80)
		}
	}
	return ""
}

func clipRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	count := 0
	cut := 0
	for i := range s {
		if count == n-1 {
			cut = i
		}
		if count == n {
			return s[:cut] + "…"
		}
		count++
	}
	return s
}

// OfferDraft puts e into the composer key, asking first through PendingReplacement when that composer holds a different draft; stashID names the stash entry e came from, taken out of the stash once applied.
func (u *ChatUXState) OfferDraft(key string, e ComposerDraftEntry, stashID string) {
	cur := u.Draft(key)
	r := DraftReplacement{Key: key, Entry: e, StashID: stashID}
	// Replacing a draft that holds only the same text loses nothing; any attachment it holds is the user's to give up.
	if len(cur.Attachments) == 0 && (strings.TrimSpace(cur.Text) == "" || cur.Text == e.Text) {
		u.applyReplacement(r)
		return
	}
	u.PendingReplacement.Set(&r)
}

// ConfirmReplacement replaces the draft the pending replacement waits on.
func (u *ChatUXState) ConfirmReplacement() {
	r := u.PendingReplacement.GetUntracked()
	u.PendingReplacement.Set(nil)
	if r != nil {
		u.applyReplacement(*r)
	}
}

func (u *ChatUXState) applyReplacement(r DraftReplacement) {
	e := ComposerDraftEntry{Text: r.Entry.Text, Attachments: append([]protocol.SessionAttachment(nil), r.Entry.Attachments...)}
	if text, atts := u.live(r.Key); text != nil {
		u.app.Scope.Batch(func() {
			text.Set(e.Text)
			atts.Set(e.Attachments)
		})
	} else {
		u.put(r.Key, e)
	}
	if r.StashID != "" {
		u.DeleteStash(r.StashID)
	}
}

// --- Alternate sends ---

// SendPromptInBackground creates and starts a session with the composer's prompt while the composer stays on a fresh new-session draft, for fanning out several tasks; a toast opens the session. From an existing session it is SendPromptAndNew.
func (s *AppState) SendPromptInBackground(text string) {
	if s.SelectedSessionID.GetUntracked() != "" {
		s.sendComposerPrompt(text, sendAndNew)
		return
	}
	s.sendComposerPrompt(text, sendBackground)
}

// SendPromptAndNew sends the composer's prompt to the session on screen and opens a new-session draft. From a new-session draft it is SendPromptInBackground.
func (s *AppState) SendPromptAndNew(text string) { s.SendPromptInBackground(text) }

// SendPromptToNewSession creates a session in the selected workspace with the composer's prompt and opens it; the session on screen gets nothing. From a new-session draft it is SendPromptInBackground.
func (s *AppState) SendPromptToNewSession(text string) {
	if s.SelectedSessionID.GetUntracked() == "" {
		s.SendPromptInBackground(text)
		return
	}
	s.sendComposerPrompt(text, sendToNew)
}

// SendPromptAlternate steers the running turn of the session on screen with the composer's prompt instead of queuing it; with nothing running it sends as usual.
func (s *AppState) SendPromptAlternate(text string) {
	if !core.Untracked(s.Scope, s.SelectedSessionRunning) {
		s.SendPrompt(text)
		return
	}
	s.sendComposerPrompt(text, sendSteer)
}

// SelectedSessionRunning reports whether the session on screen is running a turn (tracked).
func (s *AppState) SelectedSessionRunning() bool {
	a := s.SelectedSession()
	return a != nil && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing)
}

// dispatchComposer sends the composer's prompt as how says.
func (s *AppState) dispatchComposer(text string, attachments []protocol.SessionAttachment, how sendMode) {
	switch how {
	case sendAndNew:
		s.dispatchPrompt(text, attachments, true, sendForeground)
		s.StartNewSessionDraft()
	case sendToNew:
		s.dispatchPrompt(text, attachments, true, how)
		// The draft it starts from stays set up as it was sent, and the session opens there once it is created.
		s.SelectedSessionID.Set("")
	case sendSteer:
		// A steer joins the turn as text, so a prompt with attachments waits in the queue instead.
		if len(attachments) > 0 {
			s.NotifyInfo(locales.ComposerSteerQueued(s.Scope))
			how = sendForeground
		}
		s.dispatchPrompt(text, attachments, true, how)
	default:
		s.dispatchPrompt(text, attachments, true, how)
	}
}

// steerPrompt steers sessionID's running turn; the daemon queues the text when the provider cannot steer. A steer cut off by a dropped connection is sent again under the same ID, but not to a daemon that would deliver it twice. It runs off the UI thread.
func (s *AppState) steerPrompt(sessionID, text, messageID string, fail func(error)) {
	var ag protocol.SessionSnapshot
	err := s.callAcrossReconnect(15*time.Second, func(ctx context.Context, cl *client.Client) error {
		var err error
		ag, err = cl.SteerSession(ctx, protocol.SteerSessionRequest{SessionID: sessionID, Text: text, ClientMessageID: messageID})
		if outboxRetryable(err) && !cl.ServerInfo().Features.IdempotentSteer {
			// Only the text of the error is kept, so nothing sends the steer again.
			return errors.New(err.Error())
		}
		return err
	})
	if err != nil {
		fail(err)
		return
	}
	s.Scope.Post(func() { s.upsertSession(ag) })
}

// notifyPlaced says which host a task was placed on, with an action that opens it there.
func (s *AppState) notifyPlaced(host protocol.PlacedHost, workspaceID string) {
	s.pollRemoteHost(host.ID)
	s.Toasts.Show(ui.ToastContent{
		ID:       "home-placed",
		Type:     ui.ToastSuccess,
		Title:    locales.HomeStartedOn(s.Scope, host.Name),
		Action:   locales.ShellOpen(s.Scope),
		OnAction: func() { s.openOnRemoteHost(host.ID, workspaceID, func(id string) { s.OpenAttention(id) }) },
	})
}

// notifyBackgroundStart says a session started in the background, with an action that opens it. Each start replaces the last one's notice, so fanning out several tasks leaves one toast.
func (s *AppState) notifyBackgroundStart(ag protocol.SessionSnapshot) {
	s.Toasts.Show(ui.ToastContent{
		ID:       "composer-background-start",
		Type:     ui.ToastSuccess,
		Title:    locales.ComposerBackgroundStarted(s.Scope, ag.Title),
		Action:   locales.ShellOpen(s.Scope),
		OnAction: s.openStarted(ag),
	})
}

// openStarted opens ag, which started while something else was on screen, from its notice.
func (s *AppState) openStarted(ag protocol.SessionSnapshot) func() {
	host := s.ActiveHostID.GetUntracked()
	return func() {
		if host != s.ActiveHostID.GetUntracked() {
			return
		}
		if s.SelectedWorkspaceID.GetUntracked() != ag.WorkspaceID {
			s.SelectWorkspace(ag.WorkspaceID)
		}
		s.ActiveNav.Set(NavWorkspace)
		s.ActivePane.Set(PaneChat)
		s.SelectSession(ag.ID)
	}
}

// notifyRestorablePrompt reports a background start that failed, with an action that puts its prompt back into the composer it came from.
func (s *AppState) notifyRestorablePrompt(err error, key, text string, atts []protocol.SessionAttachment) {
	t := ui.ToastContent{Type: ui.ToastError, Title: err.Error()}
	if text != "" || len(atts) > 0 {
		t.Action = locales.ComposerRestorePrompt(s.Scope)
		t.OnAction = func() { s.Chat.RestoreDraft(key, text, atts) }
	}
	s.Toasts.Show(t)
}

// --- Large pastes ---

// attachLargePaste uploads a pasted text of LargePasteBytes or more, or one that would take the draft past ComposerMessageMaxChars, as a text file and keeps it out of the draft. It reports whether it took the paste.
func (s *AppState) attachLargePaste(p core.PasteEvent) bool {
	if p.Text == "" || len(p.Files) > 0 || len(p.URIs) > 0 {
		return false
	}
	if len(p.Text) < LargePasteBytes && utf8.RuneCountInString(s.ComposerDraft.GetUntracked())+utf8.RuneCountInString(p.Text) <= ComposerMessageMaxChars {
		return false
	}
	if s.Client() == nil || core.Untracked(s.Scope, s.SelectedWorkspace) == nil {
		return false
	}
	name := "pasted-" + uuid.NewString()[:8] + ".txt"
	// chat.Composer.PasteBehavior is one setting for every paste: core.PasteReport would keep every pasted text out of the editor, small ones included, for the app to insert itself (nsgo core/element.go:501-507), so the field inserts this paste too; the draft edit that follows is dropped and the controlled field goes back to the draft.
	s.Chat.suppressedPaste = p.Text
	s.AttachBytes(name, "text/plain", []byte(p.Text))
	s.NotifyInfo(locales.ComposerPasteAttached(s.Scope, name))
	return true
}

// takeSuppressedPaste reports whether the draft edit next carries a paste that attachLargePaste took as a file, which the composer then drops.
func (u *ChatUXState) takeSuppressedPaste(next string) bool {
	p := u.suppressedPaste
	if p == "" {
		return false
	}
	u.suppressedPaste = ""
	return next != u.app.ComposerDraft.GetUntracked() && strings.Contains(pasteLineBreaks.Replace(next), pasteLineBreaks.Replace(p))
}

// pasteLineBreaks folds CRLF and CR line breaks, which a field may convert as it inserts a paste.
var pasteLineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// PasteComposerText adds the clipboard's text to the end of the draft however large it is (composer.paste.text, T3 Code's "paste inline").
func (s *AppState) PasteComposerText() {
	s.Scope.ReadClipboard(func(text string) {
		if text == "" {
			return
		}
		s.Chat.suppressedPaste = ""
		s.UpdateComposerDraft(s.ComposerDraft.GetUntracked() + text)
	})
}

// --- Cited response excerpts ---

// AttachResponseQuote adds an excerpt of the session's response itemID to the composer on screen, cut to protocol.ResponseQuoteMaxChars with a notice.
func (s *AppState) AttachResponseQuote(sessionID, itemID, text string) {
	text, clipped := protocol.ClipResponseQuote(text)
	if text == "" {
		return
	}
	title := ""
	for _, a := range s.Sessions.GetUntracked() {
		if a.ID == sessionID {
			title = a.Title
			break
		}
	}
	// A quote from the split's transcript goes into the split's composer.
	key := s.Chat.ActiveDraftKey()
	if s.SplitPane.GetUntracked() == PaneSessionChat && sessionID != "" && s.SplitSessionID.GetUntracked() == sessionID {
		key = s.Chat.SessionDraftKey(sessionID)
	}
	s.attachOnceTo(key, protocol.SessionAttachment{Type: protocol.AttachmentResponseQuote, Name: title, Path: itemID, MimeType: "application/kaji-response-quote", Data: text})
	if clipped {
		s.NotifyInfo(locales.ComposerQuoteClipped(s.Scope, strconv.Itoa(protocol.ResponseQuoteMaxChars)))
	}
}

// ResponseQuoteLabel is a quoted excerpt's chip text.
func ResponseQuoteLabel(a protocol.SessionAttachment) string {
	return "“" + clipRunes(strings.Join(strings.Fields(a.Data), " "), 48) + "”"
}

func quoteKey(a protocol.SessionAttachment) string {
	sum := sha256.Sum256([]byte(a.Data))
	return "quote:" + a.Path + ":" + hex.EncodeToString(sum[:6])
}

// attachOnce adds att to the composer on screen unless it is already there.
func (s *AppState) attachOnce(att protocol.SessionAttachment) {
	s.attachOnceTo(s.Chat.ActiveDraftKey(), att)
}

// attachOnceTo adds att to composer draftKey unless it is already there.
func (s *AppState) attachOnceTo(draftKey string, att protocol.SessionAttachment) {
	key := AttachmentKey(att)
	for _, a := range s.Chat.Draft(draftKey).Attachments {
		if AttachmentKey(a) == key {
			return
		}
	}
	s.Chat.appendAttachment(draftKey, att)
}

// ContextAttachmentLabel is the chip text of a quoted response, a side chat's answer, a session reference, a quoted terminal, or a review comment or quoted file, which names the file and line.
func ContextAttachmentLabel(a protocol.SessionAttachment) string {
	switch a.Type {
	case protocol.AttachmentResponseQuote, protocol.AttachmentSideChatResult:
		return ResponseQuoteLabel(a)
	case protocol.AttachmentReviewComment, protocol.AttachmentFileQuote:
		return path.Base(a.Name)
	case protocol.AttachmentTerminalQuote:
		return clipRunes(a.Name, 48)
	}
	return "@" + clipRunes(a.Name, 48)
}
