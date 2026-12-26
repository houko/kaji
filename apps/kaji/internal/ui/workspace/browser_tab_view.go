package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/browserauto"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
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

// browserTabLayer is one tab's web view, stacked over the pane's area and hidden unless it is the shown tab. While the tab is awake, it registers its web view with the app's browser host, so session commands reach it in the background.
func browserTabLayer(cx *core.Scope, app *state.AppState, id string, hooks browserTabLayerHooks) core.Node {
	colors := ui.ColorsOf(cx)
	br := app.Browser
	ref := &core.Ref{}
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
			OnError:                 func(err error) { br.NoteFailure(id, err) },
			OnNavigationStateChange: func(nav core.WebNavigation) { br.NoteNavigation(id, nav) },
			OnOpenWindow:            func(req core.WebWindowRequest) { br.OpenWindow(id, req) },
			OnDownloadStart:         func(req core.WebDownloadRequest, decide func(string)) { decide(br.DownloadPath(id, req)) },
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
			core.Show{When: func() bool { return br.Awake(id) }, Then: func(cx *core.Scope) core.Node {
				cx.Cleanup(br.AttachWebView(id, ref))
				return core.Show{When: func() bool { return !tab().Away }, Then: func(*core.Scope) core.Node {
					// A web view takes its profile only when it is made.
					return core.Each(func() []string { return []string{tab().Profile} }, func(profile string) string { return profile }, func(*core.Scope, func() string, func() int) core.Node {
						return core.Show{
							When: app.BrowserMobileMode.Get,
							Then: func(cx *core.Scope) core.Node { return webView(cx, true) },
							Else: func(cx *core.Scope) core.Node { return webView(cx, false) },
						}
					})
				}}
			}},
			core.Show{When: func() bool { return tab().Failed != "" }, Then: func(cx *core.Scope) core.Node { return browserFailure(cx, app, tab) }},
		},
	}
}

// browserFailure stands over a tab's web view, which still has the page before or nothing, and says why the page could not be loaded.
func browserFailure(cx *core.Scope, app *state.AppState, tab func() state.BrowserTab) core.Node {
	colors := ui.ColorsOf(cx)
	line := func(text func() string, size core.Points, weight core.FontWeight, color func() core.Color, lines int) core.Node {
		return core.Text{ContentFunc: text, MaxLines: lines, Style: core.Style{FontSize: size, FontWeight: weight, TextAlign: core.TextAlignCenter, MaxWidth: core.Pct(100)}, StyleFunc: theme.Colored(color)}
	}
	return core.View{
		TestID:     "browser-failure",
		Selectable: true,
		Style:      core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10, Padding: core.All(24)},
		StyleFunc:  theme.Filled(colors.Surface),
		Children: []core.Node{
			theme.Icon(lucide.Unplug, 26, colors.Muted),
			line(func() string { return locales.BrowserLoadFailed(cx) }, 15, ui.Semibold, colors.Text, 0),
			line(func() string { return tab().URL }, 12.5, ui.Regular, colors.Muted, 2),
			line(func() string { return tab().Failed }, 12.5, ui.Regular, colors.Muted, 4),
			motion.Action{TestID: "browser-failure-retry", Icon: lucide.RotateCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, TextFunc: func() string { return locales.MediaRetry(cx) }, OnPress: func() { app.Browser.Reload(core.Untracked(cx, tab).ID) }},
		},
	}
}
