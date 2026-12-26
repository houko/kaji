package sheets

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// ModelBrowserSheet lists the models of every provider under its name, each with the size of its context.
func ModelBrowserSheet(cx *core.Scope, app *state.AppState) core.Node {
	type group struct {
		provider, name string
		models         []formdata.ModelBrowserEntry
	}
	return phone.Sheet{TestID: "model-browser-dialog", Open: app.ModelBrowserOpen.Get, OnClose: func() { app.ModelBrowserOpen.Set(false) }, Title: func() string { return locales.ModelBrowserTitle(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		query := core.NewSignal(cx, "")
		groups := core.NewMemoFunc(cx, func() []group {
			var out []group
			entries := formdata.ModelBrowserEntries(app, query.Get())
			if marked := formdata.FavoriteEntries(app, entries); len(marked) > 0 {
				out = append(out, group{models: marked})
			}
			for _, e := range entries {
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
					phone.SectionHeader(cx, func() string {
						if g().provider == "" {
							return locales.ModelFavorites(cx)
						}
						return g().name
					}, nil),
					core.Each(func() []formdata.ModelBrowserEntry { return g().models }, func(e formdata.ModelBrowserEntry) string { return e.Key }, func(cx *core.Scope, item func() formdata.ModelBrowserEntry, _ func() int) core.Node {
						// The favorites show the same models a second time.
						prefix := "model-opt-"
						if core.Untracked(cx, g).provider == "" {
							prefix = "model-favorite-"
						}
						e := core.Untracked(cx, item)
						choice := phone.ActionRow{TestID: prefix + e.Model.ID, Text: func() string { return item().Model.Label },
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
								cx.Untrack(func() { formdata.ChooseBrowsedModel(app, item()) })
							}}
						star := phone.IconButton{TestID: prefix + "star-" + e.Model.ID, Icon: func() *core.SVG { return formdata.FavoriteStar(app, e) }, Size: 19,
							Tint: func() core.Color {
								if app.IsFavoriteModel(e.ProviderID, e.Model.ID) {
									return phone.ColorsOf(cx).AccentText()
								}
								return phone.ColorsOf(cx).Faint()
							},
							Label: func() string { return formdata.FavoriteLabel(cx, app, e) + ", " + e.Model.Label },
							OnPress: func() {
								cx.PlayHaptic(core.HapticSelection)
								app.ToggleFavoriteModel(e.ProviderID, e.Model.ID)
							}}
						return core.Group{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: []core.Node{
							core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0)}, Children: []core.Node{choice}}, star,
						}}, phone.Hairline(cx, phone.Inset)}
					}),
				}}
			}),
		)
	})}}
}
