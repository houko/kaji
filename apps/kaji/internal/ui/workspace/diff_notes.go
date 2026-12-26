package workspace

import (
	"fmt"
	"slices"
	"sync/atomic"
	"unsafe"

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

// DiffNoteHooks connect the stacked diffs to the diff pane's notes: start opens the note composer on lines of a file, selectLines reports the lines selected on a file's numbers, nil when none, which the 'c' key writes a note on, and reveal scrolls to the file a note picked in the notes list is on.
type DiffNoteHooks struct {
	Start       func(path string, lines basediff.LineRange)
	SelectLines func(path string, lines *basediff.LineRange)
	Reveal      *core.Signal[string]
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

// NoteLines names a note's lines, "L4" or "L4–6".
func NoteLines(start, end int) string {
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
							theme.Textf(func() string { n := note.Get(); return NoteLines(n.StartLine, n.EndLine) }, 11.5, ui.Medium, colors.Muted),
							ReviewNoteBadges(cx, note.Get),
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
					ReviewNoteAuthor(cx, app, note.Get, "review-note-author-"),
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

// ReviewNoteBadges mark a note outdated, when its lines are gone, and sent, once it went to a session.
func ReviewNoteBadges(cx *core.Scope, note func() protocol.ReviewNote) core.Node {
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
