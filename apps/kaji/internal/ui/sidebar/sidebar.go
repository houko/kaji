package sidebar

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// View renders the left sidebar: a search box and +, Home with what waits on the user, the one workspace list grouped by status (or by project), and the destinations, usage and host switcher at its foot.
type View struct {
	App       *state.AppState
	OnDismiss func() // called on compact screens when a workspace or section is chosen
	// Compact is the phone's Spaces page: the workspace list alone, since the tab bar already holds Home and More holds the destinations, usage and hosts the footer lists.
	Compact    bool
	WithStripe bool
}

// listView is what the rows of one sidebar share: the rows in the order shown, the row the list's keys act on while the list has the keyboard focus, and whether mod is held, which shows each row's jump number.
type listView struct {
	order     func() []string
	cursor    func() string
	modHeld   func() bool
	onDismiss func()
	// compact is the phone's Spaces page, where Home already shows that nothing needs you, so an empty Needs you group is left out.
	compact bool
	idx     *sidebarIndex
}

func (v View) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	app := v.App
	sh := app.Shell

	motion.Reflow(cx, func() {
		sh.SidebarGrouping.Get()
		sh.SidebarNested.Get()
		sh.SidebarShowBranch.Get()
		sh.SidebarShowSource.Get()
		sh.HiddenProvenance.Get()
		app.ShowArchived.Get()
		app.SidebarActiveFirst.Get()
		app.SelectedLabelID.Get()
	})
	sections := core.NewMemoFunc(cx, sh.SidebarSections, sidebarSectionsEqual)
	order := core.NewMemoFunc(cx, func() []string {
		secs := sections.Get()
		total := 0
		for i := range secs {
			if !sh.SectionCollapsed(secs[i].Key) {
				total += len(secs[i].Workspaces)
			}
		}
		if total == 0 {
			return nil
		}
		ids := make([]string, 0, total)
		for i := range secs {
			if sh.SectionCollapsed(secs[i].Key) {
				continue
			}
			for j := range secs[i].Workspaces {
				ids = append(ids, secs[i].Workspaces[j].ID)
			}
		}
		return ids
	}, slices.Equal)
	listFocused := core.NewSignal(cx, false)
	filterShown := core.NewSignal(cx, false)
	cursor := core.NewMemo(cx, func() string {
		if !listFocused.Get() {
			return ""
		}
		return sh.SidebarCursorRow()
	})
	modHeld := func() bool { return core.KeyHeld(cx, "mod") }
	idx := newSidebarIndex(cx, app, order.Get, cursor.Get)
	lv := listView{order: order.Get, cursor: cursor.Get, modHeld: modHeld, onDismiss: v.OnDismiss, compact: v.Compact, idx: idx}
	isEmpty := func() bool {
		for _, sec := range sections.Get() {
			if len(sec.Workspaces) > 0 {
				return false
			}
		}
		return true
	}
	// Holding mod holds the list's layout as well, and a sidebar that goes away (a compact screen's sheet closing) lets go of every hold it made.
	cx.Effect(func() {
		held := modHeld()
		cx.Untrack(func() { sh.FreezeSidebar(state.FreezeModifier, held) })
	})
	cx.Cleanup(func() { sh.FreezeSidebar(state.FreezePointer|state.FreezeFocus|state.FreezeModifier, false) })

	return core.View{
		TestID: "left-sidebar",
		Style: core.Style{
			FlexGrow: 1,
			MinWidth: core.Pt(0),
		},
		StyleFunc: func() core.Style {
			// On the phone the root already keeps the page clear of the safe area.
			if v.Compact {
				return core.Style{Background: colors.Background()}
			}
			return core.Style{
				PaddingEnv:   core.EnvEdges{Top: core.EnvSafeArea, Bottom: core.EnvSafeArea},
				Background:   theme.SidebarSurface(cx),
				Borders:      core.Edges{Right: 1},
				BorderColors: core.EdgeColors{Right: colors.Line()},
			}
		},
		Children: []core.Node{
			motion.QuietSky(colors.Accent), sidebarHeader(cx, app, filterShown, v.OnDismiss, v.Compact),
			projectHint(cx, app),
			filterRow(cx, app, filterShown),
			// The label the list is filtered by, clearable wherever the filter came from (the list's options, a chip on a row or the workspace header).
			shellkit.LabelFilterChip(cx, app),

			// Workspace list; its layout holds still while the pointer rests on it or the keyboard focus is in it, where its keys walk and decide its rows.
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						TestID:    "sidebar-list",
						Focusable: func() bool { return true },
						LabelFunc: func() string { return locales.NavWorkspaces(cx) },
						Style:     core.Style{Padding: core.Edges{Top: 2, Right: 8, Bottom: 12, Left: 8}, Gap: 2, CornerRadius: 8},
						StyleFunc: func() core.Style {
							// The row the keys act on shows the focus. A ring around the list is for one without rows, inside it, as the scrolling clips what lies outside.
							if cursor.Get() != "" {
								return core.Style{}
							}
							return core.Style{FocusVisible: ui.FocusRing(-2)}
						},
						OnMouseEnter: func(core.MouseEvent) { sh.FreezeSidebar(state.FreezePointer, true) },
						OnMouseLeave: func(core.MouseEvent) { sh.FreezeSidebar(state.FreezePointer, false) },
						OnFocusIn: func() {
							listFocused.Set(true)
							sh.FreezeSidebar(state.FreezeFocus, true)
						},
						OnFocusOut: func() {
							listFocused.Set(false)
							sh.FreezeSidebar(state.FreezeFocus, false)
						},
						Children: []core.Node{
							core.Show{
								When: listFocused.Get,
								Then: func(cx *core.Scope) core.Node {
									return shortcuts.ListBindings(app, state.ListSidebar, func(id string) { sh.RunSidebarKey(id) })
								},
							},
							core.Show{When: func() bool { return !v.Compact && !v.WithStripe }, Then: func(cx *core.Scope) core.Node { return homeRow(cx, app, v.OnDismiss) }},
							botsSidebarSection(cx, app, v.OnDismiss, v.Compact),
							core.Show{
								When: isEmpty,
								Then: func(cx *core.Scope) core.Node { return emptyList(cx, app) },
								Else: func(cx *core.Scope) core.Node {
									return core.EachFunc(sections.Get, func(sec state.SidebarSection) string { return sec.Key }, equalSidebarSection,
										func(cx *core.Scope, item func() state.SidebarSection, _ func() int) core.Node {
											return sidebarSection(cx, app, item, lv)
										})
								},
							},
							otherHostWorkspaces(cx, app, v.OnDismiss),
						},
					},
				},
			},

			core.Show{When: func() bool { return !v.Compact }, Then: func(cx *core.Scope) core.Node { return taskNavigator(cx, app) }},

			// Multi-select bulk actions (Paseo sidebar-selection)
			core.Show{
				When: sh.SelectionActive,
				Then: func(cx *core.Scope) core.Node { return selectionBar(cx, app, order.Get) },
			},

			core.Show{When: func() bool { return !v.Compact }, Then: func(cx *core.Scope) core.Node { return sidebarFooter(cx, app, v.OnDismiss, v.WithStripe) }},
			daemonUpdateConfirm(cx, app),
		},
	}
}

// sidebarHeader is the search box, which opens the command center on the workspaces, with the list's options at its end, and + for a new task in Home's dispatch bar.
func sidebarHeader(cx *core.Scope, app *state.AppState, filterShown *core.Signal[bool], onDismiss func(), compact bool) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	return core.View{
		TestID:  "sidebar-header",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
			Padding:    core.Edges{Top: 12, Right: 10, Bottom: 8, Left: 10},
			FlexShrink: core.NoShrink,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pt(30), CornerRadius: 8, BorderWidth: 1},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
				},
				Children: []core.Node{
					motion.Button{
						TestID:    "sidebar-search",
						LabelFunc: func() string { return locales.SidebarSearch(cx) },
						OnPress:   func(core.PressEvent) { sh.OpenWorkspaceSearch() },
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pct(100), Padding: core.Edges{Left: 9, Right: 4}},
						Children: []core.Node{
							motion.Crest(lucide.Search, 24, filterShown.Get),
							core.Text{
								ContentFunc: func() string { return locales.SidebarSearch(cx) },
								MaxLines:    1,
								Style:       core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1)},
								StyleFunc:   theme.Colored(colors.Faint),
							},
						},
					},
					ui.Tooltip{
						TextFunc: shortcuts.Tooltip(cx, app, "command-center.toggle"),
						Trigger: motion.Button{
							TestID:    "sidebar-commands",
							LabelFunc: func() string { return locales.CommandCenter(cx) },
							OnPress:   func(core.PressEvent) { app.CommandOpen.Set(true) },
							Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, MinWidth: core.Pt(24), Height: core.Pt(22), CornerRadius: 5, Padding: core.Symmetric(0, 4), FlexShrink: core.NoShrink},
							StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} },
							Children: []core.Node{
								core.Show{
									When: func() bool { return !compact && sh.ShortcutCombo("command-center.toggle") != "" },
									Then: func(cx *core.Scope) core.Node {
										return core.Text{
											ContentFunc: func() string { return shortcuts.Display(cx, sh.ShortcutCombo("command-center.toggle")) },
											MaxLines:    1, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Muted),
										}
									},
									Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Command, 13, colors.Muted) },
								},
							},
						},
					},
					ui.Tooltip{TextFunc: func() string { return locales.ShellSidebarView(cx) }, Trigger: listOptions(cx, app, filterShown)},
				},
			},
			motion.IconButton{
				TestID:    "sidebar-new",
				Icon:      lucide.Plus,
				LabelFunc: func() string { return locales.NewWorkspace(cx) },
				Tooltip:   shortcuts.Tooltip(cx, app, "workspace.new"),
				OnPress: func() {
					app.Home.Show(true)
					if onDismiss != nil {
						onDismiss()
					}
				},
			},
		},
	}
}

// homeRow is the list's first row: Home, with the number of workspaces that wait on the user to act on the hosts Home ranks (state.HomeState.Waiting).
func homeRow(cx *core.Scope, app *state.AppState, onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	count := func() int { return app.Home.WaitingCount() }
	return motion.Button{
		TestID: "nav-home",
		LabelFunc: func() string {
			if n := count(); n > 0 {
				return locales.NavHome(cx) + ", " + strconv.Itoa(n)
			}
			return locales.NavHome(cx)
		},
		OnPress: func(core.PressEvent) {
			app.Home.Show(false)
			if onDismiss != nil {
				onDismiss()
			}
		},
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(7, 8), CornerRadius: 8, Margin: core.Edges{Bottom: 4}},
		StyleFunc: func() core.Style {
			if app.HomeShown() {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: []core.Node{
			theme.KajiMark{Size: 16, TestID: "sidebar-brand-mark"},
			core.Text{
				ContentFunc: func() string { return locales.NavHome(cx) },
				MaxLines:    1,
				Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc:   theme.Colored(colors.Text),
			},
			core.Show{
				When: func() bool { return count() > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "nav-home-count",
						ContentFunc: func() string { return strconv.Itoa(count()) },
						Style:       core.Style{FontSize: 11.5, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium},
						StyleFunc: func() core.Style {
							return core.Style{Color: theme.AttentionColor(state.AttentionPermission, cx.Dark(), colors.Faint())}
						},
					}
				},
			},
		},
	}
}

// emptyList is the list before any workspace exists: start a task, or try the demo.
func emptyList(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{
			Padding:      core.All(12),
			CornerRadius: 10,
			BorderWidth:  1,
			Gap:          6,
			Margin:       core.Edges{Top: 8},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:  colors.Surface(),
				BorderColor: colors.Border(),
			}
		},
		Children: []core.Node{
			theme.Textf(func() string { return locales.SidebarNoWorkspaces(cx) }, 13, ui.Medium, colors.Text),
			theme.Textf(func() string { return locales.SidebarNoWorkspacesDesc(cx) }, 12, ui.Regular, colors.Muted),
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Top: 4}},
				Children: []core.Node{
					motion.Action{
						TestID:   "sidebar-empty-new",
						TextFunc: func() string { return locales.NewWorkspace(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.Home.Show(true) },
					},
					motion.Action{
						TestID:   "sidebar-empty-demo",
						TextFunc: func() string { return locales.WelcomeStartDemo(cx) },
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						// The longest label ends in an ellipsis where larger texts leave the card too narrow for it.
						Style:     core.Style{MaxWidth: core.Pct(100)},
						TextStyle: core.Style{NumberOfLines: 1, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						OnPress:   func() { app.CreateDemoWorkspace() },
					},
				},
			},
		},
	}
}

// workspaceRow renders one workspace in three places: its status glyph (its jump number while mod is held), its title, and what it waits on or how long ago it was active, with its line counts. Its branch and where it came from join under the title when the list's Display options show them. nest reports the row's place in the workspace tree of a section that shows it, nil in flat sections.
func workspaceRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, lv listView, nest func() treeSlot) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	wsID := core.Untracked(cx, item).ID
	isSelected := func() bool { return lv.idx.isSelected(wsID) }
	isPicked := core.NewMemo(cx, func() bool { return lv.idx.isPicked(wsID) }).Get
	isCursor := func() bool { return lv.idx.isCursor(wsID) }

	// The status glyph shows the workspace's place in the attention ranking, by shape and color: an unread finish shows a green check until read, a read workspace an empty circle.
	summary := core.NewMemo(cx, func() wsSessionSummary { return lv.idx.summaryFor(wsID) }).Get
	bucket := core.NewMemo(cx, func() string { return summary().bucket }).Get
	kind := core.NewMemo(cx, func() state.AttentionKind {
		return kindFromSummaryNow(item(), summary())
	}).Get
	// quiet is the color of a row's least important texts, which the faint one is too close to the highlight for.
	quiet := func() core.Color {
		if isSelected() {
			return colors.Muted()
		}
		return colors.Faint()
	}

	lead := core.Dynamic(func(cx *core.Scope) core.Node {
		if lv.modHeld() {
			if n := lv.idx.jumpHint(wsID); n > 0 {
				return core.Text{
					TestID:  "ws-row-hint-" + strconv.Itoa(n),
					Content: strconv.Itoa(n),
					Style:   core.Style{Width: core.Pt(14), FontSize: 11.5, FontFamily: ui.Mono, FontWeight: core.FontWeightSemibold, TextAlign: core.TextAlignCenter},
					StyleFunc: func() core.Style {
						return core.Style{Color: colors.Accent()}
					},
				}
			}
		}
		if isPicked() {
			return core.View{
				TestID:   "ws-picked-" + wsID,
				Style:    core.Style{Width: core.Pt(14), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
				Children: []core.Node{theme.Icon(lucide.SquareCheck, 14, colors.Accent)},
			}
		}
		return statusGlyph(cx, "ws-status-"+wsID, kind, quiet)
	})

	row := motion.Button{
		TestID:    "ws-row-" + item().ID,
		LabelFunc: func() string { return item().Title },
		Selected:  isPicked,
		OnPress: func(ev core.PressEvent) {
			if sh.PressWorkspaceRow(item().ID, ev.Modifiers, cx.Env().AppleKeys(), core.Untracked(cx, lv.order)) {
				return
			}
			app.OpenAttention(item().ID)
			if lv.onDismiss != nil {
				lv.onDismiss()
			}
		},
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          8,
			Padding:      core.Symmetric(6, 8),
			CornerRadius: 8,
			MinWidth:     core.Pt(0),
		},
		StyleFunc: func() core.Style {
			s := core.Style{BorderWidth: 1, BorderColor: core.Transparent}
			if isCursor() {
				s.BorderColor = colors.Accent()
			}
			if isSelected() {
				s.Background = colors.Now().Selection
			}
			return s
		},
		Children: []core.Node{
			rowTint(cx, app, item),
			lead,
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return item().Title },
								MaxLines:    1,
								Style:       core.Style{FontSize: 13, FlexShrink: core.Shrink(1)},
								StyleFunc: func() core.Style {
									if isSelected() {
										return core.Style{Color: colors.Text()}
									}
									return core.Style{Color: colors.Muted()}
								},
							},
							rowMutedGlyph(cx, item),
							rowRunningGlyph(cx, app, item),
						},
					},
					core.Show{
						When: func() bool { return item().Comment != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "ws-comment-" + item().ID,
								ContentFunc: func() string { return item().Comment },
								MaxLines:    1,
								Style:       core.Style{FontSize: 11.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
					},
					rowDetails(cx, app, item, kind, summary, lv.idx, quiet),
				},
			},
			rowLineCounts(cx, item),
		},
	}
	status := rowStatus(cx, app, item, kind, summary, isSelected, quiet, lv.idx.now.Get)

	var trigger core.Node
	if item().Archived {
		row.Children = append(row.Children, status)
		if nest != nil {
			row.Style.FlexGrow = 1
			row.Style.FlexShrink = core.Shrink(1)
		}
		trigger = row
	} else {
		frame := rowFrame(cx, app, item, kind, row, status, isCursor, lv.idx.snoozeOpen)
		if nest != nil {
			frame.Style.FlexGrow = 1
			frame.Style.FlexShrink = core.Shrink(1)
		}
		trigger = frame
	}
	if nest != nil {
		trigger = treeRow(cx, app, item, nest, trigger)
	}
	trigger = withLabelChips(cx, app, item, nest, trigger)
	// The row's session can be dragged onto the composer to mention it, and the row onto the chat's right edge to open the workspace's most recent session in the split (its menu's Add to split does the same); on compact screens the sidebar is a sheet over the composer and there is no split, so the row only scrolls.
	menu := ui.ContextMenu{Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		return core.Group(rowMenu(cx, app, item, bucket, summary, lv.idx))
	})}}
	if lv.onDismiss == nil {
		card := newDetailsCard(cx, app, item, kind, summary, isSelected)
		trigger = sessionDragSource(cx, app, item, summary, card.hold, trigger)
		// Without a pointer to rest, a press on the row would open the card.
		if core.Untracked(cx, cx.Env().Desktop) {
			trigger = card.around("ws-details-"+wsID, trigger)
			menu.OnOpenChange = func(open bool, _ base.Reason) { card.hold(open) }
		}
	}
	menu.Trigger = trigger
	return menu
}

// rowRunningGlyph marks a workspace whose scripts run, such as a server left on, and names them.
func rowRunningGlyph(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	names := core.NewMemo(cx, func() string { return strings.Join(app.RunningScriptsOf(item().ID), ", ") })
	return core.Show{When: func() bool { return names.Get() != "" }, Then: func(cx *core.Scope) core.Node {
		return ui.Tooltip{
			TestID:   "ws-running-" + item().ID,
			TextFunc: func() string { return locales.SidebarScriptsRunning(cx, names.Get()) },
			Style:    core.Style{FlexShrink: core.NoShrink},
			Trigger:  theme.Icon(lucide.Play, 11, ui.ColorsOf(cx).Muted),
		}
	}}
}

// statusGlyph leads a row with its workspace's attention kind, by shape and color, quiet's when nothing goes on.
func statusGlyph(cx *core.Scope, testID string, kind func() state.AttentionKind, quiet func() core.Color) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(14), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
		Children: []core.Node{core.Icon{
			TestID:    testID,
			SVGFunc:   func() *core.SVG { return theme.AttentionGlyph(kind())() },
			LabelFunc: func() string { return theme.AttentionLabel(cx, kind()) },
			Style:     core.Style{Width: core.Pt(12), Height: core.Pt(12), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{Color: theme.AttentionColor(kind(), cx.Dark(), quiet())}
			},
		}},
	}
}

func waitingLabelFromSummary(cx *core.Scope, st wsSessionSummary) string {
	if !st.hasWaitingOn {
		return ""
	}
	if st.waitingLock != "" {
		return locales.AttentionWaitingLock(cx, st.waitingLock)
	}
	return locales.AttentionWaitingSessions(cx, st.waitingCount)
}

func workingLabelFromSummary(cx *core.Scope, st wsSessionSummary) string {
	if st.activity == protocol.ActivityWaiting {
		return cmp.Or(waitingLabelFromSummary(cx, st), theme.ActivityLabel(cx, st.activity))
	}
	return cmp.Or(theme.ActivityLabel(cx, st.activity), waitingLabelFromSummary(cx, st))
}

// rowActivityFromSummary says what the sessions of a working workspace do, or "" when that is not known or the row's last place already says what they wait for.
func rowActivityFromSummary(cx *core.Scope, st wsSessionSummary, kind state.AttentionKind) string {
	if kind != state.AttentionWorking {
		return ""
	}
	doing := workingLabelFromSummary(cx, st)
	if doing == waitingLabelFromSummary(cx, st) {
		return ""
	}
	return doing
}

// rowDetails is the line under a row's title with what its sessions do, its branch and where it came from, the last two while the list's Display options show them. The activity stands here and not beside the time, where it would take the title's room.
func rowDetails(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, kind func() state.AttentionKind, summary func() wsSessionSummary, idx *sidebarIndex, quiet func() core.Color) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	doing := core.NewMemo(cx, func() string { return rowActivityFromSummary(cx, summary(), kind()) })
	return core.Show{
		When: func() bool {
			return sh.SidebarShowBranch.Get() || sh.SidebarShowSource.Get() || app.MultiHost() || doing.Get() != ""
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{When: func() bool { return doing.Get() != "" }, Then: func(cx *core.Scope) core.Node {
						return core.Text{TestID: "ws-activity-" + item().ID, ContentFunc: doing.Get, MaxLines: 1, Style: core.Style{FontSize: 11, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Muted)}
					}},
					core.Show{
						When: sh.SidebarShowSource.Get,
						Then: func(cx *core.Scope) core.Node { return provenanceBadge(cx, app, item, idx, quiet) },
					},
					core.Show{When: app.MultiHost, Then: func(cx *core.Scope) core.Node {
						return core.Text{TestID: "ws-owner-" + item().ID, ContentFunc: app.ActiveHostName, MaxLines: 1, Style: core.Style{FontSize: 11, MaxWidth: core.Pt(88)}, StyleFunc: theme.Colored(colors.Muted)}
					}},
					core.Show{
						When: sh.SidebarShowBranch.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID: "ws-branch-" + item().ID,
								ContentFunc: func() string {
									if w := item(); w.Branch != "" {
										return w.Branch
									}
									return string(item().Kind)
								},
								MaxLines: 1,
								// The branch gives way to the activity.
								Style:     core.Style{FontSize: 11, FlexShrink: core.Shrink(1000)},
								StyleFunc: theme.Colored(quiet),
							}
						},
					},
				},
			}
		},
	}
}

// rowLineCounts is a row's added and removed lines while its checkout has changes.
func rowLineCounts(cx *core.Scope, item func() protocol.Workspace) core.Node {
	return core.Show{
		When: func() bool {
			st := item().CheckoutStatus
			return st != nil && (st.Additions > 0 || st.Deletions > 0)
		},
		Then: func(cx *core.Scope) core.Node {
			count := func(f func(*protocol.CheckoutStatus) string) func() string {
				return func() string {
					if st := item().CheckoutStatus; st != nil {
						return f(st)
					}
					return ""
				}
			}
			return core.View{
				Style: core.Style{Direction: core.Row, Gap: 3, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Text{
						ContentFunc: count(func(st *protocol.CheckoutStatus) string { return "+" + strconv.Itoa(st.Additions) }),
						Style:       core.Style{FontSize: 10.5, FontFamily: ui.Mono},
						StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} },
					},
					core.Text{
						ContentFunc: count(func(st *protocol.CheckoutStatus) string { return "-" + strconv.Itoa(st.Deletions) }),
						Style:       core.Style{FontSize: 10.5, FontFamily: ui.Mono},
						StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
					},
				},
			}
		},
	}
}

// rowStatus is a row's last place: what the workspace waits on while it waits on the user, on other sessions or on a lock, its wake time while snoozed, how long its longest turn has run while it works, else how long ago it was last active.
func rowStatus(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, kind func() state.AttentionKind, summary func() wsSessionSummary, isSelected func() bool, quiet func() core.Color, now func() time.Time) core.Node {
	colors := ui.ColorsOf(cx)
	wsID := core.Untracked(cx, item).ID
	text := core.NewMemo(cx, func() string {
		return rowStatusTextFromSummary(cx, app, item(), summary(), kind(), now(), shellkit.ShortDuration)
	})
	return core.Text{
		TestID:      "ws-state-" + wsID,
		ContentFunc: text.Get,
		MaxLines:    1,
		Style:       core.Style{FontSize: 11, FlexShrink: core.NoShrink, MaxWidth: core.Pt(120)},
		StyleFunc: func() core.Style {
			if kind().NeedsUser() && kind() != state.AttentionReady {
				// The status hues are too close to the default dark highlight for text this small; the glyph keeps its own.
				if isSelected() {
					return core.Style{FontWeight: core.FontWeightMedium, Color: colors.Text()}
				}
				return core.Style{FontWeight: core.FontWeightMedium, Color: theme.AttentionColor(kind(), cx.Dark(), quiet())}
			}
			return core.Style{Color: quiet()}
		},
	}
}

func rowStatusTextFromSummary(cx *core.Scope, app *state.AppState, w protocol.Workspace, st wsSessionSummary, kind state.AttentionKind, now time.Time, age func(time.Duration) string) string {
	if !w.Archived && app.Shell.IsCompleted(w.ID) {
		return locales.InboxDone(cx)
	}
	switch kind {
	case state.AttentionPermission:
		return locales.SidebarStatusApproval(cx)
	case state.AttentionQuestion:
		return locales.SidebarStatusQuestion(cx)
	case state.AttentionFailed:
		return locales.AttentionFailed(cx)
	case state.AttentionUsageLimited:
		return locales.SidebarStatusLimit(cx)
	case state.AttentionSnoozed:
		return shellkit.SnoozedLabel(cx, w)
	}
	if kind == state.AttentionWorking {
		if waits := waitingLabelFromSummary(cx, st); waits != "" && workingLabelFromSummary(cx, st) == waits {
			return waits
		}
		if since := st.workingSince; !since.IsZero() {
			return age(app.HostTime(now).Sub(since))
		}
	}
	since := w.UpdatedAt
	if st.latestAt.After(since) {
		since = st.latestAt
	}
	if kind.NeedsUser() && !w.Archived && !st.waitingSince.IsZero() {
		since = st.waitingSince
	}
	if since.IsZero() {
		return ""
	}
	return age(now.Sub(since))
}

// rowStatusText names what a workspace waits on while it waits on the user, on other sessions or on a lock, its wake time while snoozed, how long its longest turn has run while it works, else how long ago it was last active, as age writes it.
func rowStatusText(cx *core.Scope, app *state.AppState, w protocol.Workspace, kind state.AttentionKind, now time.Time, age func(time.Duration) string) string {
	return rowStatusTextWith(cx, app, w, app.Sessions.Get(), kind, now, age)
}

func rowStatusTextWith(cx *core.Scope, app *state.AppState, w protocol.Workspace, sessions []protocol.SessionSnapshot, kind state.AttentionKind, now time.Time, age func(time.Duration) string) string {
	if !w.Archived && app.Shell.IsCompleted(w.ID) {
		return locales.InboxDone(cx)
	}
	switch kind {
	case state.AttentionPermission:
		return locales.SidebarStatusApproval(cx)
	case state.AttentionQuestion:
		return locales.SidebarStatusQuestion(cx)
	case state.AttentionFailed:
		return locales.AttentionFailed(cx)
	case state.AttentionUsageLimited:
		return locales.SidebarStatusLimit(cx)
	case state.AttentionSnoozed:
		return shellkit.SnoozedLabel(cx, w)
	}
	ranked := state.RankWorkspace(w, sessions, now)
	if kind == state.AttentionWorking {
		if waits := theme.WaitingLabel(cx, ranked.Top); waits != "" && theme.WorkingLabel(cx, sessions, w.ID, ranked.Top) == waits {
			return waits
		}
		if since := state.WorkingSince(sessions, w.ID); !since.IsZero() {
			return age(app.HostTime(now).Sub(since))
		}
	}
	if ranked.Since.IsZero() {
		return ""
	}
	return age(now.Sub(ranked.Since))
}

// rowMenu is a row's context menu: the verbs used most, then More with the rest.
func rowMenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, bucket func() string, summary func() wsSessionSummary, idx *sidebarIndex) []core.Node {
	sh := app.Shell
	active := func() bool { return !item().Archived }
	return []core.Node{
		motion.MenuItem{
			TestID: "ws-menu-pin-" + item().ID,
			TextFunc: func() string {
				if item().Pinned {
					return locales.ActionUnpin(cx)
				}
				return locales.ActionPin(cx)
			},
			Icon:     lucide.Pin,
			OnSelect: func() { sh.TogglePin(item().ID) },
		},
		core.Show{When: active, Then: func(cx *core.Scope) core.Node { return snoozeSubmenu(cx, app, item) }},
		core.Show{When: active, Then: func(cx *core.Scope) core.Node {
			var panes []core.Node
			for _, k := range shellkit.WorkspacePanes {
				icon, label := shellkit.PaneMeta(cx, k)
				panes = append(panes, motion.MenuItem{
					TestID:   "ws-menu-pane-" + string(k) + "-" + item().ID,
					TextFunc: label, Icon: icon,
					OnSelect: func() { app.OpenWorkspacePane(item().ID, k) },
				})
			}
			return motion.Submenu{
				TestID: "ws-menu-panes-" + item().ID,
				Text:   locales.ShellGroupPanes(cx), Icon: lucide.LayoutGrid, Back: locales.ShellBack(cx),
				Children: panes,
			}
		}},
		core.Show{
			When: active,
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID: "ws-menu-done-" + item().ID,
					TextFunc: func() string {
						if sh.IsCompleted(item().ID) {
							return locales.DiffNoteReopen(cx)
						}
						return locales.InboxMarkDone(cx)
					},
					Disabled: func() bool { return !sh.IsCompleted(item().ID) && !sh.CanComplete(item().ID) },
					Icon:     lucide.Check,
					OnSelect: func() {
						if sh.IsCompleted(item().ID) {
							sh.ReopenTask(item().ID)
							return
						}
						sh.DoneWorkspace(item().ID)
					},
				}
			},
		},
		motion.MenuItem{
			TestID:   "ws-menu-rename-" + item().ID,
			TextFunc: func() string { return locales.ShellRename(cx) },
			Icon:     lucide.Pencil,
			OnSelect: func() { app.RenameWorkspaceID.Set(item().ID) },
		},
		core.Show{
			When: active,
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-menu-archive-" + item().ID,
					TextFunc: func() string { return locales.SessionArchive(cx) },
					Icon:     lucide.Archive,
					OnSelect: func() { sh.ConfirmArchiveWorkspace(item(), false) },
				}
			},
		},
		sessionRefMenuItems(cx, app, item, summary, idx),
		core.Show{
			When: func() bool {
				return app.ActiveNav.Get() == state.NavWorkspace && summary().canOpenInSplit(app.SelectedSessionID.Get)
			},
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-menu-split-" + item().ID,
					TextFunc: func() string { return locales.SessionSplitOpen(cx) },
					Icon:     lucide.Columns2,
					OnSelect: func() { app.OpenWorkspaceInSplit(item().ID) },
				}
			},
		},
		motion.Submenu{
			TestID:   "ws-menu-more-" + item().ID,
			Text:     locales.NavMore(cx),
			Icon:     lucide.Ellipsis,
			Back:     locales.ShellBack(cx),
			Children: rowMoreMenu(cx, app, item, bucket, summary, idx),
		},
	}
}

// rowMoreMenu is the rest of a row's menu: read state, mute, color, title, window, tab, selection, mirror and the archives that take more than the row.
func rowMoreMenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, bucket func() string, summary func() wsSessionSummary, idx *sidebarIndex) []core.Node {
	sh := app.Shell
	wsID := core.Untracked(cx, item).ID
	return []core.Node{
		core.Show{
			When: func() bool {
				b := bucket()
				return b == protocol.BucketAttention || b == protocol.BucketFailed || b == protocol.BucketWaitingReset
			},
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-mark-read-" + wsID,
					TextFunc: func() string { return locales.WorkspaceMarkRead(cx) },
					Icon:     lucide.CheckCheck,
					OnSelect: func() { app.MarkWorkspaceRead(item().ID) },
				}
			},
		},
		core.Show{
			When: func() bool { return bucket() == protocol.BucketDone && summary().hasSettled },
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-mark-unread-" + item().ID,
					TextFunc: func() string { return locales.WorkspaceMarkUnread(cx) },
					Icon:     lucide.CircleDot,
					OnSelect: func() { app.MarkWorkspaceUnread(item().ID) },
				}
			},
		},
		core.Show{
			When: func() bool { return !item().Archived },
			Then: func(cx *core.Scope) core.Node { return rowMuteMenu(cx, app, item) },
		},
		core.Show{
			When: func() bool { return !item().Archived },
			Then: func(cx *core.Scope) core.Node { return shellkit.ColorMenu(cx, app, item) },
		},
		motion.MenuItem{
			TestID:   "ws-menu-regenerate-title-" + item().ID,
			TextFunc: func() string { return locales.TitleRegenerate(cx) },
			Icon:     lucide.Sparkles,
			Disabled: func() bool { return app.Titles.WorkspaceRunning(item().ID) },
			OnSelect: func() { app.Titles.RegenerateWorkspace(item().ID) },
		},
		// A platform without windows, such as a phone, leaves the item out rather than showing it disabled.
		core.Show{When: func() bool { return sh.OpenWindowWithWS != nil }, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{
				TestID:   "ws-menu-new-window-" + item().ID,
				TextFunc: func() string { return locales.ShellOpenInNewWindow(cx) },
				Icon:     lucide.AppWindow,
				OnSelect: func() { sh.OpenWindowWithWS(item().ID) },
			}
		}},
		// The workspace tab row's menu items, for a workspace open as a tab, as the row itself is hidden unless Settings → Appearance shows it. The compact layout has no tabs.
		core.Show{
			When: func() bool { return !app.CompactLayout.Get() && idx.isOpenTab(wsID) },
			Then: func(cx *core.Scope) core.Node {
				id := item().ID
				return motion.Submenu{
					TestID: "ws-menu-tab-" + id,
					Text:   locales.ShellWorkspaceTab(cx),
					Icon:   lucide.PanelTop,
					Back:   locales.ShellWorkspaceTab(cx),
					Children: []core.Node{
						motion.MenuItem{TestID: "ws-menu-tab-close-" + id, TextFunc: func() string { return locales.ShellCloseTab(cx) }, Icon: lucide.X, OnSelect: func() { app.CloseWorkspaceTab(id) }},
						motion.MenuItem{TestID: "ws-menu-tab-close-others-" + id, TextFunc: func() string { return locales.ShellCloseOthers(cx) }, OnSelect: func() { sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(id, "others")) }},
						motion.MenuItem{TestID: "ws-menu-tab-close-left-" + id, TextFunc: func() string { return locales.ShellCloseLeft(cx) }, Icon: lucide.ArrowLeftToLine, OnSelect: func() { sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(id, "left")) }},
						motion.MenuItem{TestID: "ws-menu-tab-close-right-" + id, TextFunc: func() string { return locales.ShellCloseRight(cx) }, Icon: lucide.ArrowRightToLine, OnSelect: func() { sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(id, "right")) }},
					},
				}
			},
		},
		motion.MenuItem{
			TestID:   "ws-menu-select-" + item().ID,
			TextFunc: func() string { return locales.ShellSelect(cx) },
			Icon:     lucide.SquareCheck,
			OnSelect: func() { sh.ToggleWorkspaceSelected(item().ID) },
		},
		core.Show{
			// While another host is active, its workspaces can be mirrored into a checkout on this machine when the local daemon is linked to it.
			When: func() bool {
				return app.ActiveHostID.Get() != "local" && !item().Archived && app.Mirror.CanMirror(app.ServerInfo.Get().ServerID)
			},
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-menu-mirror-" + item().ID,
					TextFunc: func() string { return locales.WorkspaceMirrorAction(cx) },
					Icon:     lucide.FolderSync,
					OnSelect: func() { app.Mirror.OpenActive(item()) },
				}
			},
		},
		motion.MenuItem{
			TextFunc: func() string { return locales.ShellArchiveProject(cx) },
			Icon:     lucide.FolderArchive,
			Disabled: func() bool { return item().ProjectID == "" },
			OnSelect: func() { sh.ArchiveProjectWorkspaces(item().ProjectID) },
		},
		core.Show{
			When: func() bool { return !item().Archived && idx.hasActiveDescendant(wsID) },
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-menu-archive-tree-" + item().ID,
					TextFunc: func() string { return locales.ShellArchiveWithDescendants(cx) },
					Icon:     lucide.FolderTree,
					OnSelect: func() { sh.RequestArchiveWithDescendants([]string{item().ID}) },
				}
			},
		},
	}
}

// hasSettledSession reports whether the workspace has a root session that finished or failed, which Mark as unread can bring back.
func hasSettledSession(app *state.AppState, wsID string) bool {
	for _, a := range app.Sessions.Get() {
		if a.WorkspaceID != wsID || a.Archived || a.ParentSessionID != "" {
			continue
		}
		switch a.Status {
		case protocol.SessionStatusIdle, protocol.SessionStatusClosed, protocol.SessionStatusError:
			return true
		}
	}
	return false
}

// sectionTitle names a sidebar group.
func sectionTitle(cx *core.Scope, sec state.SidebarSection) string {
	switch sec.Kind {
	case "pinned":
		return locales.ShellPinned(cx)
	case "project":
		if sec.Name == "" {
			return locales.ShellNoProject(cx)
		}
		return sec.Name
	case "inbox":
		return inboxSectionTitle(cx, sec.Name)
	case "timeline":
		return sec.Name
	}
	return ""
}

// sidebarSection renders one group: a collapsible header that remembers its state across launches, then its rows.
func sidebarSection(cx *core.Scope, app *state.AppState, item func() state.SidebarSection, lv listView) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	rows := func() []protocol.Workspace { return item().Workspaces }
	nested := item().Depth != nil
	var list core.Node = core.EachFunc(rows, func(w protocol.Workspace) string { return w.ID }, equalWorkspace,
		func(cx *core.Scope, w func() protocol.Workspace, _ func() int) core.Node {
			var nest func() treeSlot
			if nested {
				nest = func() treeSlot {
					sec, id := item(), w().ID
					return treeSlot{Depth: sec.Depth[id], Children: sec.Children[id], Nested: len(sec.Children) > 0}
				}
			}
			return workspaceRow(cx, app, w, lv, nest)
		})
	if item().Kind == "inbox" && item().Name == state.InboxNeedsYou {
		rowsList := list
		list = core.Show{
			When: func() bool {
				return len(rows()) == 0 && app.SidebarFilter.Get() == "" && app.SelectedLabelID.Get() == ""
			},
			Then: func(cx *core.Scope) core.Node { return allClear(cx) },
			Else: func(*core.Scope) core.Node { return rowsList },
		}
	}
	collapsed := func() bool { return sh.SectionCollapsed(item().Key) }
	var mark core.Node = core.Group{}
	if id := item().ProjectID; item().Kind == "project" && id != "" {
		mark = shellkit.ProjectMark(cx, app, "sidebar", id, func() string { return item().Name })
	}
	header := motion.Button{
		TestID:    "sidebar-section-" + item().Key,
		LabelFunc: func() string { return sectionTitle(cx, item()) },
		Expanded:  func() bool { return !collapsed() },
		OnPress:   func(core.PressEvent) { sh.ToggleSection(item().Key) },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Edges{Top: 8, Right: 6, Bottom: 3, Left: 6}},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				icon := lucide.ChevronDown
				if collapsed() {
					icon = lucide.ChevronRight
				}
				return theme.Icon(icon, 12, colors.Faint)
			}),
			mark,
			core.Text{
				ContentFunc: func() string { return sectionTitle(cx, item()) },
				MaxLines:    1,
				Style:       core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc:   theme.Colored(colors.Muted),
			},
			core.Text{
				ContentFunc: func() string { return strconv.Itoa(len(item().Workspaces)) },
				Style:       core.Style{FontSize: 11, FontFamily: ui.Mono},
				StyleFunc:   theme.Colored(colors.Faint),
			},
		},
	}
	var headerNode core.Node = header
	if item().Kind == "project" && item().ProjectID != "" {
		headerNode = ui.ContextMenu{
			Trigger: header,
			Children: []core.Node{
				motion.MenuItem{
					TextFunc: func() string { return locales.ShellArchiveProject(cx) },
					Icon:     lucide.FolderArchive,
					OnSelect: func() { sh.ArchiveProjectWorkspaces(item().ProjectID) },
				},
			},
		}
	}
	group := core.View{
		TestID: "sidebar-group-" + item().Key,
		Style:  core.Style{Gap: 2},
		Children: []core.Node{
			headerNode,
			core.Show{When: func() bool { return !collapsed() }, Then: func(*core.Scope) core.Node { return list }},
		},
	}
	if lv.compact && item().Kind == "inbox" && item().Name == state.InboxNeedsYou {
		return core.Show{When: func() bool { return len(rows()) > 0 }, Then: func(*core.Scope) core.Node { return group }}
	}
	return group
}

// selectionBar is shown while workspaces are selected: count, select all, archive the selection, leave select mode.
func selectionBar(cx *core.Scope, app *state.AppState, order func() []string) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	return core.View{
		TestID: "sidebar-selection-bar",
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        4,
			Padding:    core.Symmetric(6, 10),
			Borders:    core.Edges{Top: 1},
			FlexShrink: core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return locales.ShellSelectedCount(cx, len(sh.SelectedWorkspaceIDs.Get())) },
				MaxLines:    1,
				Style:       core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc:   theme.Colored(colors.Text),
			},
			motion.IconButton{
				TestID:    "btn-selection-all",
				Icon:      lucide.CheckCheck,
				Size:      26,
				LabelFunc: func() string { return locales.ShellSelectAll(cx) },
				OnPress:   func() { sh.SelectAllWorkspaces(core.Untracked(cx, order)) },
			},
			motion.IconButton{
				TestID:    "btn-selection-archive",
				Icon:      lucide.Archive,
				Size:      26,
				LabelFunc: func() string { return locales.ShellArchiveSelected(cx, len(sh.SelectedWorkspaceIDs.Get())) },
				OnPress:   func() { sh.RequestArchiveWorkspaces(sh.SelectedWorkspaceIDs.GetUntracked()) },
			},
			motion.Reveal{
				When: func() bool { return len(sh.ActiveDescendants(sh.SelectedWorkspaceIDs.Get())) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return motion.IconButton{
						TestID:    "btn-selection-archive-tree",
						Icon:      lucide.FolderTree,
						Size:      26,
						LabelFunc: func() string { return locales.ShellArchiveWithDescendants(cx) },
						OnPress:   func() { sh.RequestArchiveWithDescendants(sh.SelectedWorkspaceIDs.GetUntracked()) },
					}
				},
			},
			motion.IconButton{
				TestID:    "btn-selection-clear",
				Icon:      lucide.X,
				Size:      26,
				LabelFunc: func() string { return locales.ActionCancel(cx) },
				OnPress:   sh.ClearSelection,
			},
		},
	}
}

// splitDragPreview follows the pointer while a sidebar row is dragged towards the session split.
func splitDragPreview(cx *core.Scope, title string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 10), CornerRadius: 8, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} },
		Children: []core.Node{
			theme.Icon(lucide.Columns2, 13, colors.Muted),
			core.Text{Content: title, MaxLines: 1, Style: core.Style{FontSize: 12.5, MaxWidth: core.Pt(220)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		},
	}
}
