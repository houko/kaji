package state

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// forgeAutoAttachDebounce matches Paseo's AUTO_ATTACH_DEBOUNCE_MS (packages/app/src/composer/forge-auto-attach.ts).
const forgeAutoAttachDebounce = 300 * time.Millisecond

// ForgeComposerState backs the composer's forge picker and the auto-attachment of pasted issue / change request URLs. Fields without signals are only touched on the UI thread.
type ForgeComposerState struct {
	Items   *core.Signal[[]protocol.ForgeItem]
	Loading *core.Signal[bool]

	cwd      string
	itemsCwd string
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

func forgeAttachmentRefKey(a protocol.AgentAttachment) string {
	kind := protocol.ForgeItemIssue
	if a.Type == protocol.AttachmentForgeChangeRequest {
		kind = protocol.ForgeItemChangeRequest
	}
	return forgeRefKey(kind, a.Number)
}

// AttachmentKey identifies a pending attachment: forge items by kind and number, agent references by agent, quoted responses and side chat answers by source and text, files by path.
func AttachmentKey(a protocol.AgentAttachment) string {
	switch {
	case protocol.IsForgeAttachment(a):
		return "forge:" + forgeAttachmentRefKey(a)
	case a.Type == protocol.AttachmentAgentRef:
		return "agent:" + a.Path
	case a.Type == protocol.AttachmentResponseQuote, a.Type == protocol.AttachmentSideChatResult:
		return quoteKey(a)
	}
	return a.Path
}

// ForgeAttachmentLabel is the chip text for a forge attachment, e.g. "!9 Cool the engine".
func ForgeAttachmentLabel(a protocol.AgentAttachment) string {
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
	next := append(append([]protocol.AgentAttachment(nil), cur...), att)
	s.PendingAttachments.Set(next)
}

// RemovePendingAttachment detaches one pending attachment. A detached forge item is remembered so auto-attachment does not bring it back while its URL is still in the draft.
func (s *AppState) RemovePendingAttachment(att protocol.AgentAttachment) {
	key := AttachmentKey(att)
	cur := s.PendingAttachments.GetUntracked()
	next := make([]protocol.AgentAttachment, 0, len(cur))
	for _, a := range cur {
		if AttachmentKey(a) != key {
			next = append(next, a)
		}
	}
	s.PendingAttachments.Set(next)
	if protocol.IsForgeAttachment(att) {
		s.ForgeComposer.removed[forgeAttachmentRefKey(att)] = true
	}
	if att.Type == protocol.AttachmentAgentRef {
		s.Chat.removedAgentRefs[att.Path] = true
	}
}

// RefreshForgeItems loads open issues and change requests of the selected workspace's forge for the composer picker.
func (s *AppState) RefreshForgeItems() {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	cwd := ws.Cwd
	if s.ForgeComposer.itemsCwd != cwd {
		s.ForgeComposer.itemsCwd = cwd
		s.ForgeComposer.Items.Set(nil)
	}
	s.ForgeComposer.Loading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		items, err := cl.SearchForgeItems(ctx, protocol.ForgeSearchRequest{Cwd: cwd, Limit: 30})
		s.Scope.Post(func() {
			s.ForgeComposer.Loading.Set(false)
			if ws := s.SelectedWorkspace(); ws == nil || ws.Cwd != cwd {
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
	s.ComposerDraft.Set(v)
	s.ScheduleForgeAutoAttach()
	s.attachMentionedAgents(v)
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
	ws := s.SelectedWorkspace()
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
				if ws := s.SelectedWorkspace(); ws == nil || ws.Cwd != cwd {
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

// LoadAgentPRRefs fetches the change requests linked to every agent; later changes arrive as agent.pr_refs.update events.
func (s *AppState) LoadAgentPRRefs() {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		refs, err := cl.ListAgentPRRefs(ctx, "")
		if err != nil {
			return
		}
		byAgent := map[string][]protocol.AgentPRRef{}
		for _, r := range refs {
			byAgent[r.AgentID] = append(byAgent[r.AgentID], r)
		}
		s.Scope.Post(func() { s.AgentPRRefs.Set(byAgent) })
	}()
}

func (s *AppState) applyAgentPRRefs(update protocol.AgentPRRefsUpdate) {
	next := make(map[string][]protocol.AgentPRRef, len(s.AgentPRRefs.GetUntracked())+1)
	for id, refs := range s.AgentPRRefs.GetUntracked() {
		next[id] = refs
	}
	if len(update.Refs) == 0 {
		delete(next, update.AgentID)
	} else {
		next[update.AgentID] = update.Refs
	}
	s.AgentPRRefs.Set(next)
}

// AgentPRRefsFor returns the change requests linked to one agent (tracked).
func (s *AppState) AgentPRRefsFor(agentID string) []protocol.AgentPRRef {
	return s.AgentPRRefs.Get()[agentID]
}

// forgeWrite runs a change request write against the selected workspace's checkout and reports the outcome to done on the UI thread.
func (s *AppState) forgeWrite(op func(ctx context.Context, cwd string) error, done func(error)) {
	cl := s.Client()
	ws := s.SelectedWorkspace()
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

// PostReviewCommentsAsPRReview submits the pending diff review comments as one comment review with inline comments on change request number, clears them once the forge accepted the review, and then calls done on the UI thread either way.
func (s *AppState) PostReviewCommentsAsPRReview(number int, done func()) {
	comments := s.ReviewComments.GetUntracked()
	if len(comments) == 0 {
		done()
		return
	}
	req := protocol.ForgePRReviewRequest{Number: number, Event: protocol.PRReviewComment}
	for _, c := range comments {
		req.Comments = append(req.Comments, protocol.ForgePRReviewComment{Path: c.File, Line: c.Line + 1, Body: c.Body})
	}
	s.SubmitPRReview(req, func(err error) {
		defer done()
		if err != nil {
			return
		}
		s.ReviewComments.Set(nil)
		s.NotifyInfo(locales.GitPRReviewPosted(s.Scope, len(req.Comments)))
	})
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

// ReviewCommentsPrompt is the review prompt builder shared by the diff pane's "Send to agent" and the PR panel's "Queue for agent": heading, then one bullet per comment at path:line with a few lines of the file around it when its content is known.
func ReviewCommentsPrompt(heading string, comments []ReviewDraftComment, contents map[string]string) string {
	var b strings.Builder
	b.WriteString(heading)
	b.WriteString("\n\n")
	for _, c := range comments {
		loc := c.File
		if c.Line >= 0 {
			loc = fmt.Sprintf("%s:%d", c.File, c.Line+1)
		}
		fmt.Fprintf(&b, "- `%s`: %s\n", loc, c.Body)
		content := contents[c.File]
		if content == "" || c.Line < 0 {
			continue
		}
		lines := strings.Split(content, "\n")
		start := max(c.Line-1, 0)
		end := min(c.Line+2, len(lines))
		if start < end {
			b.WriteString("  ```\n")
			for i := start; i < end; i++ {
				fmt.Fprintf(&b, "  %d | %s\n", i+1, lines[i])
			}
			b.WriteString("  ```\n")
		}
	}
	return b.String()
}

// PRThreadsPrompt batches review threads into one prompt through ReviewCommentsPrompt: each thread becomes a comment at its location carrying the conversation and its URL.
func PRThreadsPrompt(pr protocol.PullRequestInfo, threads []protocol.PRThread, contents map[string]string) string {
	comments := make([]ReviewDraftComment, 0, len(threads))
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
		comments = append(comments, ReviewDraftComment{ID: th.ID, File: th.Path, Line: th.Line - 1, Body: text})
	}
	heading := fmt.Sprintf("Please address these review threads on %s %s (%s):", protocol.ForgeItemLabel(pr.Forge, protocol.ForgeItemChangeRequest, pr.Number), pr.Title, pr.URL)
	return ReviewCommentsPrompt(heading, comments, contents)
}
