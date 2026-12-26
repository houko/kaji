package workspace

import (
	"context"
	"slices"
	"strings"

	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// diffPane is the Review pane, Paseo's Diff & Code Review workflow powered by NSGo's ui/diff.View: the branch, a turn, the uncommitted or staged changes or the branch's commits compared, Unified vs Split view, Stage/Unstage/Discard, durable inline review notes, and the comment column (diff_notes.go) that lists them with the pull request's threads and sends them to a session. Its keys (shortcuts_review.go) step through files and changes, write a note and send the comments. Commits go through Ship's Commit… dialog.
func diffPane(cx *core.Scope, app *state.AppState) core.Node {
	motion.Reflow(cx, func() {
		app.DiffReview.HideTests.Get()
		app.DiffReview.Order.Get()
		app.ReviewNotes.Filter.Get()
		app.DiffIgnoreWhitespace.Get()
	})
	colors := ui.ColorsOf(cx)
	draft := app.DiffReview.Draft
	// focusNote puts the keyboard in the note the user starts, but not in one that comes back with its checkout.
	focusNote := false
	// selectedLines are the lines last selected on a file's numbers, which the 'c' key writes a note on.
	selectedLines := core.NewSignal[*workspace.DiffNoteDraft](cx, nil)
	revealNoteFile := core.NewSignal(cx, "")
	// The pane stays mounted across workspaces, so a line selection made in one checkout must not write a note into the next.
	cx.Effect(func() {
		app.CheckoutID()
		cx.Untrack(func() { selectedLines.Set(nil) })
	})

	generatedLoads := workspace.NewGeneratedLoads(cx)
	nav := &workspace.DiffNav{Stack: &core.Ref{}, Hunks: map[*workspace.DiffFileHunks]bool{}}
	stackHooks := workspace.DiffStackHooks{
		Nav:      nav,
		Scrolled: core.NewSignal(cx, false),
		Top:      &core.Ref{},
		Load:     func(f protocol.CheckoutDiffFile) { generatedLoads.Load(app, f) },
		Loading:  func(f protocol.CheckoutDiffFile) bool { return generatedLoads.IsLoading(app, f) },
	}
	workspace.RequestDiffRanking(cx, app, stackHooks.Scrolled)

	visibleFiles := workspace.VisibleDiffFiles(cx, app, generatedLoads)
	selectedFile := core.NewMemoFunc(cx, func() *protocol.CheckoutDiffFile {
		files := visibleFiles.Get()
		if len(files) == 0 {
			return nil
		}
		path := app.SelectedDiffPath.Get()
		for i := range files {
			if files[i].Path == path {
				cp := files[i]
				return &cp
			}
		}
		cp := files[0]
		return &cp
	}, func(a, b *protocol.CheckoutDiffFile) bool {
		if a == b {
			return true
		}
		if a == nil || b == nil {
			return false
		}
		return *a == *b
	})
	hasVisibleFiles := core.NewMemo(cx, func() bool { return len(visibleFiles.Get()) > 0 }).Get

	refreshDiff := func() { workspace.RefreshCheckout(app) }
	workspace.SubscribeLiveDiff(cx, app)

	// writeNote opens the note composer on d's lines. What was typed for other lines moves along.
	writeNote := func(d workspace.DiffNoteDraft) {
		app.SelectedDiffPath.Set(d.Path)
		cx.Untrack(func() {
			typed, _ := draft()
			focusNote = true
			app.DiffReview.SetDraft(workspace.NewReviewNote(visibleFiles.Get(), d, typed.Body))
		})
	}
	startNote := func(path string, lines basediff.LineRange) {
		writeNote(workspace.DiffNoteDraft{Path: path, Side: workspace.NoteSide(lines.Side), Start: min(lines.Start, lines.End), End: max(lines.Start, lines.End)})
	}
	noteHooks := workspace.DiffNoteHooks{
		Start: startNote,
		SelectLines: func(path string, lines *basediff.LineRange) {
			if lines == nil {
				if cur := selectedLines.GetUntracked(); cur != nil && cur.Path == path {
					selectedLines.Set(nil)
				}
				return
			}
			selectedLines.Set(&workspace.DiffNoteDraft{Path: path, Side: workspace.NoteSide(lines.Side), Start: lines.Start, End: lines.End})
		},
		Reveal: revealNoteFile,
	}
	// addNoteHere opens the note composer on the selected lines, else on the first line of the selected file (Orca's 'c' on the focused line).
	addNoteHere := func() {
		if sel := selectedLines.GetUntracked(); sel != nil && slices.ContainsFunc(visibleFiles.GetUntracked(), func(f protocol.CheckoutDiffFile) bool { return f.Path == sel.Path }) {
			writeNote(*sel)
			return
		}
		if sf := selectedFile.GetUntracked(); sf != nil {
			startNote(sf.Path, basediff.LineRange{Side: basediff.New})
		}
	}
	saveNote := func() {
		cx.Untrack(func() {
			n, ok := draft()
			if n.Body = strings.TrimSpace(n.Body); ok && n.Body != "" {
				if n.AnchorText == "" {
					n = workspace.NewReviewNote(visibleFiles.Get(), workspace.DiffNoteDraft{Path: n.File, Side: n.Side, Start: n.StartLine, End: n.EndLine}, n.Body)
				}
				app.ReviewNotes.Add(n)
			}
		})
		app.DiffReview.DropDraft()
	}
	// The Review keys: j/k step through the files, n/p through the changes, whose first line c then writes a note on.
	runKey := func(id string) bool {
		switch id {
		case "review.file.next", "review.file.prev":
			step := 1
			if id == "review.file.prev" {
				step = -1
			}
			if nav.File == nil || !nav.File(step) {
				return false
			}
			// Lines picked on the file left behind are no longer where c writes.
			if sel := selectedLines.GetUntracked(); sel != nil && sel.Path != app.SelectedDiffPath.GetUntracked() {
				selectedLines.Set(nil)
			}
			return true
		case "review.hunk.next", "review.hunk.prev":
			step := 1
			if id == "review.hunk.prev" {
				step = -1
			}
			m, ok := nav.Hunk(step)
			if ok {
				app.SelectedDiffPath.Set(m.Path)
				selectedLines.Set(&workspace.DiffNoteDraft{Path: m.Path, Side: m.Side, Start: m.Line, End: m.Line})
			}
			return ok || nav.Far(step)
		case "review.comment":
			cx.Untrack(func() {
				if _, writing := draft(); !writing {
					addNoteHere()
				}
			})
			return true
		}
		return false
	}
	cx.Cleanup(app.DiffReview.BindKeys(runKey))
	bodyWidth := core.NewSignal(cx, core.Points(0))
	bodyHeight := core.NewSignal(cx, core.Points(0))
	columnBeside := func() bool { return bodyWidth.Get() >= reviewCommentColumnMinPane }
	comments := reviewCommentsRoom{app: app, beside: columnBeside, height: bodyHeight.Get}

	runGitOp := workspace.DiffGitOp(app)

	instrumentOpen, toggleInstrument := instrumentState(cx)
	return core.View{
		TestID: "pane-diff",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Diff toolbar
			equipment(cx, state.PaneDiff, instrumentOpen, toggleInstrument, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 12),
					Borders:        core.Edges{Bottom: 1},
					Gap:            8,
					Wrap:           core.Wrap,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							diffScopeSelect(cx, app, refreshDiff),
							motion.Checkbox{
								TestID:  "diff-ignore-whitespace",
								Checked: app.DiffIgnoreWhitespace.Get,
								OnChange: func(v bool) {
									app.DiffIgnoreWhitespace.Set(v)
									refreshDiff()
								},
								TextFunc: func() string { return locales.DiffIgnoreWhitespace(cx) },
							},
							motion.Checkbox{
								TestID:   "diff-hide-tests",
								Checked:  app.DiffReview.HideTests.Get,
								OnChange: func(v bool) { _ = app.DiffReview.HideTests.Set(v) },
								TextFunc: func() string { return locales.DiffHideTests(cx) },
							},
							motion.Action{
								TestID: "diff-toggle-unified",
								TextFunc: func() string {
									if app.DiffUnified.Get() {
										return locales.DiffUnified(cx)
									}
									return locales.DiffSplit(cx)
								},
								Variant: ui.ButtonOutline,
								Size:    ui.SizeSmall,
								OnPress: func() { app.DiffUnified.Update(func(v bool) bool { return !v }) },
							},
							diffOrderSelect(cx, app),
							diffApplyOrderButton(cx, app, app.DiffFiles.Get, stackHooks),
						},
					},
					core.View{
						// Shrinkable like the row above, so the actions wrap inside a narrow pane instead of running past its edge.
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							motion.Action{
								TestID:   "diff-stage-all",
								TextFunc: func() string { return locales.DiffStageAll(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress: func() {
									cl := app.Client()
									if cl == nil {
										return
									}
									runGitOp(func(ctx context.Context, cwd string) error { return cl.StageFiles(ctx, cwd, nil) }, locales.DiffStageAll(cx))
								},
							},
							motion.Action{
								TestID:   "diff-unstage-all",
								TextFunc: func() string { return locales.DiffUnstageAll(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress: func() {
									cl := app.Client()
									if cl == nil {
										return
									}
									runGitOp(func(ctx context.Context, cwd string) error { return cl.UnstageFiles(ctx, cwd, nil) }, locales.DiffUnstageAll(cx))
								},
							},
							motion.Action{
								TestID:   "btn-diff-add-comment",
								TextFunc: func() string { return locales.DiffReviewComment(cx) },
								Icon:     lucide.MessageSquarePlus,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return !hasVisibleFiles() },
								OnPress:  addNoteHere,
							},
							reviewSessionMenu(cx, app),
							wrapLinesButton(cx, app, "diff-wrap-lines", nil),
							motion.IconButton{
								Icon:      lucide.RefreshCw,
								Size:      26,
								LabelFunc: func() string { return locales.ExplorerRefresh(cx) },
								OnPress:   refreshDiff,
							},
						},
					},
				},
			}),
			diffSharedWorktreeHint(cx, app),
			workspace.DiffKindsBar(cx, app.DiffFiles.Get),

			// Changed file tree + stacked diffs, with the comment column beside them, or under them in a narrow pane
			core.View{
				Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				OnLayout: func(b core.Bounds) { bodyWidth.Set(b.Size.Width); bodyHeight.Set(b.Size.Height) },
				StyleFunc: func() core.Style {
					if columnBeside() {
						return core.Style{Direction: core.Row}
					}
					return core.Style{Direction: core.Column}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(visibleFiles.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node { return diffEmptyState(cx, app) },
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
								Children: []core.Node{
									// Inline comment composer bar when user clicked "+" on a diff line
									motion.Reveal{
										When: func() bool { _, writing := draft(); return writing },
										Then: func(cx *core.Scope) core.Node {
											// Return breaks a line in the note; mod+enter saves it from inside the field.
											cx.OnKeyWith("mod+enter", core.KeyOptions{When: core.KeyAlways}, saveNote)
											focus := focusNote
											focusNote = false
											return core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        8,
													Padding:    core.Symmetric(8, 12),
													Borders:    core.Edges{Bottom: 1},
													FlexShrink: core.NoShrink,
												},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
												},
												Children: []core.Node{
													theme.Textf(func() string {
														if n, ok := draft(); ok {
															return n.File + " " + workspace.NoteLines(n.StartLine, n.EndLine)
														}
														return ""
													}, 12, ui.Medium, colors.Muted),
													core.View{
														Style: core.Style{FlexGrow: 1},
														Children: []core.Node{
															motion.Input{
																TestID: "diff-comment-input",
																Value:  func() string { n, _ := draft(); return n.Body },
																OnChange: func(text string) {
																	cx.Untrack(func() {
																		if n, ok := draft(); ok {
																			n.Body = text
																			app.DiffReview.SetDraft(n)
																		}
																	})
																},
																PlaceholderFunc: func() string { return locales.DiffReviewComment(cx) },
																LabelFunc:       func() string { return locales.DiffReviewComment(cx) },
																Multiline:       true,
																AutoFocus:       focus,
																Style:           core.Style{MinHeight: core.Pt(44), MaxHeight: core.Pt(140)},
															},
														},
													},
													theme.Text(cx.KeyLabel("mod+enter"), 11, ui.Regular, colors.Faint),
													motion.Action{
														TestID:   "diff-comment-save",
														TextFunc: func() string { return locales.ActionSave(cx) },
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														OnPress:  saveNote,
													},
													motion.Action{
														TestID:   "diff-comment-cancel",
														TextFunc: func() string { return locales.ActionCancel(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														// A cancelled note is dropped, so the next one starts empty.
														OnPress: app.DiffReview.DropDraft,
													},
												},
											}
										},
									},

									workspace.DiffFilesView(cx, app, visibleFiles.Get, runGitOp, noteHooks, stackHooks),
								},
							}
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							if !instrumentOpen() && len(app.ReviewNotes.Listed()) == 0 && app.ReviewNotes.PR() == nil && app.ReviewNotes.Filter.Get() == state.ReviewCommentsAll {
								return core.Style{Display: core.DisplayNone}
							}
							if columnBeside() {
								return core.Style{Width: core.Pt(reviewCommentColumnWidth), FlexShrink: core.NoShrink, MinHeight: core.Pt(0), Borders: core.Edges{Left: 1}, BorderColors: core.EdgeColors{Left: colors.Line()}}
							}
							under := core.Style{FlexShrink: core.NoShrink, Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: colors.Line()}}
							if comments.lists() {
								under.Height, under.MinHeight = core.Pct(reviewCommentsShare*100), core.Pt(reviewCommentsMinHeight)
							}
							return under
						},
						Children: []core.Node{reviewCommentColumn(cx, app, comments, revealNoteFile.Set)},
					},
				},
			},

			shortcuts.ScopedBindings(app, state.ScopeReview, func(id string) {
				if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
					a.Run(app)
				}
			}),
		},
	}
}
