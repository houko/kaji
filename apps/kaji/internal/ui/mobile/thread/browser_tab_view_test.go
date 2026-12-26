//go:build !js

package thread

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBrowserTabOfAnotherComputerHasNoWebView takes the page of a tab down while the app is connected to another computer, where its requests would arrive otherwise.
func TestBrowserTabOfAnotherComputerHasNoWebView(t *testing.T) {
	var id string
	s, _ := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		id = app.Browser.OpenTab("w1", "https://example.com/", true, false).ID
		return workspace.BrowserTabLayer(cx, app, id, workspace.BrowserTabLayerHooks{Visible: func() bool { return true }, OnMessage: func(string) {}, OnLoad: func() {}})
	})
	webView := "id:browser-webview-" + id
	s.WaitUntil(3*time.Second, func() bool { return len(s.QueryMounted(webView)) == 1 })
	away := func(is bool) {
		s.Post(func() {
			s.state.Browser.Tabs.Update(func(list []state.BrowserTab) []state.BrowserTab {
				tab := list[0]
				tab.Away = is
				return []state.BrowserTab{tab}
			})
		})
		s.Settle()
	}
	away(true)
	if len(s.QueryMounted(webView)) != 0 {
		t.Fatal("the page of the other computer still runs")
	}
	away(false)
	if len(s.QueryMounted(webView)) != 1 {
		t.Fatal("the page did not come back")
	}
}

// TestAPageIsDrawnOnTheCanvasOfItsScheme covers pages that set no background: the text of a light page is black, and that of a dark one white.
func TestAPageIsDrawnOnTheCanvasOfItsScheme(t *testing.T) {
	var id string
	s, _ := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		id = app.Browser.OpenTab("w1", "https://example.com/", true, false).ID
		return workspace.BrowserTabLayer(cx, app, id, workspace.BrowserTabLayerHooks{Visible: func() bool { return true }, OnMessage: func(raw string) { app.Browser.NoteConsole(id, raw) }, OnLoad: func() {}})
	})
	webView := "id:browser-webview-" + id
	s.WaitUntil(3*time.Second, func() bool { return len(s.QueryMounted(webView)) == 1 })
	want := func(when string, canvas core.Color) {
		t.Helper()
		if got := s.QueryMounted(webView)[0].Style.Background; got != canvas {
			t.Errorf("%s the page is drawn on %08x, want %08x", when, uint32(got), uint32(canvas))
		}
	}
	say := func(message string) {
		s.Post(func() { s.state.Browser.NoteConsole(id, message) })
		s.Settle()
	}
	want("as it loads", workspace.PageCanvas)
	say(`{"type":"kaji-console","page":"a","dark":true}`)
	want("in the dark scheme", workspace.PageCanvasDark)
	say(`{"type":"kaji-console","page":"b"}`)
	want("as the next one comes,", workspace.PageCanvas)
}

// TestOpeningAPortLoadsItInTheTabThatIsThere opens a server from Scripts or from the ports of a contact, where no browser is on screen to notice the address.
func TestOpeningAPortLoadsItInTheTabThatIsThere(t *testing.T) {
	for name, before := range map[string]string{"a blank tab": "", "another server": "http://127.0.0.1:3000", "no tab": "-"} {
		t.Run(name, func(t *testing.T) {
			s, _ := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
				return core.Show{When: func() bool { return app.ActivePane.Get() == state.PaneBrowser }, Then: func(cx *core.Scope) core.Node { return phoneBrowserPage(cx, app) }}
			})
			if before != "-" {
				s.Post(func() { s.state.Browser.OpenTab("w", before, true, false) })
				s.Settle()
			}
			const page = "http://127.0.0.1:5173"
			for range 2 {
				s.Post(func() { s.state.OpenURLInBrowser(page) })
				s.Settle()
				tabs := s.state.Browser.Tabs.GetUntracked()
				if len(tabs) != 1 || tabs[0].URL != page || tabs[0].SourceURL != page {
					t.Fatalf("the tabs are %+v", tabs)
				}
				if !s.Exists("id:pane-browser") {
					t.Fatal("the browser does not show")
				}
				s.Post(func() { s.state.ActivePane.Set(state.PaneChat) })
				s.Settle()
			}
		})
	}
}

// TestDesignInstructionStaysWhileAnUploadHoldsItBack picks an element while a file is still on its way to the host, which holds back every message.
func TestDesignInstructionStaysWhileAnUploadHoldsItBack(t *testing.T) {
	s, host := startLive(t, nil, phoneBrowserPage)
	s.Post(func() {
		s.state.AttachBytes("notes.txt", "text/plain", []byte("notes"))
		s.state.BrowserDesignMode.Set(true)
		s.state.BrowserPickedElement.Set(&state.BrowserElementPick{Tag: "button", Selector: "#pay"})
	})
	const input = "id:browser-design-instruction-input"
	s.WaitFor(input, 3*time.Second)
	s.Type(input, "Make it blue")
	s.Press("id:btn-browser-design-send")
	s.Settle()
	if n := host.count(protocol.MsgSendSessionMsgReq); n != 0 {
		t.Fatalf("%d messages went out without the file", n)
	}
	if got := s.Find(input).Text; got != "Make it blue" {
		t.Fatalf("the instruction became %q", got)
	}
	s.Post(func() { s.state.Chat.CancelUpload(s.state.Chat.Uploads()[0].ID) })
	s.Settle()
	s.Press("id:btn-browser-design-send")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgSendSessionMsgReq) == 1 })
	var req protocol.SendSessionMessageRequest
	host.last(t, protocol.MsgSendSessionMsgReq, &req)
	if !strings.Contains(req.Text, "Make it blue") {
		t.Fatalf("sent %q", req.Text)
	}
}
