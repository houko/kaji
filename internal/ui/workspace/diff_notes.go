package workspace

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// diffNoteDraft is the review note being written: its file, side and lines (from 0).
type diffNoteDraft struct {
	Path       string
	Side       protocol.ReviewNoteSide
	Start, End int
}

// diffNoteHooks connect the stacked diffs to the diff pane's notes: start opens the note composer on lines of a file, selectLines reports the lines selected on a file's numbers, nil when none, which the 'c' key writes a note on, and reveal scrolls to the file a note picked in the notes list is on.
type diffNoteHooks struct {
	start       func(path string, lines basediff.LineRange)
	selectLines func(path string, lines *basediff.LineRange)
	reveal      *core.Signal[string]
}

// newReviewNote is a note on the draft's lines, anchored to their text in the files the pane shows, which carry the contents of generated files loaded on request.
func newReviewNote(files []protocol.CheckoutDiffFile, d diffNoteDraft, body string) protocol.ReviewNote {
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

// noteSide is the review note side of a diff side.
func noteSide(s basediff.Side) protocol.ReviewNoteSide {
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

// fileReviewNotes are the selected workspace's notes on path, placed in the diff shown (tracked).
func fileReviewNotes(app *state.AppState, path string) []protocol.ReviewNote {
	var mine []protocol.ReviewNote
	for _, n := range app.ReviewNotes.Selected() {
		if n.File == path {
			mine = append(mine, n)
		}
	}
	if len(mine) == 0 {
		return nil
	}
	return state.AnchorReviewNotes(mine, app.DiffFiles.Get())
}

// reviewNoteAnnotations are a file's notes as the diff view's annotations, each under the last of its lines.
func reviewNoteAnnotations(app *state.AppState, path func() string) func() []basediff.Annotation {
	return func() []basediff.Annotation {
		notes := fileReviewNotes(app, path())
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
}

// reviewNoteCard is a note under its lines (Orca's DiffCommentCard): its lines and state over its body with Resolve and Delete; a resolved note collapses to one muted line with Reopen.
func reviewNoteCard(cx *core.Scope, app *state.AppState, path func() string, id string) core.Node {
	colors := ui.ColorsOf(cx)
	note := core.NewMemo(cx, func() protocol.ReviewNote {
		for _, n := range fileReviewNotes(app, path()) {
			if n.ID == id {
				return n
			}
		}
		return protocol.ReviewNote{ID: id}
	})
	deleteBtn := ui.IconButton{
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
					ui.Icon(lucide.CircleCheck, 13, colors.Up),
					core.Text{
						ContentFunc: func() string { return note.Get().Body },
						MaxLines:    1,
						Style:       core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
					ui.Button{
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
							ui.Textf(func() string { n := note.Get(); return noteLines(n.StartLine, n.EndLine) }, 11.5, ui.Medium, colors.Muted),
							reviewNoteAuthor(cx, app, note.Get),
							reviewNoteBadges(cx, note.Get),
							core.View{Style: core.Style{FlexGrow: 1}},
							ui.Button{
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

// reviewNoteBadges mark a note outdated, when its lines are gone, and sent, once it went to an agent.
func reviewNoteBadges(cx *core.Scope, note func() protocol.ReviewNote) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			core.Show{
				When: func() bool { return note().Outdated },
				Then: func(cx *core.Scope) core.Node {
					return ui.Badge{TextFunc: func() string { return locales.DiffNoteOutdated(cx) }, Variant: ui.BadgeWarn}
				},
			},
			core.Show{
				When: func() bool { return !note().SentAt.IsZero() },
				Then: func(cx *core.Scope) core.Node {
					return ui.Badge{TextFunc: func() string { return locales.DiffNoteSent(cx) }}
				},
			},
		},
	}
}

// reviewNotesControls are the diff toolbar's note actions: the notes list across files, the "Send notes to" menu of the workspace's agents and a new one (Orca's SendNotesButton and NotesSendMenu), and posting the notes as a PR review in branch mode.
func reviewNotesControls(cx *core.Scope, app *state.AppState, openPRNumber func() int, reveal func(path string)) core.Node {
	postingPRReview := core.NewSignal(cx, false)
	unresolved := func() int { return len(app.ReviewNotes.Unresolved()) }
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(app.ReviewNotes.Selected()) > 0 },
				Then: func(cx *core.Scope) core.Node { return reviewNotesList(cx, app, reveal) },
			},
			core.Show{
				When: func() bool { return unresolved() > 0 },
				Then: func(cx *core.Scope) core.Node {
					return ui.Menu{
						TestID:       "btn-send-review",
						Open:         app.ReviewNotes.SendMenuOpen.Get,
						OnOpenChange: func(open bool, _ base.Reason) { app.ReviewNotes.SendMenuOpen.Set(open) },
						Trigger: ui.Button{
							TextFunc: func() string { return fmt.Sprintf("%s (%d)", locales.DiffSendReview(cx), unresolved()) },
							Icon:     lucide.Send,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
						},
						Children: []core.Node{
							ui.MenuLabel{Text: locales.DiffSendNotesTo(cx)},
							core.Each(app.ReviewNotes.TargetAgents, func(a protocol.AgentSnapshot) string { return a.ID },
								func(cx *core.Scope, item func() protocol.AgentSnapshot, _ func() int) core.Node {
									id := core.Untracked(cx, item).ID
									return ui.MenuItem{
										TestID: "review-send-agent-" + id,
										TextFunc: func() string {
											if a := item(); a.Title != "" {
												return a.Title
											}
											return item().Provider
										},
										Icon:     theme.ProviderIcon(cx, item().Provider, app.ProviderExtends(item().Provider)),
										Checked:  func() bool { return app.SelectedAgentID.Get() == id },
										OnSelect: func() { app.ReviewNotes.SendTo(id) },
									}
								}),
							ui.MenuSeparator{},
							ui.MenuItem{
								TestID:   "review-send-new-agent",
								TextFunc: func() string { return locales.DiffSendNotesNewAgent(cx) },
								Icon:     lucide.Plus,
								OnSelect: func() { app.ReviewNotes.SendTo("") },
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool {
					return unresolved() > 0 && app.DiffMode.Get() == protocol.DiffModeBranchBase && openPRNumber() > 0
				},
				Then: func(cx *core.Scope) core.Node {
					return ui.Button{
						TestID:   "btn-post-pr-review",
						TextFunc: func() string { return locales.DiffPostPRReview(cx) },
						Icon:     lucide.GitPullRequest,
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						Busy:     postingPRReview.Get,
						OnPress: func() {
							postingPRReview.Set(true)
							app.ReviewNotes.PostAsPRReview(openPRNumber(), func() { postingPRReview.Set(false) })
						},
					}
				},
			},
		},
	}
}

// reviewNotesList is the notes popover (Orca's notes shelf): every note of the workspace across files, each opening its file, with Clear all behind a confirmation.
func reviewNotesList(cx *core.Scope, app *state.AppState, reveal func(path string)) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	confirmClear := core.NewSignal(cx, false)
	return core.Group{
		ui.Popover{
			TestID:       "btn-review-notes",
			Open:         open.Get,
			OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
			Placement:    core.PlaceBottom,
			Align:        core.AlignEnd,
			Trigger: ui.Button{
				TextFunc: func() string { return fmt.Sprintf("%s (%d)", locales.DiffNotes(cx), len(app.ReviewNotes.Selected())) },
				Icon:     lucide.MessageSquareText,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
			},
			Style: core.Style{MinWidth: core.Pt(300)},
			Children: []core.Node{
				core.Scroll{
					Style: core.Style{MaxHeight: core.Pt(320)},
					Children: []core.Node{
						core.View{
							Style: core.Style{Gap: 2},
							Children: []core.Node{
								core.Each(app.ReviewNotes.Selected, func(n protocol.ReviewNote) string { return n.ID },
									func(cx *core.Scope, item func() protocol.ReviewNote, _ func() int) core.Node {
										id := core.Untracked(cx, item).ID
										return base.Button{
											TestID:    "review-notes-item-" + id,
											LabelFunc: func() string { return item().File + ": " + item().Body },
											Style:     core.Style{Gap: 2, Padding: core.Symmetric(6, 8), CornerRadius: 6},
											StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
											OnPress:   func(core.PressEvent) { open.Set(false); reveal(item().File) },
											Children: []core.Node{
												core.View{
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
													Children: []core.Node{
														core.Text{
															ContentFunc: func() string { n := item(); return n.File + " " + noteLines(n.StartLine, n.EndLine) },
															MaxLines:    1,
															Style:       core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
															StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
														},
														core.Show{
															When: func() bool { return item().Resolved },
															Then: func(cx *core.Scope) core.Node {
																return ui.Badge{TextFunc: func() string { return locales.DiffNoteResolved(cx) }, Variant: ui.BadgeSuccess}
															},
														},
														reviewNoteBadges(cx, item),
													},
												},
												core.Text{
													ContentFunc: func() string { return item().Body },
													MaxLines:    1,
													Style:       core.Style{FontSize: 12.5},
													StyleFunc: func() core.Style {
														if item().Resolved {
															return core.Style{Color: colors.Muted()}
														}
														return core.Style{Color: colors.Text()}
													},
												},
											},
										}
									}),
							},
						},
					},
				},
				ui.Button{
					TestID:   "review-notes-clear",
					TextFunc: func() string { return locales.DiffNotesClearAll(cx) },
					Icon:     lucide.Trash,
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					OnPress:  func() { open.Set(false); confirmClear.Set(true) },
				},
			},
		},
		ui.AlertDialog{
			TestID:    "review-notes-clear-dialog",
			Open:      confirmClear.Get,
			TitleFunc: func() string { return locales.DiffNotesClearTitle(cx) },
			DescriptionFunc: func() string {
				return locales.DiffNotesClearDescription(cx, len(app.ReviewNotes.Selected()))
			},
			OnOpenChange: func(v bool, _ base.Reason) { confirmClear.Set(v) },
			Actions: []ui.AlertAction{
				{
					TextFunc: func() string { return locales.ActionCancel(cx) },
					Role:     core.AlertCancel,
					OnPress:  func() { confirmClear.Set(false) },
				},
				{
					TestID:   "review-notes-clear-confirm",
					TextFunc: func() string { return locales.DiffNotesClearAll(cx) },
					Role:     core.AlertDestructive,
					OnPress: func() {
						confirmClear.Set(false)
						app.ReviewNotes.ClearAll()
					},
				},
			},
		},
	}
}
