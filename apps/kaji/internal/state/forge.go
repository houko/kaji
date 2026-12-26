package state

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// forgeAutoAttachDebounce matches Paseo's AUTO_ATTACH_DEBOUNCE_MS (packages/app/src/composer/forge-auto-attach.ts).
const forgeAutoAttachDebounce = 300 * time.Millisecond

// forgeItemsMaxAge is how long the composer's forge items count as current: focusing the composer after that loads them again, so an issue or change request opened since shows up under "#".
const forgeItemsMaxAge = time.Minute

// ForgeComposerState backs the composer's forge picker and the auto-attachment of pasted issue / change request URLs. Fields without signals are only touched on the UI thread.
type ForgeComposerState struct {
	Items   *core.Signal[[]protocol.ForgeItem]
	Loading *core.Signal[bool]

	cwd      string
	itemsCwd string
	itemsAt  time.Time       // when the last load of itemsCwd's items started
	removed  map[string]bool // refs the user detached; not re-attached while their URL stays in the draft
	inflight map[string]bool
	timer    *time.Timer
}

func newForgeComposerState(cx *core.Scope) *ForgeComposerState {
	return &ForgeComposerState{
		Items:    core.NewSignalFunc(cx, []protocol.ForgeItem(nil), nil),
		Loading:  core.NewSignal(cx, false),
		removed:  map[string]bool{},
		inflight: map[string]bool{},
	}
}

func forgeRefKey(kind string, number int) string {
	return kind + ":" + strconv.Itoa(number)
}

func forgeAttachmentRefKey(a protocol.SessionAttachment) string {
	kind := protocol.ForgeItemIssue
	if a.Type == protocol.AttachmentForgeChangeRequest {
		kind = protocol.ForgeItemChangeRequest
	}
	return forgeRefKey(kind, a.Number)
}

// AttachmentKey identifies a pending attachment: forge items by kind and number, session references by session, review comments by comment, quoted responses and side chat answers by source and text, quoted files and terminals by name and text, files by path.
func AttachmentKey(a protocol.SessionAttachment) string {
	switch {
	case protocol.IsForgeAttachment(a):
		return "forge:" + forgeAttachmentRefKey(a)
	case a.Type == protocol.AttachmentSessionRef:
		return "session:" + a.Path
	case a.Type == protocol.AttachmentReviewComment:
		return "review:" + a.Path
	case a.Type == protocol.AttachmentFileQuote, a.Type == protocol.AttachmentTerminalQuote:
		return excerptKey(a)
	case a.Type == protocol.AttachmentResponseQuote, a.Type == protocol.AttachmentSideChatResult:
		return quoteKey(a)
	}
	return a.Path
}

// ForgeAttachmentLabel is the chip text for a forge attachment, e.g. "!9 Cool the engine".
func ForgeAttachmentLabel(a protocol.SessionAttachment) string {
	def := protocol.LookupForgeDefinition(a.Forge)
	prefix := def.IssuePrefix
	if a.Type == protocol.AttachmentForgeChangeRequest {
		prefix = def.ChangeRequestPrefix
	}
	return prefix + strconv.Itoa(a.Number) + " " + a.Name
}

// ForgeItemLabel is the picker row text for a forge item, e.g. "!9 Cool the engine".
func ForgeItemLabel(it protocol.ForgeItem) string {
	return ForgeAttachmentLabel(it.Attachment())
}

// CurrentForge returns the forge of the selected workspace's checkout, or nil.
func (s *AppState) CurrentForge() *protocol.ForgeInfo {
	if st := s.CheckoutStatus.Get(); st != nil {
		return st.Forge
	}
	return nil
}

// AttachForgeItem adds an issue or change request to the pending prompt attachments, once.
func (s *AppState) AttachForgeItem(it protocol.ForgeItem) {
	att := it.Attachment()
	key := AttachmentKey(att)
	cur := s.PendingAttachments.GetUntracked()
	for _, a := range cur {
		if AttachmentKey(a) == key {
			return
		}
	}
	delete(s.ForgeComposer.removed, forgeAttachmentRefKey(att))
	next := append(append([]protocol.SessionAttachment(nil), cur...), att)
	s.PendingAttachments.Set(next)
}

// RemovePendingAttachment detaches one pending attachment. A detached forge item is remembered so auto-attachment does not bring it back while its URL is still in the draft.
func (s *AppState) RemovePendingAttachment(att protocol.SessionAttachment) {
	key := AttachmentKey(att)
	cur := s.PendingAttachments.GetUntracked()
	next := make([]protocol.SessionAttachment, 0, len(cur))
	for _, a := range cur {
		if AttachmentKey(a) != key {
			next = append(next, a)
		}
	}
	s.PendingAttachments.Set(next)
	if protocol.IsForgeAttachment(att) {
		s.ForgeComposer.removed[forgeAttachmentRefKey(att)] = true
	}
	if att.Type == protocol.AttachmentSessionRef {
		s.Chat.removedSessionRefs[att.Path] = true
	}
}

// EnsureForgeItems loads the composer's forge items for the selected workspace unless they are loaded or loading, or its checkout has no forge.
func (s *AppState) EnsureForgeItems() {
	ws := s.GitWorkspace()
	if ws == nil || s.CurrentForge() == nil {
		return
	}
	if !s.ForgeComposer.needsLoad(ws.Cwd, time.Now()) {
		return
	}
	s.RefreshForgeItems()
}

// needsLoad reports whether cwd's forge items are missing or older than forgeItemsMaxAge and no load of them is under way.
func (fc *ForgeComposerState) needsLoad(cwd string, now time.Time) bool {
	if fc.itemsCwd != cwd {
		return true
	}
	if fc.Loading.GetUntracked() {
		return false
	}
	return fc.Items.GetUntracked() == nil || now.Sub(fc.itemsAt) > forgeItemsMaxAge
}

// RefreshForgeItems loads open issues and change requests of the selected workspace's forge for the composer picker.
func (s *AppState) RefreshForgeItems() {
	cl := s.Client()
	ws := s.GitWorkspace()
	if cl == nil || ws == nil {
		return
	}
	cwd := ws.Cwd
	if s.ForgeComposer.itemsCwd != cwd {
		s.ForgeComposer.itemsCwd = cwd
		s.ForgeComposer.Items.Set(nil)
	}
	s.ForgeComposer.Loading.Set(true)
	s.ForgeComposer.itemsAt = time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		items, err := cl.SearchForgeItems(ctx, protocol.ForgeSearchRequest{Cwd: cwd, Limit: 30})
		s.Scope.Post(func() {
			s.ForgeComposer.Loading.Set(false)
			if ws := s.GitWorkspace(); ws == nil || ws.Cwd != cwd {
				return
			}
			if err != nil {
				s.ForgeComposer.Items.Set(nil)
				return
			}
			s.ForgeComposer.Items.Set(items)
		})
	}()
}

// UpdateComposerDraft stores an edited draft and schedules forge URL auto-attachment.
func (s *AppState) UpdateComposerDraft(v string) {
	if s.Chat.takeSuppressedPaste(v) {
		return
	}
	v = s.Prompts.takeMention(v)
	v = s.rewriteSessionLinks(s.ComposerDraft.GetUntracked(), v)
	s.ComposerDraft.Set(v)
	s.ScheduleForgeAutoAttach()
	s.attachMentionedSessions(v)
}

// ScheduleForgeAutoAttach debounces draft edits, then attaches every issue / change request URL of the workspace's repository found in the draft, as Paseo's composer does for pasted forge URLs.
func (s *AppState) ScheduleForgeAutoAttach() {
	fc := s.ForgeComposer
	if fc.timer != nil {
		fc.timer.Stop()
	}
	fc.timer = time.AfterFunc(forgeAutoAttachDebounce, func() {
		s.Scope.Post(s.runForgeAutoAttach)
	})
}

func (s *AppState) runForgeAutoAttach() {
	fc := s.ForgeComposer
	ws := s.GitWorkspace()
	cl := s.Client()
	if ws == nil || cl == nil {
		return
	}
	if fc.cwd != ws.Cwd {
		// Refs carried over from another workspace's draft are not attached to this one.
		fc.cwd = ws.Cwd
		fc.removed = map[string]bool{}
		fc.inflight = map[string]bool{}
	}
	forge := s.CheckoutStatus.GetUntracked()
	if forge == nil || forge.Forge == nil || forge.Cwd != ws.Cwd {
		return
	}
	refs := protocol.ExtractForgeRefs(s.ComposerDraft.GetUntracked(), forge.Forge)
	present := map[string]bool{}
	for _, r := range refs {
		present[forgeRefKey(r.Kind, r.Number)] = true
	}
	// A detached ref whose URL left the draft can be auto-attached again if pasted later.
	for key := range fc.removed {
		if !present[key] {
			delete(fc.removed, key)
		}
	}
	attached := map[string]bool{}
	for _, a := range s.PendingAttachments.GetUntracked() {
		if protocol.IsForgeAttachment(a) {
			attached[forgeAttachmentRefKey(a)] = true
		}
	}
	cwd := ws.Cwd
	for _, r := range refs {
		key := forgeRefKey(r.Kind, r.Number)
		if fc.removed[key] || attached[key] || fc.inflight[key] {
			continue
		}
		fc.inflight[key] = true
		go func(r protocol.ForgeRef, key string) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			item, err := cl.GetForgeItem(ctx, cwd, r.Kind, r.Number)
			s.Scope.Post(func() {
				delete(fc.inflight, key)
				// fc.cwd only moves on the next draft edit, so also check the selection: a workspace switch clears the pending attachments and the result must not land in the new workspace.
				if err != nil || item == nil || fc.cwd != cwd || fc.removed[key] {
					return
				}
				if ws := s.GitWorkspace(); ws == nil || ws.Cwd != cwd {
					return
				}
				// Only attach refs still in the draft when the lookup returns.
				for _, cur := range protocol.ExtractForgeRefs(s.ComposerDraft.GetUntracked(), forge.Forge) {
					if forgeRefKey(cur.Kind, cur.Number) == key {
						s.AttachForgeItem(*item)
						return
					}
				}
			})
		}(r, key)
	}
}

// LoadSessionPRRefs fetches the change requests linked to every session; later changes arrive as session.pr_refs.update events.
func (s *AppState) LoadSessionPRRefs() {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		refs, err := cl.ListSessionPRRefs(ctx, "")
		if err != nil {
			return
		}
		bySession := map[string][]protocol.SessionPRRef{}
		for _, r := range refs {
			bySession[r.SessionID] = append(bySession[r.SessionID], r)
		}
		s.Scope.Post(func() { s.SessionPRRefs.Set(bySession) })
	}()
}

func (s *AppState) applySessionPRRefs(update protocol.SessionPRRefsUpdate) {
	next := make(map[string][]protocol.SessionPRRef, len(s.SessionPRRefs.GetUntracked())+1)
	for id, refs := range s.SessionPRRefs.GetUntracked() {
		next[id] = refs
	}
	if len(update.Refs) == 0 {
		delete(next, update.SessionID)
	} else {
		next[update.SessionID] = update.Refs
	}
	s.SessionPRRefs.Set(next)
}

// SessionPRRefsFor returns the change requests linked to one session (tracked).
func (s *AppState) SessionPRRefsFor(sessionID string) []protocol.SessionPRRef {
	return s.SessionPRRefs.Get()[sessionID]
}

// forgeWrite runs a change request write against the selected workspace's checkout and reports the outcome to done on the UI thread.
func (s *AppState) forgeWrite(op func(ctx context.Context, cwd string) error, done func(error)) {
	cl := s.Client()
	ws := s.GitWorkspace()
	if cl == nil || ws == nil {
		done(fmt.Errorf("not connected to a daemon"))
		return
	}
	cwd := ws.Cwd
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		err := op(ctx, cwd)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
			}
			done(err)
		})
	}()
}

// ReplyToPRThread posts a reply to a review thread of change request number.
func (s *AppState) ReplyToPRThread(number int, threadID, body string, done func(error)) {
	cl := s.Client()
	s.forgeWrite(func(ctx context.Context, cwd string) error {
		return cl.ReplyToPRThread(ctx, protocol.ForgePRThreadReplyRequest{Cwd: cwd, Number: number, ThreadID: threadID, Body: body})
	}, done)
}

// SetPRThreadResolved resolves or reopens a review thread of change request number.
func (s *AppState) SetPRThreadResolved(number int, threadID string, resolved bool, done func(error)) {
	cl := s.Client()
	s.forgeWrite(func(ctx context.Context, cwd string) error {
		return cl.SetPRThreadResolved(ctx, protocol.ForgePRThreadResolveRequest{Cwd: cwd, Number: number, ThreadID: threadID, Resolved: resolved})
	}, done)
}

// SubmitPRReview submits a review on change request number of the selected workspace.
func (s *AppState) SubmitPRReview(req protocol.ForgePRReviewRequest, done func(error)) {
	cl := s.Client()
	s.forgeWrite(func(ctx context.Context, cwd string) error {
		req.Cwd = cwd
		return cl.SubmitPRReview(ctx, req)
	}, done)
}

// WithPRThreadResolved returns a copy of tl with every comment of thread threadID marked resolved or unresolved, for an optimistic update before the forge answers.
func WithPRThreadResolved(tl *protocol.PRTimeline, threadID string, resolved bool) *protocol.PRTimeline {
	if tl == nil {
		return nil
	}
	next := *tl
	next.Items = append([]protocol.PRTimelineItem(nil), tl.Items...)
	for i := range next.Items {
		if next.Items[i].ThreadID == threadID {
			next.Items[i].IsResolved = resolved
		}
	}
	return &next
}

// WithPRThreadReply returns a copy of tl with a pending reply appended to thread threadID, shown until the reloaded timeline carries the posted comment.
func WithPRThreadReply(tl *protocol.PRTimeline, threadID, body string, at time.Time) *protocol.PRTimeline {
	if tl == nil {
		return nil
	}
	next := *tl
	next.Items = append([]protocol.PRTimelineItem(nil), tl.Items...)
	var root *protocol.PRTimelineItem
	for i := range tl.Items {
		if tl.Items[i].ThreadID == threadID {
			root = &tl.Items[i]
			break
		}
	}
	if root == nil {
		return &next
	}
	next.Items = append(next.Items, protocol.PRTimelineItem{
		ID: "pending:" + threadID + ":" + strconv.FormatInt(at.UnixNano(), 10), Kind: "review_comment", Body: body, CreatedAt: at,
		ThreadID: threadID, Path: root.Path, Line: root.Line, StartLine: root.StartLine, IsResolved: root.IsResolved, IsOutdated: root.IsOutdated,
	})
	return &next
}

// PRThreadsPrompt batches review threads into one prompt through protocol.ReviewCommentsPrompt: each thread becomes a comment at its location carrying the conversation and its URL.
func PRThreadsPrompt(pr protocol.PullRequestInfo, threads []protocol.PRThread, contents map[string]string) string {
	notes := make([]protocol.ReviewNote, 0, len(threads))
	for _, th := range threads {
		var convo []string
		for _, c := range th.Comments {
			if body := strings.TrimSpace(c.Body); body != "" {
				convo = append(convo, c.Author+": "+strings.Join(strings.Fields(body), " "))
			}
		}
		text := strings.Join(convo, " / ")
		if len(th.Comments) > 0 && th.Comments[0].URL != "" {
			text += " (" + th.Comments[0].URL + ")"
		}
		notes = append(notes, protocol.ReviewNote{ID: th.ID, File: th.Path, StartLine: th.Line - 1, EndLine: th.Line - 1, Body: text})
	}
	heading := fmt.Sprintf("Please address these review threads on %s %s (%s):", protocol.ForgeItemLabel(pr.Forge, protocol.ForgeItemChangeRequest, pr.Number), pr.Title, pr.URL)
	return protocol.ReviewCommentsPrompt(heading, notes, contents)
}
