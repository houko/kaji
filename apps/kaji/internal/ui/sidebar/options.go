package sidebar

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// listOptions is the ⋯ at the end of the search box: how the list is grouped (by status, or by project as the workspace list did), the filter field, the label filter, what the rows show beside their title, the project grouping's own options, and which workspaces it hides by origin (Orca sidebar layout filters).
func listOptions(cx *core.Scope, app *state.AppState, filterShown *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	return listOptionsMenu(cx, app, filterShown, motion.MenuFace{
		Style: core.Style{Width: core.Pt(24), Height: core.Pt(24), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6, FlexShrink: core.NoShrink, Margin: core.Edges{Right: 3}},
		StyleFunc: func() core.Style {
			if sh.GroupingNow() != state.SidebarGroupStatus || len(sh.HiddenProvenance.Get()) > 0 || app.SelectedLabelID.Get() != "" {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: []core.Node{theme.Icon(lucide.SlidersHorizontal, 15, colors.Muted)},
	})
}

// listOptionsMenu is the options' menu under face, which shows its trigger: the menu owns the trigger's press, so the face is a plain view, as an IconButton would take the press with no handler.
func listOptionsMenu(cx *core.Scope, app *state.AppState, filterShown *core.Signal[bool], face core.Node) core.Node {
	sh := app.Shell
	open := core.NewSignal(cx, false)
	byProject := func() bool { return sh.GroupingNow() == state.SidebarGroupProject }
	toggle := func(testID string, label func() string, on func() bool, flip func()) core.Node {
		return motion.MenuItem{TestID: testID, TextFunc: label, Checked: on, OnSelect: flip}
	}
	group := func(mode, testID string, label func() string) core.Node {
		return toggle(testID, label, func() bool { return sh.GroupingNow() == mode }, func() {
			_ = sh.SidebarGrouping.Set(mode)
			_ = sh.SidebarProjectHint.Set(false)
		})
	}
	provenance := func(name, testID string, label func() string) core.Node {
		return toggle(testID, label, func() bool { return sh.ProvenanceHidden(name) }, func() { sh.ToggleProvenanceFilter(name) })
	}
	persisted := func(p *core.Persisted[bool]) func() {
		return func() { _ = p.Set(!p.GetUntracked()) }
	}
	return motion.Menu{
		TestID:       "sidebar-options",
		LabelFunc:    func() string { return locales.ShellSidebarView(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Face:         face,
		Children: []core.Node{
			group(state.SidebarGroupStatus, "sidebar-group-status", func() string { return locales.ShellGroupByStatus(cx) }),
			group(state.SidebarGroupProject, "sidebar-group-project", func() string { return locales.ShellGroupByProject(cx) }),
			group(state.SidebarGroupTimeline, "sidebar-group-timeline", func() string { return locales.ShellGroupByTime(cx) }),
			ui.MenuSeparator{},
			toggle("sidebar-show-filter", func() string { return locales.SidebarShowFilter(cx) }, func() bool { return filterShown.Get() || app.SidebarFilter.Get() != "" }, func() {
				if filterShown.GetUntracked() || app.SidebarFilter.GetUntracked() != "" {
					filterShown.Set(false)
					app.SidebarFilter.Set("")
					return
				}
				filterShown.Set(true)
			}),
			motion.Submenu{
				TestID: "sidebar-labels",
				Text:   locales.LabelsTitle(cx),
				Icon:   lucide.Tag,
				Back:   locales.ShellBack(cx),
				Children: []core.Node{
					toggle("sidebar-label-all", func() string { return locales.SidebarAllLabels(cx) }, func() bool { return app.SelectedLabelID.Get() == "" }, func() { app.SelectedLabelID.Set("") }),
					core.Each(app.Labels.Get, func(l protocol.WorkspaceLabel) string { return l.ID },
						func(cx *core.Scope, item func() protocol.WorkspaceLabel, _ func() int) core.Node {
							id := item().ID
							return toggle("sidebar-label-"+id, func() string { return item().Name }, func() bool { return app.SelectedLabelID.Get() == id }, func() { app.SelectedLabelID.Set(id) })
						}),
					ui.MenuSeparator{},
					motion.MenuItem{
						TestID:   "sidebar-manage-labels",
						TextFunc: func() string { return locales.SidebarManageLabels(cx) },
						OnSelect: func() { app.LabelManagerOpen.Set(true) },
					},
				},
			},
			motion.Submenu{
				TestID: "sidebar-display",
				Text:   locales.SidebarDisplay(cx),
				Icon:   lucide.Eye,
				Back:   locales.ShellBack(cx),
				Children: []core.Node{
					toggle("sidebar-show-branch", func() string { return locales.SidebarShowBranch(cx) }, sh.SidebarShowBranch.Get, persisted(sh.SidebarShowBranch)),
					toggle("sidebar-show-source", func() string { return locales.SidebarShowSource(cx) }, sh.SidebarShowSource.Get, persisted(sh.SidebarShowSource)),
				},
			},
			// Grouped by status, the list orders rows by whose move it is and lists archived workspaces under Done, so it has no use for these.
			core.Show{
				When: byProject,
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						ui.MenuSeparator{},
						toggle("sidebar-show-archived", func() string { return locales.SidebarArchived(cx) }, app.ShowArchived.Get, func() { app.ShowArchived.Update(func(v bool) bool { return !v }) }),
						toggle("sidebar-active-first", func() string { return locales.SidebarActiveFirst(cx) }, app.SidebarActiveFirst.Get, func() { app.SidebarActiveFirst.Update(func(v bool) bool { return !v }) }),
						toggle("sidebar-nested", func() string { return locales.SidebarNested(cx) }, sh.SidebarNested.Get, persisted(sh.SidebarNested)),
					}
				},
			},
			ui.MenuSeparator{},
			provenance(state.SidebarHideAutomation, "sidebar-hide-automation", func() string { return locales.SidebarHideAutomation(cx) }),
			provenance(state.SidebarHideCLI, "sidebar-hide-cli", func() string { return locales.SidebarHideCLI(cx) }),
			provenance(state.SidebarHideOtherClient, "sidebar-hide-other-client", func() string { return locales.SidebarHideOtherClient(cx) }),
		},
	}
}

// filterRow is the field that filters the list by title, shown from the list's options and while it holds text.
func filterRow(cx *core.Scope, app *state.AppState, filterShown *core.Signal[bool]) core.Node {
	return motion.Reveal{
		When: func() bool { return filterShown.Get() || app.SidebarFilter.Get() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.Edges{Right: 10, Bottom: 6, Left: 10}, FlexShrink: core.NoShrink},
				Children: []core.Node{
					motion.Input{
						TestID:          "sidebar-filter",
						Value:           app.SidebarFilter.Get,
						OnChange:        app.SidebarFilter.Set,
						AutoFocus:       true,
						PlaceholderFunc: func() string { return locales.SidebarFilterPlaceholder(cx) },
						LabelFunc:       func() string { return locales.SidebarFilterPlaceholder(cx) },
						Style:           core.Style{Height: core.Pt(28)},
					},
				},
			}
		},
	}
}

// projectHint offers a user of the former workspace list, once, to group the list by project as it was.
func projectHint(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	return core.Show{
		When: func() bool {
			return sh.SidebarProjectHint.Get() && sh.GroupingNow() != state.SidebarGroupProject
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "sidebar-project-hint",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Margin: core.Edges{Right: 10, Bottom: 6, Left: 10}, Padding: core.Edges{Left: 4}, CornerRadius: 8, BorderWidth: 1, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
				},
				Children: []core.Node{
					motion.Action{
						TestID:   "sidebar-project-hint-apply",
						TextFunc: func() string { return locales.SidebarProjectHint(cx) },
						Icon:     lucide.FolderGit2,
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						Flex:     1,
						OnPress:  func() { sh.AnswerProjectHint(true) },
					},
					motion.IconButton{
						TestID:    "sidebar-project-hint-dismiss",
						Icon:      lucide.X,
						Size:      24,
						IconSize:  13,
						LabelFunc: func() string { return locales.ActionClose(cx) },
						OnPress:   func() { sh.AnswerProjectHint(false) },
					},
				},
			}
		},
	}
}
