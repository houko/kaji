package reviewdata

import (
	"net/url"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// WebLinkMenu is the menu of a link in a text (textview.View.LinkMenu): for a web page the browsers it can open in, the one a press uses first, and the built-in items for the rest. The menu is made as the text renders, which must not depend on what it reads.
func WebLinkMenu(cx *core.Scope, app *state.AppState) func(string, []core.MenuItem) []core.MenuItem {
	return func(href string, items []core.MenuItem) []core.MenuItem {
		return core.Untracked(cx, func() []core.MenuItem {
			u, err := url.Parse(href)
			if err != nil || u.Scheme != "http" && u.Scheme != "https" || !cx.Env().HasWebView() || app.SelectedWorkspaceID.Get() == "" {
				return items
			}
			own := core.MenuItem{Label: locales.LinkOpenInKaji(cx), OnSelect: func() { app.OpenInBrowserTab(href) }}
			system := core.MenuItem{Label: locales.LinkOpenInSystem(cx), OnSelect: func() { cx.OpenURL(href, nil) }}
			open := []core.MenuItem{system, own}
			if app.ServedElsewhere(href) {
				open = []core.MenuItem{own, system}
			}
			// The last built-in item copies the link.
			return append(open, items[max(len(items)-1, 0):]...)
		})
	}
}
