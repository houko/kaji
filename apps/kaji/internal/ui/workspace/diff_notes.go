package workspace

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/nsgo-dev/nsgo/base"
	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DiffNoteDraft is the review note being written: its file, side and lines (from 0).
type DiffNoteDraft struct {
	Path       string
	Side       protocol.ReviewNoteSide
	Start, End int
}

// diffNoteHooks connect the stacked diffs to the diff pane's notes: start opens the note composer on lines of a file, selectLines reports the lines selected on a file's numbers, nil when none, which the 'c' key writes a note on, and reveal scrolls to the file a note picked in the notes list is on.
type diffNoteHooks struct {
	start       func(path string, lines basediff.LineRange)
	selectLines func(path string, lines *basediff.LineRange)
	reveal      *core.Signal[string]
	anchored    func() anchoredNotesIndex
}

// anchoredNotesIndex holds a workspace's review notes anchored once against the current diff files, indexed by file path and note ID for O(1) lookup across stacked file views.
type anchoredNotesIndex struct {
	byFile map[string][]protocol.ReviewNote
	byID   map[string]protocol.ReviewNote
}

func newAnchoredNotesMemo(cx *core.Scope, app *state.AppState) *core.Memo[anchoredNotesIndex] {
	return core.NewMemoFunc(cx, func() anchoredNotesIndex {
		anchored := app.ReviewNotes.Anchored()
		if len(anchored) == 0 {
			return anchoredNotesIndex{}
		}
		counts := make(map[string]int, len(anchored))
		for i := range anchored {
			counts[anchored[i].File]++
		}
		slab := make([]protocol.ReviewNote, len(anchored))
		idx := anchoredNotesIndex{
			byFile: make(map[string][]protocol.ReviewNote, len(counts)),
			byID:   make(map[string]protocol.ReviewNote, len(anchored)),
		}
		off := 0
		for i := range anchored {
			n := anchored[i]
			if _, ok := idx.byFile[n.File]; !ok {
				cnt := counts[n.File]
				idx.byFile[n.File] = slab[off : off : off+cnt]
				off += cnt
			}
			idx.byFile[n.File] = append(idx.byFile[n.File], n)
			idx.byID[n.ID] = n
		}
		return idx
	}, anchoredNotesIndexEqual)
}

func anchoredNotesIndexEqual(a, b anchoredNotesIndex) bool {
	if len(a.byID) != len(b.byID) || len(a.byFile) != len(b.byFile) {
		return false
	}
	for id, na := range a.byID {
		nb, ok := b.byID[id]
		if !ok || na != nb {
			return false
		}
	}
	for f, la := range a.byFile {
		lb, ok := b.byFile[f]
		if !ok || !slices.Equal(la, lb) {
			return false
		}
	}
	return true
}

// NewReviewNote is a note on the draft's lines, anchored to their text in the files the pane shows, which carry the contents of generated files loaded on request.
func NewReviewNote(files []protocol.CheckoutDiffFile, d DiffNoteDraft, body string) protocol.ReviewNote {
	n := protocol.ReviewNote{File: d.Path, Side: d.Side, StartLine: d.Start, EndLine: d.End, Body: body}
	for _, f := range files {
		if f.Path != d.Path {
			continue
		}
		content := f.NewContent
		if d.Side == protocol.ReviewNoteSideOld {
			content = f.OldContent
		}
		n.AnchorText = protocol.ReviewNoteAnchor(content, d.Start, d.End)
		break
	}
	return n
}

// NoteSide is the review note side of a diff side.
func NoteSide(s basediff.Side) protocol.ReviewNoteSide {
	if s == basediff.Old {
		return protocol.ReviewNoteSideOld
	}
	return protocol.ReviewNoteSideNew
}

// noteLines names a note's lines, "L4" or "L4–6".
func noteLines(start, end int) string {
	if end > start {
		return fmt.Sprintf("L%d–%d", start+1, end+1)
	}
	return fmt.Sprintf("L%d", start+1)
}

// FileReviewNotes are the selected workspace's notes on path, placed in the diff shown (tracked).
func FileReviewNotes(app *state.AppState, path string) []protocol.ReviewNote {
	return app.ReviewNotes.AnchoredForFile(path)
}

func notesToAnnotations(notes []protocol.ReviewNote) []basediff.Annotation {
	if len(notes) == 0 {
		return nil
	}
	out := make([]basediff.Annotation, 0, len(notes))
	for _, n := range notes {
		side := basediff.New
		if n.OnOldSide() {
			side = basediff.Old
		}
		out = append(out, basediff.Annotation{ID: n.ID, Side: side, Line: n.EndLine})
	}
	return out
}

type annotationCacheEntry struct {
	notes  []protocol.ReviewNote // keeps backing array pinned so SliceData identity cannot be reused by GC
	byFile map[string][]basediff.Annotation
}

var reviewAnnotationCache atomic.Pointer[annotationCacheEntry]

func cachedAnnotationsByFile(anchored []protocol.ReviewNote) map[string][]basediff.Annotation {
	if len(anchored) == 0 {
		return nil
	}
	if entry := reviewAnnotationCache.Load(); entry != nil && len(entry.notes) == len(anchored) && unsafe.SliceData(entry.notes) == unsafe.SliceData(anchored) {
		return entry.byFile
	}
	counts := make(map[string]int, len(anchored))
	for i := range anchored {
		counts[anchored[i].File]++
	}
	slab := make([]basediff.Annotation, len(anchored))
	byFile := make(map[string][]basediff.Annotation, len(counts))
	off := 0
	for i := range anchored {
		n := &anchored[i]
		if _, ok := byFile[n.File]; !ok {
			cnt := counts[n.File]
			byFile[n.File] = slab[off : off : off+cnt]
			off += cnt
		}
		side := basediff.New
		if n.OnOldSide() {
			side = basediff.Old
		}
		byFile[n.File] = append(byFile[n.File], basediff.Annotation{ID: n.ID, Side: side, Line: n.EndLine})
	}
	reviewAnnotationCache.Store(&annotationCacheEntry{notes: anchored, byFile: byFile})
	return byFile
}

// ReviewNoteAnnotations are a file's notes as the diff view's annotations, each under the last of its lines.
func ReviewNoteAnnotations(app *state.AppState, path func() string) func() []basediff.Annotation {
	return func() []basediff.Annotation {
		anchored := app.ReviewNotes.Anchored()
		if len(anchored) == 0 {
			return nil
		}
		return cachedAnnotationsByFile(anchored)[path()]
	}
}

// reviewNoteAnnotationsWith reads a file's annotations from the shared anchored index and deduplicates with slices.Equal so unchanged files skip diff view relayouts.
func reviewNoteAnnotationsWith(cx *core.Scope, idx func() anchoredNotesIndex, path func() string) func() []basediff.Annotation {
	return core.NewMemoFunc(cx, func() []basediff.Annotation {
		return notesToAnnotations(idx().byFile[path()])
	}, slices.Equal).Get
}

// reviewNoteCard is a note under its lines (Orca's DiffCommentCard): its lines and state over its body with Resolve and Delete; a resolved note collapses to one muted line with Reopen.
func reviewNoteCard(cx *core.Scope, app *state.AppState, path func() string, id string) core.Node {
	return reviewNoteCardWith(cx, app, nil, path, id)
}

func reviewNoteCardWith(cx *core.Scope, app *state.AppState, idx func() anchoredNotesIndex, path func() string, id string) core.Node {
	colors := ui.ColorsOf(cx)
	note := core.NewMemo(cx, func() protocol.ReviewNote {
		if idx != nil {
			if n, ok := idx().byID[id]; ok {
				return n
			}
			return protocol.ReviewNote{ID: id}
		}
		for _, n := range FileReviewNotes(app, path()) {
			if n.ID == id {
				return n
			}
		}
		return protocol.ReviewNote{ID: id}
	})
	deleteBtn := motion.IconButton{
		TestID:    "review-note-delete-" + id,
		Icon:      lucide.Trash,
		Size:      22,
		LabelFunc: func() string { return locales.ActionDelete(cx) },
		OnPress:   func() { app.ReviewNotes.Delete(id) },
	}
	return core.Show{
		When: func() bool { return note.Get().Resolved },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "review-note-resolved-" + id,
				Style: core.Style{
					Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8,
					Padding: core.Symmetric(3, 10), CornerRadius: 6, BorderWidth: 1,
				},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
				Children: []core.Node{
					theme.Icon(lucide.CircleCheck, 13, colors.Up),
					core.Text{
						ContentFunc: func() string { return note.Get().Body },
						MaxLines:    1,
						Style:       core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
					motion.Action{
						TestID:   "review-note-reopen-" + id,
						TextFunc: func() string { return locales.DiffNoteReopen(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.ReviewNotes.SetResolved(id, false) },
					},
					deleteBtn,
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "review-note-" + id,
				Style: core.Style{
					Gap: 4, Padding: core.Symmetric(6, 10), CornerRadius: 6, BorderWidth: 1,
				},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} },
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							theme.Textf(func() string { n := note.Get(); return noteLines(n.StartLine, n.EndLine) }, 11.5, ui.Medium, colors.Muted),
							reviewNoteBadges(cx, note.Get),
							core.View{Style: core.Style{FlexGrow: 1}},
							motion.Action{
								TestID:   "review-note-resolve-" + id,
								TextFunc: func() string { return locales.DiffNoteResolve(cx) },
								Icon:     lucide.Check,
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ReviewNotes.SetResolved(id, true) },
							},
							deleteBtn,
						},
					},
					reviewNoteAuthor(cx, app, note.Get, "review-note-author-"),
					core.Text{
						ContentFunc: func() string { return note.Get().Body },
						Style:       core.Style{FontSize: 12.5},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
				},
			}
		},
	}
}

// reviewNoteBadges mark a note outdated, when its lines are gone, and sent, once it went to a session.
func reviewNoteBadges(cx *core.Scope, note func() protocol.ReviewNote) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			core.Show{
				When: func() bool { return note().Outdated },
				Then: func(cx *core.Scope) core.Node {
					return motion.Badge{TextFunc: func() string { return locales.DiffNoteOutdated(cx) }, Variant: ui.BadgeWarn}
				},
			},
			core.Show{
				When: func() bool { return !note().SentAt.IsZero() },
				Then: func(cx *core.Scope) core.Node {
					return motion.Badge{TextFunc: func() string { return locales.DiffNoteSent(cx) }}
				},
			},
		},
	}
}

// reviewCommentColumnWidth is the comment column's width beside the diff; reviewCommentColumnMinPane is the narrowest pane that keeps it there rather than under the diff.
const (
	reviewCommentColumnWidth   = 300
	reviewCommentColumnMinPane = 880
)

// Under the diff the open comments take reviewCommentsShare of the height, and at least reviewCommentsMinHeight. A pane that would leave the diff less than reviewDiffMinHeight folds them.
const (
	reviewCommentsShare     = 0.4
	reviewCommentsMinHeight = 160
	reviewDiffMinHeight     = 200
)

// reviewCommentsRoom decides how much of the comments the pane shows (all tracked).
type reviewCommentsRoom struct {
	app    *state.AppState
	beside func() bool
	height func() core.Points
}

// folds reports whether the header folds the list: only under the diff, and only when there is one.
func (r reviewCommentsRoom) folds() bool {
	return !r.beside() && len(r.app.ReviewNotes.Listed()) > 0
}

// lists reports whether the list shows. The header counts the comments, so an empty list has nothing to add under the diff.
func (r reviewCommentsRoom) lists() bool {
	if r.beside() {
		return true
	}
	if !r.folds() {
		return false
	}
	switch r.app.ReviewNotes.Fold.Get() {
	case state.ReviewCommentsOpen:
		return true
	case state.ReviewCommentsFolded:
		return false
	}
	return r.height()*(1-reviewCommentsShare) >= reviewDiffMinHeight
}

// sends reports whether the buttons that send the comments show: with the list, and folded while there is something to send or their menu is open.
func (r reviewCommentsRoom) sends() bool {
	return r.lists() || len(r.app.ReviewNotes.Sendable()) > 0 || r.app.ReviewNotes.SendMenuOpen.Get()
}

func (r reviewCommentsRoom) toggle() {
	fold := state.ReviewCommentsOpen
	if core.Untracked(r.app.Scope, r.lists) {
		fold = state.ReviewCommentsFolded
	}
	r.app.ReviewNotes.Fold.Set(fold)
}

// reviewCommentColumn is the Review pane's comment column (wireframe §6): the workspace's Kaji notes (●) and its pull request's review threads (◆) in one list by file and line, filtered to all, the local notes or the PR's. Each comment opens its file and can be quoted into the composer; a thread can be replied to, resolved and handed to the session. The footer sends the open comments to the session on screen, or through "Send to…" to another session, a new one, or the pull request as a review.
func reviewCommentColumn(cx *core.Scope, app *state.AppState, room reviewCommentsRoom, reveal func(path string)) core.Node {
	colors := ui.ColorsOf(cx)
	notes := app.ReviewNotes
	confirmClear := core.NewSignal(cx, false)
	postingPRReview := core.NewSignal(cx, false)
	replyThread := core.NewSignal(cx, "")
	replyText := core.NewSignal(cx, "")
	// A reply being written belongs to the checkout it was started in.
	cx.Effect(func() {
		app.CheckoutID()
		cx.Untrack(func() { replyThread.Set(""); replyText.Set("") })
	})
	filterButton := func(f state.ReviewCommentFilter, text string) core.Node {
		return motion.ToggleButton{
			TestID: "review-comments-filter-" + string(f),
			Text:   text,
			On:     func() bool { return notes.Filter.Get() == f },
			OnChange: func(bool) {
				notes.Filter.Set(f)
				notes.Fold.Set(state.ReviewCommentsOpen)
			},
		}
	}
	targetName := func() string {
		if a := app.SelectedSession(); a != nil {
			if a.Title != "" {
				return a.Title
			}
			return a.Provider
		}
		return ""
	}

	count := func() string { return locales.DiffComments(cx, len(notes.Listed())) }
	header := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(6, 10), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink, Wrap: core.Wrap},
		StyleFunc: func() core.Style {
			return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			core.Show{
				When: room.folds,
				Then: func(cx *core.Scope) core.Node {
					return motion.Button{
						TestID:    "review-comments-fold",
						LabelFunc: count,
						Expanded:  room.lists,
						OnPress:   func(core.PressEvent) { room.toggle() },
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(2, 4), CornerRadius: 6},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
						Children: []core.Node{
							theme.IconOf(func() *core.SVG {
								if room.lists() {
									return lucide.ChevronDown()
								}
								return lucide.ChevronRight()
							}, 14, colors.Muted),
							theme.Textf(count, 12, ui.Semibold, colors.Text),
						},
					}
				},
				Else: func(*core.Scope) core.Node { return theme.Textf(count, 12, ui.Semibold, colors.Text) },
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			ui.ToggleGroup{
				TestID: "review-comments-filter",
				Label:  locales.DiffCommentsFilter(cx),
				Children: []core.Node{
					filterButton(state.ReviewCommentsAll, locales.DiffCommentsAll(cx)),
					filterButton(state.ReviewCommentsLocal, locales.DiffCommentsLocal(cx)),
					filterButton(state.ReviewCommentsPR, locales.DiffCommentsPR(cx)),
				},
			},
			core.Show{
				// Clear all deletes the Kaji notes, so it shows only where they are listed.
				When: func() bool { return len(notes.Selected()) > 0 && notes.Filter.Get() != state.ReviewCommentsPR },
				Then: func(cx *core.Scope) core.Node {
					return motion.IconButton{
						TestID:    "review-notes-clear",
						Icon:      lucide.Trash,
						Size:      24,
						LabelFunc: func() string { return locales.DiffNotesClearAll(cx) },
						OnPress:   func() { confirmClear.Set(true) },
					}
				},
			},
		},
	}

	status := core.Show{
		When: func() bool {
			return notes.Filter.Get() != state.ReviewCommentsLocal && notes.PR() != nil && (notes.PRLoading.Get() || notes.PRError.Get() != "")
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.Symmetric(6, 10)},
				Children: []core.Node{
					theme.Textf(func() string {
						if err := notes.PRError.Get(); err != "" {
							return err
						}
						return locales.GitPRActivityLoading(cx)
					}, 12, ui.Regular, func() core.Color {
						if notes.PRError.Get() != "" {
							return theme.StatusDanger(cx.Dark())
						}
						return colors.Muted()
					}),
				},
			}
		},
	}

	list := core.Scroll{
		TestID: "review-comments-list",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(notes.Listed()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style:    core.Style{Padding: core.All(12), AlignItems: core.AlignCenter},
						Children: []core.Node{theme.Textf(func() string { return locales.DiffCommentsEmpty(cx) }, 12, ui.Regular, colors.Muted)},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 2, Padding: core.Symmetric(4, 4)},
						Children: []core.Node{
							core.EachFunc(notes.Listed, func(c state.ReviewComment) string { return c.ID() }, EqualReviewComment,
								func(cx *core.Scope, item func() state.ReviewComment, _ func() int) core.Node {
									return reviewCommentRow(cx, app, item, reveal, replyThread, replyText)
								}),
						},
					}
				},
			},
		},
	}

	footer := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(8, 10), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: []core.Node{
			// The buttons show the actions' current keys, built again when one is rebound.
			core.Dynamic(func(cx *core.Scope) core.Node {
				sendKey, sendToKey := app.Shell.ShortcutCombo("review.sendNotes"), app.Shell.ShortcutCombo("review.sendNotesTo")
				return core.Group{
					// The session's title can be a whole prompt: the button takes the room Send to… leaves and cuts its label there.
					motion.Action{
						TestID:    "btn-send-review",
						Flex:      1,
						Style:     core.Style{MinWidth: core.Pt(0)},
						TextStyle: core.Style{NumberOfLines: 1, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						TextFunc: func() string {
							label := locales.DiffSendToNewSession(cx)
							if name := targetName(); name != "" {
								label = locales.DiffSendTo(cx, name)
							}
							return label
						},
						Shortcut: sendKey,
						Icon:     lucide.Send,
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						Disabled: func() bool { return len(notes.Sendable()) == 0 },
						OnPress:  func() { notes.SendTo(app.SelectedSessionID.GetUntracked()) },
					},
					motion.Menu{
						TestID:       "btn-send-review-to",
						Open:         notes.SendMenuOpen.Get,
						OnOpenChange: func(open bool, _ base.Reason) { notes.SendMenuOpen.Set(open) },
						Placement:    core.PlaceTop,
						Align:        core.AlignEnd,
						Trigger: ui.Button{
							TextFunc: func() string { return locales.DiffSendToChoose(cx) },
							Shortcut: sendToKey,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							Style:    core.Style{FlexShrink: core.NoShrink},
						},
						Children: []core.Node{
							ui.MenuLabel{Text: locales.DiffSendNotesTo(cx)},
							core.EachFunc(notes.TargetSessions, func(a protocol.SessionSnapshot) string { return a.ID }, EqualSessionSnapshot,
								func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
									id := core.Untracked(cx, item).ID
									return motion.MenuItem{
										TestID: "review-send-session-" + id,
										TextFunc: func() string {
											if a := item(); a.Title != "" {
												return a.Title
											}
											return item().Provider
										},
										Icon:     theme.ProviderIcon(cx, item().Provider, app.ProviderExtends(item().Provider)),
										Checked:  func() bool { return app.SelectedSessionID.Get() == id },
										Disabled: func() bool { return len(notes.Sendable()) == 0 },
										OnSelect: func() { notes.SendTo(id) },
									}
								}),
							ui.MenuSeparator{},
							motion.MenuItem{
								TestID:   "review-send-new-session",
								TextFunc: func() string { return locales.DiffSendNotesNewSession(cx) },
								Icon:     lucide.Plus,
								Disabled: func() bool { return len(notes.Sendable()) == 0 },
								OnSelect: func() { notes.SendTo("") },
							},
							core.Show{
								When: notes.CanPostPRReview,
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										ui.MenuSeparator{},
										motion.MenuItem{
											TestID:   "review-send-pr-review",
											TextFunc: func() string { return locales.DiffPostPRReview(cx) },
											Icon:     lucide.GitPullRequest,
											Disabled: postingPRReview.Get,
											OnSelect: func() {
												pr := notes.PR()
												if pr == nil {
													return
												}
												postingPRReview.Set(true)
												notes.PostAsPRReview(pr.Number, func() { postingPRReview.Set(false) })
											},
										},
									}
								},
							},
						},
					},
				}
			}),
		},
	}

	return core.View{
		TestID: "review-comments",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			header,
			status,
			core.Show{When: room.lists, Then: func(*core.Scope) core.Node { return list }},
			core.Show{When: room.sends, Then: func(*core.Scope) core.Node { return footer }},
			motion.AlertDialog{
				TestID:    "review-notes-clear-dialog",
				Open:      confirmClear.Get,
				TitleFunc: func() string { return locales.DiffNotesClearTitle(cx) },
				DescriptionFunc: func() string {
					return locales.DiffNotesClearDescription(cx, len(notes.Selected()))
				},
				OnOpenChange: func(v bool, _ base.Reason) { confirmClear.Set(v) },
				Actions: []ui.AlertAction{
					{
						TextFunc: func() string { return locales.ActionCancel(cx) },
						Role:     core.AlertCancel,
						Variant:  ui.ButtonGhost,
						OnPress:  func() { confirmClear.Set(false) },
					},
					{
						TestID:   "review-notes-clear-confirm",
						TextFunc: func() string { return locales.DiffNotesClearAll(cx) },
						Role:     core.AlertDestructive,
						OnPress: func() {
							confirmClear.Set(false)
							notes.ClearAll()
						},
					},
				},
			},
		},
	}
}

// reviewCommentRow is one comment of the column: its kind's mark (● a Kaji note, ◆ a pull request thread), its place, which opens the file, who wrote it and its state, its text, a thread's replies, and its actions.
func reviewCommentRow(cx *core.Scope, app *state.AppState, item func() state.ReviewComment, reveal func(path string), replyThread, replyText *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	notes := app.ReviewNotes
	first := core.Untracked(cx, item)
	id := first.ID()
	isThread := first.Thread != nil
	busy := func() bool { return isThread && notes.ThreadPending(id) }
	action := func(testID string, text func() string, icon func() *core.SVG, press func()) motion.Action {
		return motion.Action{TestID: testID, TextFunc: text, Icon: icon, Variant: ui.ButtonGhost, Size: ui.SizeSmall, Disabled: busy, OnPress: press}
	}
	toComposer := action("review-comment-quote-"+id, func() string { return locales.DiffCommentToComposer(cx) }, lucide.ArrowRight, func() {
		notes.QuoteToComposer(item())
		app.NotifyInfo(locales.DiffCommentQuoted(cx))
	})
	toComposer.LabelFunc = func() string { return locales.DiffCommentToComposerLabel(cx) }

	mark := "●"
	if isThread {
		mark = "◆"
	}
	head := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			core.Text{
				TestID:    "review-comment-mark-" + id,
				Content:   mark,
				Style:     core.Style{FontSize: 11, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Color: reviewCommentMarkColor(cx, isThread, item().Resolved())} },
			},
			motion.Button{
				TestID:    "review-comment-open-" + id,
				LabelFunc: func() string { return item().Location() },
				OnPress:   func(core.PressEvent) { reveal(item().File()) },
				Style:     core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), CornerRadius: 4, Padding: core.Symmetric(1, 2)},
				StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Location() },
						MaxLines:    1,
						Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
				},
			},
			core.Text{
				ContentFunc: func() string { return item().Author() },
				MaxLines:    1,
				Style:       core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Show{
				When: func() bool { return item().Resolved() },
				Then: func(cx *core.Scope) core.Node {
					return motion.Badge{TextFunc: func() string { return locales.DiffNoteResolved(cx) }, Variant: ui.BadgeSuccess}
				},
			},
			core.Show{
				When: func() bool { c := item(); return c.Thread != nil && c.Thread.IsOutdated },
				Then: func(cx *core.Scope) core.Node {
					return motion.Badge{TextFunc: func() string { return locales.GitPRThreadOutdated(cx) }, Variant: ui.BadgeWarn}
				},
			},
			core.Show{
				When: func() bool { return !isThread },
				Then: func(cx *core.Scope) core.Node {
					return reviewNoteBadges(cx, func() protocol.ReviewNote {
						if n := item().Note; n != nil {
							return *n
						}
						return protocol.ReviewNote{}
					})
				},
			},
		},
	}

	body := core.Text{
		ContentFunc: func() string { return item().Body() },
		MaxLines:    6,
		Style:       core.Style{FontSize: 12.5, LineHeightMultiple: 1.35},
		StyleFunc: func() core.Style {
			if item().Resolved() {
				return core.Style{Color: colors.Muted()}
			}
			return core.Style{Color: colors.Text()}
		},
	}

	// A thread's replies follow its first comment, each under its author; a reply being posted shows faded.
	replies := core.Each(func() []protocol.PRTimelineItem {
		if th := item().Thread; th != nil && len(th.Comments) > 1 {
			return th.Comments[1:]
		}
		return nil
	}, func(m protocol.PRTimelineItem) string { return m.ID }, func(cx *core.Scope, m func() protocol.PRTimelineItem, _ func() int) core.Node {
		style := core.Style{FontSize: 12, LineHeightMultiple: 1.35}
		if strings.HasPrefix(core.Untracked(cx, m).ID, "pending:") {
			style.Opacity = core.Alpha(0.6)
		}
		return core.View{
			Style:     core.Style{Gap: 2, Padding: core.Edges{Left: 8}, Borders: core.Edges{Left: 2}},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}} },
			Children: []core.Node{
				theme.Textf(func() string { return m().Author }, 11.5, ui.Medium, colors.Muted),
				core.Text{ContentFunc: func() string { return strings.TrimSpace(m().Body) }, MaxLines: 4, Style: style, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
			},
		}
	})

	noteActions := func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Wrap: core.Wrap},
			Children: []core.Node{
				toComposer,
				core.Show{
					When: func() bool { return item().Resolved() },
					Then: func(cx *core.Scope) core.Node {
						return action("review-comment-reopen-"+id, func() string { return locales.DiffNoteReopen(cx) }, lucide.RotateCcw, func() { notes.SetResolved(id, false) })
					},
					Else: func(cx *core.Scope) core.Node {
						return action("review-comment-resolve-"+id, func() string { return locales.DiffNoteResolve(cx) }, lucide.Check, func() { notes.SetResolved(id, true) })
					},
				},
				motion.IconButton{
					TestID:    "review-comment-delete-" + id,
					Icon:      lucide.Trash,
					Size:      24,
					LabelFunc: func() string { return locales.ActionDelete(cx) },
					OnPress:   func() { notes.Delete(id) },
				},
			},
		}
	}

	threadActions := func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Wrap: core.Wrap},
			Children: []core.Node{
				action("btn-pr-thread-reply-"+id, func() string { return locales.GitPRThreadReply(cx) }, lucide.Reply, func() {
					if replyThread.GetUntracked() != id {
						replyText.Set("")
					}
					replyThread.Set(id)
				}),
				core.Show{
					When: func() bool { return item().Resolved() },
					Then: func(cx *core.Scope) core.Node {
						return action("btn-pr-thread-unresolve-"+id, func() string { return locales.GitPRThreadUnresolve(cx) }, lucide.RotateCcw, func() { notes.SetThreadResolved(id, false) })
					},
					Else: func(cx *core.Scope) core.Node {
						return action("btn-pr-thread-resolve-"+id, func() string { return locales.GitPRThreadResolve(cx) }, lucide.CircleCheck, func() { notes.SetThreadResolved(id, true) })
					},
				},
				action("btn-pr-thread-session-"+id, func() string { return locales.DiffThreadToSession(cx) }, lucide.Bot, func() { notes.SendThread(id) }),
				toComposer,
			},
		}
	}

	replyComposer := func(cx *core.Scope) core.Node {
		send := func() {
			text := replyText.GetUntracked()
			replyThread.Set("")
			replyText.Set("")
			notes.ReplyToThread(id, text, func(ok bool) {
				if !ok {
					replyThread.Set(id)
					replyText.Set(text)
				}
			})
		}
		return core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				motion.Input{
					TestID:          "pr-thread-reply-input-" + id,
					Value:           replyText.Get,
					OnChange:        replyText.Set,
					Multiline:       true,
					AutoFocus:       true,
					PlaceholderFunc: func() string { return locales.GitPRThreadReplyPlaceholder(cx) },
					Label:           locales.GitPRThreadReply(cx),
					Style:           core.Style{MinHeight: core.Pt(56)},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6},
					Children: []core.Node{
						motion.Action{
							TextFunc: func() string { return locales.ActionCancel(cx) },
							Variant:  ui.ButtonGhost,
							Size:     ui.SizeSmall,
							OnPress: func() {
								replyThread.Set("")
								replyText.Set("")
							},
						},
						motion.Action{
							TestID:   "btn-pr-thread-send-" + id,
							TextFunc: func() string { return locales.GitPRThreadSend(cx) },
							Icon:     lucide.Send,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Disabled: func() bool { return strings.TrimSpace(replyText.Get()) == "" },
							OnPress:  send,
						},
					},
				},
			},
		}
	}

	children := []core.Node{head}
	if !isThread {
		children = append(children, core.Show{
			When: func() bool { n := item().Note; return n != nil && n.AuthorSessionID != "" },
			Then: func(cx *core.Scope) core.Node {
				return reviewNoteAuthor(cx, app, func() protocol.ReviewNote {
					if n := item().Note; n != nil {
						return *n
					}
					return protocol.ReviewNote{}
				}, "review-comment-author-")
			},
		})
	}
	children = append(children, body)
	if isThread {
		children = append(children, core.View{Style: core.Style{Gap: 4}, Children: []core.Node{replies}}, motion.Reveal{
			When: func() bool { return replyThread.Get() == id },
			Then: replyComposer,
			Else: threadActions,
		})
	} else {
		children = append(children, noteActions(cx))
	}
	return core.View{
		TestID: "review-comment-" + id,
		Style:  core.Style{Transition: motion.Feedback, Gap: 4, Padding: core.Symmetric(6, 8), CornerRadius: 6},
		StyleFunc: func() core.Style {
			return core.Style{Hover: &core.Style{Background: colors.Hover()}}
		},
		Children: children,
	}
}

// reviewCommentMarkColor colors a comment's mark: the accent for an open note, the forge's for an open thread, muted once resolved.
func reviewCommentMarkColor(cx *core.Scope, thread, resolved bool) core.Color {
	colors := ui.ColorsOf(cx)
	switch {
	case resolved:
		return colors.Faint()
	case thread:
		return theme.StatusWarning(cx.Dark())
	}
	return colors.Accent()
}
