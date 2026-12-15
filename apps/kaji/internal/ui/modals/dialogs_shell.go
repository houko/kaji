package modals

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/changelog"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// archiveRiskReasons lists why archiving may lose work (Paseo buildWorktreeArchiveRiskReasons).
func archiveRiskReasons(cx *core.Scope, r state.ArchiveRisk) []string {
	var out []string
	if r.Uncommitted {
		var stat []string
		if r.Additions > 0 {
			stat = append(stat, locales.ShellLinesAdded(cx, r.Additions))
		}
		if r.Deletions > 0 {
			stat = append(stat, locales.ShellLinesDeleted(cx, r.Deletions))
		}
		if len(stat) > 0 {
			out = append(out, locales.ShellUncommittedWithDiff(cx, strings.Join(stat, ", ")))
		} else {
			out = append(out, locales.ShellUncommitted(cx))
		}
	}
	if r.Unpushed > 0 {
		out = append(out, locales.ShellUnpushedCommits(cx, r.Unpushed))
	}
	if r.LocalFiles.Total > 0 {
		out = append(out, locales.ShellLocalFilesAtRisk(cx, r.LocalFiles.Total, strings.Join(r.LocalFiles.Sample(3), ", ")))
	}
	if r.LocalFiles.Unknown {
		out = append(out, locales.ShellLocalFilesUnchecked(cx))
	}
	return out
}

// archiveConfirmRisk is the risk shown by the single-workspace archive confirmation: the checkout status plus the local files the daemon found when the confirmation was requested.
func archiveConfirmRisk(app *state.AppState) (state.ArchiveRisk, bool) {
	w := app.ArchiveConfirmWS.Get()
	if w == nil {
		return state.ArchiveRisk{}, false
	}
	r := state.WorkspaceArchiveRisk(*w)
	if inspected := app.Shell.ArchiveConfirmRisk.Get(); inspected.Workspace.ID == w.ID {
		r.LocalFiles = inspected.LocalFiles
	}
	return r, true
}

// archiveConfirmDescription explains the single-workspace archive confirmation.
func archiveConfirmDescription(cx *core.Scope, app *state.AppState) string {
	r, ok := archiveConfirmRisk(app)
	if !ok {
		return ""
	}
	if reasons := archiveRiskReasons(cx, r); len(reasons) > 0 {
		return strings.Join(reasons, "\n")
	}
	if r.Workspace.Kind != protocol.WorkspaceKindWorktree {
		return locales.ConfirmArchiveDirtyFolder(cx)
	}
	return locales.ConfirmArchiveDirty(cx)
}

// archiveDeleteLabel names the destructive archive action, which reads "Archive anyway" when it would delete local files only the worktree holds.
func archiveDeleteLabel(cx *core.Scope, localFilesAtRisk bool, fallback func(*core.Scope) string) string {
	if localFilesAtRisk {
		return locales.ArchiveAnyway(cx)
	}
	return fallback(cx)
}

// bulkArchiveDialog confirms archiving several workspaces when some could lose work (Paseo confirmRiskyBulkWorktreeArchive).
func bulkArchiveDialog(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	return motion.AlertDialog{
		TestID:    "bulk-archive-dialog",
		Open:      func() bool { return len(sh.BulkArchiveRisks.Get()) > 0 },
		TitleFunc: func() string { return locales.ShellArchiveCountTitle(cx, len(sh.BulkArchiveRisks.Get())) },
		DescriptionFunc: func() string {
			var lines []string
			for _, r := range sh.BulkArchiveRisks.Get() {
				if reasons := archiveRiskReasons(cx, r); len(reasons) > 0 {
					lines = append(lines, r.Workspace.Title+": "+strings.Join(reasons, ", "))
				}
			}
			return strings.Join(lines, "\n")
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				sh.BulkArchiveRisks.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { sh.BulkArchiveRisks.Set(nil) },
			},
			{
				TestID: "bulk-archive-confirm",
				TextFunc: func() string {
					return archiveDeleteLabel(cx, slices.ContainsFunc(sh.BulkArchiveRisks.Get(), func(r state.ArchiveRisk) bool { return r.LocalFiles.Risky() }), locales.AgentArchive)
				},
				Role:    core.AlertDestructive,
				Variant: ui.ButtonDanger,
				OnPress: sh.ConfirmBulkArchive,
			},
		},
	}
}

// dirtyCloseDialog confirms closing editor tabs with unsaved edits.
func dirtyCloseDialog(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	return motion.AlertDialog{
		TestID:    "dirty-close-dialog",
		Open:      func() bool { return sh.DirtyClose.Get() != nil },
		TitleFunc: func() string { return locales.ShellDiscardTitle(cx) },
		DescriptionFunc: func() string {
			req := sh.DirtyClose.Get()
			if req == nil {
				return ""
			}
			names := make([]string, 0, len(req.Dirty))
			for _, p := range req.Dirty {
				names = append(names, filepath.Base(p))
			}
			return strings.Join(names, ", ")
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				sh.DirtyClose.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TestID:   "dirty-close-cancel",
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { sh.DirtyClose.Set(nil) },
			},
			{
				TestID:   "dirty-close-discard",
				TextFunc: func() string { return locales.ShellDiscard(cx) },
				Role:     core.AlertDestructive,
				Variant:  ui.ButtonDanger,
				OnPress:  sh.ConfirmDirtyClose,
			},
		},
	}
}

// addProjectDialog is Paseo's add-project flow: a folder on the connected host, a GitHub repository to clone, or a new folder, with suggestions from agent history.
func addProjectDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	folder := core.NewSignal(cx, "")
	repo := core.NewSignal(cx, "")
	cloneDir := core.NewSignal(cx, "")
	parent := core.NewSignal(cx, "")
	name := core.NewSignal(cx, "")
	errText := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	cx.Effect(func() {
		if r := sh.AddProjectRepo.Get(); r != "" {
			cx.Untrack(func() {
				repo.Set(r)
				sh.AddProjectRepo.Set("")
			})
		}
	})

	finish := func(err error) {
		busy.Set(false)
		if err != nil {
			errText.Set(err.Error())
			return
		}
		errText.Set("")
		folder.Set("")
		repo.Set("")
		cloneDir.Set("")
		name.Set("")
		sh.AddProjectOpen.Set(false)
		app.OpenProjects(state.ProjectsTabList)
	}
	submit := func() {
		if busy.GetUntracked() {
			return
		}
		errText.Set("")
		switch sh.AddProjectTab.GetUntracked() {
		case state.AddProjectClone:
			r := strings.TrimSpace(repo.GetUntracked())
			if r == "" {
				errText.Set(locales.ShellRepoRequired(cx))
				return
			}
			busy.Set(true)
			app.NotifyInfo(locales.ShellCloning(cx, r))
			sh.CloneProject(r, strings.TrimSpace(cloneDir.GetUntracked()), finish)
		case state.AddProjectNewFolder:
			busy.Set(true)
			sh.CreateProjectFolder(strings.TrimSpace(parent.GetUntracked()), name.GetUntracked(), finish)
		default:
			p := strings.TrimSpace(folder.GetUntracked())
			if p == "" {
				errText.Set(locales.ShellFolderRequired(cx))
				return
			}
			busy.Set(true)
			sh.AddProjects([]string{p}, func(failed map[string]string) {
				if msg, bad := failed[p]; bad {
					finish(errorString(msg))
					return
				}
				// Home's dispatch bar starts in the project just added, as onboarding ends there.
				app.Home.PickProject(p)
				finish(nil)
			})
		}
	}
	tab := func(id string, build func(cx *core.Scope) core.Node) core.Node {
		return core.Show{When: func() bool { return sh.AddProjectTab.Get() == id }, Then: build}
	}

	return motion.Dialog{
		TestID:    "add-project-dialog",
		Open:      sh.AddProjectOpen.Get,
		TitleFunc: func() string { return locales.ShellAddProject(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			sh.AddProjectOpen.Set(open)
			if !open {
				errText.Set("")
			}
		},
		OnConfirm: submit,
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(0)},
				Children: []core.Node{
					motion.Tabs[string]{
						TestID: "add-project-tabs",
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{
								{Value: state.AddProjectFolder, Label: locales.ShellTabFolder(cx), TestID: "add-project-tab-folder"},
								{Value: state.AddProjectClone, Label: locales.ShellTabClone(cx), TestID: "add-project-tab-clone"},
								{Value: state.AddProjectNewFolder, Label: locales.ShellTabNewFolder(cx), TestID: "add-project-tab-new-folder"},
							}
						},
						Value:    sh.AddProjectTab.Get,
						OnChange: func(v string) { errText.Set(""); sh.AddProjectTab.Set(v) },
					},
					tab(state.AddProjectFolder, func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Gap: 12},
							Children: []core.Node{
								modalField(cx, func() string { return locales.ProjectsPath(cx) }, "",
									shellkit.PathField(cx, app, folder, "add-project-path", func() string { return locales.ShellFolderPlaceholder(cx) })),
								ui.Textf(func() string { return locales.ShellSuggested(cx) }, 12.5, ui.Medium, colors.Text),
								core.Scroll{TestID: "add-project-suggestions", StyleFunc: func() core.Style {
									// Keep the centered dialog steady as provider history arrives.
									return core.Style{Height: core.Pt(min(208, max(72, cx.Env().Window().Height-420))), MinHeight: core.Pt(0)}
								}, Children: []core.Node{shellkit.SuggestionList(cx, app, func() { sh.AddProjectOpen.Set(false); app.OpenProjects(state.ProjectsTabList) })}},
							},
						}
					}),
					tab(state.AddProjectClone, func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Gap: 12},
							Children: []core.Node{
								modalField(cx, func() string { return locales.ShellRepository(cx) }, "", shellkit.RepoField(cx, app, repo, "add-project-repo")),
								modalField(cx, func() string { return locales.ShellCloneInto(cx) }, "",
									shellkit.PathField(cx, app, cloneDir, "add-project-clone-dir", func() string { return locales.ShellCloneIntoPlaceholder(cx) })),
							},
						}
					}),
					tab(state.AddProjectNewFolder, func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Gap: 12},
							Children: []core.Node{
								modalField(cx, func() string { return locales.ShellParentFolder(cx) }, "",
									shellkit.PathField(cx, app, parent, "add-project-parent", func() string { return locales.ShellFolderPlaceholder(cx) })),
								modalField(cx, func() string { return locales.ProjectsName(cx) }, "",
									motion.Input{
										TestID:    "add-project-name",
										Value:     name.Get,
										OnChange:  name.Set,
										LabelFunc: func() string { return locales.ProjectsName(cx) },
									}),
							},
						}
					}),
					core.Show{
						When: func() bool { return errText.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return ui.Textf(errText.Get, 12, ui.Regular, colors.Danger)
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonSecondary,
				OnPress:  func() { sh.AddProjectOpen.Set(false) },
			},
			motion.Action{
				TestID: "add-project-submit",
				TextFunc: func() string {
					switch sh.AddProjectTab.Get() {
					case state.AddProjectClone:
						return locales.ShellClone(cx)
					case state.AddProjectNewFolder:
						return locales.ActionCreate(cx)
					}
					return locales.ShellAddProject(cx)
				},
				Variant:  ui.ButtonPrimary,
				Disabled: busy.Get,
				OnPress:  submit,
			},
		},
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

// onboardingDialog walks a fresh client through appearance, providers, projects and pairing a phone (Paseo onboarding/internal/steps).
func onboardingDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	step := sh.OnboardingStep
	stepTitle := func() string {
		switch step.Get() {
		case state.OnboardingProviders:
			return locales.ShellOnboardProviders(cx)
		case state.OnboardingProjects:
			return locales.ShellOnboardProjects(cx)
		case state.OnboardingPhone:
			return locales.ShellOnboardPhone(cx)
		}
		return locales.ShellOnboardAppearance(cx)
	}
	page := func(n int, build func(cx *core.Scope) core.Node) core.Node {
		return motion.Reveal{When: func() bool { return step.Get() == n }, Then: build}
	}
	complete := func() { sh.CompleteOnboarding(changelog.Latest()) }

	return motion.Dialog{
		TestID:    "onboarding-dialog",
		Open:      sh.OnboardingOpen.Get,
		TitleFunc: func() string { return locales.ShellOnboardWelcome(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				complete()
			}
		},
		Children: []core.Node{
			core.Scroll{TestID: "onboarding-pages", Style: core.Style{MinHeight: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
				core.View{
					Style: core.Style{Gap: 12, MinWidth: core.Pt(0)},
					Children: []core.Node{
						shellkit.MissionHeading("onboarding-route", lucide.Compass, func() string { return locales.CampusMap(cx) + "  ◆  " + stepTitle() }, func() string {
							return locales.ShellStepOf(cx, strconv.Itoa(step.Get()+1), strconv.Itoa(state.OnboardingStepCount))
						}),
						core.Dynamic(func(*core.Scope) core.Node {
							var segments []core.Node
							for i := 0; i < state.OnboardingStepCount; i++ {
								color := colors.Line()
								if i <= step.Get() {
									color = colors.Accent()
								}
								segments = append(segments, core.View{Style: core.Style{Background: color, Height: core.Pt(5), CornerRadius: 3, FlexGrow: 1}})
							}
							return core.View{Style: core.Style{Direction: core.Row, Gap: 5}, Children: segments}
						}),
						page(state.OnboardingAppearance, func(cx *core.Scope) core.Node {
							return shellkit.ThemePicker(cx, app)
						}),
						page(state.OnboardingProviders, func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "onboarding-providers",
								Style:  core.Style{Gap: 6},
								Children: []core.Node{
									core.Each(app.Providers.Get, func(p protocol.ProviderSnapshotEntry) string { return p.Provider },
										func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 8), CornerRadius: 8, BorderWidth: 1},
												StyleFunc: func() core.Style {
													return core.Style{BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														Children: []core.Node{
															theme.ProviderMark{Provider: item().Provider, Extends: item().Extends, Size: 16, TestID: "provider-icon-" + item().Provider},
															ui.Textf(func() string {
																p := item()
																if p.Label != "" {
																	return p.Label
																}
																return p.Provider
															}, 13, ui.Regular, colors.Text),
														},
													},
													motion.Badge{TextFunc: func() string { return providerStatusText(cx, item()) }},
												},
											}
										}),
									motion.Action{
										TestID:   "onboarding-open-providers",
										TextFunc: func() string { return locales.ShellProviderSettings(cx) },
										Icon:     lucide.Settings,
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress: func() {
											app.SettingsSection.Set("providers")
											app.ActiveNav.Set(state.NavSettings)
											complete()
										},
									},
								},
							}
						}),
						page(state.OnboardingProjects, func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									shellkit.SuggestionList(cx, app, nil),
									motion.Action{
										TestID:   "onboarding-add-project",
										TextFunc: func() string { return locales.ShellAddProject(cx) },
										Icon:     lucide.Plus,
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress: func() {
											sh.AddProjectTab.Set(state.AddProjectFolder)
											sh.AddProjectOpen.Set(true)
										},
									},
								},
							}
						}),
						page(state.OnboardingPhone, func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									ui.Textf(func() string { return locales.ShellPhoneHint(cx) }, 12.5, ui.Regular, colors.Muted),
									motion.Action{
										TestID:   "onboarding-pair",
										TextFunc: func() string { return locales.HostPair(cx) },
										Icon:     lucide.QrCode,
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.PairDialogOpen.Set(true) },
									},
								},
							}
						}),
					},
				},
			}},
		},
		Footer: []core.Node{
			motion.Action{
				TestID:   "onboarding-skip",
				TextFunc: func() string { return locales.ShellSkip(cx) },
				Variant:  ui.ButtonGhost,
				OnPress:  complete,
			},
			core.Show{
				When: func() bool { return step.Get() > 0 },
				Then: func(cx *core.Scope) core.Node {
					return motion.Action{
						TestID:   "onboarding-back",
						TextFunc: func() string { return locales.ShellBack(cx) },
						Variant:  ui.ButtonSecondary,
						OnPress:  func() { step.Update(func(v int) int { return v - 1 }) },
					}
				},
			},
			motion.Action{
				TestID: "onboarding-next",
				TextFunc: func() string {
					if step.Get() == state.OnboardingStepCount-1 {
						return locales.ShellFinish(cx)
					}
					return locales.ShellNext(cx)
				},
				Variant: ui.ButtonPrimary,
				OnPress: func() {
					if step.GetUntracked() >= state.OnboardingStepCount-1 {
						complete()
						app.Home.Show(false)
						return
					}
					step.Update(func(v int) int { return v + 1 })
				},
			},
		},
	}
}

func providerStatusText(cx *core.Scope, p protocol.ProviderSnapshotEntry) string {
	if p.Status == protocol.ProviderStatusReady {
		return locales.ShellProviderReady(cx)
	}
	if !p.Enabled {
		return locales.ShellProviderDisabled(cx)
	}
	return locales.ShellProviderMissing(cx)
}

// changelogDialog is the what's-new sheet over the embedded release notes, the latest release first and older ones a page at a time (Paseo changelog-sheet.tsx and use-revealed-releases.ts).
func changelogDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	releases := changelog.Releases()
	shown := core.NewSignal(cx, 5)
	visible := func() []changelog.Release {
		n := shown.Get()
		if n > len(releases) {
			n = len(releases)
		}
		return releases[:n]
	}
	return motion.Dialog{
		TestID:    "changelog-dialog",
		Open:      sh.ChangelogOpen.Get,
		TitleFunc: func() string { return locales.ShellWhatsNew(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				sh.CloseChangelog(changelog.Latest())
			}
		},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{MinWidth: core.Pt(360), MaxHeight: core.Pt(520)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 18},
						Children: []core.Node{
							core.Show{
								When: sh.KeymapNotice.Get,
								Then: func(cx *core.Scope) core.Node { return keymapComparison(cx, app) },
							},
							core.Each(visible, func(r changelog.Release) string { return r.Version },
								func(cx *core.Scope, item func() changelog.Release, _ func() int) core.Node {
									r := item()
									children := []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8},
											Children: []core.Node{
												ui.Textf(func() string { return r.Version }, 15, ui.Semibold, colors.Text),
												ui.Textf(func() string { return r.Date }, 12, ui.Regular, colors.Muted),
											},
										},
									}
									if r.Highlights != "" {
										children = append(children, ui.TextView{Markdown: r.Highlights, Selectable: true})
									}
									for _, s := range r.Sections {
										children = append(children,
											ui.Textf(func() string { return s.Title }, 13, ui.Semibold, colors.Text),
											ui.TextView{Markdown: s.Body, Selectable: true})
									}
									return core.View{TestID: "changelog-release-" + r.Version, Style: core.Style{Gap: 8}, Children: children}
								}),
							motion.Reveal{
								When: func() bool { return shown.Get() < len(releases) },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TextFunc: func() string { return locales.ShellShowMore(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  func() { shown.Update(func(v int) int { return v + 10 }) },
									}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TestID:   "changelog-close",
				TextFunc: func() string { return locales.ActionClose(cx) },
				Variant:  ui.ButtonPrimary,
				OnPress:  func() { sh.CloseChangelog(changelog.Latest()) },
			},
		},
	}
}

// keymapComparison is the top of the what's-new sheet after the update that changed the default keys: each changed action's old key beside its new one, and a switch that keeps the old ones (state.ChangedDefaults).
func keymapComparison(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	// The old keys lean on the arrow and the new ones start from it, so each pair reads as one move.
	keyCell := func(keys string, width core.Points, justify core.Justify) core.Node {
		cell := core.View{Style: core.Style{Width: core.Pt(width), Direction: core.Row, JustifyContent: justify}}
		if keys != "" {
			cell.Children = []core.Node{motion.Badge{Text: keys}}
		}
		return cell
	}
	label := func(text func() string) core.Node {
		return core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: ui.Colored(colors.Text)}
	}
	rowStyle := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(5, 0), Borders: core.Edges{Bottom: 1}}
	rowColors := func() core.Style {
		return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
	}
	children := []core.Node{ui.Textf(func() string { return locales.ShellWhatsNewKeys(cx) }, 15, ui.Semibold, colors.Text)}
	for _, row := range keymapRows() {
		old, next := keyRange(cx, row, func(c state.ChangedDefault) string { return c.Old }), keyRange(cx, row, func(c state.ChangedDefault) string { return c.New })
		arrow := core.Node(core.View{Style: core.Style{Width: core.Pt(12)}})
		if old != "" {
			arrow = ui.Icon(lucide.ArrowRight, 12, colors.Faint)
		}
		first := row[0]
		children = append(children, core.View{
			TestID:    "whats-new-keys-" + first.Family,
			Style:     rowStyle,
			StyleFunc: rowColors,
			Children: []core.Node{
				label(func() string { return keymapRowLabel(cx, first) }),
				keyCell(old, 72, core.JustifyEnd),
				arrow,
				keyCell(next, 88, core.JustifyStart),
			},
		})
	}
	children = append(children, core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 0)},
		Children: []core.Node{
			label(func() string { return locales.ShellKeepLegacyKeys(cx) }),
			motion.Switch{
				TestID:    "whats-new-keep-legacy",
				LabelFunc: func() string { return locales.ShellKeepLegacyKeys(cx) },
				Checked:   sh.LegacyKeysKept,
				OnChange: func(on bool) {
					if on {
						sh.KeepLegacyKeys()
					} else {
						sh.UseNewKeys()
					}
				},
			},
		},
	})
	return core.View{TestID: "whats-new-keys", Style: core.Style{Gap: 2}, Children: children}
}

// keymapRows gathers state.ChangedDefaults into the comparison's rows, one per family in the order they first appear.
func keymapRows() [][]state.ChangedDefault {
	var rows [][]state.ChangedDefault
	for _, c := range state.ChangedDefaults {
		if n := len(rows); n > 0 && rows[n-1][0].Family == c.Family {
			rows[n-1] = append(rows[n-1], c)
			continue
		}
		rows = append(rows, []state.ChangedDefault{c})
	}
	return rows
}

// keymapRowLabel names a comparison row after its family, or after its one action.
func keymapRowLabel(cx *core.Scope, c state.ChangedDefault) string {
	switch c.Family {
	case state.FamilyPanes:
		return locales.ShellPanes(cx)
	case state.FamilyJumps:
		return locales.ShortcutJumpWorkspace(cx, "1–9")
	case "nav.home":
		return locales.ShellWhatsNewKeysHome(cx)
	}
	return shortcuts.Label(cx, c.ActionID)
}

// keyRange shows the keys key picks from a row as the platform names them: one key, the first and last of several (⌘1–⌘7), or "" for none.
func keyRange(cx *core.Scope, row []state.ChangedDefault, key func(state.ChangedDefault) string) string {
	var keys []string
	for _, c := range row {
		if k := key(c); k != "" {
			keys = append(keys, shortcuts.Display(cx, k))
		}
	}
	switch len(keys) {
	case 0:
		return ""
	case 1:
		return keys[0]
	}
	return keys[0] + "–" + keys[len(keys)-1]
}
