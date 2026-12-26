package state

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReviewCommentFilter picks the comments the Review pane's comment column lists.
type ReviewCommentFilter string

const (
	// ReviewCommentsAll lists Kaji notes and pull request threads together.
	ReviewCommentsAll ReviewCommentFilter = "all"
	// ReviewCommentsLocal lists Kaji notes only.
	ReviewCommentsLocal ReviewCommentFilter = "local"
	// ReviewCommentsPR lists pull request threads only.
	ReviewCommentsPR ReviewCommentFilter = "pr"
)

// ReviewComment is one row of the comment column: a Kaji review note or a review thread of the checkout's pull request. Exactly one of Note and Thread is set.
type ReviewComment struct {
	Note   *protocol.ReviewNote
	Thread *protocol.PRThread
}

// ID is the note's or the thread's ID.
func (c ReviewComment) ID() string {
	if c.Thread != nil {
		return c.Thread.ID
	}
	return c.Note.ID
}

// File is the path the comment is on.
func (c ReviewComment) File() string {
	if c.Thread != nil {
		return c.Thread.Path
	}
	return c.Note.File
}

// Lines are the comment's first and last line, from 1; 0 for a thread GitHub no longer places on a line.
func (c ReviewComment) Lines() (start, end int) {
	if th := c.Thread; th != nil {
		if th.StartLine > 0 && th.StartLine < th.Line {
			return th.StartLine, th.Line
		}
		return th.Line, th.Line
	}
	return c.Note.StartLine + 1, max(c.Note.EndLine, c.Note.StartLine) + 1
}

// Location names the comment's place as "file:12" or "file:12-14".
func (c ReviewComment) Location() string {
	start, end := c.Lines()
	switch {
	case start <= 0:
		return c.File()
	case end > start:
		return fmt.Sprintf("%s:%d-%d", c.File(), start, end)
	}
	return fmt.Sprintf("%s:%d", c.File(), start)
}

// Resolved reports a resolved note or thread.
func (c ReviewComment) Resolved() bool {
	if c.Thread != nil {
		return c.Thread.IsResolved
	}
	return c.Note.Resolved
}

// Author is who opened a thread, "" for a note.
func (c ReviewComment) Author() string {
	if c.Thread != nil && len(c.Thread.Comments) > 0 {
		return c.Thread.Comments[0].Author
	}
	return ""
}

// Body is the note's text or the thread's first comment.
func (c ReviewComment) Body() string {
	if c.Thread != nil {
		if len(c.Thread.Comments) == 0 {
			return ""
		}
		return strings.TrimSpace(c.Thread.Comments[0].Body)
	}
	return strings.TrimSpace(c.Note.Body)
}

// Attachment is the comment as a composer chip that carries it into the next prompt: its location, and its text, a thread's replies following its first comment with their authors.
func (c ReviewComment) Attachment() protocol.SessionAttachment {
	var lines []string
	if th := c.Thread; th != nil {
		for _, m := range th.Comments {
			body := strings.TrimSpace(m.Body)
			if body == "" {
				continue
			}
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, m.Author+": "+body)
		}
	} else {
		lines = append(lines, c.Body())
	}
	text, _ := protocol.ClipResponseQuote(strings.Join(lines, "\n"))
	return protocol.SessionAttachment{Type: protocol.AttachmentReviewComment, Name: c.Location(), Path: c.ID(), MimeType: "application/kaji-review-comment", Data: text}
}

// MergeReviewComments lists notes and threads in one order, by file and then by first line, so a file's notes and pull request threads interleave. On the same line notes come before threads, each in the order given.
func MergeReviewComments(notes []protocol.ReviewNote, threads []protocol.PRThread) []ReviewComment {
	out := make([]ReviewComment, 0, len(notes)+len(threads))
	for i := range notes {
		out = append(out, ReviewComment{Note: &notes[i]})
	}
	for i := range threads {
		out = append(out, ReviewComment{Thread: &threads[i]})
	}
	slices.SortStableFunc(out, func(a, b ReviewComment) int {
		if c := cmp.Compare(a.File(), b.File()); c != 0 {
			return c
		}
		as, _ := a.Lines()
		bs, _ := b.Lines()
		if c := cmp.Compare(as, bs); c != 0 {
			return c
		}
		return cmp.Compare(kindRank(a), kindRank(b))
	})
	return out
}

func kindRank(c ReviewComment) int {
	if c.Thread != nil {
		return 1
	}
	return 0
}

// FilterReviewComments keeps the comments filter lists: all of them, the Kaji notes, or the pull request threads.
func FilterReviewComments(comments []ReviewComment, filter ReviewCommentFilter) []ReviewComment {
	if filter != ReviewCommentsLocal && filter != ReviewCommentsPR {
		return comments
	}
	out := make([]ReviewComment, 0, len(comments))
	for _, c := range comments {
		if (c.Thread != nil) == (filter == ReviewCommentsPR) {
			out = append(out, c)
		}
	}
	return out
}

// PRThreads collects a pull request timeline's review threads, each with its replies, in the order they were opened.
func PRThreads(tl *protocol.PRTimeline) []protocol.PRThread {
	if tl == nil {
		return nil
	}
	var out []protocol.PRThread
	for _, e := range protocol.BuildPRTimeline(tl.Items) {
		if e.Thread != nil {
			out = append(out, *e.Thread)
		}
		out = append(out, e.Threads...)
	}
	return out
}

// prTimelineLoad is the pull request activity the comment column and the PR pane show: the timeline of change request number of the checkout (CheckoutID), as last loaded.
type prTimelineLoad struct {
	checkout string
	number   int
	timeline *protocol.PRTimeline
}

// PR is the change request of the selected workspace's checkout, open or not, nil when it has none (tracked).
func (r *ReviewNotesState) PR() *protocol.PullRequestInfo {
	ws := r.app.GitWorkspace()
	st := r.app.CheckoutStatus.Get()
	if ws == nil || st == nil || st.Cwd != ws.Cwd || st.PullRequest == nil {
		return nil
	}
	return st.PullRequest
}

// PRTimeline is the checkout's change request's activity, nil until it loaded (tracked).
func (r *ReviewNotesState) PRTimeline() *protocol.PRTimeline {
	pr := r.PR()
	cur := r.pr.Get()
	if pr == nil || cur.checkout != r.app.CheckoutID() || cur.number != pr.Number {
		return nil
	}
	return cur.timeline
}

// Threads are the checkout's change request's review threads (tracked).
func (r *ReviewNotesState) Threads() []protocol.PRThread {
	return PRThreads(r.PRTimeline())
}

// UnresolvedThreads counts the checkout's change request's review threads still open (tracked).
func (r *ReviewNotesState) UnresolvedThreads() int {
	n := 0
	for _, th := range r.Threads() {
		if !th.IsResolved {
			n++
		}
	}
	return n
}

// Comments are the selected workspace's notes, placed in the diff shown, and its pull request's threads, in MergeReviewComments' order (tracked).
func (r *ReviewNotesState) Comments() []ReviewComment {
	if r.comments != nil {
		return r.comments.Get()
	}
	return MergeReviewComments(AnchorReviewNotes(r.Selected(), r.app.DiffFiles.Get()), r.Threads())
}

// Listed are the comments the column shows under its filter (tracked).
func (r *ReviewNotesState) Listed() []ReviewComment {
	if r.listed != nil {
		return r.listed.Get()
	}
	return FilterReviewComments(r.Comments(), r.Filter.Get())
}

// Sendable are the listed comments still open, which a send includes (tracked).
func (r *ReviewNotesState) Sendable() []ReviewComment {
	var out []ReviewComment
	for _, c := range r.Listed() {
		if !c.Resolved() {
			out = append(out, c)
		}
	}
	return out
}

// ReloadPR fetches the checkout's change request's activity again; the current one stays shown meanwhile.
func (r *ReviewNotesState) ReloadPR() {
	pr := core.Untracked(r.app.Scope, r.PR)
	ws := r.app.GitWorkspace()
	if pr == nil || ws == nil {
		return
	}
	// A load that went out while a reply or resolution was still on its way to the forge, or before one was shown, may not have it, and would undo it on screen; the reload after that change settles the state.
	checkout, number, edits, settled := r.app.checkoutIDOf(*ws), pr.Number, r.edits, len(r.pending.GetUntracked()) == 0
	r.app.LoadPRTimeline(ws.Cwd, number, func(tl *protocol.PRTimeline, err error) {
		if !settled || r.edits != edits {
			return
		}
		// An answer for a checkout or request no longer shown is dropped, so its error does not show on another; the load for the one shown settles the state.
		if pr := core.Untracked(r.app.Scope, r.PR); core.Untracked(r.app.Scope, r.app.CheckoutID) != checkout || pr == nil || pr.Number != number {
			return
		}
		r.PRLoading.Set(false)
		if err != nil {
			r.PRError.Set(err.Error())
			return
		}
		r.PRError.Set("")
		r.pr.Set(prTimelineLoad{checkout: checkout, number: number, timeline: tl})
	})
}

// watchPR loads the checkout's change request's activity while the Review or the PR pane shows, and again when the forge reports the request changed.
func (r *ReviewNotesState) watchPR(cx *core.Scope) {
	s := r.app
	loaded := ""
	cx.Effect(func() {
		shown := func(k PaneKind) bool { return s.ActivePane.Get() == k || s.SplitPane.Get() == k }
		if s.ActiveNav.Get() != NavWorkspace || !shown(PaneDiff) && !shown(PaneGit) {
			return
		}
		pr := r.PR()
		if pr == nil {
			loaded = ""
			return
		}
		key := fmt.Sprintf("%s|%d|%s|%s", s.CheckoutID(), pr.Number, pr.HeadSHA, pr.UpdatedAt.Format(time.RFC3339Nano))
		if key == loaded {
			return
		}
		loaded = key
		cx.Untrack(func() {
			if r.pr.Get().number != pr.Number || r.pr.Get().checkout != s.CheckoutID() {
				r.PRLoading.Set(true)
			}
			r.ReloadPR()
		})
	})
}

// updateThreads shows an optimistic change to the loaded timeline until the forge answers.
func (r *ReviewNotesState) updateThreads(change func(*protocol.PRTimeline) *protocol.PRTimeline) (undo func()) {
	prev := r.pr.GetUntracked()
	next := prev
	next.timeline = change(prev.timeline)
	r.edits++
	r.pr.Set(next)
	// The forge refused the change: show the timeline before it, then the forge's, as other changes may have landed meanwhile.
	return func() {
		r.pr.Set(prev)
		r.ReloadPR()
	}
}

func (r *ReviewNotesState) setThreadPending(id string, on bool) {
	r.pending.Update(func(cur map[string]bool) map[string]bool {
		next := make(map[string]bool, len(cur)+1)
		for k, v := range cur {
			next[k] = v
		}
		if on {
			next[id] = true
		} else {
			delete(next, id)
		}
		return next
	})
}

// ThreadPending reports a thread waiting for the forge to take a reply or a resolution (tracked).
func (r *ReviewNotesState) ThreadPending(id string) bool { return r.pending.Get()[id] }

// ReplyToThread posts a reply to a thread, showing it at once; done gets whether the forge took it, on the UI thread.
func (r *ReviewNotesState) ReplyToThread(id, body string, done func(ok bool)) {
	pr := core.Untracked(r.app.Scope, r.PR)
	body = strings.TrimSpace(body)
	if pr == nil || body == "" {
		done(false)
		return
	}
	undo := r.updateThreads(func(tl *protocol.PRTimeline) *protocol.PRTimeline { return WithPRThreadReply(tl, id, body, time.Now()) })
	r.setThreadPending(id, true)
	r.app.ReplyToPRThread(pr.Number, id, body, func(err error) {
		r.setThreadPending(id, false)
		if err != nil {
			undo()
			done(false)
			return
		}
		done(true)
		r.ReloadPR()
	})
}

// SetThreadResolved resolves or reopens a thread, showing it at once.
func (r *ReviewNotesState) SetThreadResolved(id string, resolved bool) {
	pr := core.Untracked(r.app.Scope, r.PR)
	if pr == nil {
		return
	}
	undo := r.updateThreads(func(tl *protocol.PRTimeline) *protocol.PRTimeline { return WithPRThreadResolved(tl, id, resolved) })
	r.setThreadPending(id, true)
	r.app.SetPRThreadResolved(pr.Number, id, resolved, func(err error) {
		r.setThreadPending(id, false)
		if err != nil {
			undo()
			return
		}
		r.ReloadPR()
	})
}

// SendThread hands one pull request thread to the session on screen, a new one when none is.
func (r *ReviewNotesState) SendThread(id string) {
	for _, c := range core.Untracked(r.app.Scope, r.Comments) {
		if c.Thread != nil && c.Thread.ID == id {
			r.send(r.app.SelectedSessionID.GetUntracked(), []ReviewComment{c})
			return
		}
	}
}

// QuoteToComposer adds a comment to the composer on screen as a chip, to send with the user's next message.
func (r *ReviewNotesState) QuoteToComposer(c ReviewComment) {
	r.app.attachOnce(r.forSession(c).Attachment())
}

// ShowThreads opens the Review pane's comment column on the pull request threads.
func (r *ReviewNotesState) ShowThreads() {
	r.Filter.Set(ReviewCommentsPR)
	r.Fold.Set(ReviewCommentsOpen)
	r.app.ShowReviewPane()
}

// CanPostPRReview reports whether the open notes can go to the checkout's open change request as a review: the diff compares the branch's commits, or the whole branch while nothing is uncommitted, so the notes' lines are the request's lines (tracked).
func (r *ReviewNotesState) CanPostPRReview() bool {
	if pr := r.PR(); pr == nil || pr.State != "open" || r.Filter.Get() == ReviewCommentsPR {
		return false
	}
	switch r.app.DiffMode.Get() {
	case protocol.DiffModeBranchBase:
	case protocol.DiffModeAll:
		if st := r.app.CheckoutStatus.Get(); st == nil || st.Dirty {
			return false
		}
	default:
		return false
	}
	for _, n := range r.Unresolved() {
		if !n.OnOldSide() {
			return true
		}
	}
	return false
}
