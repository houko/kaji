package explorer

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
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

// View renders Paseo's Explorer sidebar/sheet: Files (with Git status badges, filter, create/delete), Git Changes, and Workspace Scripts.
type View struct {
	App        *state.AppState
	FullWidth  bool   // true when hosted inside a mobile bottom sheet
	OnNavigate func() // optional callback to close mobile sheet after picking an item
}

func (v View) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	app := v.App
	curDir := core.NewSignal(cx, "")
	dirEntries := core.NewSignalFunc(cx, []protocol.FileEntry(nil), nil)
	filterQuery := core.NewSignal(cx, "")
	creatingFile := core.NewSignal(cx, false)
	newFileName := core.NewSignal(cx, "")
	renamingPath := core.NewSignal(cx, "")
	renameDraft := core.NewSignal(cx, "")
	openMenuPath := core.NewSignal(cx, "")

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
		if app.ExplorerTab.Get() == "ports" {
			cx.Untrack(func() { app.RefreshListeningPorts() })
		}
	})

	cx.Effect(func() {
		files := app.WorkspaceFiles.Get()
		cx.Untrack(func() {
			if curDir.GetUntracked() == "" {
				dirEntries.Set(files)
			}
		})
	})

	filteredEntries := core.NewMemoFunc(cx, func() []protocol.FileEntry {
		q := strings.ToLower(strings.TrimSpace(filterQuery.Get()))
		all := dirEntries.Get()
		if q == "" {
			return all
		}
		var out []protocol.FileEntry
		for _, e := range all {
			if strings.Contains(strings.ToLower(e.Name), q) {
				out = append(out, e)
			}
		}
		return out
	}, nil)

	createNewFile := func() {
		name := strings.TrimSpace(newFileName.GetUntracked())
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if name == "" || cl == nil || ws == nil {
			return
		}
		rel := name
		if baseDir := curDir.GetUntracked(); baseDir != "" {
			rel = filepath.ToSlash(filepath.Join(baseDir, name))
		}
		newFileName.Set("")
		creatingFile.Set(false)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := cl.WriteFile(ctx, ws.Cwd, rel, ""); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				app.OpenFile(rel)
				loadDir(curDir.GetUntracked())
			})
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}()
	}

	submitRename := func() {
		oldRel := strings.TrimSpace(renamingPath.GetUntracked())
		newRel := strings.TrimSpace(renameDraft.GetUntracked())
		cl := app.Client()
		ws := app.SelectedWorkspace()
		renamingPath.Set("")
		renameDraft.Set("")
		if oldRel == "" || newRel == "" || oldRel == newRel || cl == nil || ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := cl.RenameFile(ctx, ws.Cwd, oldRel, newRel); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				if app.OpenFilePath.GetUntracked() == oldRel {
					app.OpenFile(newRel)
				}
				app.NotifyInfo("Renamed to " + newRel)
				loadDir(curDir.GetUntracked())
			})
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}()
	}

	deleteEntry := func(rel string) {
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if rel == "" || cl == nil || ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := cl.DeleteFile(ctx, ws.Cwd, rel); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				if app.OpenFilePath.GetUntracked() == rel {
					app.OpenFilePath.Set("")
					app.OpenFileContent.Set("")
				}
				app.NotifyInfo("Deleted " + rel)
				loadDir(curDir.GetUntracked())
			})
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}()
	}

	attachToChat := func(e protocol.FileEntry) {
		ws := app.SelectedWorkspace()
		fullPath := e.Path
		if ws != nil {
			fullPath = filepath.Join(ws.Cwd, filepath.FromSlash(e.Path))
		}
		app.PendingAttachments.Update(func(prev []protocol.AgentAttachment) []protocol.AgentAttachment {
			return append(append([]protocol.AgentAttachment(nil), prev...), protocol.AgentAttachment{
				Type: "file",
				Name: e.Name,
				Path: fullPath,
			})
		})
		app.ActivePane.Set(state.PaneChat)
		app.NotifyInfo("Attached " + e.Name)
		if v.OnNavigate != nil {
			v.OnNavigate()
		}
	}

	gitBadgeColor := func(st string) core.Color {
		switch st {
		case "A", "?":
			return theme.StatusSuccess(cx.Dark())
		case "D":
			return theme.StatusDanger(cx.Dark())
		default:
			return theme.StatusWarning(cx.Dark())
		}
	}

	rootStyle := core.Style{
		Width:      core.Pt(256),
		FlexShrink: core.NoShrink,
		Borders:    core.Edges{Left: 1},
	}
	if v.FullWidth {
		rootStyle = core.Style{
			FlexGrow:  1,
			MinHeight: core.Pt(0),
			MinWidth:  core.Pt(0),
		}
	}

	return core.View{
		TestID: "right-explorer",
		Style:  rootStyle,
		StyleFunc: func() core.Style {
			if v.FullWidth {
				return core.Style{Background: colors.Surface()}
			}
			return core.Style{
				Background:   theme.SidebarSurface(cx),
				BorderColors: core.EdgeColors{Left: colors.Line()},
			}
		},
		Children: []core.Node{
			// Explorer tabs: Files | Changes | Scripts + New File + Refresh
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
					core.Scroll{
						Horizontal: true,
						Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Gap: 3},
								Children: []core.Node{
									tabBtn(cx, app, "files", func() string { return locales.ExplorerFiles(cx) }),
									tabBtn(cx, app, "changes", func() string {
										if n := len(app.DiffFiles.Get()); n > 0 {
											return fmt.Sprintf("%s (%d)", locales.ExplorerChanges(cx), n)
										}
										return locales.ExplorerChanges(cx)
									}),
									tabBtn(cx, app, "scripts", func() string { return locales.ExplorerScripts(cx) }),
									tabBtn(cx, app, "ports", func() string { return locales.ExplorerPorts(cx) }),
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 2},
						Children: []core.Node{
							core.Show{
								When: func() bool { return app.ExplorerTab.Get() == "files" },
								Then: func(cx *core.Scope) core.Node {
									return ui.IconButton{
										TestID:    "btn-explorer-new-file",
										Icon:      lucide.FilePlus,
										Size:      24,
										LabelFunc: func() string { return locales.ExplorerNewFile(cx) },
										OnPress:   func() { creatingFile.Update(func(b bool) bool { return !b }) },
									}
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
				},
			},

			// Body
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(8), Gap: 4},
						Children: []core.Node{
							// Files tab
							core.Show{
								When: func() bool { return app.ExplorerTab.Get() == "files" },
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										ui.Input{
											Value:       filterQuery.Get,
											OnChange:    filterQuery.Set,
											Placeholder: locales.SidebarFilterPlaceholder(cx),
											Style:       core.Style{Height: core.Pt(28), FontSize: 12},
										},
										core.Show{
											When: creatingFile.Get,
											Then: func(cx *core.Scope) core.Node {
												return core.View{
													Style: core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter},
													Children: []core.Node{
														ui.Input{
															TestID:      "explorer-new-file-input",
															Value:       newFileName.Get,
															OnChange:    newFileName.Set,
															Placeholder: "filename.go",
															OnSubmit:    func(string) { createNewFile() },
															Style:       core.Style{FlexGrow: 1, Height: core.Pt(28), FontSize: 12},
														},
														ui.Button{
															TextFunc: func() string { return locales.ActionCreate(cx) },
															Variant:  ui.ButtonPrimary,
															Size:     ui.SizeSmall,
															OnPress:  createNewFile,
														},
													},
												}
											},
										},
										core.Show{
											When: func() bool { return renamingPath.Get() != "" },
											Then: func(cx *core.Scope) core.Node {
												return core.View{
													TestID: "explorer-rename-bar",
													Style:  core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter},
													Children: []core.Node{
														ui.Input{
															TestID:   "explorer-rename-input",
															Value:    renameDraft.Get,
															OnChange: renameDraft.Set,
															OnSubmit: func(string) { submitRename() },
															Style:    core.Style{FlexGrow: 1, Height: core.Pt(28), FontSize: 12},
														},
														ui.Button{
															TextFunc: func() string { return locales.ActionSave(cx) },
															Variant:  ui.ButtonPrimary,
															Size:     ui.SizeSmall,
															OnPress:  submitRename,
														},
														ui.IconButton{
															Icon:    lucide.X,
															Size:    22,
															Label:   locales.ActionCancel(cx),
															OnPress: func() { renamingPath.Set("") },
														},
													},
												}
											},
										},
										core.Show{
											When: func() bool { return curDir.Get() != "" },
											Then: func(cx *core.Scope) core.Node {
												return base.Button{
													Label:   "..",
													OnPress: func(core.PressEvent) { loadDir("") },
													Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 8), CornerRadius: 6},
													Children: []core.Node{
														ui.Icon(lucide.CornerLeftUp, 13, colors.Muted),
														core.Text{ContentFunc: func() string { return curDir.Get() }, MaxLines: 1, Style: core.Style{FontSize: 12, FontFamily: ui.Mono}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
													},
												}
											},
										},
										core.Each(filteredEntries.Get, func(e protocol.FileEntry) string { return e.Path },
											func(cx *core.Scope, item func() protocol.FileEntry, _ func() int) core.Node {
												e := item()
												icon := lucide.FileText
												if e.IsDir {
													icon = lucide.Folder
												}
												return core.View{
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
													Children: []core.Node{
														base.Button{
															TestID: "explorer-file-" + e.Name,
															Label:  e.Name,
															OnPress: func(core.PressEvent) {
																if e.IsDir {
																	loadDir(e.Path)
																} else {
																	app.OpenFile(e.Path)
																	if v.OnNavigate != nil {
																		v.OnNavigate()
																	}
																}
															},
															Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6, Padding: core.Symmetric(5, 8), CornerRadius: 6, FlexGrow: 1, MinWidth: core.Pt(0)},
															StyleFunc: func() core.Style {
																if !e.IsDir && app.OpenFilePath.Get() == e.Path {
																	return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
																}
																return core.Style{Color: colors.Muted()}
															},
															Children: []core.Node{
																core.View{
																	Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, MinWidth: core.Pt(0)},
																	Children: []core.Node{
																		ui.Icon(icon, 14, ui.Inherited),
																		core.Text{Content: e.Name, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)}},
																	},
																},
																core.Show{
																	When: func() bool { return e.GitState != "" },
																	Then: func(cx *core.Scope) core.Node {
																		return core.Text{
																			Content:   e.GitState,
																			Style:     core.Style{FontSize: 11, FontFamily: ui.Mono, FontWeight: core.FontWeightSemibold, FlexShrink: core.NoShrink},
																			StyleFunc: func() core.Style { return core.Style{Color: gitBadgeColor(e.GitState)} },
																		}
																	},
																},
															},
														},
														ui.Menu{
															Open: func() bool { return openMenuPath.Get() == e.Path },
															OnOpenChange: func(open bool, _ base.Reason) {
																if open {
																	openMenuPath.Set(e.Path)
																} else if openMenuPath.GetUntracked() == e.Path {
																	openMenuPath.Set("")
																}
															},
															Trigger: ui.Button{
																TestID:  "explorer-menu-" + e.Name,
																Icon:    lucide.Ellipsis,
																Variant: ui.ButtonGhost,
																Size:    ui.SizeSmall,
																Label:   "Actions for " + e.Name,
																Style:   core.Style{Padding: core.All(3), MinWidth: core.Pt(20), Height: core.Pt(22)},
															},
															Children: []core.Node{
																core.Show{
																	When: func() bool { return !e.IsDir },
																	Then: func(cx *core.Scope) core.Node {
																		return core.Group{
																			ui.MenuItem{
																				TextFunc: func() string { return locales.ExplorerAttachChat(cx) },
																				Icon:     lucide.Paperclip,
																				OnSelect: func() {
																					openMenuPath.Set("")
																					attachToChat(e)
																				},
																			},
																		}
																	},
																},
																ui.MenuItem{
																	TextFunc: func() string { return locales.ExplorerCopyPath(cx) },
																	Icon:     lucide.Copy,
																	OnSelect: func() {
																		openMenuPath.Set("")
																		cx.SetClipboard(e.Path)
																		app.NotifyInfo("Copied " + e.Path)
																	},
																},
																ui.MenuItem{
																	TextFunc: func() string { return locales.ExplorerRevealFinder(cx) },
																	Icon:     lucide.FolderOpen,
																	OnSelect: func() {
																		openMenuPath.Set("")
																		if ws := app.SelectedWorkspace(); ws != nil {
																			full := filepath.Join(ws.Cwd, filepath.FromSlash(e.Path))
																			cx.RevealFile(full, nil)
																		}
																	},
																},
																ui.MenuItem{
																	TextFunc: func() string { return locales.ExplorerRename(cx) },
																	Icon:     lucide.Pencil,
																	OnSelect: func() {
																		openMenuPath.Set("")
																		renamingPath.Set(e.Path)
																		renameDraft.Set(e.Path)
																	},
																},
																ui.MenuSeparator{},
																ui.MenuItem{
																	TextFunc: func() string { return locales.ActionDelete(cx) },
																	Icon:     lucide.Trash,
																	OnSelect: func() {
																		openMenuPath.Set("")
																		deleteEntry(e.Path)
																	},
																},
															},
														},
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
											return core.Each(app.DiffFiles.Get, func(f protocol.CheckoutDiffFile) string { return fmt.Sprintf("%v:%s", f.Staged, f.Path) },
												func(cx *core.Scope, item func() protocol.CheckoutDiffFile, _ func() int) core.Node {
													f := item()
													return base.Button{
														Label: f.Path,
														OnPress: func(core.PressEvent) {
															app.SelectedDiffPath.Set(f.Path)
															app.ActivePane.Set(state.PaneDiff)
															if v.OnNavigate != nil {
																v.OnNavigate()
															}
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
												OnPress: func(core.PressEvent) {
													app.ActivePane.Set(state.PaneScripts)
													if v.OnNavigate != nil {
														v.OnNavigate()
													}
												},
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 8), CornerRadius: 6},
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
							// Ports tab (Orca-style live TCP listener discovery + 1-click preview)
							core.Show{
								When: func() bool { return app.ExplorerTab.Get() == "ports" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "explorer-ports-panel",
										Style:  core.Style{Gap: 6},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(2, 4)},
												Children: []core.Node{
													ui.Textf(func() string { return fmt.Sprintf("%s (%d)", locales.ExplorerPorts(cx), len(app.ListeningPorts.Get())) }, 11.5, ui.Medium, colors.Muted),
													ui.IconButton{
														TestID:    "btn-explorer-ports-refresh",
														Icon:      lucide.RefreshCw,
														Size:      22,
														LabelFunc: func() string { return locales.UsageRefresh(cx) },
														OnPress:   func() { app.RefreshListeningPorts() },
													},
												},
											},
											core.Show{
												When: func() bool { return len(app.ListeningPorts.Get()) == 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style:    core.Style{Padding: core.All(12), AlignItems: core.AlignCenter},
														Children: []core.Node{ui.Textf(func() string { return locales.ExplorerPortsEmpty(cx) }, 11.5, ui.Regular, colors.Muted)},
													}
												},
												Else: func(cx *core.Scope) core.Node {
													return core.Each(app.ListeningPorts.Get, func(p protocol.ListeningPort) string { return fmt.Sprintf("%d:%d", p.Port, p.PID) },
														func(cx *core.Scope, item func() protocol.ListeningPort, _ func() int) core.Node {
															p := item()
															return core.View{
																TestID: fmt.Sprintf("explorer-port-%d", p.Port),
																Style: core.Style{
																	Padding:      core.Symmetric(7, 8),
																	CornerRadius: 8,
																	BorderWidth:  1,
																	Gap:          4,
																},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
																},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
																				Children: []core.Node{
																					core.View{
																						Style:     core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: core.NoShrink},
																						StyleFunc: func() core.Style { return core.Style{Background: theme.DotSuccess(cx.Dark())} },
																					},
																					core.Text{
																						Content:   fmt.Sprintf(":%d", p.Port),
																						Style:     core.Style{FontFamily: ui.Mono, FontSize: 12, FontWeight: core.FontWeightSemibold},
																						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
																					},
																					core.Text{
																						Content:   p.Process,
																						MaxLines:  1,
																						Style:     core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)},
																						StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
																					},
																				},
																			},
																			core.View{
																				Style: core.Style{Direction: core.Row, Gap: 3, FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					ui.Button{
																						TestID:   fmt.Sprintf("btn-port-preview-%d", p.Port),
																						TextFunc: func() string { return locales.ExplorerPortsPreview(cx) },
																						Variant:  ui.ButtonSecondary,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							app.OpenURLInBrowser(p.URL)
																							if v.OnNavigate != nil {
																								v.OnNavigate()
																							}
																						},
																					},
																					ui.IconButton{
																						Icon:  lucide.Copy,
																						Size:  22,
																						Label: "Copy URL",
																						OnPress: func() {
																							cx.SetClipboard(p.URL)
																							app.NotifyInfo("Copied " + p.URL)
																						},
																					},
																				},
																			},
																		},
																	},
																},
															}
														})
												},
											},
										},
									}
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
		Style:     core.Style{Padding: core.Symmetric(4, 6), CornerRadius: 6},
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
