package shell

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm/kaji/apps/kaji/locales"
)

// mobileTabBar is the compact layout's bottom tab bar: Home with the count of workspaces that need the user, Spaces (the workspace list), ＋ (Home's dispatch bar in a sheet) and More. It hides while the software keyboard shows. It is built from base.Tabs rather than ui.TabShell because TabShell cannot hold the ＋ action or give its tab buttons TestIDs (https://github.com/nsgo-dev/nsgo/issues/3226).
func mobileTabBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	needsYou := func() int { return len(app.Home.Waiting()) }
	tabStyle := func() core.Style {
		return core.Style{
			FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(ui.RowHeight + 12),
			AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 2, CornerRadius: ui.RadiusControl,
			Color: colors.Muted(), Active: &core.Style{Background: colors.Pressed()},
			Selected: &core.Style{Color: colors.Accent()}, FocusVisible: ui.FocusRing(cx, -2),
		}
	}
	tab := func(testID string, t state.MobileTab, icon func() *core.SVG, label func() string, badge func() int) core.Node {
		face := ui.Icon(icon, 22, ui.Inherited)
		if badge != nil {
			face = core.View{Children: []core.Node{face, core.Show{
				When: func() bool { return badge() > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID:                      testID + "-badge",
						Style:                       core.Style{Position: core.Absolute, Top: core.Pt(-3), Right: core.Pt(-10), MinWidth: core.Pt(16), Height: core.Pt(16), Padding: core.Symmetric(0, 4), CornerRadius: 8, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						StyleFunc:                   ui.Filled(colors.Danger),
						PointerEvents:               core.PointerEventsNone,
						AccessibilityElementsHidden: func() bool { return true },
						Children: []core.Node{core.Text{
							ContentFunc: func() string { return strconv.Itoa(badge()) },
							MaxLines:    1,
							Style:       core.Style{FontSize: 10, LineHeight: 12, FontWeight: ui.Medium, Color: core.RGB(0xffffff)},
						}},
					}
				},
			}}}
		}
		return base.Tab{
			TestID:    testID,
			LabelFunc: label,
			AccessibilityValue: func() core.AccessibilityValue {
				if badge == nil || badge() == 0 {
					return core.AccessibilityValue{}
				}
				return core.AccessibilityValue{Text: strconv.Itoa(badge())}
			},
			Selected:  func() bool { return sh.MobileTab() == t },
			OnPress:   func(core.PressEvent) { sh.SelectMobileTab(t) },
			StyleFunc: tabStyle,
			Children: []core.Node{
				face,
				core.Text{ContentFunc: label, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Medium})},
			},
		}
	}
	return core.View{
		TestID: "tabbar",
		Style:  core.Style{Direction: core.Row, Padding: core.Symmetric(4, 8), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			s := core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Top: colors.Line()}}
			if cx.Env().KeyboardHeight() > 0 {
				s.Display = core.DisplayNone
			}
			return s
		},
		Children: []core.Node{
			base.Tabs{
				LabelFunc: func() string { return locales.AppName(cx) },
				Style:     core.Style{Direction: core.Row, FlexGrow: 1, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					tab("tab-home", state.MobileTabHome, lucide.House, func() string { return locales.NavHome(cx) }, needsYou),
					tab("tab-spaces", state.MobileTabSpaces, lucide.LayoutList, func() string { return locales.NavSpaces(cx) }, nil),
					// ＋ is an action, not a page: it opens the dispatch sheet over the page that shows. It has a tab's shape and color so the four slots weigh the same and the bar stays symmetric; only the tabs show a selected state.
					base.Button{
						TestID:    "tab-new",
						LabelFunc: func() string { return locales.NewWorkspace(cx) },
						OnPress:   func(core.PressEvent) { sh.DispatchSheetOpen.Set(true) },
						StyleFunc: func() core.Style { s := tabStyle(); s.Selected = nil; return s },
						Children: []core.Node{
							ui.Icon(lucide.SquarePlus, 22, ui.Inherited),
							core.Text{ContentFunc: func() string { return locales.NavNew(cx) }, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Medium})},
						},
					},
					tab("tab-more", state.MobileTabMore, lucide.Ellipsis, func() string { return locales.NavMore(cx) }, nil),
				},
			},
		},
	}
}

// mobileSpaces is the compact layout's Spaces page: the sidebar's workspace list in full, which makes way for whatever a row or destination in it opens.
func mobileSpaces(app *state.AppState) core.Node {
	return core.View{
		TestID: "spaces-surface",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			sidebar.View{App: app, OnDismiss: func() { app.SidebarOpen.Set(false) }},
		},
	}
}

// mobileDispatchSheet is Home's dispatch bar in a sheet, as the tab bar's ＋ opens it; it closes once the task opens its workspace.
func mobileDispatchSheet(cx *core.Scope, app *state.AppState, isCompact func() bool) core.Node {
	open := func() bool { return isCompact() && app.Shell.DispatchSheetOpen.Get() }
	return core.Show{
		When: open,
		Then: func(cx *core.Scope) core.Node {
			return ui.Sheet{
				TestID:       "dispatch-sheet",
				Open:         open,
				CloseOnSwipe: true,
				LabelFunc:    func() string { return locales.NewWorkspace(cx) },
				OnClose:      func() { app.Shell.DispatchSheetOpen.Set(false) },
				Children:     []core.Node{screens.DispatchBar(cx, app, true)},
			}
		},
	}
}
