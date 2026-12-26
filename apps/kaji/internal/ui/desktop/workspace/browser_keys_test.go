//go:build !js && !android

package workspace

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTheBrowserTakesTheKeysOfABrowser goes to the address by its key and types another one over it, and finds the title of a page on its tab.
func TestTheBrowserTakesTheKeysOfABrowser(t *testing.T) {
	const field = "id:browser-url-input"
	var s *state.AppState
	var id string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.Projects.Set([]protocol.Project{{ID: "p", Name: "orders"}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "p", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.SelectedWorkspaceID.Set("w")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneBrowser)
		id = s.Browser.OpenTab("w", "http://localhost:3000/", true, false).ID
		return core.Group{shortcuts.Bindings(s, func(action string) bool {
			a, ok := state.ShortcutActionByID(action)
			return ok && a.Run != nil && a.Run(s)
		}), BrowserPane(cx, s)}
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Locale: "en", HasWebView: true}))
	app.Settle()
	app.Find("id:browser-tab-1 >> text:localhost:3000")
	app.Post(func() {
		s.Browser.NoteLoad(id, core.WebNavigation{URL: "http://localhost:3000/", Title: "Open orders"})
	})
	app.Settle()
	app.Find("id:browser-tab-1 >> text:Open orders")

	app.Key("mod+l")
	app.Settle()
	if v := app.Find(field); !v.Focused {
		t.Fatal("the address has not got the keyboard")
	}
	app.Key("mod+r")
	app.Settle()
	if did := app.FindMounted("id:browser-webview-" + id).WebCommands; !slices.ContainsFunc(did, func(c nsgotest.WebCommand) bool { return c.Command == nsgotest.WebReload }) {
		t.Fatalf("the page was asked for %v", did)
	}

	app.Post(func() { s.ActivePane.Set(state.PaneChat) })
	app.Settle()
	app.Post(func() {
		for _, action := range []string{"browser.address", "browser.reload"} {
			if a, _ := state.ShortcutActionByID(action); a.Live(s) {
				t.Errorf("%s is live without the browser", action)
			}
		}
	})
}
