package workspace

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// diffPane renders Paseo's complete Diff & Code Review workflow powered by NSGo's ui/diff.View:
// Working Tree / Staged / Branch comparison, Unified vs Split view, Stage/Unstage/Discard,
// Commit box, and inline review annotations sent straight to the active agent.
func diffPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	commitMsg := core.NewSignal(cx, "")
	generatingCommit := core.NewSignal(cx, false)
	committing := core.NewSignal(cx, false)
	draftCommentLine := core.NewSignal(cx, -1)
	draftCommentText := core.NewSignal(cx, "")

	// visibleFiles are the diff's files in file tree order, test files left out while Hide tests is on.
	visibleFiles := core.NewMemoFunc(cx, func() []protocol.CheckoutDiffFile {
		files := app.DiffFiles.Get()
		if app.DiffReview.HideTests.Get() {
			kept := make([]protocol.CheckoutDiffFile, 0, len(files))
			for _, f := range files {
				if !state.IsTestPath(f.Path) {
					kept = append(kept, f)
				}
			}
			files = kept
		}
		return orderDiffFiles(files)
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

	refreshDiff := func() {
		if ws := app.SelectedWorkspace(); ws != nil {
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}
	}
	subscribeLiveDiff(cx, app)

	startComment := func(path string, line int) {
		app.SelectedDiffPath.Set(path)
		draftCommentLine.Set(line)
	}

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

	sendReviewToAgent := func() {
		comments := app.ReviewComments.GetUntracked()
		if len(comments) == 0 {
			return
		}
		byPath := make(map[string]string)
		for _, f := range app.DiffFiles.GetUntracked() {
			byPath[f.Path] = f.NewContent
		}
		var b strings.Builder
		b.WriteString("Please address these inline code review comments:\n\n")
		for _, c := range comments {
			fmt.Fprintf(&b, "- `%s:%d`: %s\n", c.File, c.Line+1, c.Body)
			if content := byPath[c.File]; content != "" {
				lines := strings.Split(content, "\n")
				start := c.Line - 1
				if start < 0 {
					start = 0
				}
				end := c.Line + 2
				if end > len(lines) {
					end = len(lines)
				}
				if start < end {
					b.WriteString("  ```\n")
					for i := start; i < end; i++ {
						fmt.Fprintf(&b, "  %d | %s\n", i+1, lines[i])
					}
					b.WriteString("  ```\n")
				}
			}
		}
		app.ReviewComments.Set(nil)
		app.ActivePane.Set(state.PaneChat)
		app.SendPrompt(b.String())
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
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap},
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
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap},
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
								OnPress:  func() { draftCommentLine.Set(0) },
							},
							core.Show{
								When: func() bool { return len(app.ReviewComments.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return ui.Button{
										TestID: "btn-send-review",
										TextFunc: func() string {
											return fmt.Sprintf("%s (%d)", locales.DiffSendReview(cx), len(app.ReviewComments.Get()))
										},
										Icon:    lucide.Send,
										Variant: ui.ButtonPrimary,
										Size:    ui.SizeSmall,
										OnPress: sendReviewToAgent,
									}
								},
							},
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
							committing.Set(true)
							go func() {
								ctx, cancel := context.WithTimeout(context.Background(), metadataRequestTimeout)
								defer cancel()
								err := cl.Commit(ctx, ws.Cwd, msg)
								app.Scope.Post(func() {
									committing.Set(false)
									if err != nil {
										app.NotifyError(err.Error())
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
								When: func() bool { return draftCommentLine.Get() >= 0 },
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
												path := ""
												if sf := selectedFile.Get(); sf != nil {
													path = sf.Path
												}
												return fmt.Sprintf("%s:%d", path, draftCommentLine.Get()+1)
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
													},
												},
											},
											ui.Button{
												TestID:   "diff-comment-save",
												TextFunc: func() string { return locales.ActionSave(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												OnPress: func() {
													body := strings.TrimSpace(draftCommentText.GetUntracked())
													sf := selectedFile.GetUntracked()
													if body != "" && sf != nil {
														list := append([]state.ReviewDraftComment(nil), app.ReviewComments.GetUntracked()...)
														list = append(list, state.ReviewDraftComment{
															ID:   uuid.NewString()[:8],
															File: sf.Path,
															Line: draftCommentLine.GetUntracked(),
															Body: body,
														})
														app.ReviewComments.Set(list)
													}
													draftCommentText.Set("")
													draftCommentLine.Set(-1)
												},
											},
											ui.Button{
												TextFunc: func() string { return locales.ActionCancel(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { draftCommentLine.Set(-1) },
											},
										},
									}
								},
							},

							diffFilesView(cx, app, visibleFiles.Get, runGitOp, startComment),
						},
					}
				},
			},
		},
	}
}
