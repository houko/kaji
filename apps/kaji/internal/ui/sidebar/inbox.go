package sidebar

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// inboxSectionTitle names a group of the list grouped by status.
func inboxSectionTitle(cx *core.Scope, name string) string {
	switch name {
	case state.InboxDrafts:
		return locales.InboxDrafts(cx)
	case state.InboxPinned:
		return locales.ShellPinned(cx)
	case state.InboxNeedsYou:
		return locales.InboxNeedsYou(cx)
	case state.InboxFailed:
		return locales.AttentionFailed(cx)
	case state.InboxReady:
		return locales.HomeReady(cx)
	case state.InboxWorking:
		return locales.InboxWorking(cx)
	case state.InboxSnoozed:
		return locales.InboxSnoozed(cx)
	}
	return locales.InboxDone(cx)
}

// allClear is the quiet state of an empty Needs you group.
func allClear(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "inbox-all-clear",
		Style:  core.Style{AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(14, 8)},
		Children: []core.Node{
			theme.Icon(lucide.Coffee, 18, colors.Faint),
			theme.Textf(func() string { return locales.InboxAllClear(cx) }, 12.5, ui.Medium, colors.Muted),
			theme.Textf(func() string { return locales.InboxAllClearDetail(cx) }, 11.5, ui.Regular, colors.Faint),
		},
	}
}

// snoozeSubmenu is the row context menu's Snooze entry.
func snoozeSubmenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	return motion.Submenu{
		TestID:   "ws-menu-snooze-" + item().ID,
		Text:     locales.InboxSnooze(cx),
		Icon:     lucide.AlarmClock,
		Back:     locales.ShellBack(cx),
		Children: []core.Node{shellkit.SnoozeItems(cx, app, item, nil, nil)},
	}
}

// rowFrame frames a live workspace row with its actions at its end: Snooze and Done (Wake now lives in the Snooze menu of a snoozed row) while the pointer or the list's cursor is on the row or its snooze menu is open (from the menu or the list's s key), the row's status otherwise. The frame takes over the row's look, so the actions sit on the row's highlight, under the pointer too. The pointer on the list freezes its layout (state.FreezeLayout), so rows do not move under Done.
func rowFrame(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, kind func() state.AttentionKind, row motion.Button, status core.Node, isCursor func() bool, snoozeOpen func(string) bool) core.View {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	wsID := core.Untracked(cx, item).ID
	hovered := core.NewSignal(cx, false)
	menuOpen := func() bool { return snoozeOpen(wsID) }
	look := row.StyleFunc
	row.StyleFunc = nil
	row.Style.Hover = &core.Style{}
	row.Style.FlexGrow = 1
	row.Style.FlexShrink = core.Shrink(1)
	row.Style.CornerRadius = 0
	return core.View{
		Style: core.Style{Transition: motion.Feedback, Direction: core.Row, AlignItems: core.AlignCenter, CornerRadius: 8, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			s := look()
			if s.Background == 0 && hovered.Get() {
				s.Background = colors.Hover()
			}
			return s
		},
		OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
		OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
		Children: []core.Node{
			row,
			core.View{
				Style: core.Style{MinWidth: core.Pt(52), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 2, Padding: core.Edges{Right: 6}, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: func() bool { return hovered.Get() || isCursor() || menuOpen() },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								motion.Menu{
									TestID:    "ws-snooze-" + item().ID,
									LabelFunc: func() string { return locales.InboxSnooze(cx) },
									Open:      menuOpen,
									OnOpenChange: func(o bool, _ base.Reason) {
										if o {
											sh.SidebarSnoozeMenu.Set(item().ID)
										} else if menuOpen() {
											sh.SidebarSnoozeMenu.Set("")
										}
									},
									// The menu owns the trigger's press, so the face is a plain view.
									Face: motion.MenuFace{
										Style:    core.Style{Width: core.Pt(22), Height: core.Pt(22), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
										Children: []core.Node{theme.Icon(lucide.AlarmClock, 14, colors.Muted)},
									},
									Children: []core.Node{shellkit.SnoozeItems(cx, app, item, nil, func() { sh.SidebarSnoozeMenu.Set("") })},
								},
								core.Show{
									When: func() bool { return kind() != state.AttentionSnoozed && sh.CanComplete(item().ID) },
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{
											TestID:    "ws-done-" + item().ID,
											Icon:      lucide.Check,
											Size:      22,
											IconSize:  14,
											LabelFunc: func() string { return locales.InboxMarkDone(cx) },
											OnPress:   func() { sh.DoneWorkspace(item().ID) },
										}
									},
								},
							}
						},
						Else: func(*core.Scope) core.Node { return status },
					},
				},
			},
		},
	}
}
