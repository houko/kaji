package sidebar

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// bucketTitle names a time bucket: Active, Today, Yesterday, Previous 7 Days, Previous 30 Days, or the month in the app's language ("March 2026").
func bucketTitle(cx *core.Scope, bucket string) string {
	switch bucket {
	case state.SidebarBucketActive:
		return locales.SidebarTimeActive(cx)
	case state.SidebarBucketToday:
		return locales.SidebarTimeToday(cx)
	case state.SidebarBucketYesterday:
		return locales.SidebarTimeYesterday(cx)
	case state.SidebarBucketWeek:
		return locales.SidebarTimeWeek(cx)
	case state.SidebarBucketMonth:
		return locales.SidebarTimeMonth(cx)
	}
	month, err := time.ParseInLocation(state.SidebarMonthLayout, bucket, time.Local)
	if err != nil {
		return locales.SidebarTimeEarlier(cx)
	}
	return i18n.FormatDate(i18n.Language(cx), month, i18n.DateOptions{Skeleton: "yMMMM"})
}

// quickFilterLabel names a sidebar quick filter.
func quickFilterLabel(cx *core.Scope, filter string) string {
	switch filter {
	case state.SidebarFilterWaiting:
		return locales.SidebarFilterWaiting(cx)
	case state.SidebarFilterUnread:
		return locales.SidebarFilterUnread(cx)
	}
	return locales.SidebarFilterNotRenamed(cx)
}

// quickFilterChips is the row of quick filters under the filter field (Alma's Not renamed, Waiting for me and Unread replies); chips that are on combine.
func quickFilterChips(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	chip := func(filter string) core.Node {
		on := func() bool { return sh.QuickFilterOn(filter) }
		label := func() string { return quickFilterLabel(cx, filter) }
		return base.Button{
			TestID:    "sidebar-quick-filter-" + filter,
			LabelFunc: label,
			Selected:  on,
			OnPress:   func(core.PressEvent) { sh.ToggleQuickFilter(filter) },
			Style:     core.Style{Padding: core.Symmetric(3, 8), CornerRadius: 999, BorderWidth: 1},
			StyleFunc: func() core.Style {
				if on() {
					return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
				}
				return core.Style{BorderColor: colors.Line(), Color: colors.Muted()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 11.5}},
			},
		}
	}
	chips := make([]core.Node, 0, len(state.SidebarQuickFilters))
	for _, f := range state.SidebarQuickFilters {
		chips = append(chips, chip(f))
	}
	return core.Scroll{
		Horizontal: true,
		NoShrink:   true,
		Style:      core.Style{FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Gap: 4, Padding: core.Symmetric(2, 10)}, Children: chips},
		},
	}
}

// projectFilterItems are the quick filters in a project header's menu, which narrow that project's section alone.
func projectFilterItems(cx *core.Scope, app *state.AppState, projectID func() string) []core.Node {
	sh := app.Shell
	var items []core.Node
	for _, f := range state.SidebarQuickFilters {
		items = append(items, ui.MenuItem{
			TestID:   "project-quick-filter-" + f + "-" + projectID(),
			TextFunc: func() string { return quickFilterLabel(cx, f) },
			Checked:  func() bool { return sh.ProjectQuickFilterOn(projectID(), f) },
			OnSelect: func() { sh.ToggleProjectQuickFilter(projectID(), f) },
		})
	}
	return items
}

// bucketedRows renders a project section's rows under a sub-header per time bucket.
func bucketedRows(cx *core.Scope, item func() state.SidebarSection, anchors *sidebarAnchors, row func(cx *core.Scope, w func() protocol.Workspace) core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Each(func() []state.SidebarBucket { return item().Buckets }, func(b state.SidebarBucket) string { return b.Key },
		func(cx *core.Scope, b func() state.SidebarBucket, _ func() int) core.Node {
			anchor := state.SidebarBucketAnchor(item().Key, b().Key)
			rows := func() []protocol.Workspace {
				sec, bk := item(), b()
				if bk.End > len(sec.Workspaces) {
					return nil
				}
				return sec.Workspaces[bk.Start:bk.End]
			}
			return core.View{
				Style: core.Style{Gap: 2},
				Children: []core.Node{
					core.View{
						TestID: "sidebar-bucket-" + anchor,
						Ref:    anchors.ref(cx, anchor),
						Style:  core.Style{Padding: core.Edges{Top: 4, Right: 6, Bottom: 1, Left: 23}},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return bucketTitle(cx, b().Name) },
								MaxLines:    1,
								Style:       core.Style{FontSize: 10.5},
								StyleFunc:   ui.Colored(colors.Faint),
							},
						},
					},
					core.Each(rows, func(w protocol.Workspace) string { return w.ID },
						func(cx *core.Scope, w func() protocol.Workspace, _ func() int) core.Node { return row(cx, w) }),
				},
			}
		})
}

// moreRow is a capped project section's last row: "Show all · N more" while rows past the cap are left out, "Show less" once they show.
func moreRow(cx *core.Scope, app *state.AppState, item func() state.SidebarSection) core.Node {
	colors := ui.ColorsOf(cx)
	label := func() string {
		if sec := item(); sec.More > 0 {
			return locales.SidebarShowAllMore(cx, sec.More)
		}
		return locales.SidebarShowLess(cx)
	}
	return core.Show{
		When: func() bool { sec := item(); return sec.More > 0 || sec.Expanded },
		Then: func(cx *core.Scope) core.Node {
			return base.Button{
				TestID:    "sidebar-more-" + item().Key,
				LabelFunc: label,
				OnPress:   func(core.PressEvent) { app.Shell.ToggleSection(state.SidebarMoreKey(item().Key)) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Top: 4, Right: 8, Bottom: 4, Left: 23}, CornerRadius: 6},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
				Children: []core.Node{
					core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12}},
				},
			}
		},
	}
}

// emptyProjectsSection folds the projects with no rows in the list into one row that expands to their names, each starting a new workspace there.
func emptyProjectsSection(cx *core.Scope, app *state.AppState, item func() state.SidebarSection) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	expanded := func() bool { return !sh.SectionCollapsed(item().Key) }
	label := func() string { return locales.SidebarEmptyProjects(cx, len(item().EmptyProjects)) }
	return core.View{
		Style: core.Style{Gap: 2},
		Children: []core.Node{
			base.Button{
				TestID:    "sidebar-section-" + item().Key,
				LabelFunc: label,
				Expanded:  expanded,
				OnPress:   func(core.PressEvent) { sh.ToggleSection(item().Key) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Edges{Top: 8, Right: 6, Bottom: 3, Left: 6}},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						icon := lucide.ChevronRight
						if expanded() {
							icon = lucide.ChevronDown
						}
						return ui.Icon(icon, 12, colors.Faint)
					}),
					core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 11.5, FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: ui.Colored(colors.Faint)},
				},
			},
			core.Show{
				When: expanded,
				Then: func(cx *core.Scope) core.Node {
					return core.Each(func() []protocol.Project { return item().EmptyProjects }, func(p protocol.Project) string { return p.ID },
						func(cx *core.Scope, p func() protocol.Project, _ func() int) core.Node {
							return emptyProjectRow(cx, app, p)
						})
				},
			},
		},
	}
}

// emptyProjectRow starts a new workspace in a project with none listed, as the Projects screen's New workspace does.
func emptyProjectRow(cx *core.Scope, app *state.AppState, p func() protocol.Project) core.Node {
	colors := ui.ColorsOf(cx)
	return base.Button{
		TestID:    "sidebar-empty-project-" + p().ID,
		LabelFunc: func() string { return locales.SidebarNewWorkspaceIn(cx, p().Name) },
		OnPress: func(core.PressEvent) {
			pr := p()
			app.CreateWorkspace(protocol.CreateWorkspaceRequest{ProjectID: pr.ID, Cwd: pr.Path, CreateWorktree: pr.IsGitRepo})
		},
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 5, Right: 8, Bottom: 5, Left: 23}, CornerRadius: 6},
		StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
		Children: []core.Node{
			ui.Icon(lucide.Folder, 13, colors.Faint),
			core.Text{ContentFunc: func() string { return p().Name }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1)}},
			ui.Icon(lucide.Plus, 13, colors.Faint),
		},
	}
}
