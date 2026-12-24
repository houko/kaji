package gitview

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// Toolbar is the view's primary Git sync actions (Fetch, Pull, Push, Stash)
// rendered as a grounded segmented inset pill for the host's title bar.
func (v *View) Toolbar(size core.Points) core.Node {
	return core.Func(func(cx *core.Scope) core.Node {
		return v.ToolbarCompact(cx, nil)
	})
}

// ToolbarCompact renders the primary Git sync actions (Fetch, Pull, Push and,
// unless Options.HideToolbarStash is set, Stash) inside one grounded segmented
// inset pill. When compact returns true, action segments collapse to icon +
// count badge while keeping full tooltips.
func (v *View) ToolbarCompact(cx *core.Scope, compact func() bool) core.Node {
	v.Bind(cx)
	colors := ui.ColorsOf(cx)
	tr := func() Tracking { v.track(); return v.tracking }
	isCompact := func() bool { return compact != nil && compact() }
	actions := []core.Node{
		v.toolbarAction(cx, opFetch, lucide.Download, v.text("fetch"), nil, v.canSync, v.openFetch, isCompact),
		v.toolbarAction(cx, opPull, lucide.ArrowDownToLine, v.text("pull"), func() int { return tr().Behind }, v.canPull, v.openPullDialog, isCompact),
		v.toolbarAction(cx, opPush, lucide.ArrowUpFromLine, v.text("push"), func() int { return tr().Ahead }, v.canSync, func() { v.openPush("") }, isCompact),
	}
	if !v.opts.HideToolbarStash {
		actions = append(actions, v.toolbarAction(cx, opStash, lucide.Archive, v.text("stash"), nil, v.canStash, v.openStash, isCompact))
	}
	return core.View{
		TestID:  "toolbar-sync-pill",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Height:       core.Pt(32),
			Padding:      core.All(2),
			Gap:          2,
			CornerRadius: 10,
			BorderWidth:  1,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:  colors.Inset(),
				BorderColor: colors.Line(),
			}
		},
		Children: actions,
	}
}

// ToolbarUtilities returns the quiet right-side title-bar utilities: a
// contextual Activity indicator (shown when a Git command is running or the
// latest command failed) and the unified Repository Actions (⋯) popup menu.
func (v *View) ToolbarUtilities(cx *core.Scope) core.Node {
	v.Bind(cx)
	r := row(2,
		v.toolbarActivityButton(cx),
		v.toolbarToolsButton(cx),
	)
	r.Style.FlexShrink = core.NoShrink
	return r
}

// toolbarActivityButton auto-surfaces in the title bar when a Git command is
// running (14pt spinner) or when the latest command failed (muted icon + 5pt
// danger dot); when idle it lives inside the Repository Actions menu.
func (v *View) toolbarActivityButton(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	visible := func() bool {
		v.track()
		return v.activity.HasRunning() || v.activity.LatestFailed()
	}
	return core.Show{
		When: visible,
		Then: func(cx *core.Scope) core.Node {
			running := core.NewMemo(cx, func() bool { v.track(); return v.activity.HasRunning() })
			failed := core.NewMemo(cx, func() bool { v.track(); return !v.activity.HasRunning() && v.activity.LatestFailed() })
			glyph := core.Dynamic(func(cx *core.Scope) core.Node {
				if running.Get() {
					return ui.Spinner{Size: 14}
				}
				icon := tintedIcon(lucide.Activity, 15, colors.Muted)
				if !failed.Get() {
					return icon
				}
				dot := core.View{
					TestID: "toolbar-activity-error-dot",
					Style: core.Style{
						Position:     core.Absolute,
						Top:          core.Pt(4),
						Right:        core.Pt(4),
						Width:        core.Pt(5),
						Height:       core.Pt(5),
						CornerRadius: 2.5,
					},
					StyleFunc: fillStyle(colors.Danger),
				}
				return core.View{
					Style: core.Style{
						Width:          core.Pt(28),
						Height:         core.Pt(28),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{icon, dot},
				}
			})
			tip := func() string {
				v.track()
				if v.activity.HasRunning() {
					return v.text("activity_running_tooltip")
				}
				if v.activity.LatestFailed() {
					return v.text("activity_failed_tooltip")
				}
				return v.text("activity_title")
			}
			button := base.Button{
				LabelFunc: tip,
				TestID:    "toolbar-activity",
				Desktop:   core.DesktopViewProps{WindowDrag: core.WindowDragOff},
				OnPress:   func(core.PressEvent) { v.openActivityDialog() },
				Style: core.Style{
					Width:          core.Pt(28),
					Height:         core.Pt(28),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					CornerRadius:   8,
					FlexShrink:     core.NoShrink,
					Disabled:       ui.Dimmed(),
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Hover:        &core.Style{Background: ui.Alpha(colors.Text(), 0.08)},
						Active:       &core.Style{Background: ui.Alpha(colors.Text(), 0.14)},
						FocusVisible: ui.FocusRing(-2),
					}
				},
				Children: []core.Node{glyph},
			}
			return ui.Tooltip{TextFunc: tip, Trigger: button, Style: core.Style{FlexShrink: core.NoShrink}}
		},
	}
}

// toolbarToolsButton is a quiet ghost menu button (⋯) grouping Repository
// Actions, Custom Commands, Activity Log, and Repository Settings in a native
// popup menu.
func (v *View) toolbarToolsButton(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	disabled := v.is(func() bool { return !v.available() })
	button := base.Button{
		Label:    v.text("repo_actions_title"),
		TestID:   "toolbar-tools",
		Disabled: disabled,
		Desktop:  core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		OnPress: func(e core.PressEvent) {
			if !v.available() {
				return
			}
			v.popup(cx, e.PagePosition, v.repoActionsMenu())
		},
		Style: core.Style{
			Width:          core.Pt(28),
			Height:         core.Pt(28),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			CornerRadius:   8,
			FlexShrink:     core.NoShrink,
			Disabled:       ui.Dimmed(),
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Hover:        &core.Style{Background: ui.Alpha(colors.Text(), 0.08)},
				Active:       &core.Style{Background: ui.Alpha(colors.Text(), 0.14)},
				FocusVisible: ui.FocusRing(-2),
			}
		},
		Children: []core.Node{tintedIcon(lucide.Ellipsis, 15, colors.Muted)},
	}
	return ui.Tooltip{Text: v.text("repo_actions_title"), Trigger: button, Style: core.Style{FlexShrink: core.NoShrink}}
}

// repoActionsMenu builds the unified Repository Actions popup menu.
func (v *View) repoActionsMenu() []core.MenuItem {
	g := &menuGroups{}
	if !v.opts.ReadOnly {
		gfLabel := v.text("gitflow_menu")
		if !v.repo.gitFlowInit {
			gfLabel = v.text("gitflow_init_menu")
		}
		g.item(gfLabel, !v.canSync(), v.openGitFlow)
	}
	g.item(v.text("lfs_menu"), false, v.openLFSDialog)
	_, _, hasHost := v.defaultHostingRemote()
	g.item(v.text("prs_menu"), !hasHost, v.openPRsDialog)
	g.item(v.text("stats_menu"), false, v.openStatsDialog)
	if !v.opts.ReadOnly {
		if v.repo.operation.Kind == OperationBisect || v.repo.bisect.Active {
			g.item(v.text("bisect_reset_menu"), !v.canSync(), v.bisectReset)
		} else {
			g.item(v.text("bisect_start_menu"), !v.canSync() || v.repo.head == "", func() {
				target := v.repo.head
				if v.section == sectionCommits && v.history.selected != "" {
					target = v.history.selected
				}
				v.startBisect(target)
			})
		}
	}
	v.customCommandItems(g, []string{"repository"}, CustomCommandContext{
		WorktreePath: v.path,
		Branch:       v.tracking.Branch,
	})
	g.group()
	g.item(v.text("activity_menu"), false, v.openActivityDialog)
	if !v.opts.ReadOnly {
		g.item(v.text("repo_settings_menu"), !v.available(), v.openRepoSettings)
	}
	return g.items
}

// toolbarAction is an inner segment of the primary Git sync pill: transparent
// at rest, lifted on hover in both Light and Dark themes, showing a 14pt
// spinner while running and a compact accent count chip when count > 0.
func (v *View) toolbarAction(cx *core.Scope, op string, icon func() *core.SVG, label string, count func() int, can func() bool, action func(), compact func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	tints := ui.TintsOf(cx)
	running := core.NewMemo(cx, func() bool { v.track(); return v.syncingOp() == op })
	glyph := core.Dynamic(func(cx *core.Scope) core.Node {
		if running.Get() {
			return ui.Spinner{Size: 14}
		}
		return tintedIcon(icon, 15, colors.Text)
	})
	children := []core.Node{
		glyph,
		core.Show{
			When: func() bool { return compact == nil || !compact() },
			Then: func(cx *core.Scope) core.Node {
				return line(label, 12.5, ui.Medium, colors.Text)
			},
		},
	}
	if count != nil {
		children = append(children, core.Show{
			When: func() bool { return count() > 0 },
			Then: func(cx *core.Scope) core.Node {
				chipText := core.Text{
					ContentFunc: func() string { return strconv.Itoa(count()) },
					MaxLines:    1,
					Style: core.Style{
						FontSize:    11,
						FontWeight:  ui.Medium,
						FontVariant: core.FontTabularNums,
						FlexShrink:  core.NoShrink,
					},
					StyleFunc: textStyle(colors.Accent),
				}
				return core.View{
					Style: core.Style{
						Padding:      core.Symmetric(1, 5),
						CornerRadius: 6,
						FlexShrink:   core.NoShrink,
					},
					StyleFunc: fillStyle(tints.Accent),
					Children:  []core.Node{chipText},
				}
			},
		})
	}
	disabled := v.is(func() bool { return !can() })
	button := base.Button{
		Label:    label,
		TestID:   "toolbar-" + op,
		Disabled: disabled,
		Desktop:  core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		OnPress: func(core.PressEvent) {
			if can() {
				action()
			}
		},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            5,
			Height:         core.Pt(26),
			CornerRadius:   7,
			FlexShrink:     core.NoShrink,
			Disabled:       &core.Style{Opacity: core.Alpha(0.4), Cursor: core.CursorDefault},
		},
		StyleFunc: func() core.Style {
			pad := core.Symmetric(0, 10)
			if compact != nil && compact() {
				pad = core.Symmetric(0, 7)
			}
			return core.Style{
				Padding:      pad,
				Color:        colors.Text(),
				Hover:        &core.Style{Background: colors.Raised(), Shadows: ui.FinOf(cx).Raised().Shadows},
				Active:       &core.Style{Background: colors.Pressed()},
				FocusVisible: ui.FocusRing(-1),
			}
		},
		Children: children,
	}
	tip := func() string { v.track(); return v.actionTooltip(op) }
	return ui.Tooltip{TextFunc: tip, Trigger: button, Style: core.Style{FlexShrink: core.NoShrink}}
}
