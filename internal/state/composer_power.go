package state

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
)

// Composer power tools ported from T3 Code: the prompt stash (promptStashStore.ts, useComposerStash.ts), the alternate sends (composer-logic.ts composer.sendBackground, composer.sendAndNewThread, composer.sendAlternate), large pastes (docs/user/composer.md "Limits and large pastes"), cited response excerpts (AssistantSelectionToolbar.tsx) and agent references (ThreadLinkPicker.tsx).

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
	ID          string                     `json:"id"`
	CreatedAt   time.Time                  `json:"createdAt"`
	Text        string                     `json:"text,omitempty"`
	Attachments []protocol.AgentAttachment `json:"attachments,omitempty"`
}

// DraftReplacement is content waiting for the user to confirm it replaces the non-empty draft of the composer Key, from a stash entry (StashID) or a prompt link.
type DraftReplacement struct {
	Key     string
	Entry   ComposerDraftEntry
	StashID string
}

type sendMode int

const (
	// sendForeground sends to the agent on screen, or creates one and opens it.
	sendForeground sendMode = iota
	// sendBackground creates and starts an agent while the composer stays on a fresh new-agent draft.
	sendBackground
	// sendAndNew sends to the agent on screen, then opens a new-agent draft.
	sendAndNew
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
	return u.stash(u.app.ComposerDraft, u.app.PendingAttachments)
}

// StashSplitComposer sets the split composer's content aside, as StashComposer does the main composer's.
func (u *ChatUXState) StashSplitComposer() bool {
	return u.stash(u.app.SplitDraft, u.app.SplitAttachments)
}

func (u *ChatUXState) stash(draft *core.Signal[string], attachments *core.Signal[[]protocol.AgentAttachment]) bool {
	s := u.app
	text := draft.GetUntracked()
	atts := attachments.GetUntracked()
	if strings.TrimSpace(text) == "" && len(atts) == 0 {
		return false
	}
	entries := u.stashUntracked()
	if len(entries) >= PromptStashMax {
		s.NotifyError(locales.ComposerStashFull(s.Scope, strconv.Itoa(PromptStashMax)))
		return false
	}
	e := PromptStashEntry{ID: uuid.NewString(), CreatedAt: time.Now().UTC(), Text: text, Attachments: append([]protocol.AgentAttachment(nil), atts...)}
	if err := u.Stash.Set(append([]PromptStashEntry{e}, entries...)); err != nil {
		// A stash that was not written must not take the composer's content.
		s.NotifyError(err.Error())
		return false
	}
	draft.Set("")
	attachments.Set(nil)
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
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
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
	e := ComposerDraftEntry{Text: r.Entry.Text, Attachments: append([]protocol.AgentAttachment(nil), r.Entry.Attachments...)}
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

// SendPromptInBackground creates and starts an agent with the composer's prompt while the composer stays on a fresh new-agent draft, for fanning out several tasks; a toast opens the agent. From an existing agent it is SendPromptAndNew.
func (s *AppState) SendPromptInBackground(text string) {
	if s.SelectedAgentID.GetUntracked() != "" {
		s.sendComposerPrompt(text, sendAndNew)
		return
	}
	s.sendComposerPrompt(text, sendBackground)
}

// SendPromptAndNew sends the composer's prompt to the agent on screen and opens a new-agent draft. From a new-agent draft it is SendPromptInBackground.
func (s *AppState) SendPromptAndNew(text string) { s.SendPromptInBackground(text) }

// SendPromptAlternate steers the running turn of the agent on screen with the composer's prompt instead of queuing it; with nothing running it sends as usual.
func (s *AppState) SendPromptAlternate(text string) {
	if !core.Untracked(s.Scope, s.SelectedAgentRunning) {
		s.SendPrompt(text)
		return
	}
	s.sendComposerPrompt(text, sendSteer)
}

// SelectedAgentRunning reports whether the agent on screen is running a turn (tracked).
func (s *AppState) SelectedAgentRunning() bool {
	a := s.SelectedAgent()
	return a != nil && (a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing)
}

// dispatchComposer sends the composer's prompt as how says.
func (s *AppState) dispatchComposer(text string, attachments []protocol.AgentAttachment, how sendMode) {
	switch how {
	case sendAndNew:
		s.dispatchPrompt(text, attachments, true, sendForeground)
		s.StartNewAgentDraft()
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

// steerPrompt steers agentID's running turn; the daemon queues the text when the provider cannot steer. It runs off the UI thread.
func (s *AppState) steerPrompt(agentID, text string, fail func(error)) {
	var ag protocol.AgentSnapshot
	err := s.callAcrossReconnect(15*time.Second, func(ctx context.Context, cl *client.Client) error {
		var err error
		ag, err = cl.SteerAgent(ctx, agentID, text)
		return err
	})
	if err != nil {
		fail(err)
		return
	}
	s.Scope.Post(func() { s.upsertAgent(ag) })
}

// notifyBackgroundStart says an agent started in the background, with an action that opens it. Each start replaces the last one's notice, so fanning out several tasks leaves one toast.
func (s *AppState) notifyBackgroundStart(ag protocol.AgentSnapshot) {
	s.Toasts.Show(ui.ToastContent{
		ID:     "composer-background-start",
		Type:   ui.ToastSuccess,
		Title:  locales.ComposerBackgroundStarted(s.Scope, ag.Title),
		Action: locales.ShellOpen(s.Scope),
		OnAction: func() {
			if s.SelectedWorkspaceID.GetUntracked() != ag.WorkspaceID {
				s.SelectWorkspace(ag.WorkspaceID)
			}
			s.ActiveNav.Set(NavWorkspace)
			s.ActivePane.Set(PaneChat)
			s.SelectAgent(ag.ID)
		},
	})
}

// notifyRestorablePrompt reports a background start that failed, with an action that puts its prompt back into the composer it came from.
func (s *AppState) notifyRestorablePrompt(err error, key, text string, atts []protocol.AgentAttachment) {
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
	// chat.Composer has no PasteBehavior, so the field inserts the text anyway; the draft edit that follows is dropped and the controlled field goes back to the draft (https://github.com/nsgo-dev/nsgo/issues/3028).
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

// AttachResponseQuote adds an excerpt of the agent's response itemID to the composer on screen, cut to protocol.ResponseQuoteMaxChars with a notice.
func (s *AppState) AttachResponseQuote(agentID, itemID, text string) {
	text, clipped := protocol.ClipResponseQuote(text)
	if text == "" {
		return
	}
	title := ""
	for _, a := range s.Agents.GetUntracked() {
		if a.ID == agentID {
			title = a.Title
			break
		}
	}
	// A quote from the split's transcript goes into the split's composer.
	key := s.Chat.ActiveDraftKey()
	if s.SplitPane.GetUntracked() == PaneAgentChat && agentID != "" && s.SplitAgentID.GetUntracked() == agentID {
		key = s.Chat.AgentDraftKey(agentID)
	}
	s.attachOnceTo(key, protocol.AgentAttachment{Type: protocol.AttachmentResponseQuote, Name: title, Path: itemID, MimeType: "application/kaji-response-quote", Data: text})
	if clipped {
		s.NotifyInfo(locales.ComposerQuoteClipped(s.Scope, strconv.Itoa(protocol.ResponseQuoteMaxChars)))
	}
}

// ResponseQuoteLabel is a quoted excerpt's chip text.
func ResponseQuoteLabel(a protocol.AgentAttachment) string {
	return "“" + clipRunes(strings.Join(strings.Fields(a.Data), " "), 48) + "”"
}

func quoteKey(a protocol.AgentAttachment) string {
	sum := sha256.Sum256([]byte(a.Data))
	return "quote:" + a.Path + ":" + hex.EncodeToString(sum[:6])
}

// attachOnce adds att to the composer on screen unless it is already there.
func (s *AppState) attachOnce(att protocol.AgentAttachment) {
	s.attachOnceTo(s.Chat.ActiveDraftKey(), att)
}

// attachOnceTo adds att to composer draftKey unless it is already there.
func (s *AppState) attachOnceTo(draftKey string, att protocol.AgentAttachment) {
	key := AttachmentKey(att)
	for _, a := range s.Chat.Draft(draftKey).Attachments {
		if AttachmentKey(a) == key {
			return
		}
	}
	s.Chat.appendAttachment(draftKey, att)
}

// --- Agent references ---

// agentMention matches the token a composer suggestion inserts for an agent reference.
var agentMention = regexp.MustCompile(`@agent:([A-Za-z0-9_.-]+)`)

// AgentMention is the draft token that references agentID.
func AgentMention(agentID string) string { return "@agent:" + agentID }

// AgentRefCandidates lists the agents the composer on screen can reference whose title or workspace matches query: this session's other agents, not archived, most recently updated first.
func (s *AppState) AgentRefCandidates(query string) []protocol.AgentSnapshot {
	q := strings.ToLower(strings.TrimSpace(query))
	selected := s.SelectedAgentID.GetUntracked()
	titles := map[string]string{}
	for _, w := range s.Workspaces.GetUntracked() {
		titles[w.ID] = w.Title
	}
	var out []protocol.AgentSnapshot
	for _, a := range s.Agents.GetUntracked() {
		if a.Archived || a.ID == selected {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(a.Title), q) && !strings.Contains(strings.ToLower(titles[a.WorkspaceID]), q) {
			continue
		}
		out = append(out, a)
	}
	slices.SortStableFunc(out, func(a, b protocol.AgentSnapshot) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out
}

// AttachAgentRef adds a reference to another of this session's agents to the composer on screen. The agent receives its identity only, with instructions to read it through get_agent_activity.
func (s *AppState) AttachAgentRef(agentID string) {
	if agentID == "" || agentID == s.SelectedAgentID.GetUntracked() {
		return
	}
	for _, a := range s.Agents.GetUntracked() {
		if a.ID == agentID && !a.Archived {
			delete(s.Chat.removedAgentRefs, agentID)
			s.attachOnce(protocol.AgentAttachment{Type: protocol.AttachmentAgentRef, Name: a.Title, Path: a.ID, MimeType: "application/kaji-agent-ref"})
			return
		}
	}
}

// attachMentionedAgents attaches the agents the draft mentions with AgentMention, except those the user detached while their mention stays. chat.Composer suggestions can only insert text, so the reference follows from the inserted token (https://github.com/nsgo-dev/nsgo/issues/2972).
func (s *AppState) attachMentionedAgents(draft string) {
	present := map[string]bool{}
	for _, m := range agentMention.FindAllStringSubmatch(draft, -1) {
		present[m[1]] = true
	}
	for id := range s.Chat.removedAgentRefs {
		if !present[id] {
			delete(s.Chat.removedAgentRefs, id)
		}
	}
	for id := range present {
		if !s.Chat.removedAgentRefs[id] {
			s.AttachAgentRef(id)
		}
	}
}

// ContextAttachmentLabel is the chip text of a quoted response, a side chat's answer or an agent reference.
func ContextAttachmentLabel(a protocol.AgentAttachment) string {
	if a.Type == protocol.AttachmentResponseQuote || a.Type == protocol.AttachmentSideChatResult {
		return ResponseQuoteLabel(a)
	}
	return "@" + clipRunes(a.Name, 48)
}
