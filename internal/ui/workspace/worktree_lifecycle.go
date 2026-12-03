package workspace

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// maxSetupLogRender bounds how much of a command log is laid out at once; the daemon already keeps only the head and tail of long output.
const maxSetupLogRender = 12000

// recoveryNeedsBanner reports whether the selected workspace shows the recovery banner instead of the plain archived banner.
func recoveryNeedsBanner(rec *protocol.WorkspaceRecoveryState) bool {
	if rec == nil {
		return false
	}
	if rec.Kind == protocol.RecoveryKindRecoverable {
		return rec.Action == protocol.RecoveryRestore
	}
	return rec.Reason != "workspace_not_found"
}

func recoveryMessage(cx *core.Scope, ws *protocol.Workspace, rec *protocol.WorkspaceRecoveryState) string {
	if rec.Kind == protocol.RecoveryKindRecoverable {
		if ws != nil && ws.Archived {
			return locales.RecoveryArchivedWorktreeRemoved(cx)
		}
		return locales.RecoveryWorktreeMissing(cx)
	}
	switch rec.Reason {
	case "project_not_found":
		return locales.RecoveryProjectMissing(cx)
	case "project_directory_missing":
		return locales.RecoverySourceMissing(cx)
	}
	return locales.RecoveryDirectoryMissing(cx)
}

// recoveryBanner offers to recreate a removed or deleted worktree on its branch (Paseo workspace recovery).
func recoveryBanner(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return recoveryNeedsBanner(app.SelectedWorkspaceRecovery()) },
		Then: func(cx *core.Scope) core.Node {
			restorable := func() bool {
				rec := app.SelectedWorkspaceRecovery()
				return rec != nil && rec.Kind == protocol.RecoveryKindRecoverable
			}
			return core.View{
				TestID: "workspace-recovery-banner",
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 14),
					Borders:        core.Edges{Bottom: 1},
					Gap:            10,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							ui.Icon(lucide.FolderX, 14, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
							ui.Textf(func() string {
								rec := app.SelectedWorkspaceRecovery()
								if rec == nil {
									return ""
								}
								return recoveryMessage(cx, app.SelectedWorkspace(), rec)
							}, 12, ui.Medium, colors.Text),
						},
					},
					core.Show{
						When: restorable,
						Then: func(cx *core.Scope) core.Node {
							return ui.Button{
								TestID:   "btn-restore-worktree",
								TextFunc: func() string { return locales.RecoveryRestoreWorktree(cx) },
								Icon:     lucide.RotateCcw,
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if ws := app.SelectedWorkspace(); ws != nil {
										app.RestoreWorkspace(ws.ID)
									}
								},
							}
						},
					},
				},
			}
		},
	}
}

func setupStatusLabel(cx *core.Scope, st protocol.WorkspaceSetupStatus) string {
	switch st {
	case protocol.SetupRunning:
		return locales.SetupStatusRunning(cx)
	case protocol.SetupCompleted:
		return locales.SetupStatusCompleted(cx)
	case protocol.SetupFailed:
		return locales.SetupStatusFailed(cx)
	case protocol.SetupBlocked:
		return locales.SetupStatusBlocked(cx)
	}
	return string(st)
}

func setupBadgeVariant(st protocol.WorkspaceSetupStatus) ui.BadgeVariant {
	switch st {
	case protocol.SetupRunning:
		return ui.BadgeAccent
	case protocol.SetupCompleted:
		return ui.BadgeSuccess
	case protocol.SetupFailed:
		return ui.BadgeDanger
	case protocol.SetupBlocked:
		return ui.BadgeWarn
	}
	return ui.BadgeNeutral
}

// setupBanner surfaces a running, failed, or approval-blocked worktree setup above the panes, with a shortcut to its logs in the Scripts pane.
func setupBanner(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	status := func() protocol.WorkspaceSetupStatus {
		ws := app.SelectedWorkspace()
		snap := app.SelectedWorkspaceSetup()
		if ws == nil || ws.Archived || snap == nil || recoveryNeedsBanner(app.SelectedWorkspaceRecovery()) {
			return ""
		}
		return snap.Status
	}
	return core.Show{
		When: func() bool { s := status(); return s != "" && s != protocol.SetupCompleted },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "workspace-setup-banner",
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 14),
					Borders:        core.Edges{Bottom: 1},
					Gap:            10,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							setupStatusIcon(cx, status, 14),
							ui.Textf(func() string {
								switch status() {
								case protocol.SetupRunning:
									return locales.SetupBannerRunning(cx)
								case protocol.SetupFailed:
									return locales.SetupBannerFailed(cx)
								}
								return locales.SetupBannerBlocked(cx)
							}, 12, ui.Medium, colors.Text),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 6, FlexShrink: core.NoShrink},
						Children: []core.Node{
							ui.Button{
								TestID:   "btn-setup-details",
								TextFunc: func() string { return locales.SetupDetails(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ActivePane.Set(state.PaneScripts) },
							},
							core.Show{
								When: func() bool { return status() != protocol.SetupRunning },
								Then: func(cx *core.Scope) core.Node { return setupRunButton(cx, app, status, "btn-setup-banner-run") },
							},
						},
					},
				},
			}
		},
	}
}

func setupRunButton(cx *core.Scope, app *state.AppState, status func() protocol.WorkspaceSetupStatus, testID string) core.Node {
	return ui.Button{
		TestID: testID,
		TextFunc: func() string {
			if status() == protocol.SetupBlocked {
				return locales.SetupRun(cx)
			}
			return locales.SetupRunAgain(cx)
		},
		Icon: func() *core.SVG {
			if status() == protocol.SetupBlocked {
				return lucide.ShieldCheck()
			}
			return lucide.RotateCw()
		},
		Variant: ui.ButtonSecondary,
		Size:    ui.SizeSmall,
		OnPress: func() {
			if ws := app.SelectedWorkspace(); ws != nil {
				app.RunWorkspaceSetup(ws.ID)
			}
		},
	}
}

func setupStatusIcon(cx *core.Scope, status func() protocol.WorkspaceSetupStatus, size core.Points) core.Node {
	return core.Show{
		When: func() bool { return status() == protocol.SetupRunning },
		Then: func(cx *core.Scope) core.Node {
			return ui.Spinner{Size: size, LineWidth: 1.5, LabelFunc: func() string { return locales.SetupStatusRunning(cx) }}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				switch status() {
				case protocol.SetupCompleted:
					return ui.Icon(lucide.CircleCheck, size, func() core.Color { return theme.StatusSuccess(cx.Dark()) })
				case protocol.SetupFailed:
					return ui.Icon(lucide.CircleX, size, func() core.Color { return theme.StatusDanger(cx.Dark()) })
				}
				return ui.Icon(lucide.ShieldAlert, size, func() core.Color { return theme.StatusWarning(cx.Dark()) })
			})
		},
	}
}

func commandStatus(c protocol.WorktreeSetupCommand) protocol.WorkspaceSetupStatus {
	switch c.Status {
	case protocol.SetupCommandCompleted:
		return protocol.SetupCompleted
	case protocol.SetupCommandFailed:
		return protocol.SetupFailed
	}
	return protocol.SetupRunning
}

func renderSetupLog(log string) string {
	log = strings.TrimRight(log, "\n")
	if len(log) > maxSetupLogRender {
		i := len(log) - maxSetupLogRender
		for i < len(log) && !utf8.RuneStart(log[i]) {
			i++
		}
		log = "…" + log[i:]
	}
	return log
}

// setupSection is the Scripts pane's worktree setup panel: overall status, per-command status and logs, and run/re-run (Paseo setup-panel).
func setupSection(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	toggled := core.NewSignalFunc(cx, map[int]bool{}, nil)
	status := func() protocol.WorkspaceSetupStatus {
		if snap := app.SelectedWorkspaceSetup(); snap != nil {
			return snap.Status
		}
		return ""
	}
	commands := func() []protocol.WorktreeSetupCommand {
		if snap := app.SelectedWorkspaceSetup(); snap != nil {
			return snap.Detail.Commands
		}
		return nil
	}
	return core.Show{
		When: func() bool { return status() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "workspace-setup-section",
				Style:  core.Style{CornerRadius: 10, BorderWidth: 1, Overflow: core.Hidden},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 12), Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									ui.Icon(lucide.Hammer, 14, colors.Muted),
									ui.Textf(func() string { return locales.SetupTitle(cx) }, 13.5, ui.Medium, colors.Text),
									ui.Badge{TextFunc: func() string { return setupStatusLabel(cx, status()) }, VariantFunc: func() ui.BadgeVariant { return setupBadgeVariant(status()) }},
								},
							},
							core.Show{
								When: func() bool {
									ws := app.SelectedWorkspace()
									return status() != protocol.SetupRunning && ws != nil && !ws.Archived && !recoveryNeedsBanner(app.SelectedWorkspaceRecovery())
								},
								Then: func(cx *core.Scope) core.Node { return setupRunButton(cx, app, status, "btn-setup-run") },
							},
						},
					},
					core.Show{
						When: func() bool {
							snap := app.SelectedWorkspaceSetup()
							return snap != nil && snap.Error != "" && len(snap.Detail.Commands) == 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Padding: core.Symmetric(8, 12), Borders: core.Edges{Top: 1}},
								StyleFunc: func() core.Style {
									return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											if snap := app.SelectedWorkspaceSetup(); snap != nil {
												return snap.Error
											}
											return ""
										},
										Style:     core.Style{FontFamily: ui.Mono, FontSize: 11.5},
										StyleFunc: func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return status() == protocol.SetupBlocked },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "workspace-setup-pending",
								Style:  core.Style{Padding: core.Symmetric(8, 12), Gap: 6, Borders: core.Edges{Top: 1}},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
								},
								Children: []core.Node{
									ui.Textf(func() string { return locales.SetupPendingCommands(cx) }, 11.5, ui.Medium, colors.Muted),
									core.Text{
										ContentFunc: func() string {
											if snap := app.SelectedWorkspaceSetup(); snap != nil {
												return strings.Join(snap.PendingCommands, "\n")
											}
											return ""
										},
										Style:     core.Style{FontFamily: ui.Mono, FontSize: 11.5},
										StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
									},
								},
							}
						},
					},
					setupSharedDirectories(cx, app),
					core.Each(commands, func(c protocol.WorktreeSetupCommand) int { return c.Index },
						func(cx *core.Scope, item func() protocol.WorktreeSetupCommand, _ func() int) core.Node {
							cmdStatus := func() protocol.WorkspaceSetupStatus { return commandStatus(item()) }
							open := func() bool {
								if v, ok := toggled.Get()[item().Index]; ok {
									return v
								}
								return item().Status != protocol.SetupCommandCompleted
							}
							return core.View{
								TestID: fmt.Sprintf("setup-command-%d", item().Index),
								Style:  core.Style{Borders: core.Edges{Top: 1}},
								StyleFunc: func() core.Style {
									return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
								},
								Children: []core.Node{
									base.Button{
										TestID:    fmt.Sprintf("setup-command-toggle-%d", item().Index),
										LabelFunc: func() string { return item().Command },
										Expanded:  open,
										OnPress: func(core.PressEvent) {
											idx, now := item().Index, open()
											next := map[int]bool{}
											for k, v := range toggled.GetUntracked() {
												next[k] = v
											}
											next[idx] = !now
											toggled.Set(next)
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 12)},
												Children: []core.Node{
													setupStatusIcon(cx, cmdStatus, 13),
													core.Text{
														ContentFunc: func() string { return item().Command },
														MaxLines:    1,
														Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
													},
													core.Text{
														ContentFunc: func() string {
															c := item()
															if c.DurationMs <= 0 {
																return ""
															}
															if c.DurationMs < 1000 {
																return fmt.Sprintf("%dms", c.DurationMs)
															}
															return (time.Duration(c.DurationMs) * time.Millisecond).Round(100 * time.Millisecond).String()
														},
														Style:     core.Style{FontSize: 11, FlexShrink: core.NoShrink},
														StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
													},
													ui.Icon(func() *core.SVG {
														if open() {
															return lucide.ChevronDown()
														}
														return lucide.ChevronRight()
													}, 12, colors.Faint),
												},
											},
										},
									},
									core.Show{
										When: func() bool { return open() && strings.TrimSpace(item().Log) != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Padding: core.Symmetric(8, 12)},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string { return renderSetupLog(item().Log) },
														Selectable:  core.SelectableOn,
														Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
														StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
													},
												},
											}
										},
									},
								},
							}
						}),
				},
			}
		},
	}
}
