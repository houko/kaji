package workspace

import "github.com/nsgo-dev/nsgo/core"

// addressBar is the address over the pages. It follows the shown page until the person types in it, and then keeps what they typed until they send it, press Escape or leave.
type addressBar struct {
	Text   *core.Signal[string]
	edited *core.Signal[bool]
	// page is the address of the shown page, untracked.
	page func() string
	// tab is the tab whose address was shown last.
	tab string
	// focused and hovered say whether the person is at the bar. Some systems take the focus off the field before a press on "Go" is heard, so the mouse resting on it counts as well.
	focused, hovered bool
}

func newAddressBar(cx *core.Scope, first string, page func() string) *addressBar {
	return &addressBar{Text: core.NewSignal(cx, first), edited: core.NewSignal(cx, false), page: page}
}

// typed is what the person made of the address.
func (a *addressBar) Typed(text string) {
	a.edited.Set(true)
	a.Text.Set(text)
}

// sent shows the address the shown tab goes to.
func (a *addressBar) sent(url string) {
	a.edited.Set(false)
	a.Text.Set(url)
}

// follow shows the address of tab's page, which loaded, moved on or came to the front, unless the person is typing over it.
func (a *addressBar) follow(tab, url string) {
	if tab == a.tab && a.edited.GetUntracked() {
		return
	}
	a.tab = tab
	a.sent(url)
}

// leave goes back to the page's address once the person is no longer at the bar. A tab without a page has none, and keeps what was typed.
func (a *addressBar) leave() {
	if a.focused || a.hovered || !a.edited.GetUntracked() {
		return
	}
	a.edited.Set(false)
	if url := a.page(); url != "" {
		a.Text.Set(url)
	}
}

// around holds the field and what sends it.
func (a *addressBar) Around(style core.Style, children ...core.Node) core.Node {
	bar := &core.Ref{}
	return core.View{
		Ref:          bar,
		Style:        style,
		OnFocusIn:    func() { a.focused = true },
		OnFocusOut:   func() { a.focused = false; a.leave() },
		OnMouseEnter: func(core.MouseEvent) { a.hovered = true },
		OnMouseLeave: func(core.MouseEvent) { a.hovered = false; a.leave() },
		Children: append(children, core.Show{When: a.edited.Get, Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: bar}, func() { a.sent(a.page()) })
			return nil
		}}),
	}
}
