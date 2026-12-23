package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Fill takes the room a page has.
var Fill = core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), MinWidth: core.Pt(0)}

// TabHeader is the header of a tab's root page: its title over the computer it shows, its own actions and Settings.
func TabHeader(cx *core.Scope, app *state.AppState, title func() string, scope core.Node, actions ...core.Node) core.Node {
	colors := ColorsOf(cx)
	line := []core.Node{HostScope(cx, app)}
	if scope != nil {
		line = append(line, scope)
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(58), Padding: core.Edges{Top: 4, Left: Inset, Right: 4}, FlexShrink: core.NoShrink}, Children: append(append([]core.Node{
		core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, Style: TypeTitle, StyleFunc: theme.Colored(colors.Text)},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14, MinHeight: core.Pt(20)}, Children: line},
		}},
	}, actions...), IconButton{TestID: "open-settings", Icon: lucide.Settings, Label: func() string { return locales.NavSettings(cx) }, OnPress: func() { app.Shell.SelectMobileTab(state.MobileTabSettings) }})}
}

// ScopeButton is a choice under a page's title. Its target reaches past its line.
func ScopeButton(cx *core.Scope, id string, label, text func() string, press func()) core.Node {
	colors := ColorsOf(cx)
	// Slop ends at the 20 point line the button is in, so the button itself is as high as a finger needs, over the title.
	return base.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { press() }, HitSlop: core.Edges{Left: 4, Right: 6},
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 5, Height: core.Pt(Target), Margin: core.Edges{Top: 23 - Target, Bottom: -3}, Padding: core.Edges{Bottom: 3}, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: pressed(cx),
		Children: []core.Node{Label(text, TypeScope.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Faint, 1), core.View{Style: core.Style{Height: core.Pt(20), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(lucide.ChevronDown, 14, colors.Faint)}}}}
}

// HostName is the name of the computer the app shows.
func HostName(app *state.AppState) string {
	id := app.ActiveHostID.Get()
	for _, h := range app.Hosts.Get() {
		if h.ID == id && h.Name != "" {
			return h.Name
		}
	}
	return id
}

// HostScope names the computer the page shows and opens the list of paired ones.
func HostScope(cx *core.Scope, app *state.AppState) core.Node {
	return ScopeButton(cx, "home-host", func() string { return locales.HomeHost(cx) + ", " + HostName(app) }, func() string { return HostName(app) }, func() { app.Shell.HostsOpen.Set(true) })
}

// HeaderText is a header's text button.
func HeaderText(cx *core.Scope, id string, text func() string, press func()) core.Node {
	return base.Button{TestID: id, LabelFunc: text, OnPress: func(core.PressEvent) { press() }, Style: core.Style{MinHeight: core.Pt(Target), Padding: core.Symmetric(0, 10), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: pressed(cx),
		Children: []core.Node{Label(text, TypeButton.Merge(core.Style{FontWeight: ui.Medium}), ColorsOf(cx).Muted, 1)}}
}

// PageHeader is the header of a page opened from another: back, its title and at most one action.
func PageHeader(cx *core.Scope, title func() string, back func(), trailing core.Node) core.Node {
	colors := ColorsOf(cx)
	kids := []core.Node{
		IconButton{TestID: "btn-mobile-back", Icon: lucide.ChevronLeft, Size: 26, Label: func() string { return locales.ShellBack(cx) }, Tint: colors.Text, OnPress: back},
		core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, Style: TypeNavTitle.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), StyleFunc: theme.Colored(colors.Text)},
	}
	if trailing != nil {
		kids = append(kids, trailing)
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(52), Padding: core.Edges{Left: 4, Right: 6}, FlexShrink: core.NoShrink}, Children: kids}
}

// Column scrolls a page's list, at most MaxWidth wide in the middle of a wider screen.
func Column(id string, children ...core.Node) core.Scroll {
	return core.Scroll{TestID: id, Style: Fill, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(MaxWidth), AlignSelf: core.AlignCenter, Padding: core.Edges{Bottom: 24}}, Children: children},
	}}
}

// AllClear stands in for a list of what waits when nothing does.
func AllClear(cx *core.Scope, id string) core.Node {
	colors := ColorsOf(cx)
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(52), Padding: core.Symmetric(0, Inset)}, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(avatarSize), AlignItems: core.AlignCenter}, Children: []core.Node{theme.Icon(lucide.CircleCheck, 22, colors.Up)}},
		Label(func() string { return locales.PhoneAllClear(cx) }, TypeBody.Merge(core.Style{FlexShrink: core.Shrink(1)}), colors.Muted, 2),
	}}
}

// Online reports whether the host answers (tracked). Everything that sends is disabled while it does not.
func Online(app *state.AppState) bool { return app.ConnStatus.Get() == "connected" }

// OfflineBar says over the tab bar that the host does not answer, and what it showed last stays readable.
func OfflineBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ColorsOf(cx)
	return core.Show{When: func() bool { return !Online(app) }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "phone-offline", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11, MinHeight: core.Pt(52), Padding: core.Edges{Left: Inset, Right: 8}, Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
		}, Children: []core.Node{
			theme.Icon(lucide.WifiOff, 19, colors.Muted),
			Label(func() string {
				if app.ActiveHostNeedsPairing() {
					return locales.PhonePairNeeded(cx, HostName(app))
				}
				return locales.PhoneOffline(cx, HostName(app))
			}, TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Muted, 1),
			core.Show{When: func() bool { return app.ConnStatus.Get() == "connecting" }, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.Symmetric(0, 8)}, Children: []core.Node{ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted}}}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: app.ActiveHostNeedsPairing, Then: func(cx *core.Scope) core.Node {
					return TextAction(cx, "phone-pair-again", func() string { return locales.PhonePairAgain(cx) }, app.OpenAddHost)
				}, Else: func(cx *core.Scope) core.Node { return reconnect(cx, app) }}
			}},
		}}
	}}
}

// reconnect dials the current host again.
func reconnect(cx *core.Scope, app *state.AppState) core.Node {
	return TextAction(cx, "phone-reconnect", func() string { return locales.PhoneReconnect(cx) }, func() {
		id := app.ActiveHostID.GetUntracked()
		for _, h := range app.Hosts.GetUntracked() {
			if h.ID == id {
				go app.ConnectHost(h)
				return
			}
		}
	})
}

// Unreached stands in for a page's content when there is none because its computer does not answer, with what brings it back when waiting is not enough. It stays empty until the first attempt has failed, which an ordinary start never sees.
func Unreached(cx *core.Scope, app *state.AppState) core.Node {
	failed := core.NewSignal(cx, false)
	cx.Effect(func() {
		if status := app.ConnStatus.Get(); status != "connecting" {
			failed.Set(status != "connected")
		}
	})
	return core.Show{When: failed.Get, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "phone-unreached", Children: []core.Node{EmptyList(cx, lucide.MonitorOff, func() string {
			if help := app.ConnHelp.Get(); help != "" {
				return help
			}
			return locales.PhoneUnreached(cx, HostName(app))
		})}}
	}}
}
