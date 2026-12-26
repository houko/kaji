//go:build !js && !android

package thread

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	deskworkspace "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTheAddressOffersRecentPages picks a page with the keys and with a press, and forgets one.
func TestTheAddressOffersRecentPages(t *testing.T) {
	const (
		field  = "id:browser-url-input"
		row    = "id:browser-recent-page"
		here   = "https://example.com/"
		orders = "http://localhost:3000/orders"
		docs   = "https://example.org/docs"
	)
	for name, page := range map[string]func(*core.Scope, *state.AppState) core.Node{"desktop": deskworkspace.BrowserPane, "phone": phoneBrowserPage} {
		t.Run(name, func(t *testing.T) {
			var s *state.AppState
			var id string
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
				s.Projects.Set([]protocol.Project{{ID: "p", Name: "orders"}})
				s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "p", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
				s.SelectedWorkspaceID.Set("w")
				s.ActivePane.Set(state.PaneBrowser)
				id = s.Browser.OpenTab("w", here, true, false).ID
				return page(cx, s)
			}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Locale: "en"}))
			app.Post(func() {
				for _, p := range [][2]string{{docs, "Docs"}, {orders, "Orders"}, {here, "Example"}} {
					s.Browser.NoteLoad(id, core.WebNavigation{URL: p[0], Title: p[1]})
				}
			})
			rows := func(when string, want int) {
				t.Helper()
				app.Settle()
				if got := len(app.QueryMounted(row)); got != want {
					t.Fatalf("%s %d pages are offered, want %d", when, got, want)
				}
			}
			goes := func(when, want string) {
				t.Helper()
				app.Settle()
				if got := app.Find(field).Text; got != want {
					t.Fatalf("%s the address is %q, want %q", when, got, want)
				}
				app.Post(func() {
					if tab, _ := s.Browser.Tab(id); tab.URL != want {
						t.Errorf("%s the tab goes to %q, want %q", when, tab.URL, want)
					}
				})
				rows(when, 0)
			}
			write := func(text string) {
				app.Focus(field)
				app.Clear(field)
				app.Type(field, text)
			}

			rows("before the person is at the address", 0)
			app.Focus(field)
			rows("at the address", 2)
			app.Key("escape")
			rows("after Escape", 0)

			write("ord")
			rows("for a word", 1)
			app.Key("down")
			app.Submit(field)
			goes("with the page chosen by a key", orders)

			write("example")
			rows("for both", 2)
			app.Key("up")
			app.Key("up")
			app.Key("up")
			app.Submit(field)
			goes("with no page chosen", "http://example")

			write("docs")
			app.Press(row)
			goes("with a page pressed", docs)

			write("docs.example")
			rows("for an address nobody was at", 0)
			write("ord")
			app.Press("id:browser-recent-forget")
			rows("once it is forgotten", 0)
		})
	}
}
