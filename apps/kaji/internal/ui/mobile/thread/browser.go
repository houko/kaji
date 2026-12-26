package thread

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// phoneBrowser shows the workspace's web pages, and until one is open what runs that could be. It is for looking at what the sessions built: the profiles, the developer tools and picking an element belong to the desktop.
type phoneBrowser struct {
	*workspace.BrowserModel
	menu *core.Signal[bool]
}

func phoneBrowserPage(cx *core.Scope, app *state.AppState) core.Node {
	b := &phoneBrowser{BrowserModel: workspace.NewBrowserModel(cx, app), menu: core.NewSignal(cx, false)}
	b.Bar.Touch = true
	br := app.Browser
	cx.Effect(func() {
		if phone.Online(app) {
			cx.Untrack(app.RefreshListeningPorts)
		}
	})
	return core.View{TestID: "pane-browser", Style: phone.Fill, Children: []core.Node{
		toolHeader(cx, app, state.PaneBrowser,
			phone.IconButton{TestID: "browser-new-tab-btn", Icon: lucide.Plus, Label: reviewdata.Saying(cx, locales.BrowserNewTab), OnPress: func() { b.AddTab("") }},
			phone.IconButton{TestID: "browser-more", Icon: lucide.Ellipsis, Label: reviewdata.Saying(cx, locales.WorkspaceHeaderMore), OnPress: func() { b.menu.Set(true) }},
		),
		phone.OfflineBar(cx, app),
		core.Show{When: func() bool { return len(br.WorkspaceTabs(b.WorkspaceID())) > 1 }, Then: func(cx *core.Scope) core.Node {
			return phoneStrip(cx, "browser-tabs", core.Each(func() []state.BrowserTab { return br.WorkspaceTabs(b.WorkspaceID()) }, func(t state.BrowserTab) string { return t.ID }, func(cx *core.Scope, t func() state.BrowserTab, _ func() int) core.Node {
				tab := core.Untracked(cx, t)
				return stripTab{TestID: fmt.Sprintf("browser-tab-%d", tab.Seq), Text: func() string { return reviewdata.NonEmpty(t().Label(), locales.BrowserNewTab(cx)) }, Label: func() string {
					label := t().Label()
					if t().Profile != "" {
						label += " · " + br.ProfileName(t().Profile)
					}
					if t().BySession {
						label += " · " + locales.BrowserSessionTab(cx)
					}
					return label
				}, On: func() bool { return b.ActiveID() == tab.ID }, OnPress: func() { br.Activate(tab.WorkspaceID, tab.ID) }}
			}), nil)
		}},
		b.address(cx),
		core.View{Style: phone.Fill, Children: []core.Node{
			// The pages stay behind the start page, hidden but in their full size, as a session may drive a tab that nobody looks at.
			core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}, StyleFunc: func() core.Style {
				if b.Empty() {
					return core.Style{Visibility: core.VisibilityHidden}
				}
				return core.Style{}
			}, Children: []core.Node{core.Show{When: func() bool { return cx.Env().HasWebView() }, Then: b.Stack, Else: func(cx *core.Scope) core.Node {
				return phone.EmptyList(cx, lucide.Globe, reviewdata.Saying(cx, locales.BrowserWebViewUnavailable))
			}}}},
			core.Show{When: b.Empty, Then: b.start},
			core.Show{When: b.Selected, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(8), Right: core.Pt(8)}, Children: []core.Node{
					phone.Button{TestID: "btn-browser-quote", Icon: lucide.TextQuote, Text: reviewdata.Saying(cx, locales.ComposerQuote), OnPress: b.Quote},
				}}
			}},
		}},
		workspace.BrowserDownloads(cx, app),
		b.sheets(cx),
	}}
}

// on runs act on the page that shows.
func (b *phoneBrowser) on(act func(*core.Ref)) func() {
	return func() {
		if ref := b.ActiveRef(); ref != nil {
			act(ref)
		}
	}
}

func (b *phoneBrowser) address(cx *core.Scope) core.Node {
	open := func() bool { return !b.Empty() }
	step := func(icon phone.Icon, label func(*core.Scope) string, id string, act func()) core.Node {
		return core.Show{When: open, Then: func(cx *core.Scope) core.Node {
			return phone.IconButton{TestID: id, Icon: icon, Label: reviewdata.Saying(cx, label), OnPress: act}
		}}
	}
	return core.View{TestID: "browser-navigation", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink, MinHeight: core.Pt(56)}, StyleFunc: func() core.Style {
		// The icons' targets reach past the margin they stand on.
		if open() {
			return core.Style{Padding: core.Symmetric(6, 4)}
		}
		return core.Style{Padding: core.Symmetric(6, phone.Inset)}
	}, Children: []core.Node{
		step(lucide.ArrowLeft, locales.BrowserBack, "browser-back", b.on(func(r *core.Ref) { r.GoBack() })),
		step(lucide.ArrowRight, locales.BrowserForward, "browser-forward", b.on(func(r *core.Ref) { r.GoForward() })),
		b.Bar.Around(core.Style{Direction: core.Row, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			phone.Field{TestID: "browser-url-input", Exact: true, Keyboard: core.KeyboardURL, Value: b.Bar.Text.Get, OnChange: b.Bar.Typed, OnSubmit: func() { b.Bar.Submit(b.Bar.Text.GetUntracked()); cx.DismissKeyboard() }, Placeholder: func() string { return "localhost:3000" }},
		),
		step(lucide.RotateCw, locales.BrowserReload, "browser-reload", func() { b.App.Browser.Reload(core.Untracked(cx, b.ActiveID)) }),
	}}
}

// served is a server the workspace runs.
type served struct {
	name string
	port int
	url  string
}

// start lists what could be opened: the scripts' services first, then whatever else listens on the computer.
func (b *phoneBrowser) start(cx *core.Scope) core.Node {
	app := b.App
	servers := core.NewMemoFunc(cx, func() []served {
		var out []served
		known := map[int]bool{}
		for _, sc := range app.WorkspaceScripts.Get() {
			if sc.Running && sc.Port > 0 && !known[sc.Port] {
				known[sc.Port] = true
				out = append(out, served{sc.Name, sc.Port, fmt.Sprintf("http://127.0.0.1:%d", sc.Port)})
			}
		}
		for _, p := range app.ListeningPorts.Get() {
			if !known[p.Port] {
				known[p.Port] = true
				out = append(out, served{p.Process, p.Port, p.URL})
			}
		}
		return out
	}, nil).Get
	return core.Show{When: func() bool { return len(servers()) == 0 }, Then: func(cx *core.Scope) core.Node {
		return phone.EmptyList(cx, lucide.Globe, reviewdata.Saying(cx, locales.ExplorerPortsEmpty))
	}, Else: func(cx *core.Scope) core.Node {
		return phone.Column("browser-ports", phone.SectionHeader(cx, reviewdata.Saying(cx, locales.ExplorerPorts), nil),
			core.Each(servers, func(s served) string { return fmt.Sprint(s.port) }, func(cx *core.Scope, s func() served, _ func() int) core.Node {
				return core.Group{phone.ActionRow{TestID: fmt.Sprintf("browser-port-%d", core.Untracked(cx, s).port), Icon: lucide.Globe, Text: func() string { return s().name }, Value: func() string { return fmt.Sprintf(":%d", s().port) }, ValueMono: true, OnPress: func() { b.Navigate(core.Untracked(cx, s).url) }}, phone.Hairline(cx, 50)}
			}))
	}}
}

func (b *phoneBrowser) sheets(cx *core.Scope) core.Node {
	app, br := b.App, b.App.Browser
	row := func(id string, icon phone.Icon, text func(*core.Scope) string, off func() bool, press func()) core.Node {
		return closing(b.menu, phone.ActionRow{TestID: id, Icon: icon, Text: reviewdata.Saying(cx, text), Disabled: off, OnPress: press})
	}
	return phone.Sheet{TestID: "browser-menu", Open: b.menu.Get, OnClose: func() { b.menu.Set(false) }, Title: reviewdata.Saying(cx, locales.PaneBrowser), NoTitle: true, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		return core.Group{
			phone.Actions(cx, row("browser-copy-url", lucide.Copy, locales.ExplorerCopyURL, b.Empty, func() { cx.SetClipboard(app.BrowserURL.GetUntracked()) })),
			core.Show{When: func() bool { t, ok := b.ActiveTab(); return ok && t.ViewportW > 0 && t.ViewportH > 0 }, Then: func(cx *core.Scope) core.Node {
				return row("browser-viewport-reset", lucide.Minimize2, locales.BrowserViewportReset, nil, func() { br.SetViewport(core.Untracked(cx, b.ActiveID), 0, 0) })
			}},
			core.Show{When: func() bool { return len(br.WorkspaceTabs(b.WorkspaceID())) > 1 }, Then: func(cx *core.Scope) core.Node {
				return row("browser-close-tab", lucide.X, locales.ActionClose, nil, func() { br.CloseTab(core.Untracked(cx, b.ActiveID)) })
			}},
		}
	})}}
}
