package screens

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func homeProjectMenu(cx *core.Scope, app *state.AppState) core.Node {
	h := app.Home
	open := core.NewSignal(cx, false)
	query := core.NewSignal(cx, "")
	colors := ui.ColorsOf(cx)
	closePicker := func() { open.Set(false); query.Set("") }
	selectProject := func(id string) { h.SetProject(id); closePicker(); h.FocusDispatch.Set(true) }
	current := core.NewMemo(cx, func() string {
		p := h.Project()
		if p == nil {
			return locales.HomeProject(cx)
		}
		for _, other := range app.Projects.Get() {
			if other.ID != p.ID && other.Name == p.Name {
				return p.Path
			}
		}
		return nonEmptyStr(p.Name, p.Path)
	}).Get
	groups := core.NewMemoFunc(cx, func() []state.HomeProjectGroup {
		if !open.Get() {
			return nil
		}
		return h.ProjectGroups(query.Get())
	}, nil)
	return core.Group{
		motion.Button{TestID: "home-project", LabelFunc: current,
			Style:    core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100), CornerRadius: 6},
			OnPress:  func(core.PressEvent) { open.Set(true) },
			Children: []core.Node{homeChip(cx, "home-project-face", lucide.FolderOpen, current)}},
		motion.Dialog{TestID: "home-project-picker", Open: open.Get,
			OnOpenChange: func(v bool, _ base.Reason) {
				if !v {
					closePicker()
				}
			},
			TitleFunc: func() string { return locales.ProjectsTitle(cx) + " · " + app.ActiveHostName() },
			StyleFunc: func() core.Style {
				w := cx.Env().Window().Width
				if w < theme.CompactBreakpoint {
					return core.Style{}
				}
				return core.Style{Width: core.Pt(min(920, w-48))}
			},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
					core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
						motion.Input{TestID: "home-project-search", AutoFocus: true, Value: query.Get, OnChange: query.Set,
							LabelFunc:       func() string { return locales.HomeProjectSearch(cx) },
							PlaceholderFunc: func() string { return locales.HomeProjectSearch(cx) },
							OnSubmit: func(string) {
								if list := groups.Get(); len(list) > 0 {
									selectProject(list[0].Items[0].Project.ID)
								}
							}},
					}},
					motion.IconButton{TestID: "home-project-group", Icon: lucide.ListTree, Size: 28, LabelFunc: func() string { return locales.HomeGroupOwner(cx) }, Selected: h.GroupByOwner, OnPress: h.ToggleOwnerGroups},
					motion.IconButton{TestID: "home-project-refresh", Icon: lucide.RefreshCw, Size: 28,
						LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: func() { app.RefreshAll() }},
				}},
				core.Scroll{StyleFunc: func() core.Style { return core.Style{MaxHeight: core.Pt(min(460, cx.Env().Window().Height*0.52))} },
					Children: []core.Node{core.View{Style: core.Style{Gap: 14, Padding: core.All(2)}, Children: []core.Node{
						core.Show{When: func() bool { return len(groups.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string { return locales.HomeNoProjects(cx) }, 13, ui.Regular, colors.Muted)
						}},
						core.EachFunc(groups.Get, func(g state.HomeProjectGroup) string { return g.Key }, equalHomeProjectGroup, func(cx *core.Scope, group func() state.HomeProjectGroup, index func() int) core.Node {
							return projectGroup(cx, app, group, index, groups.Get, selectProject)
						}),
					}}},
				},
			},
			Footer: []core.Node{
				motion.Action{TestID: "home-project-manage", Variant: ui.ButtonGhost, Icon: lucide.Settings2, TextFunc: func() string { return locales.HomeManageProjects(cx) },
					OnPress: func() { closePicker(); app.OpenProjects(state.ProjectsTabList) }},
				motion.Action{TestID: "home-project-other", Variant: ui.ButtonOutline, Icon: lucide.FolderPlus, TextFunc: func() string { return locales.HomeOtherLocation(cx) },
					OnPress: func() { closePicker(); app.NewWorkspaceOpen.Set(true) }},
			},
		},
	}
}

// homeProjectGroupTitle names a group of the project picker.
func homeProjectGroupTitle(cx *core.Scope, g state.HomeProjectGroup) string {
	switch g.Key {
	case "pinned":
		return locales.ShellPinned(cx)
	case "all":
		return locales.NavProjects(cx)
	case "owner-":
		return locales.HomeOtherProjects(cx)
	}
	return g.Owner
}

func projectGroup(cx *core.Scope, app *state.AppState, group func() state.HomeProjectGroup, index func() int, all func() []state.HomeProjectGroup, choose func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	width := core.NewSignal(cx, core.Points(0))
	key := group().Key
	items := func() []state.HomeProject { return group().Items }
	title := func() string { return homeProjectGroupTitle(cx, group()) }
	header := []core.Node{core.Text{ContentFunc: func() string { return title() + "  " + strconv.Itoa(len(items())) }, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Muted)}}
	if strings.HasPrefix(key, "owner-") {
		canMove := func(delta int) bool {
			i := index() + delta
			list := all()
			return i >= 0 && i < len(list) && list[i].Key != "pinned"
		}
		header = append(header, core.Show{When: func() bool { return canMove(-1) || canMove(1) }, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				motion.IconButton{TestID: "home-up-" + key, Icon: lucide.ChevronUp, Size: 21, IconSize: 13,
					LabelFunc: func() string { return locales.QueueUp(cx) + " · " + title() }, Disabled: func() bool { return !canMove(-1) }, OnPress: func() { app.Home.MoveOwner(group().Owner, -1) }},
				motion.IconButton{TestID: "home-down-" + key, Icon: lucide.ChevronDown, Size: 21, IconSize: 13,
					LabelFunc: func() string { return locales.QueueDown(cx) + " · " + title() }, Disabled: func() bool { return !canMove(1) }, OnPress: func() { app.Home.MoveOwner(group().Owner, 1) }},
			}
		}})
	}
	return core.View{TestID: "home-group-" + key, Style: core.Style{Gap: 7}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: header},
		core.View{OnLayout: func(b core.Bounds) { width.Set(b.Size.Width) }, Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
			Children: []core.Node{core.EachFunc(items, func(e state.HomeProject) string { return e.Project.ID }, equalHomeProject, func(cx *core.Scope, item func() state.HomeProject, _ func() int) core.Node {
				return projectCard(cx, app, item, width.Get, choose)
			})}},
	}}
}

func projectCard(cx *core.Scope, app *state.AppState, item func() state.HomeProject, width func() core.Points, choose func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	h := app.Home
	id := item().Project.ID
	selected := func() bool { p := h.Project(); return p != nil && p.ID == id }
	name := func() string { p := item().Project; return nonEmptyStr(p.Name, filepath.Base(p.Path)) }
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Padding: core.All(5), CornerRadius: 9, BorderWidth: 1, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			w := width()
			cols := max(1, min(4, int((w+8)/210)))
			style := core.Style{Width: core.Pt(max(0, (w-core.Points(cols-1)*8)/core.Points(cols)-0.5)), BorderColor: colors.Border()}
			if selected() {
				style.BorderColor = colors.Accent()
				style.Background = ui.Alpha(colors.Accent(), 0.07)
			}
			return style
		},
		Children: []core.Node{
			ui.Tooltip{TextFunc: func() string { return item().Project.Path }, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Trigger: motion.Button{TestID: "home-project-" + id, Selected: selected, LabelFunc: func() string { return name() + " · " + item().Project.Path },
					Style:   core.Style{Gap: 5, Padding: core.Symmetric(5, 6), CornerRadius: 5, MinWidth: core.Pt(0)},
					OnPress: func(core.PressEvent) { choose(id) },
					Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter}, Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								if selected() {
									return theme.Icon(lucide.CircleCheck, 14, colors.Accent)
								}
								return shellkit.ProjectMark(cx, app, "home", id, name)
							}),
							core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontWeight: core.FontWeightSemibold, FontSize: 13, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
						}},
						core.Text{ContentFunc: func() string { return filepath.Dir(item().Project.Path) }, MaxLines: 1, EllipsizeMode: core.EllipsizeHead, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Muted)},
						projectCardInfo(cx, item),
					},
				}},
			motion.IconButton{TestID: "home-pin-" + id, Icon: func() *core.SVG {
				if item().Pinned {
					return lucide.PinOff()
				}
				return lucide.Pin()
			}, Size: 23, IconSize: 13,
				LabelFunc: func() string {
					if item().Pinned {
						return locales.ActionUnpin(cx) + " " + name()
					}
					return locales.ActionPin(cx) + " " + name()
				},
				OnPress: func() { h.ToggleProjectPin(item().Project) }},
		},
	}
}

func projectCardInfo(cx *core.Scope, item func() state.HomeProject) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(16)}, Children: []core.Node{
		core.Show{When: func() bool { return item().Branch != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Group{theme.Icon(lucide.GitBranch, 11, colors.Muted), core.Text{ContentFunc: func() string { return item().Branch }, MaxLines: 1, Style: core.Style{FontSize: 11, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Muted)}}
		}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			st := item().Checkout
			if st == nil || st.Additions+st.Deletions == 0 {
				return core.Group{}
			}
			return core.Group{theme.Text("+"+strconv.Itoa(st.Additions), 11, ui.Medium, func() core.Color { return theme.TextSuccess(cx.Dark()) }),
				theme.Text("−"+strconv.Itoa(st.Deletions), 11, ui.Medium, func() core.Color { return theme.TextDanger(cx.Dark()) })}
		}),
		core.Show{When: func() bool { return item().Draft }, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(func() string { return locales.HomeDraft(cx) }, 11, ui.Medium, colors.Accent)
		}},
	}}
}

func homeProjectTools(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.Home.Project() != nil && !app.CompactLayout.Get() }, Then: func(cx *core.Scope) core.Node {
		var buttons []core.Node
		for _, pane := range []state.PaneKind{state.PaneTerminal, state.PaneDiff, state.PaneScripts} {
			icon, label := shellkit.PaneMeta(cx, pane)
			buttons = append(buttons, motion.IconButton{
				TestID: "home-tool-" + string(pane), Icon: icon, Size: 26, IconSize: 14, LabelFunc: label,
				OnPress: func() { app.Home.OpenProjectPane(pane) },
			})
		}
		return core.View{TestID: "home-project-tools", LabelFunc: func() string { return locales.HomeProjectTools(cx) }, Style: core.Style{Direction: core.Row, Gap: 2}, Children: buttons}
	}}
}

func homeBranchPicker(cx *core.Scope, app *state.AppState) core.Node {
	h := app.Home
	return core.Show{When: func() bool {
		p := h.Project()
		return p != nil && p.IsGitRepo && (h.Worktree.Get() || h.Count.Get() > 1)
	}, Then: func(cx *core.Scope) core.Node {
		// A background project refresh must not close a search in progress.
		type target struct{ host, id, path, name, base string }
		current := core.NewMemo(cx, func() target {
			if p := h.Project(); p != nil {
				return target{app.ActiveHostID.Get(), p.ID, p.Path, p.Name, p.DefaultBranch}
			}
			return target{}
		})
		return core.Dynamic(func(cx *core.Scope) core.Node {
			p := current.Get()
			if p.id == "" {
				return core.Group{}
			}
			open := core.NewSignal(cx, false)
			choose := func(branch string) { h.SetBaseBranch(branch); open.Set(false); h.FocusDispatch.Set(true) }
			return core.Group{
				motion.Button{TestID: "home-branch", LabelFunc: func() string { return locales.GitBaseBranch(cx) + " " + h.BaseBranch() },
					Style:    core.Style{MinWidth: core.Pt(0), MaxWidth: core.Pct(100), FlexShrink: core.Shrink(1)},
					OnPress:  func(core.PressEvent) { open.Set(true) },
					Children: []core.Node{homeChip(cx, "home-branch-face", lucide.GitBranch, func() string { return nonEmptyStr(h.BaseBranch(), locales.HomeBranchDefault(cx)) })}},
				motion.Dialog{TestID: "home-branch-picker", Open: open.Get, OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
					TitleFunc: func() string { return locales.GitBaseBranch(cx) + " · " + p.name },
					Children:  []core.Node{core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node { return branchChoices(cx, h, p.base, choose) }}},
				},
			}
		})
	}}
}

// matchBranches are the branches whose names contain query, whatever its case.
func matchBranches(branches []string, query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	var result []string
	for _, b := range branches {
		if strings.Contains(strings.ToLower(b), q) {
			result = append(result, b)
		}
	}
	return result
}

func branchChoices(cx *core.Scope, h *state.HomeState, defaultBranch string, choose func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	branches := core.NewSignalFunc(cx, []string(nil), nil)
	loading := core.NewSignal(cx, true)
	query := core.NewSignal(cx, "")
	failure := core.NewSignal(cx, "")
	h.LoadBranches(cx, func(list []string, err error) {
		if err != nil {
			failure.Set(err.Error())
		} else {
			branches.Set(list)
		}
		loading.Set(false)
	})
	matches := func() []string { return matchBranches(branches.Get(), query.Get()) }
	return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
		motion.Input{TestID: "home-branch-search", Value: query.Get, OnChange: query.Set, AutoFocus: true,
			LabelFunc: func() string { return locales.HomeBranchSearch(cx) }, PlaceholderFunc: func() string { return locales.HomeBranchSearch(cx) },
			OnSubmit: func(string) {
				if list := matches(); len(list) > 0 {
					choose(list[0])
				}
			}},
		motion.Action{TestID: "home-branch-default", Icon: lucide.RotateCcw, Size: ui.SizeSmall, Variant: ui.ButtonGhost,
			TextFunc: func() string { return strings.TrimSpace(locales.HomeBranchDefault(cx) + " " + defaultBranch) }, OnPress: func() { choose("") }},
		core.Show{When: loading.Get, Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 16} }},
		core.Show{When: func() bool { return !loading.Get() && len(matches()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(func() string { return nonEmptyStr(failure.Get(), locales.HomeNoBranches(cx)) }, 12, ui.Regular, colors.Muted)
		}},
		core.Scroll{Style: core.Style{MaxHeight: core.Pt(280)}, Children: []core.Node{core.View{Children: []core.Node{
			core.Each(matches, func(b string) string { return b }, func(cx *core.Scope, b func() string, _ func() int) core.Node {
				return motion.Button{TestID: "home-branch-item-" + b(), Selected: func() bool { return b() == h.BaseBranch() }, LabelFunc: b,
					OnPress: func(core.PressEvent) { choose(b()) }, Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 9), CornerRadius: 6},
					Children: []core.Node{theme.Icon(lucide.GitBranch, 13, colors.Muted),
						core.Text{ContentFunc: b, MaxLines: 1, Style: core.Style{FontSize: 13, FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
						core.Show{When: func() bool { return b() == h.BaseBranch() }, Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Check, 14, colors.Accent) }},
					}}
			}),
		}}}},
	}}
}
