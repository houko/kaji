package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// pages are the recent pages under the address (tracked). An address nobody has changed is not a query.
func (a *addressBar) pages() []state.RecentPage {
	if a.recent == nil {
		return nil
	}
	if !a.edited.Get() {
		return a.recent("")
	}
	return a.recent(a.Text.Get())
}

// shut takes the recent pages away until the person comes back to the field or types on.
func (a *addressBar) shut() {
	a.listed.Set(false)
	a.chosen.Set(-1)
	// The mouse does not leave a list that goes.
	a.overList = false
}

// list is the recent pages under the bar. The field keeps the focus, and the arrow keys move through them.
func (a *addressBar) list(cx *core.Scope, bar *core.Ref) core.Node {
	colors := ui.ColorsOf(cx)
	pages := core.NewMemoFunc(cx, a.pages, nil).Get
	step := func(by int) func() {
		return func() {
			n := len(core.Untracked(cx, pages)) + 1
			a.chosen.Set((a.chosen.GetUntracked()+1+by+n)%n - 1)
		}
	}
	keys := core.KeyOptions{When: core.KeyAlways, FocusWithin: bar, Repeat: true}
	cx.OnKeyWith("down", keys, step(1))
	cx.OnKeyWith("up", keys, step(-1))
	forget := func(p state.RecentPage) {
		a.forget(p)
		a.chosen.Set(-1)
		if len(core.Untracked(cx, a.pages)) == 0 {
			a.overList = false
		}
	}
	cx.OnKeyWith("shift+delete", keys, func() {
		if list, at := core.Untracked(cx, pages), a.chosen.GetUntracked(); at >= 0 && at < len(list) {
			forget(list[at])
		}
	})
	height := core.Points(30)
	if a.Touch {
		height = 48
	}
	return core.Overlay{
		Anchor: bar, Placement: core.PlaceBottom, Align: core.AlignStart, Offset: 6, Margin: 8,
		OnPressOutside: func(core.Point) { a.shut() },
		OnMouseEnter:   func(core.MouseEvent) { a.overList = true },
		OnMouseLeave:   func(core.MouseEvent) { a.overList = false; a.leave() },
		StyleFunc: func() core.Style {
			return ui.FinOf(cx).Menu().Over(core.Style{Padding: core.All(4), Width: core.Pt(max(260, a.width.Get())), CornerRadius: ui.RadiusCard, BorderWidth: 1, Color: colors.Text()})
		},
		Children: []core.Node{core.View{TestID: "browser-recent", Role: core.RoleListbox, LabelFunc: func() string { return locales.BrowserRecentPages(cx) }, Children: []core.Node{
			core.Each(pages, func(p state.RecentPage) string { return p.URL }, func(cx *core.Scope, page func() state.RecentPage, index func() int) core.Node {
				over := core.NewSignal(cx, false)
				on := func() bool { return a.chosen.Get() == index() }
				return core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, CornerRadius: 6},
					StyleFunc: func() core.Style {
						if on() || over.Get() {
							return core.Style{Background: colors.Hover()}
						}
						return core.Style{}
					},
					OnMouseEnter: func(core.MouseEvent) { over.Set(true) },
					OnMouseLeave: func(core.MouseEvent) { over.Set(false) },
					Children: []core.Node{
						core.View{
							TestID: "browser-recent-page", Role: core.RoleOption, NoFocus: true, Selected: on,
							LabelFunc: func() string { return page().Name() + " " + page().Address() },
							Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(height), MinWidth: core.Pt(0), FlexGrow: 1, FlexShrink: core.Shrink(1), Padding: core.Symmetric(0, 8)},
							OnPress: func(core.PressEvent) {
								url := core.Untracked(cx, page).URL
								a.shut()
								a.open(url)
								if a.Touch {
									cx.DismissKeyboard()
								}
							},
							Children: []core.Node{
								theme.Icon(lucide.Globe, 12, colors.Muted),
								core.Text{ContentFunc: func() string { return page().Name() }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
								core.Text{ContentFunc: func() string { return page().Address() }, MaxLines: 1, Style: core.Style{FontSize: 11.5, FlexShrink: core.Shrink(2), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
							},
						},
						motion.Button{
							TestID: "browser-recent-forget", NoFocus: true,
							LabelFunc: func() string { return locales.BrowserForgetPage(cx) },
							OnPress:   func(core.PressEvent) { forget(core.Untracked(cx, page)) },
							Style:     core.Style{Width: core.Pt(height), Height: core.Pt(height), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
							StyleFunc: func() core.Style {
								if a.Touch || on() || over.Get() {
									return core.Style{Opacity: core.Alpha(1)}
								}
								return core.Style{Opacity: core.Alpha(0)}
							},
							Children: []core.Node{theme.Icon(lucide.X, 12, colors.Muted)},
						},
					},
				}
			}),
		}}},
	}
}
