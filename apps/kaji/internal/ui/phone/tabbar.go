package phone

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// tabBarHeight is the bar's and the compose key's, and tabBarClear what a list keeps free over it.
const (
	tabBarHeight core.Points = 60
	tabBarClear  core.Points = 18
)

// Tab is one of the root pages.
type Tab struct {
	TestID   string
	Icon     Icon
	Text     func() string
	Selected func() bool
	// Waits is how much waits for the user there, a dot while another tab shows.
	Waits   func() int
	OnPress func()
}

// tabBarBottom is the bar's distance from the screen's edge: over iOS's home indicator, whose area it reaches into, and clear of Android's navigation bar.
func tabBarBottom(cx *core.Scope) core.Points {
	env := cx.Env()
	safe := env.SafeArea().Bottom
	if env.OS() == core.OSIOS && safe > 0 {
		return safe - 8
	}
	return safe + 14
}

// TabClearance is what a tab's list leaves free at its end, so its last row stands over the floating bar. TabPage gives it to the page as its bottom inset (core.Insets).
func TabClearance(cx *core.Scope) core.Points {
	return tabBarBottom(cx) + tabBarHeight + tabBarClear
}

// TabBar floats over the root pages: one capsule of tabs, and beside it the round key that starts a new conversation.
func TabBar(cx *core.Scope, compose IconButton, tabs ...Tab) core.Node {
	colors := ColorsOf(cx)
	shadow := []core.BoxShadow{{Color: core.RGB(0).Faded(.18), Offset: core.Point{Y: 6}, Blur: 20}}
	var items []core.Node
	for _, t := range tabs {
		tint := func() core.Color {
			if t.Selected() {
				return colors.Text()
			}
			return colors.Muted()
		}
		waits := func() int {
			if t.Waits == nil {
				return 0
			}
			return t.Waits()
		}
		name := Label(t.Text, TypeTab.Merge(core.Style{MaxWidth: core.Pct(100)}), nil, 1)
		name.MaxFontSizeMultiplier = 1.3
		// Four tabs leave about 52 points each on a narrow phone. A longer name or larger text gets smaller there before it is cut.
		name.AdjustsFontSizeToFit, name.MinimumFontScale = true, .7
		name.StyleFunc = func() core.Style {
			s := core.Style{Color: tint()}
			if t.Selected() {
				s.FontWeight = ui.Semibold
			}
			return s
		}
		items = append(items, base.Button{Role: core.RoleTab, TestID: t.TestID, Selected: t.Selected, LabelFunc: func() string {
			if n := waits(); n > 0 {
				return t.Text() + ", " + locales.InboxNeedsYou(cx) + " " + strconv.Itoa(n)
			}
			return t.Text()
		}, OnPress: func(core.PressEvent) { cx.PlayHaptic(core.HapticSelection); t.OnPress() },
			Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(Target), Padding: core.Symmetric(0, 2), Gap: 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}.Merge(Rounded(26)),
			StyleFunc: func() core.Style {
				s := core.Style{FocusVisible: focusRingNeg2, Active: activeOpacity70}
				if t.Selected() {
					s.Background = colors.TabFill()
				}
				return s
			},
			Children: []core.Node{theme.IconOf(t.Icon, 22, tint), name, core.Show{When: func() bool { return !t.Selected() && waits() > 0 }, Then: func(*core.Scope) core.Node {
				return core.View{TestID: t.TestID + "-waits", Style: core.Style{Position: core.Absolute, Top: core.Pt(6), Left: core.Pct(50), Margin: core.Edges{Left: 8}, Width: core.Pt(9), Height: core.Pt(9), CornerRadius: 4.5}, StyleFunc: theme.Filled(colors.WaitingFill)}
			}}},
		})
	}
	off := func() bool { return compose.Disabled != nil && compose.Disabled() }
	return core.View{TestID: "tab-bar", Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), AlignItems: core.AlignCenter}, PointerEvents: core.PointerEventsBoxNone, StyleFunc: func() core.Style {
		return core.Style{Bottom: core.Pt(tabBarBottom(cx))}
	}, Children: []core.Node{core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Direction: core.Row, Gap: 10, Height: core.Pt(tabBarHeight), Width: core.Pct(100), MaxWidth: core.Pt(MaxWidth), Padding: core.Symmetric(0, Inset)}, Children: []core.Node{
		core.View{Role: core.RoleTabList, LabelFunc: func() string { return locales.AppName(cx) }, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Direction: core.Row, Padding: core.All(3), BorderWidth: 1, Shadows: shadow}.Merge(Rounded(30)), StyleFunc: func() core.Style {
			return core.Style{Background: colors.BarFill(), BorderColor: colors.Border()}
		}, Children: items},
		base.Button{TestID: compose.TestID, LabelFunc: compose.Label, Disabled: compose.Disabled, OnPress: func(core.PressEvent) { compose.OnPress() },
			Style: core.Style{Width: core.Pt(tabBarHeight), Height: core.Pt(tabBarHeight), CornerRadius: tabBarHeight / 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink, Shadows: shadow},
			StyleFunc: func() core.Style {
				s := core.Style{Background: colors.AccentFill(), FocusVisible: focusRing2, Active: &core.Style{Background: colors.Now().AccentPressed}}
				if off() {
					s.Background, s.Active = colors.Raised(), nil
				}
				return s
			},
			Children: []core.Node{theme.Icon(lucide.SquarePen, 23, func() core.Color {
				if off() {
					return colors.Faint()
				}
				return colors.OnAccent()
			})}},
	}}}}
}
