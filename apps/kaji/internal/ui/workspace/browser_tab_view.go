package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/browserauto"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// What a page without a background of its own is drawn on, as in a browser: white, or nearly black for a page in the dark scheme, whose text is light.
const (
	pageCanvas     core.Color = 0xffffffff
	pageCanvasDark core.Color = 0x1e1e1eff
)

type browserTabLayerHooks struct {
	visible   func() bool
	onMessage func(string)
	onLoad    func()
}

// browserTabLayer is one tab's web view, stacked over the pane's area and hidden unless it is the shown tab. It registers its web view with the app's browser host so session commands reach the tab while it is in the background.
func browserTabLayer(cx *core.Scope, app *state.AppState, id string, hooks browserTabLayerHooks) core.Node {
	colors := ui.ColorsOf(cx)
	br := app.Browser
	ref := &core.Ref{}
	cx.Cleanup(br.AttachWebView(id, ref))
	tab := func() state.BrowserTab {
		for _, t := range br.Tabs.Get() {
			if t.ID == id {
				return t
			}
		}
		return state.BrowserTab{}
	}
	webView := func(cx *core.Scope, mobile bool) core.Node {
		cx.Cleanup(func() { br.EndDownloads(id) })
		// A web view with no choice of place saves into the app's own folder.
		var place func(core.WebDownloadRequest, func(string))
		if br.PlacesDownloads() {
			place = func(req core.WebDownloadRequest, decide func(string)) { decide(br.DownloadPath(id, req)) }
		}
		return core.WebView{
			TestID:                          "browser-webview-" + id,
			DataStore:                       core.Untracked(cx, tab).Profile,
			Ref:                             ref,
			Mobile:                          mobile,
			MessageOrigins:                  []string{"*"},
			OnMessage:                       hooks.onMessage,
			InjectedJavaScriptBeforeContent: browserauto.RuntimeScript,
			SourceFunc: func() core.WebSource {
				return core.WebSource{Src: tab().SourceURL}
			},
			OnLoad: func(nav core.WebNavigation) {
				br.NoteLoad(id, nav)
				hooks.onLoad()
			},
			OnNavigationStateChange: func(nav core.WebNavigation) { br.NoteNavigation(id, nav) },
			OnOpenWindow:            func(req core.WebWindowRequest) { br.OpenWindow(id, req) },
			OnDownloadStart:         place,
			OnDownload:              func(d core.WebDownload) { br.NoteDownload(id, d) },
			StyleFunc: func() core.Style {
				canvas := pageCanvas
				if br.Console.Get()[id].Dark {
					canvas = pageCanvasDark
				}
				t := tab()
				if t.ViewportW > 0 && t.ViewportH > 0 {
					return core.Style{Background: canvas, Width: core.Pt(core.Points(t.ViewportW)), Height: core.Pt(core.Points(t.ViewportH)), FlexShrink: core.NoShrink}
				}
				return core.Style{Background: canvas, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}
			},
		}
	}
	return core.View{
		Style: core.Style{
			Position: core.Absolute,
			Top:      core.Pt(0),
			Left:     core.Pt(0),
			Right:    core.Pt(0),
			Bottom:   core.Pt(0),
			Overflow: core.Hidden,
		},
		StyleFunc: func() core.Style {
			if hooks.visible() {
				return core.Style{ZIndex: 1, Visibility: core.VisibilityVisible, Background: colors.Inset()}
			}
			return core.Style{Visibility: core.VisibilityHidden}
		},
		Children: []core.Node{
			core.Show{When: func() bool { return !tab().Away }, Then: func(*core.Scope) core.Node {
				// A web view takes its profile only when it is made.
				return core.Each(func() []string { return []string{tab().Profile} }, func(profile string) string { return profile }, func(*core.Scope, func() string, func() int) core.Node {
					return core.Show{
						When: app.BrowserMobileMode.Get,
						Then: func(cx *core.Scope) core.Node { return webView(cx, true) },
						Else: func(cx *core.Scope) core.Node { return webView(cx, false) },
					}
				})
			}},
		},
	}
}
