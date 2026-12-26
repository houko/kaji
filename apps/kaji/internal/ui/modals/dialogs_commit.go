package modals

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// commitRequestTimeout covers a commit or message generation whose model turn runs up to the daemon's five minute deadline.
const commitRequestTimeout = 6 * time.Minute

// commitForm is what the commit dialog and its phone sheet share.
type commitForm struct {
	files               *core.Signal[[]protocol.CheckoutDiffFile]
	message             *core.Signal[string]
	loading, generating *core.Signal[bool]
	// included reports whether a file goes into the commit, include decides it, and chosen counts the ones that do.
	included         func(path string) bool
	include          func(path string, on bool)
	chosen           func() int
	generate, commit func()
}

// commitDialog is Ship's Commit…: the working tree's changed files, each of which can be left out of the commit, and the message, which is generated from the chosen files when left blank. The commit runs on the Ship button, which shows its progress and result.
func commitDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	open := app.Ship.CommitOpen
	files := core.NewSignalFunc(cx, []protocol.CheckoutDiffFile(nil), nil)
	excluded := core.NewSignalFunc(cx, map[string]bool{}, nil)
	message := core.NewSignal(cx, "")
	loading := core.NewSignal(cx, false)
	generating := core.NewSignal(cx, false)

	// at is the checkout the dialog opened in: its files, its message and the commit stay there.
	var at protocol.Workspace
	// Opening the dialog lists the working tree's changes, all of them chosen.
	cx.Effect(func() {
		if !open.Get() {
			return
		}
		cx.Untrack(func() {
			files.Set(nil)
			excluded.Set(map[string]bool{})
			message.Set("")
			cl := app.Client()
			ws := app.GitWorkspace()
			if cl == nil || ws == nil {
				return
			}
			at = *ws
			cwd := at.Cwd
			loading.Set(true)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				resp, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: cwd, Mode: protocol.DiffModeWorkingTree})
				app.Scope.Post(func() {
					if at.Cwd != cwd {
						// Open in another checkout by now, whose own files are on their way.
						return
					}
					loading.Set(false)
					if err != nil {
						app.NotifyError(err.Error())
						return
					}
					files.Set(commitFiles(resp.Files))
				})
			}()
		})
	})

	// selection is the chosen files: every change when none is left out, else the chosen paths, unstaging the staged ones left out.
	selection := func() state.CommitSelection {
		out := excluded.GetUntracked()
		var sel state.CommitSelection
		for _, f := range files.GetUntracked() {
			paths := []string{app.CheckoutPath(f.Path)}
			if f.OldPath != "" && f.OldPath != f.Path {
				paths = append(paths, app.CheckoutPath(f.OldPath))
			}
			switch {
			case !out[f.Path]:
				sel.Paths = append(sel.Paths, paths...)
			case f.Staged:
				sel.Exclude = append(sel.Exclude, paths...)
			}
		}
		if !anyExcluded(out) {
			return state.CommitSelection{All: true}
		}
		return sel
	}
	chosen := func() int {
		n := 0
		for _, f := range files.Get() {
			if !excluded.Get()[f.Path] {
				n++
			}
		}
		return n
	}
	include := func(path string, on bool) {
		excluded.Update(func(m map[string]bool) map[string]bool {
			out := make(map[string]bool, len(m)+1)
			for k, v := range m {
				out[k] = v
			}
			if on {
				delete(out, path)
			} else {
				out[path] = true
			}
			return out
		})
	}
	generate := func() {
		cl := app.Client()
		if cl == nil || at.Cwd == "" {
			return
		}
		cwd, sel := at.Cwd, selection()
		generating.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), commitRequestTimeout)
			defer cancel()
			// The daemon describes the staged changes, so the chosen files are staged first.
			msg, err := "", state.StageSelection(ctx, cl, cwd, sel)
			if err == nil {
				msg, err = cl.GenerateCommitMessage(ctx, cwd)
			}
			app.Scope.Post(func() {
				generating.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				if at.Cwd == cwd {
					message.Set(msg)
				}
			})
		}()
	}
	commit := func() {
		if chosen() == 0 {
			return
		}
		sel, msg := selection(), strings.TrimSpace(message.GetUntracked())
		open.Set(false)
		app.Ship.RunIn(at, state.ShipCommitDialog, commitRequestTimeout, func(ctx context.Context, cl *client.Client, ws protocol.Workspace, stage func(state.ShipStage)) (state.ShipResult, error) {
			stage(state.ShipStageCommit)
			return state.ShipResult{Stage: state.ShipStageCommit, CommitMessage: msg}, state.CommitChanges(ctx, cl, ws.Cwd, sel, msg)
		})
	}

	if cx.Env().Idiom() == core.IdiomPhone {
		return commitSheet(cx, app, commitForm{files: files, message: message, loading: loading, generating: generating, included: func(path string) bool { return !excluded.Get()[path] }, include: include, chosen: chosen, generate: generate, commit: commit})
	}
	return motion.Dialog{
		TestID:    "ship-commit-dialog",
		Open:      open.Get,
		TitleFunc: func() string { return locales.ShipCommitTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(560), core.Pt(640)),
		OnOpenChange: func(o bool, _ base.Reason) {
			if !o {
				open.Set(false)
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100)},
				Children: []core.Node{
					core.Show{
						When: loading.Get,
						Then: func(cx *core.Scope) core.Node { return ui.Spinner{} },
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(files.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return theme.Textf(func() string { return locales.ShipBlockNoChanges(cx) }, 12.5, ui.Regular, colors.Muted)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Scroll{
										TestID: "ship-commit-files",
										Style:  core.Style{MaxHeight: core.Pt(260)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Gap: 2},
												Children: []core.Node{
													core.Each(files.Get, func(f protocol.CheckoutDiffFile) string { return f.Path },
														func(cx *core.Scope, item func() protocol.CheckoutDiffFile, _ func() int) core.Node {
															f := item()
															return core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(3, 2)},
																Children: []core.Node{
																	motion.Checkbox{
																		TestID:    "ship-commit-file-" + f.Path,
																		Checked:   func() bool { return !excluded.Get()[f.Path] },
																		LabelFunc: func() string { return locales.ShipCommitFileToggle(cx, f.Path) },
																		OnChange:  func(on bool) { include(f.Path, on) },
																	},
																	core.Text{Content: f.Path, MaxLines: 1, Style: core.Style{FontFamily: ui.Mono, FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
																	core.Text{Content: commitFileStat(f), Style: core.Style{FontFamily: ui.Mono, FontSize: 11}, StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} }},
																},
															}
														}),
												},
											},
										},
									}
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									motion.Input{
										TestID:          "ship-commit-msg",
										Value:           message.Get,
										OnChange:        message.Set,
										Multiline:       true,
										PlaceholderFunc: func() string { return locales.MetadataCommitPlaceholder(cx) },
										LabelFunc:       func() string { return locales.DiffCommit(cx) },
									},
								},
							},
							motion.Action{
								TestID:    "ship-commit-generate",
								Icon:      lucide.Sparkles,
								Variant:   ui.ButtonGhost,
								Size:      ui.SizeSmall,
								LabelFunc: func() string { return locales.MetadataGenerateCommit(cx) },
								Busy:      generating.Get,
								Disabled:  func() bool { return chosen() == 0 },
								OnPress:   generate,
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, OnPress: func() { open.Set(false) }},
			motion.Action{
				TestID:   "ship-commit-submit",
				TextFunc: func() string { return locales.DiffCommit(cx) + " · " + locales.GitCommitFiles(cx, chosen()) },
				Icon:     lucide.GitCommitHorizontal,
				Variant:  ui.ButtonPrimary,
				Disabled: func() bool { return chosen() == 0 || generating.Get() },
				OnPress:  commit,
			},
		},
	}
}

// commitFiles lists each changed path once: the working tree diff gives a partly staged file a staged and an unstaged entry, which the commit takes or leaves together, so they merge into one row, staged, with both entries' line counts.
func commitFiles(diff []protocol.CheckoutDiffFile) []protocol.CheckoutDiffFile {
	out := make([]protocol.CheckoutDiffFile, 0, len(diff))
	at := make(map[string]int, len(diff))
	for _, f := range diff {
		i, seen := at[f.Path]
		if !seen {
			at[f.Path] = len(out)
			out = append(out, f)
			continue
		}
		m := &out[i]
		m.Staged = m.Staged || f.Staged
		m.Binary = m.Binary || f.Binary
		m.Additions += f.Additions
		m.Deletions += f.Deletions
		if m.OldPath == "" {
			m.OldPath = f.OldPath
		}
	}
	return out
}

func anyExcluded(m map[string]bool) bool {
	for _, v := range m {
		if v {
			return true
		}
	}
	return false
}

// commitFileStat is a file's line counts, "+12 −3".
func commitFileStat(f protocol.CheckoutDiffFile) string {
	if f.Binary {
		return "bin"
	}
	return "+" + strconv.Itoa(f.Additions) + " −" + strconv.Itoa(f.Deletions)
}
