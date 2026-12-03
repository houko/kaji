package workspace

import (
	"context"
	"slices"
	"strings"
	"time"

	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// diffPane renders Paseo's complete Diff & Code Review workflow powered by NSGo's ui/diff.View: Working Tree / Staged / Branch comparison, Unified vs Split view, Stage/Unstage/Discard, Commit box, and durable inline review notes sent to an agent of the workspace.
func diffPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	commitMsg := core.NewSignal(cx, "")
	generatingCommit := core.NewSignal(cx, false)
	committing := core.NewSignal(cx, false)
	draftNote := core.NewSignal[*diffNoteDraft](cx, nil)
	draftCommentText := core.NewSignal(cx, "")
	// selectedLines are the lines last selected on a file's numbers, which the 'c' key writes a note on.
	selectedLines := core.NewSignal[*diffNoteDraft](cx, nil)
	revealNoteFile := core.NewSignal(cx, "")
	// The pane stays mounted across workspaces, so a draft or line selection made in one must not write a note into the next.
	cx.Effect(func() {
		app.SelectedWorkspaceID.Get()
		cx.Untrack(func() {
			draftNote.Set(nil)
			selectedLines.Set(nil)
		})
	})

	generatedLoads := newGeneratedLoads(cx)
	stackHooks := diffStackHooks{
		scrolled: core.NewSignal(cx, false),
		top:      &core.Ref{},
		load:     func(f protocol.CheckoutDiffFile) { generatedLoads.load(app, f) },
		loading:  func(f protocol.CheckoutDiffFile) bool { return generatedLoads.isLoading(app, f) },
	}
	requestDiffRanking(cx, app, stackHooks.scrolled)

	// visibleFiles are the diff's files in the stack's order, loaded generated diffs swapped in and test files left out while Hide tests is on.
	visibleFiles := core.NewMemoFunc(cx, func() []protocol.CheckoutDiffFile {
		files := generatedLoads.substitute(app, app.DiffFiles.Get())
		if app.DiffReview.HideTests.Get() {
			kept := make([]protocol.CheckoutDiffFile, 0, len(files))
			for _, f := range files {
				if !state.IsTestPath(f.Path) {
					kept = append(kept, f)
				}
			}
			files = kept
		}
		return orderedDiffFiles(app, files)
	}, nil)
	selectedFile := core.NewMemo(cx, func() *protocol.CheckoutDiffFile {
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
	})

	// Git operation goroutines call this after their RPC, so the selection is read on the graph goroutine.
	refreshDiff := func() {
		app.Scope.Post(func() {
			if ws := app.SelectedWorkspace(); ws != nil {
				app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
		})
	}
	subscribeLiveDiff(cx, app)

	startNote := func(path string, lines basediff.LineRange) {
		app.SelectedDiffPath.Set(path)
		draftNote.Set(&diffNoteDraft{Path: path, Side: noteSide(lines.Side), Start: min(lines.Start, lines.End), End: max(lines.Start, lines.End)})
	}
	noteHooks := diffNoteHooks{
		start: startNote,
		selectLines: func(path string, lines *basediff.LineRange) {
			if lines == nil {
				if cur := selectedLines.GetUntracked(); cur != nil && cur.Path == path {
					selectedLines.Set(nil)
				}
				return
			}
			selectedLines.Set(&diffNoteDraft{Path: path, Side: noteSide(lines.Side), Start: lines.Start, End: lines.End})
		},
		reveal: revealNoteFile,
	}
	// addNoteHere opens the note composer on the selected lines, else on the first line of the selected file (Orca's 'c' on the focused line).
	addNoteHere := func() {
		if sel := selectedLines.GetUntracked(); sel != nil && slices.ContainsFunc(visibleFiles.GetUntracked(), func(f protocol.CheckoutDiffFile) bool { return f.Path == sel.Path }) {
			app.SelectedDiffPath.Set(sel.Path)
			d := *sel
			draftNote.Set(&d)
			return
		}
		if sf := selectedFile.GetUntracked(); sf != nil {
			startNote(sf.Path, basediff.LineRange{Side: basediff.New})
		}
	}
	saveNote := func() {
		body := strings.TrimSpace(draftCommentText.GetUntracked())
		if d := draftNote.GetUntracked(); body != "" && d != nil {
			app.ReviewNotes.Add(newReviewNote(visibleFiles.GetUntracked(), *d, body))
		}
		draftCommentText.Set("")
		draftNote.Set(nil)
	}
	cx.OnKey("c", func() {
		if draftNote.GetUntracked() == nil {
			addNoteHere()
		}
	})

	runGitOp := func(op func(ctx context.Context, cwd string) error, okMsg string) {
		ws := app.SelectedWorkspace()
		if ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := op(ctx, ws.Cwd); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				if okMsg != "" {
					app.NotifyInfo(okMsg)
				}
			})
			refreshDiff()
		}()
	}

	// openPRNumber is the open change request of the checkout, which branch mode can post the review comments to.
	openPRNumber := func() int {
		st := app.CheckoutStatus.Get()
		if st == nil || st.PullRequest == nil || st.PullRequest.State != "open" {
			return 0
		}
		return st.PullRequest.Number
	}

	return core.View{
		TestID: "pane-diff",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Diff toolbar
			core.View{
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
							ui.Checkbox{
								TestID:  "diff-ignore-whitespace",
								Checked: app.DiffIgnoreWhitespace.Get,
								OnChange: func(v bool) {
									app.DiffIgnoreWhitespace.Set(v)
									refreshDiff()
								},
								TextFunc: func() string { return locales.DiffIgnoreWhitespace(cx) },
							},
							ui.Checkbox{
								TestID:   "diff-hide-tests",
								Checked:  app.DiffReview.HideTests.Get,
								OnChange: func(v bool) { _ = app.DiffReview.HideTests.Set(v) },
								TextFunc: func() string { return locales.DiffHideTests(cx) },
							},
							ui.Button{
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
							ui.Button{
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
							ui.Button{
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
							ui.Button{
								TestID:   "btn-diff-add-comment",
								TextFunc: func() string { return locales.DiffReviewComment(cx) },
								Icon:     lucide.MessageSquarePlus,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return selectedFile.Get() == nil },
								OnPress:  addNoteHere,
							},
							reviewAgentMenu(cx, app),
							reviewNotesControls(cx, app, openPRNumber, revealNoteFile.Set),
							ui.IconButton{
								Icon:      lucide.RefreshCw,
								Size:      26,
								LabelFunc: func() string { return locales.ExplorerRefresh(cx) },
								OnPress:   refreshDiff,
							},
						},
					},
				},
			},

			// Quick commit row
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
					Padding:    core.Symmetric(6, 12),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1},
						Children: []core.Node{
							ui.Input{
								TestID:          "diff-commit-msg",
								Value:           commitMsg.Get,
								OnChange:        commitMsg.Set,
								PlaceholderFunc: func() string { return locales.MetadataCommitPlaceholder(cx) },
								LabelFunc:       func() string { return locales.DiffCommit(cx) },
							},
						},
					},
					ui.Button{
						TestID:    "diff-commit-generate",
						Icon:      lucide.Sparkles,
						Variant:   ui.ButtonGhost,
						Size:      ui.SizeSmall,
						LabelFunc: func() string { return locales.MetadataGenerateCommit(cx) },
						Busy:      generatingCommit.Get,
						Disabled:  func() bool { return committing.Get() || len(app.DiffFiles.Get()) == 0 },
						OnPress: func() {
							cl := app.Client()
							ws := app.SelectedWorkspace()
							if cl == nil || ws == nil {
								return
							}
							generatingCommit.Set(true)
							go func() {
								ctx, cancel := context.WithTimeout(context.Background(), metadataRequestTimeout)
								defer cancel()
								msg, err := cl.GenerateCommitMessage(ctx, ws.Cwd)
								app.Scope.Post(func() {
									generatingCommit.Set(false)
									if err != nil {
										app.NotifyError(err.Error())
										return
									}
									commitMsg.Set(msg)
								})
							}()
						},
					},
					ui.Button{
						TestID:   "diff-commit-btn",
						TextFunc: func() string { return locales.DiffCommit(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						Busy:     committing.Get,
						Disabled: generatingCommit.Get,
						OnPress: func() {
							cl := app.Client()
							ws := app.SelectedWorkspace()
							if cl == nil || ws == nil {
								return
							}
							// A blank message asks the daemon to generate one, which can take as long as a model turn.
							msg := strings.TrimSpace(commitMsg.GetUntracked())
							w := *ws
							committing.Set(true)
							done := app.GitRecovery.BeginCheckoutOp(w.ID)
							go func() {
								ctx, cancel := context.WithTimeout(context.Background(), metadataRequestTimeout)
								defer cancel()
								err := cl.Commit(ctx, w.Cwd, msg)
								app.Scope.Post(func() {
									committing.Set(false)
									done()
									if err != nil {
										app.GitRecovery.RecordFailure(w, err, msg, "")
										app.NotifyError(describeErr(cx, err))
										return
									}
									commitMsg.Set("")
									app.NotifyInfo("Committed changes")
								})
								refreshDiff()
							}()
						},
					},
				},
			},

			diffSharedWorktreeHint(cx, app),

			gitRecoveryCard(cx, app),

			// Changed file tree + stacked diffs
			core.Show{
				When: func() bool { return len(visibleFiles.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node { return diffEmptyState(cx, app) },
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
						Children: []core.Node{
							// Inline comment composer bar when user clicked "+" on a diff line
							core.Show{
								When: func() bool { return draftNote.Get() != nil },
								Then: func(cx *core.Scope) core.Node {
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
											ui.Textf(func() string {
												if d := draftNote.Get(); d != nil {
													return d.Path + " " + noteLines(d.Start, d.End)
												}
												return ""
											}, 12, ui.Medium, colors.Muted),
											core.View{
												Style: core.Style{FlexGrow: 1},
												Children: []core.Node{
													ui.Input{
														TestID:      "diff-comment-input",
														Value:       draftCommentText.Get,
														OnChange:    draftCommentText.Set,
														Placeholder: locales.DiffReviewComment(cx),
														Label:       locales.DiffReviewComment(cx),
														AutoFocus:   true,
														OnSubmit:    func(string) { saveNote() },
													},
												},
											},
											ui.Button{
												TestID:   "diff-comment-save",
												TextFunc: func() string { return locales.ActionSave(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												OnPress:  saveNote,
											},
											ui.Button{
												TextFunc: func() string { return locales.ActionCancel(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { draftNote.Set(nil) },
											},
										},
									}
								},
							},

							diffFilesView(cx, app, visibleFiles.Get, runGitOp, noteHooks, stackHooks),
						},
					}
				},
			},
		},
	}
}

// diffContents maps each diff file to its new content, for review prompts that quote lines around a comment.
func diffContents(app *state.AppState) map[string]string {
	byPath := make(map[string]string)
	for _, f := range app.DiffFiles.GetUntracked() {
		byPath[f.Path] = f.NewContent
	}
	return byPath
}
