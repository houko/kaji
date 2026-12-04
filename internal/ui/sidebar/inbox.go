package sidebar

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// inboxMode reports whether the sidebar shows the inbox (tracked).
func inboxMode(app *state.AppState) bool {
	return app.Shell.SidebarMode.Get() == state.SidebarModeInbox
}

// modeToggle switches the sidebar between the workspace list and the inbox (Cindy task inbox mode switch).
func modeToggle(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	return ui.IconButton{
		TestID:   "btn-sidebar-inbox",
		Icon:     lucide.Inbox,
		Selected: func() bool { return inboxMode(app) },
		LabelFunc: func() string {
			if inboxMode(app) {
				return locales.SidebarModeList(cx)
			}
			return locales.SidebarModeInbox(cx)
		},
		OnPress: func() {
			next := state.SidebarModeInbox
			if inboxMode(app) {
				next = state.SidebarModeList
			}
			_ = sh.SidebarMode.Set(next)
		},
	}
}

// inboxSectionTitle names an inbox section.
func inboxSectionTitle(cx *core.Scope, name string) string {
	switch name {
	case state.InboxNeedsYou:
		return locales.InboxNeedsYou(cx)
	case state.InboxWorking:
		return locales.InboxWorking(cx)
	case state.InboxSnoozed:
		return locales.InboxSnoozed(cx)
	}
	return locales.InboxDone(cx)
}

// allClear is the quiet state of an empty Needs you section.
func allClear(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "inbox-all-clear",
		Style:  core.Style{AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(14, 8)},
		Children: []core.Node{
			ui.Icon(lucide.Coffee, 18, colors.Faint),
			ui.Textf(func() string { return locales.InboxAllClear(cx) }, 12.5, ui.Medium, colors.Muted),
			ui.Textf(func() string { return locales.InboxAllClearDetail(cx) }, 11.5, ui.Regular, colors.Faint),
		},
	}
}

// snoozeSubmenu is the row context menu's Snooze entry.
func snoozeSubmenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	return ui.Submenu{
		TestID:   "ws-menu-snooze-" + item().ID,
		Text:     locales.InboxSnooze(cx),
		Icon:     lucide.AlarmClock,
		Back:     locales.ShellBack(cx),
		Children: []core.Node{shellkit.SnoozeItems(cx, app, item, nil, nil)},
	}
}

// inboxActionable reports whether rows of an inbox section offer Snooze and Done; Done rows are archived and offer neither.
func inboxActionable(section string) bool {
	return section == state.InboxNeedsYou || section == state.InboxWorking || section == state.InboxSnoozed
}

// inboxRow frames a workspace row with the inbox's actions at its end: Snooze and Done (Wake now lives in the Snooze menu of a snoozed row) while the pointer is on the row, the row is open or its snooze menu is open, the status glyph otherwise. The frame takes over the row's look, so the actions sit on the row's highlight, and their place stays reserved so the row's text never reflows under the pointer. The pointer on the list freezes its layout (state.FreezeLayout), so rows do not move under Done.
func inboxRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, section func() string, row base.Button, glyph core.Node, isSelected func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	hovered := core.NewSignal(cx, false)
	menuOpen := core.NewSignal(cx, false)
	look := row.StyleFunc
	row.StyleFunc = nil
	row.Style.FlexGrow = 1
	row.Style.CornerRadius = 0
	return core.View{
		Style:        core.Style{Direction: core.Row, AlignItems: core.AlignCenter, CornerRadius: 8, MinWidth: core.Pt(0)},
		StyleFunc:    look,
		OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
		OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
		Children: []core.Node{
			row,
			core.View{
				Style: core.Style{Width: core.Pt(54), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 2, Padding: core.Edges{Right: 6}, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: func() bool { return hovered.Get() || isSelected() || menuOpen.Get() },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								ui.Menu{
									TestID:       "ws-snooze-" + item().ID,
									LabelFunc:    func() string { return locales.InboxSnooze(cx) },
									Open:         menuOpen.Get,
									OnOpenChange: func(o bool, _ base.Reason) { menuOpen.Set(o) },
									// The menu owns the trigger's press, so the face is a plain view.
									Face: core.View{
										Style:    core.Style{Width: core.Pt(22), Height: core.Pt(22), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
										Children: []core.Node{ui.Icon(lucide.AlarmClock, 14, colors.Muted)},
									},
									Children: []core.Node{shellkit.SnoozeItems(cx, app, item, nil, func() { menuOpen.Set(false) })},
								},
								core.Show{
									When: func() bool { return section() != state.InboxSnoozed },
									Then: func(cx *core.Scope) core.Node {
										return ui.IconButton{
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
						Else: func(*core.Scope) core.Node { return glyph },
					},
				},
			},
		},
	}
}
