package explorer

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// View renders Paseo's right-hand Explorer sidebar: Files, Git Changes, and Workspace Scripts.
type View struct {
	App *state.AppState
}

func (v View) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	app := v.App
	curDir := core.NewSignal(cx, "")
	dirEntries := core.NewSignalFunc(cx, []protocol.FileEntry(nil), nil)

	loadDir := func(rel string) {
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if cl == nil || ws == nil {
			return
		}
		curDir.Set(rel)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			list, err := cl.ListFiles(ctx, ws.Cwd, rel)
			if err == nil {
				app.Scope.Post(func() { dirEntries.Set(list) })
			}
		}()
	}

	cx.Effect(func() {
		files := app.WorkspaceFiles.Get()
		cx.Untrack(func() {
			if curDir.GetUntracked() == "" {
				dirEntries.Set(files)
			}
		})
	})

	return core.View{
		TestID: "right-explorer",
		Style: core.Style{
			Width:      core.Pt(256),
			FlexShrink: core.NoShrink,
			Borders:    core.Edges{Left: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   theme.SidebarSurface(cx),
				BorderColors: core.EdgeColors{Left: colors.Line()},
			}
		},
		Children: []core.Node{
			// Explorer tabs: Files | Changes | Scripts
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 8),
					Borders:        core.Edges{Bottom: 1},
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 4},
						Children: []core.Node{
							tabBtn(cx, app, "files", func() string { return locales.ExplorerFiles(cx) }),
							tabBtn(cx, app, "changes", func() string { return locales.ExplorerChanges(cx) }),
							tabBtn(cx, app, "scripts", func() string { return locales.ExplorerScripts(cx) }),
						},
					},
					ui.IconButton{
						Icon:      lucide.RefreshCw,
						Size:      24,
						LabelFunc: func() string { return locales.ExplorerRefresh(cx) },
						OnPress: func() {
							if ws := app.SelectedWorkspace(); ws != nil {
								curDir.Set("")
								app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
							}
						},
					},
				},
			},

			// Body
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(8), Gap: 2},
						Children: []core.Node{
							// Files tab
							core.Show{
								When: func() bool { return app.ExplorerTab.Get() == "files" },
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										core.Show{
											When: func() bool { return curDir.Get() != "" },
											Then: func(cx *core.Scope) core.Node {
												return base.Button{
													Label:   "Back to root",
													OnPress: func(core.PressEvent) { loadDir("") },
													Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 8), CornerRadius: 6},
													Children: []core.Node{
														ui.Icon(lucide.CornerLeftUp, 13, colors.Muted),
														core.Text{ContentFunc: func() string { return curDir.Get() }, MaxLines: 1, Style: core.Style{FontSize: 12, FontFamily: ui.Mono}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
													},
												}
											},
										},
										core.Each(dirEntries.Get, func(e protocol.FileEntry) string { return e.Path },
											func(cx *core.Scope, item func() protocol.FileEntry, _ func() int) core.Node {
												e := item()
												icon := lucide.FileText
												if e.IsDir {
													icon = lucide.Folder
												}
												return base.Button{
													TestID: "explorer-file-" + e.Name,
													Label:  e.Name,
													OnPress: func(core.PressEvent) {
														if e.IsDir {
															loadDir(e.Path)
														} else {
															app.OpenFile(e.Path)
														}
													},
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Symmetric(5, 8), CornerRadius: 6},
													StyleFunc: func() core.Style {
														if !e.IsDir && app.OpenFilePath.Get() == e.Path {
															return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
														}
														return core.Style{Color: colors.Muted()}
													},
													Children: []core.Node{
														ui.Icon(icon, 14, ui.Inherited),
														core.Text{Content: e.Name, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)}},
													},
												}
											}),
									}
								},
							},

							// Changes tab
							core.Show{
								When: func() bool { return app.ExplorerTab.Get() == "changes" },
								Then: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return len(app.DiffFiles.Get()) == 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Padding: core.All(12)},
												Children: []core.Node{
													ui.Textf(func() string { return locales.DiffNoChanges(cx) }, 12.5, ui.Regular, colors.Muted),
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return core.Each(app.DiffFiles.Get, func(f protocol.CheckoutDiffFile) string { return f.Path },
												func(cx *core.Scope, item func() protocol.CheckoutDiffFile, _ func() int) core.Node {
													f := item()
													return base.Button{
														Label: f.Path,
														OnPress: func(core.PressEvent) {
															app.SelectedDiffPath.Set(f.Path)
															app.ActivePane.Set(state.PaneDiff)
														},
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6, Padding: core.Symmetric(6, 8), CornerRadius: 6},
														Children: []core.Node{
															core.Text{Content: f.Path, MaxLines: 1, Style: core.Style{FontSize: 12, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
															core.Text{Content: fmt.Sprintf("+%d -%d", f.Additions, f.Deletions), Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} }},
														},
													}
												})
										},
									}
								},
							},

							// Scripts tab
							core.Show{
								When: func() bool { return app.ExplorerTab.Get() == "scripts" },
								Then: func(cx *core.Scope) core.Node {
									return core.Each(app.WorkspaceScripts.Get, func(sc protocol.ScriptStatus) string { return sc.ScriptID },
										func(cx *core.Scope, item func() protocol.ScriptStatus, _ func() int) core.Node {
											return base.Button{
												LabelFunc: func() string { return item().Name },
												OnPress:   func(core.PressEvent) { app.ActivePane.Set(state.PaneScripts) },
												Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 8), CornerRadius: 6},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
														Children: []core.Node{
															core.View{
																Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
																StyleFunc: func() core.Style {
																	if item().Running {
																		return core.Style{Background: theme.DotSuccess(cx.Dark())}
																	}
																	return core.Style{Background: colors.Faint()}
																},
															},
															core.Text{ContentFunc: func() string { return item().Name }, Style: core.Style{FontSize: 12.5}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
														},
													},
													ui.Icon(lucide.ChevronRight, 13, colors.Muted),
												},
											}
										})
								},
							},
						},
					},
				},
			},
		},
	}
}

func tabBtn(cx *core.Scope, app *state.AppState, id string, label func() string) core.Node {
	colors := ui.ColorsOf(cx)
	active := func() bool { return app.ExplorerTab.Get() == id }
	return base.Button{
		TestID:    "explorer-tab-" + id,
		LabelFunc: label,
		OnPress:   func(core.PressEvent) { app.ExplorerTab.Set(id) },
		Style:     core.Style{Padding: core.Symmetric(4, 8), CornerRadius: 6},
		StyleFunc: func() core.Style {
			if active() {
				return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: []core.Node{
			core.Text{ContentFunc: label, Style: core.Style{FontSize: 12}},
		},
	}
}
