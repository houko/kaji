package state

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReviewNotesState holds the Review pane's comments: the diff review notes the daemon keeps per workspace (Orca's durable diff comments), which every client shows, survive restarts and stay pinned after going to a session until they are resolved, and the review threads of the checkout's pull request (review_comments.go).
type ReviewNotesState struct {
	app *AppState
	// byWorkspace maps workspace ID to its notes as the daemon last listed or pushed them.
	byWorkspace *core.Signal[map[string][]protocol.ReviewNote]
	// SendMenuOpen opens the comment column's "Send to…" menu, for the review.sendNotesTo shortcut too.
	SendMenuOpen *core.Signal[bool]
	// Filter is what the comment column lists: everything, the notes or the pull request threads.
	Filter *core.Signal[ReviewCommentFilter]
	// Fold is whether the comments under the diff show their list or only their header line. Beside the diff they always show it.
	Fold *core.Signal[ReviewCommentsFold]
	// PRLoading is set while the open pull request's activity loads for the first time, and PRError holds why the last load failed.
	PRLoading *core.Signal[bool]
	PRError   *core.Signal[string]

	// drafts maps a checkout (CheckoutID) to the comment the phone's Review page has open, which outlives that page.
	drafts *core.Signal[map[string]ReviewDraft]

	pr      *core.Signal[prTimelineLoad]
	pending *core.Signal[map[string]bool]
	// edits counts the optimistic changes shown over the loaded timeline (updateThreads); a load started before the latest one, or while one was pending, is dropped (ReloadPR).
	edits int

	// Memoized anchored notes & comment lists so diff views and the comment column anchor once per diff/note change.
	anchored       *core.Memo[[]protocol.ReviewNote]
	anchoredByFile *core.Memo[map[string][]protocol.ReviewNote]
	comments       *core.Memo[[]ReviewComment]
	listed         *core.Memo[[]ReviewComment]
}

// ReviewCommentsFold is what the user chose for the comments under the diff.
type ReviewCommentsFold string

const (
	// ReviewCommentsByRoom folds them in a pane too short for both, where the diff goes first.
	ReviewCommentsByRoom ReviewCommentsFold = ""
	ReviewCommentsOpen   ReviewCommentsFold = "open"
	ReviewCommentsFolded ReviewCommentsFold = "folded"
)

// ReviewDraft is a comment being written. Its AnchorText keeps it on its lines while the file changes.
type ReviewDraft struct {
	Note protocol.ReviewNote
	// Saving is set until the host has answered.
	Saving bool
}

func newReviewNotesState(cx *core.Scope, s *AppState) *ReviewNotesState {
	r := &ReviewNotesState{
		app:          s,
		byWorkspace:  core.NewSignalFunc(cx, map[string][]protocol.ReviewNote(nil), nil),
		SendMenuOpen: core.NewSignal(cx, false),
		Filter:       core.NewSignal(cx, ReviewCommentsAll),
		Fold:         core.NewSignal(cx, ReviewCommentsByRoom),
		PRLoading:    core.NewSignal(cx, false),
		PRError:      core.NewSignal(cx, ""),
		drafts:       core.NewSignalFunc(cx, map[string]ReviewDraft(nil), nil),
		pr:           core.NewSignalFunc(cx, prTimelineLoad{}, nil),
		pending:      core.NewSignalFunc(cx, map[string]bool(nil), nil),
	}
	type anchoredFileStamp struct {
		path       string
		present    bool
		binary     bool
		tooLarge   bool
		deferred   bool
		oldContent string
		newContent string
	}
	var (
		prevSelPtr   uintptr
		prevSelLen   int
		prevFiles    []anchoredFileStamp
		prevFileIdx  map[string]int
		prevAnchored []protocol.ReviewNote
		hasPrev      bool
	)
	r.anchored = core.NewMemoFunc(cx, func() []protocol.ReviewNote {
		sel := r.Selected()
		if len(sel) == 0 {
			hasPrev = false
			prevAnchored = nil
			return nil
		}
		files := r.app.DiffFiles.Get()
		selPtr := sliceDataPtr(sel)
		if hasPrev && selPtr == prevSelPtr && len(sel) == prevSelLen {
			// Verify only the files referenced by notes (last-wins matching AnchorReviewNotes).
			// Track which stamped files we saw and whether each matches the last entry in files.
			var seenBuf [32]int
			var lastIdx []int
			if len(prevFiles) <= len(seenBuf) {
				lastIdx = seenBuf[:len(prevFiles)]
			} else {
				lastIdx = make([]int, len(prevFiles))
			}
			for i := range lastIdx {
				lastIdx[i] = -1
			}
			for i := range files {
				if slot, ok := prevFileIdx[files[i].Path]; ok {
					lastIdx[slot] = i
				}
			}
			unchanged := true
			for slot := range prevFiles {
				st := &prevFiles[slot]
				fi := lastIdx[slot]
				if fi < 0 {
					if st.present {
						unchanged = false
						break
					}
					continue
				}
				f := &files[fi]
				if !st.present || f.Binary != st.binary || f.TooLarge != st.tooLarge || f.Deferred != st.deferred ||
					f.OldContent != st.oldContent || f.NewContent != st.newContent {
					unchanged = false
					break
				}
			}
			if unchanged {
				return prevAnchored
			}
		}
		out := AnchorReviewNotes(sel, files)
		prevSelPtr = selPtr
		prevSelLen = len(sel)
		if prevFileIdx == nil {
			prevFileIdx = make(map[string]int, len(sel))
		} else {
			clear(prevFileIdx)
		}
		prevFiles = prevFiles[:0]
		for i := range sel {
			p := sel[i].File
			if _, ok := prevFileIdx[p]; !ok {
				prevFileIdx[p] = len(prevFiles)
				prevFiles = append(prevFiles, anchoredFileStamp{path: p})
			}
		}
		for i := range files {
			if slot, ok := prevFileIdx[files[i].Path]; ok {
				f := &files[i]
				prevFiles[slot] = anchoredFileStamp{
					path:       f.Path,
					present:    true,
					binary:     f.Binary,
					tooLarge:   f.TooLarge,
					deferred:   f.Deferred,
					oldContent: f.OldContent,
					newContent: f.NewContent,
				}
			}
		}
		prevAnchored = out
		hasPrev = true
		return out
	}, func(a, b []protocol.ReviewNote) bool {
		if len(a) != len(b) {
			return false
		}
		if len(a) == 0 || unsafe.SliceData(a) == unsafe.SliceData(b) {
			return true
		}
		return slices.Equal(a, b)
	})
	r.anchoredByFile = core.NewMemoFunc(cx, func() map[string][]protocol.ReviewNote {
		anchored := r.anchored.Get()
		if len(anchored) == 0 {
			return nil
		}
		counts := make(map[string]int, len(anchored))
		for i := range anchored {
			counts[anchored[i].File]++
		}
		slab := make([]protocol.ReviewNote, len(anchored))
		m := make(map[string][]protocol.ReviewNote, len(counts))
		off := 0
		for i := range anchored {
			f := anchored[i].File
			if _, ok := m[f]; !ok {
				cnt := counts[f]
				m[f] = slab[off : off : off+cnt]
				off += cnt
			}
			m[f] = append(m[f], anchored[i])
		}
		return m
	}, nil)
	r.comments = core.NewMemoFunc(cx, func() []ReviewComment {
		return MergeReviewComments(r.anchored.Get(), r.Threads())
	}, nil)
	r.listed = core.NewMemoFunc(cx, func() []ReviewComment {
		return FilterReviewComments(r.comments.Get(), r.Filter.Get())
	}, nil)
	r.watchPR(cx)
	return r
}

// Anchored returns the selected workspace's notes anchored once against the current diff files (tracked, memoized).
func (r *ReviewNotesState) Anchored() []protocol.ReviewNote {
	if r.anchored != nil {
		return r.anchored.Get()
	}
	return AnchorReviewNotes(r.Selected(), r.app.DiffFiles.Get())
}

// AnchoredForFile returns the selected workspace's anchored notes for path in O(1) using the memoized per-file index (tracked).
func (r *ReviewNotesState) AnchoredForFile(path string) []protocol.ReviewNote {
	if r.anchoredByFile != nil {
		return r.anchoredByFile.Get()[path]
	}
	var out []protocol.ReviewNote
	for _, n := range AnchorReviewNotes(r.Selected(), r.app.DiffFiles.Get()) {
		if n.File == path {
			out = append(out, n)
		}
	}
	return out
}

// Selected returns the selected workspace's notes in the order they were written, and of a folder with several repositories those on files of the chosen one, named from its root as its diff does (tracked).
func (r *ReviewNotesState) Selected() []protocol.ReviewNote {
	notes := r.byWorkspace.Get()[r.app.SelectedWorkspaceID.Get()]
	repository := r.app.ActiveRepository()
	if repository == "" {
		ws := r.app.SelectedWorkspace()
		if ws == nil || len(ws.ExtraDirs) == 0 {
			return notes
		}
		// Those on files of a further folder are about its repository.
		return slices.DeleteFunc(slices.Clone(notes), func(n protocol.ReviewNote) bool { return r.app.ExtraDirOf(n.File) != "" })
	}
	var out []protocol.ReviewNote
	for _, n := range notes {
		if file, ok := strings.CutPrefix(n.File, repository+"/"); ok {
			n.File = file
			out = append(out, n)
		}
	}
	return out
}

// stored is n as the host and the sessions know it, with its file named from the workspace's folder.
func (r *ReviewNotesState) stored(n protocol.ReviewNote) protocol.ReviewNote {
	n.File = r.app.inWorkspace(n.File)
	return n
}

// Unresolved returns the selected workspace's notes still open, which the next send includes (tracked).
func (r *ReviewNotesState) Unresolved() []protocol.ReviewNote {
	var out []protocol.ReviewNote
	for _, n := range r.Selected() {
		if !n.Resolved {
			out = append(out, n)
		}
	}
	return out
}

// apply shows a workspace's notes as the daemon listed or pushed them.
func (r *ReviewNotesState) apply(update protocol.ReviewNotesUpdate) {
	if update.WorkspaceID == "" {
		return
	}
	next := make(map[string][]protocol.ReviewNote, len(r.byWorkspace.GetUntracked())+1)
	for id, notes := range r.byWorkspace.GetUntracked() {
		next[id] = notes
	}
	next[update.WorkspaceID] = update.Notes
	r.byWorkspace.Set(next)
}

// change runs a note request for the selected workspace and shows the notes the daemon answers with, or the error.
func (r *ReviewNotesState) change(op func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error)) {
	r.changeThen(op, func(bool) {})
}

// changeThen is change, and runs done on the UI thread with whether the daemon took it.
func (r *ReviewNotesState) changeThen(op func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error), done func(ok bool)) {
	cl := r.app.Client()
	wsID := r.app.SelectedWorkspaceID.GetUntracked()
	if cl == nil || wsID == "" {
		done(false)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		update, err := op(ctx, cl, wsID)
		r.app.Scope.Post(func() {
			if err != nil {
				r.app.NotifyError(err.Error())
				done(false)
				return
			}
			r.apply(update)
			done(true)
		})
	}()
}

// Add saves a new note on the selected workspace.
func (r *ReviewNotesState) Add(n protocol.ReviewNote) {
	n = r.stored(n)
	r.change(func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error) {
		return cl.UpsertReviewNotes(ctx, wsID, []protocol.ReviewNote{n})
	})
}

// Draft returns the comment being written in the selected workspace's checkout, on the lines its text has moved to (tracked).
func (r *ReviewNotesState) Draft() (ReviewDraft, bool) {
	d, ok := r.drafts.Get()[r.app.CheckoutID()]
	if ok {
		d.Note = AnchorReviewNotes([]protocol.ReviewNote{d.Note}, r.app.DiffFiles.Get())[0]
	}
	return d, ok
}

// SetDraft keeps n as the comment being written in the selected workspace's checkout.
func (r *ReviewNotesState) SetDraft(n protocol.ReviewNote) {
	r.setDraft(r.app.CheckoutID(), &ReviewDraft{Note: n})
}

// DropDraft gives up the comment being written in the selected workspace's checkout.
func (r *ReviewNotesState) DropDraft() {
	r.setDraft(r.app.CheckoutID(), nil)
}

func (r *ReviewNotesState) setDraft(checkout string, d *ReviewDraft) {
	next := maps.Clone(r.drafts.GetUntracked())
	if next == nil {
		next = map[string]ReviewDraft{}
	}
	delete(next, checkout)
	if d != nil && checkout != "" {
		next[checkout] = *d
	}
	r.drafts.Set(next)
}

// SaveDraft saves the comment being written, which stays until the host has it.
func (r *ReviewNotesState) SaveDraft() {
	checkout := r.app.CheckoutID()
	var d ReviewDraft
	r.app.Scope.Untrack(func() { d, _ = r.Draft() })
	if d.Saving || strings.TrimSpace(d.Note.Body) == "" {
		return
	}
	if d.Note.ID == "" {
		// The host may store a comment whose answer is then lost: under the same ID, saving it again does not write it twice.
		d.Note.ID = "rn-" + uuid.NewString()[:12]
	}
	d.Saving = true
	r.setDraft(checkout, &d)
	note := r.stored(d.Note)
	r.changeThen(func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error) {
		return cl.UpsertReviewNotes(ctx, wsID, []protocol.ReviewNote{note})
	}, func(ok bool) {
		switch cur, open := r.drafts.GetUntracked()[checkout]; {
		case !open || cur.Note.ID != d.Note.ID:
			// Given up or replaced meanwhile.
		case ok:
			r.setDraft(checkout, nil)
		default:
			d.Saving = false
			r.setDraft(checkout, &d)
		}
	})
}

// Delete deletes one note.
func (r *ReviewNotesState) Delete(id string) {
	r.change(func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error) {
		return cl.DeleteReviewNotes(ctx, wsID, []string{id}, false)
	})
}

// ClearAll deletes every note Selected returns.
func (r *ReviewNotesState) ClearAll() {
	if ws := r.app.SelectedWorkspace(); r.app.ActiveRepository() != "" || ws != nil && len(ws.ExtraDirs) > 0 {
		var ids []string
		for _, n := range r.Selected() {
			ids = append(ids, n.ID)
		}
		r.change(func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error) {
			return cl.DeleteReviewNotes(ctx, wsID, ids, false)
		})
		return
	}
	r.change(func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error) {
		return cl.DeleteReviewNotes(ctx, wsID, nil, true)
	})
}

// SetResolved resolves or reopens one note.
func (r *ReviewNotesState) SetResolved(id string, resolved bool) {
	r.change(func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error) {
		return cl.ResolveReviewNotes(ctx, wsID, []string{id}, resolved)
	})
}

// TargetSessions lists the selected workspace's top-level sessions a review can go to (tracked).
func (r *ReviewNotesState) TargetSessions() []protocol.SessionSnapshot {
	wsID := r.app.SelectedWorkspaceID.Get()
	var out []protocol.SessionSnapshot
	for _, a := range r.app.Sessions.Get() {
		if a.WorkspaceID == wsID && wsID != "" && !a.Archived && a.ParentSessionID == "" {
			out = append(out, a)
		}
	}
	return out
}

// SendTo sends the open comments the column lists, notes and pull request threads, as one prompt to sessionID, or to a new session in the workspace when sessionID is empty, and reports whether there was any. The notes are marked sent and stay pinned, so the user can check the revision and resolve them; the next send includes the ones still open (Orca's "Send notes to" menu).
func (r *ReviewNotesState) SendTo(sessionID string) bool {
	if r.app.SelectedWorkspaceID.GetUntracked() == "" {
		return false
	}
	return r.send(sessionID, core.Untracked(r.app.Scope, r.Sendable))
}

// send sends comments as one prompt to sessionID, a new session when "", and opens the chat on it.
func (r *ReviewNotesState) send(sessionID string, comments []ReviewComment) bool {
	app := r.app
	var notes []protocol.ReviewNote
	var threads []protocol.PRThread
	for _, c := range comments {
		c = r.forSession(c)
		if c.Thread != nil {
			threads = append(threads, *c.Thread)
		} else {
			notes = append(notes, *c.Note)
		}
	}
	pr := core.Untracked(app.Scope, r.PR)
	if pr == nil {
		threads = nil
	}
	if len(notes) == 0 && len(threads) == 0 {
		return false
	}
	contents := make(map[string]string)
	for _, f := range app.DiffFiles.GetUntracked() {
		contents[app.inWorkspace(f.Path)] = f.NewContent
	}
	var parts []string
	if len(notes) > 0 {
		parts = append(parts, protocol.ReviewCommentsPrompt("Please address these inline code review comments:", notes, contents))
	}
	if len(threads) > 0 {
		parts = append(parts, app.InRepository(PRThreadsPrompt(*pr, threads, contents)))
	}
	r.SendMenuOpen.Set(false)
	app.ActivePane.Set(PaneChat)
	if sessionID == "" {
		app.SelectedSessionID.Set("")
	} else if sessionID != app.SelectedSessionID.GetUntracked() {
		app.SelectSession(sessionID)
	}
	// The review goes on its own, leaving the composer's draft and attachments for the user's next message.
	app.dispatchPrompt(strings.Join(parts, "\n\n"), nil, false, sendForeground)
	if len(notes) == 0 {
		return true
	}
	ids := make([]string, len(notes))
	for i, n := range notes {
		ids[i] = n.ID
	}
	r.change(func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error) {
		return cl.MarkReviewNotesSent(ctx, wsID, ids)
	})
	return true
}

// forSession is c with its file named from the workspace's folder, where the sessions work.
func (r *ReviewNotesState) forSession(c ReviewComment) ReviewComment {
	if c.Thread != nil {
		th := *c.Thread
		th.Path = r.app.inWorkspace(th.Path)
		return ReviewComment{Thread: &th}
	}
	n := r.stored(*c.Note)
	return ReviewComment{Note: &n}
}

// PostAsPRReview submits the unresolved new-side notes as one comment review with inline comments on change request number and deletes them once the forge accepted it, since they then live on as the PR's review threads; done runs on the UI thread either way.
func (r *ReviewNotesState) PostAsPRReview(number int, done func()) {
	app := r.app
	var ids []string
	req := protocol.ForgePRReviewRequest{Number: number, Event: protocol.PRReviewComment}
	for _, n := range AnchorReviewNotes(r.Unresolved(), app.DiffFiles.GetUntracked()) {
		if n.OnOldSide() {
			continue
		}
		c := protocol.ForgePRReviewComment{Path: n.File, Line: n.EndLine + 1, Body: n.Body}
		if n.StartLine < n.EndLine {
			c.StartLine = n.StartLine + 1
		}
		req.Comments = append(req.Comments, c)
		ids = append(ids, n.ID)
	}
	if len(ids) == 0 {
		done()
		return
	}
	app.SubmitPRReview(req, func(err error) {
		defer done()
		if err != nil {
			return
		}
		app.NotifyInfo(locales.GitPRReviewPosted(app.Scope, len(req.Comments)))
		r.change(func(ctx context.Context, cl *client.Client, wsID string) (protocol.ReviewNotesUpdate, error) {
			return cl.DeleteReviewNotes(ctx, wsID, ids, false)
		})
	})
}

// AnchorReviewNotes places notes in the diff files shown: each follows its anchor text in its side's content there, as the daemon does against the working tree, so the diff of the index, a branch or a turn shows it at the right line too. Notes on files the diff leaves out, or carries without contents, keep the daemon's lines.
func AnchorReviewNotes(notes []protocol.ReviewNote, files []protocol.CheckoutDiffFile) []protocol.ReviewNote {
	if len(notes) == 0 {
		return []protocol.ReviewNote{}
	}
	out := make([]protocol.ReviewNote, len(notes))
	if len(files) == 0 {
		copy(out, notes)
		return out
	}
	// For a handful of notes against many files, scan backwards (last wins) without allocating a map.
	if len(notes) <= 4 && len(files) > 8 {
		for i, n := range notes {
			out[i] = n
			for j := len(files) - 1; j >= 0; j-- {
				f := &files[j]
				if f.Path != n.File {
					continue
				}
				if !f.Binary && !f.TooLarge && !f.Deferred {
					content := f.NewContent
					if n.OnOldSide() {
						content = f.OldContent
					}
					out[i] = protocol.ReanchorReviewNote(n, content)
				}
				break
			}
		}
		return out
	}
	// Index only the file paths referenced by notes (storing slice index int instead of copying CheckoutDiffFile structs).
	byPath := make(map[string]int, len(notes))
	for i := range notes {
		byPath[notes[i].File] = -1
	}
	for i := range files {
		p := files[i].Path
		if _, wanted := byPath[p]; wanted {
			byPath[p] = i
		}
	}
	for i, n := range notes {
		out[i] = n
		fi, ok := byPath[n.File]
		if !ok || fi < 0 {
			continue
		}
		f := &files[fi]
		if f.Binary || f.TooLarge || f.Deferred {
			continue
		}
		content := f.NewContent
		if n.OnOldSide() {
			content = f.OldContent
		}
		out[i] = protocol.ReanchorReviewNote(n, content)
	}
	return out
}
