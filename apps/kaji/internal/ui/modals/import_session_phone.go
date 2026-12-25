package modals

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// importSessionSheet goes on with a session that was started outside of Kaji. The page under it stays until one was chosen.
func importSessionSheet(cx *core.Scope, app *state.AppState) core.Node {
	// chosen is the session being imported, "" for none.
	chosen, refreshing := core.NewSignal(cx, ""), core.NewSignal(cx, false)
	key := func(s protocol.ProviderSessionSummary) string { return s.Provider + ":" + s.ProviderSessionID }
	title := func() string { return locales.PhWorkImport(cx) }
	return phone.Sheet{TestID: "import-session-dialog", Open: app.ImportSessionOpen.Get, OnClose: func() { app.ImportSessionOpen.Set(false) }, Title: title, NoTitle: true, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		filter := core.NewSignal(cx, "")
		// The host lists them provider by provider; sort once when ProviderSessions changes rather than on every keystroke.
		sortedSessions := core.NewMemoFunc(cx, func() []protocol.ProviderSessionSummary {
			list := slices.Clone(app.ProviderSessions.Get())
			slices.SortStableFunc(list, func(a, b protocol.ProviderSessionSummary) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
			return list
		}, nil)
		sessions := core.NewMemoFunc(cx, func() []protocol.ProviderSessionSummary {
			all := sortedSessions.Get()
			q := strings.ToLower(strings.TrimSpace(filter.Get()))
			if q == "" {
				return all
			}
			var out []protocol.ProviderSessionSummary
			for _, s := range all {
				if containsFoldLower(s.Title, q) || containsFoldLower(s.Provider, q) || containsFoldLower(s.Cwd, q) {
					out = append(out, s)
				}
			}
			return out
		}, nil).Get
		return core.Group{
			sheetHeading(cx, title, core.Show{When: refreshing.Get, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Width: core.Pt(phone.Target), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted}}}
			}, Else: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "import-session-refresh", Icon: lucide.RefreshCw, Size: 20, Label: func() string { return locales.ExplorerRefresh(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() {
					refreshing.Set(true)
					app.RefreshAllThen(func() { refreshing.Set(false) })
				}}
			}}),
			searchBody(cx, "",
				phone.FilterField(cx, "import-session-filter", filter.Get, filter.Set, func() string { return locales.SidebarSearch(cx) }, func() { filter.Set("") }),
				core.Show{When: func() bool { return len(sessions()) == 0 }, Then: func(cx *core.Scope) core.Node {
					return searchLine(cx, func() bool { return refreshing.Get() && len(app.ProviderSessions.Get()) == 0 }, func() string {
						if len(app.ProviderSessions.Get()) > 0 {
							return locales.TerminalFindNoMatches(cx)
						}
						return locales.SessionsEmpty(cx)
					})
				}},
				core.Each(sessions, key, func(cx *core.Scope, item func() protocol.ProviderSessionSummary, _ func() int) core.Node {
					id, provider := key(item()), item().Provider
					folder := func() string { return path.Base(strings.ReplaceAll(item().Cwd, `\`, "/")) }
					detail := func() string {
						name := provider
						if p := app.ProviderByID(provider); p != nil {
							name = cmp.Or(p.Label, provider)
						}
						return name + " · " + folder()
					}
					return searchRow{TestID: "import-session-" + id,
						Mark:     theme.ProviderMark{Provider: provider, Extends: app.ProviderExtends(provider), Size: 20},
						Title:    func() string { return cmp.Or(strings.Join(strings.Fields(item().Title), " "), folder()) },
						Aside:    func() string { return searchDate(cx, item().UpdatedAt) },
						Lines:    []core.Node{phone.Label(detail, phone.TypeBody, colors.Faint, 1)},
						Detail:   detail,
						Busy:     func() bool { return chosen.Get() == id },
						Disabled: func() bool { return chosen.Get() != "" || !phone.Online(app) },
						OnPress: func() {
							chosen.Set(id)
							importProviderSession(app, core.Untracked(cx, item), func() { chosen.Set("") })
						}}
				}),
			),
		}
	})}}
}

// sheetHeading is a sheet's title with one action at its end, for a sheet with NoTitle.
func sheetHeading(cx *core.Scope, title func() string, action core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 4}}, Children: []core.Node{
		core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, Style: phone.TypeName.Merge(phone.Grow), StyleFunc: theme.Colored(phone.ColorsOf(cx).Text)},
		action,
	}}
}
