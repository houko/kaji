package modals

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// modelBrowserSheet lists the models of every provider under its name, each with the size of its context.
func modelBrowserSheet(cx *core.Scope, app *state.AppState) core.Node {
	type group struct {
		provider, name string
		models         []modelBrowserEntry
	}
	return phone.Sheet{TestID: "model-browser-dialog", Open: app.ModelBrowserOpen.Get, OnClose: func() { app.ModelBrowserOpen.Set(false) }, Title: func() string { return locales.ModelBrowserTitle(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		query := core.NewSignal(cx, "")
		groups := core.NewMemoFunc(cx, func() []group {
			var out []group
			for _, e := range modelBrowserEntries(app, query.Get()) {
				if n := len(out); n == 0 || out[n-1].provider != e.ProviderID {
					out = append(out, group{provider: e.ProviderID, name: e.ProviderName})
				}
				out[len(out)-1].models = append(out[len(out)-1].models, e)
			}
			return out
		}, nil).Get
		return searchBody(cx, "",
			phone.FilterField(cx, "model-browser-search", query.Get, query.Set, func() string { return locales.SidebarSearch(cx) }, func() { query.Set("") }),
			core.Show{When: func() bool { return len(groups()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return searchLine(cx, func() bool { return false }, func() string { return locales.TerminalFindNoMatches(cx) })
			}},
			core.Each(groups, func(g group) string { return g.provider }, func(cx *core.Scope, g func() group, _ func() int) core.Node {
				return core.View{Children: []core.Node{
					phone.SectionHeader(cx, func() string { return g().name }, nil),
					core.Each(func() []modelBrowserEntry { return g().models }, func(e modelBrowserEntry) string { return e.Key }, func(cx *core.Scope, item func() modelBrowserEntry, _ func() int) core.Node {
						return core.Group{phone.ActionRow{TestID: "model-opt-" + item().Model.ID, Text: func() string { return item().Model.Label },
							Value: func() string {
								if n := item().Model.ContextWindowMaxTokens; n > 0 {
									return fmt.Sprintf("%dK", n/1000)
								}
								return ""
							},
							Checked: func() bool {
								return app.ComposerProvider.Get() == item().ProviderID && app.ComposerModel.Get() == item().Model.ID
							},
							OnPress: func() {
								cx.PlayHaptic(core.HapticSelection)
								cx.Untrack(func() { chooseBrowsedModel(app, item()) })
							}}, phone.Hairline(cx, phone.Inset)}
					}),
				}}
			}),
		)
	})}}
}
