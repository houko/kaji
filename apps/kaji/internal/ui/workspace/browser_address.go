package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// addressBar is the address over the pages. It follows the shown page until the person types in it, and then keeps what they typed until they send it, press Escape or leave.
type addressBar struct {
	text   *core.Signal[string]
	edited *core.Signal[bool]
	// page is the address of the shown page, untracked.
	page func() string
	// open goes to an address.
	open func(url string)
	// recent are the pages to offer for what the person typed, "" before they did (tracked).
	recent func(query string) []state.RecentPage
	forget func(state.RecentPage)
	// listed shows the recent pages, and chosen is the one the arrow keys are on, -1 for none.
	listed *core.Signal[bool]
	chosen *core.Signal[int]
	width  *core.Signal[core.Points]
	// touch makes the recent pages tall enough for a finger.
	touch bool
	// tab is the tab whose address was shown last.
	tab string
	// focused and hovered say whether the person is at the bar. Some systems take the focus off the field before a press on "Go" or on a recent page is heard, so the mouse resting there counts as well.
	focused, hovered, overList bool
}

func newAddressBar(cx *core.Scope, first string, page func() string) *addressBar {
	return &addressBar{text: core.NewSignal(cx, first), edited: core.NewSignal(cx, false), listed: core.NewSignal(cx, false), chosen: core.NewSignal(cx, -1), width: core.NewSignal(cx, core.Points(0)), page: page}
}

// typed is what the person made of the address.
func (a *addressBar) typed(text string) {
	a.edited.Set(true)
	a.text.Set(text)
	a.chosen.Set(-1)
	a.listed.Set(true)
}

// submit goes to the recent page the arrow keys are on, else to what was typed.
func (a *addressBar) submit(text string) {
	if pages, at := a.pages(), a.chosen.GetUntracked(); a.listed.GetUntracked() && at >= 0 && at < len(pages) {
		text = pages[at].URL
	}
	a.shut()
	a.open(text)
}

// sent shows the address the shown tab goes to.
func (a *addressBar) sent(url string) {
	a.edited.Set(false)
	a.text.Set(url)
}

// follow shows the address of tab's page, which loaded, moved on or came to the front, unless the person is typing over it.
func (a *addressBar) follow(tab, url string) {
	if tab == a.tab && a.edited.GetUntracked() {
		return
	}
	if tab != a.tab {
		a.shut()
	}
	a.tab = tab
	a.sent(url)
}

// leave goes back to the page's address once the person is no longer at the bar. A tab without a page has none, and keeps what was typed.
func (a *addressBar) leave() {
	if a.focused || a.hovered || a.overList {
		return
	}
	a.shut()
	if !a.edited.GetUntracked() {
		return
	}
	a.edited.Set(false)
	if url := a.page(); url != "" {
		a.text.Set(url)
	}
}

// around holds the field and what sends it.
func (a *addressBar) around(style core.Style, children ...core.Node) core.Node {
	bar := &core.Ref{}
	return core.View{
		Ref:      bar,
		Style:    style,
		OnLayout: func(b core.Bounds) { a.width.Set(b.Size.Width) },
		OnFocusIn: func() {
			if !a.focused {
				a.focused = true
				a.listed.Set(true)
			}
		},
		OnFocusOut:   func() { a.focused = false; a.leave() },
		OnMouseEnter: func(core.MouseEvent) { a.hovered = true },
		OnMouseLeave: func(core.MouseEvent) { a.hovered = false; a.leave() },
		Children: append(children,
			core.Show{When: func() bool { return a.edited.Get() || a.listed.Get() }, Then: func(cx *core.Scope) core.Node {
				cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: bar}, func() { a.shut(); a.sent(a.page()) })
				return nil
			}},
			core.Show{When: func() bool { return a.listed.Get() && len(a.pages()) > 0 }, Then: func(cx *core.Scope) core.Node { return a.list(cx, bar) }},
		),
	}
}
