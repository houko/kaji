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

// TestThePageLeavesATypedAddressAlone has pages load under an address the person has not sent yet.
func TestThePageLeavesATypedAddressAlone(t *testing.T) {
	const (
		field = "id:browser-url-input"
		first = "https://example.com/"
		moved = "https://example.com/orders"
		typed = "https://example.org/typed"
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
				id = s.Browser.OpenTab("w", first, true, false).ID
				return page(cx, s)
			}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Locale: "en"}))
			app.Settle()
			shows := func(when, want string) {
				t.Helper()
				app.Settle()
				if got := app.Find(field).Text; got != want {
					t.Fatalf("%s the address is %q, want %q", when, got, want)
				}
			}
			load := func(url string) {
				app.Post(func() {
					s.Browser.NoteNavigation(id, core.WebNavigation{URL: url, Loading: true})
					s.Browser.NoteLoad(id, core.WebNavigation{URL: url, Title: "Orders"})
				})
			}
			write := func() {
				app.Focus(field)
				app.Clear(field)
				app.Type(field, typed)
			}

			load(moved)
			shows("after a page loaded", moved)

			write()
			load(first)
			shows("while a page loads under it", typed)
			app.Key("escape")
			shows("after Escape", first)

			write()
			load(moved)
			app.Key("tab")
			if name == "desktop" {
				shows("with the focus on Go", typed)
				app.Key("tab")
			}
			shows("once the field is left", moved)

			write()
			if name == "desktop" {
				app.Press("id:browser-go-btn")
			} else {
				app.Submit(field)
			}
			shows("once it is sent", typed)
			app.Post(func() {
				if tab, _ := s.Browser.Tab(id); tab.URL != typed {
					t.Errorf("the tab goes to %q", tab.URL)
				}
			})
			load(moved)
			shows("after the page sent it elsewhere", moved)

			write()
			app.Post(func() { s.Browser.OpenTab("w", first, true, false) })
			shows("with another tab in front", first)
		})
	}
}
