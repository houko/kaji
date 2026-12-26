package thread

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// phoneBrowser shows the workspace's web pages, and until one is open what runs that could be.
type phoneBrowser struct {
	*workspace.BrowserModel
	colors              phone.Colors
	menu                *core.Signal[bool]
	profiles            *workspace.BrowserProfiles
	script, instruction *core.Signal[string]
}

func phoneBrowserPage(cx *core.Scope, app *state.AppState) core.Node {
	b := &phoneBrowser{BrowserModel: workspace.NewBrowserModel(cx, app), colors: phone.ColorsOf(cx), menu: core.NewSignal(cx, false), script: core.NewSignal(cx, ""), instruction: core.NewSignal(cx, "")}
	b.profiles = workspace.NewBrowserProfiles(cx, b.BrowserModel)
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
		b.designing(cx),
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
		b.picked(cx),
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

// designing says that a tap on the page picks what it hits, and ends that.
func (b *phoneBrowser) designing(cx *core.Scope) core.Node {
	return core.Show{When: b.App.BrowserDesignMode.Get, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "browser-design-bar", Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
			phoneNotice{TestID: "browser-design-notice", Icon: lucide.Crosshair, Tint: b.colors.AccentText, Text: reviewdata.Saying(cx, locales.BrowserDesignMode), ActionID: "browser-design-end", Action: reviewdata.Saying(cx, locales.ActionClose), Run: b.ToggleDesignMode},
		}}
	}}
}

// picked is the element the user tapped, and what they want of it.
func (b *phoneBrowser) picked(cx *core.Scope) core.Node {
	app := b.App
	pick := func() state.BrowserElementPick {
		if p := app.BrowserPickedElement.Get(); p != nil {
			return *p
		}
		return state.BrowserElementPick{}
	}
	return core.Show{When: func() bool { return app.BrowserDesignMode.Get() && app.BrowserPickedElement.Get() != nil }, Then: func(cx *core.Scope) core.Node {
		send := func() {
			if app.SendDesignPickToSession(core.Untracked(cx, pick), b.instruction.GetUntracked()) {
				b.instruction.Set("")
			}
		}
		return core.View{TestID: "browser-design-card", Children: []core.Node{phoneDock(cx,
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Margin: core.Edges{Right: -12}}, Children: []core.Node{
				phone.Label(func() string { return pick().Selector }, phone.TypeMonoName.Merge(phone.Grow), b.colors.Text, 1),
				phone.IconButton{TestID: "browser-design-clear", Icon: lucide.X, Label: reviewdata.Saying(cx, locales.BrowserClearCapture), OnPress: func() { app.BrowserPickedElement.Set(nil) }},
			}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 4}, Children: []core.Node{
				phone.Field{TestID: "browser-design-instruction-input", Value: b.instruction.Get, OnChange: b.instruction.Set, Placeholder: reviewdata.Saying(cx, locales.PhThreadMessage), Multiline: true},
				phone.SendButton(cx, "btn-browser-design-send", reviewdata.Saying(cx, locales.BrowserDesignSend), func() bool { return !phone.Online(app) }, send),
			}},
		)}}
	}}
}

func (b *phoneBrowser) sheets(cx *core.Scope) core.Node {
	app, br := b.App, b.App.Browser
	row := func(id string, icon phone.Icon, text func(*core.Scope) string, off func() bool, press func()) core.Node {
		return closing(b.menu, phone.ActionRow{TestID: id, Icon: icon, Text: reviewdata.Saying(cx, text), Disabled: off, OnPress: press})
	}
	run := func(script string) {
		b.EvalJS(script)
		b.script.Set("")
	}
	return core.Group{
		phone.Sheet{TestID: "browser-menu", Open: b.menu.Get, OnClose: func() { b.menu.Set(false) }, Title: reviewdata.Saying(cx, locales.PaneBrowser), NoTitle: true, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
			return core.Group{
				phone.Actions(cx,
					row("browser-copy-url", lucide.Copy, locales.ExplorerCopyURL, b.Empty, func() { cx.SetClipboard(app.BrowserURL.GetUntracked()) }),
					core.Show{When: app.BrowserDesignMode.Get, Then: func(cx *core.Scope) core.Node {
						return row("btn-browser-design-pick", lucide.Crosshair, locales.BrowserDesignCaptureSample, b.Empty, b.CaptureActiveElement)
					}, Else: func(cx *core.Scope) core.Node {
						return row("btn-browser-design-mode", lucide.Crosshair, locales.BrowserDesignMode, b.Empty, b.ToggleDesignMode)
					}},
					row("browser-devtools-toggle", lucide.Terminal, b.Console.Title, b.Empty, func() { b.Console.Open.Set(true) }),
					profileRow(b.profiles, cx, b.menu),
					switchRow(cx, "browser-mobile-toggle", reviewdata.Saying(cx, locales.BrowserMobileToggle), app.BrowserMobileMode.Get, app.BrowserMobileMode.Set),
				),
				core.Show{When: func() bool { t, ok := b.ActiveTab(); return ok && t.ViewportW > 0 && t.ViewportH > 0 }, Then: func(cx *core.Scope) core.Node {
					return row("browser-viewport-reset", lucide.Minimize2, locales.BrowserViewportReset, nil, func() { br.SetViewport(core.Untracked(cx, b.ActiveID), 0, 0) })
				}},
				core.Show{When: func() bool { return len(br.WorkspaceTabs(b.WorkspaceID())) > 1 }, Then: func(cx *core.Scope) core.Node {
					return row("browser-close-tab", lucide.X, locales.ActionClose, nil, func() { br.CloseTab(core.Untracked(cx, b.ActiveID)) })
				}},
			}
		})}},
		profileSheets(b.profiles, cx),
		phone.Sheet{TestID: "browser-devtools-drawer", Open: b.Console.Open.Get, OnClose: func() { b.Console.Open.Set(false) }, Title: reviewdata.Saying(cx, locales.BrowserDevtoolsTitle), Children: []core.Node{phone.Pad(10,
			core.Show{When: func() bool { return len(b.Console.Lines()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return phone.MonoBox(cx, "browser-devtools-log", func() string { return workspace.ConsoleWords(b.Console.Lines()) })
			}},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap}, Children: []core.Node{
				phone.TextAction(cx, "browser-devtools-dom", reviewdata.Saying(cx, locales.BrowserInspectDom), func() { b.EvalJS(workspace.BrowserInspectJS) }),
				phone.TextAction(cx, "browser-devtools-links", reviewdata.Saying(cx, locales.BrowserListLinks), func() { b.EvalJS(workspace.BrowserLinksJS) }),
				phone.TextAction(cx, "browser-devtools-clear", reviewdata.Saying(cx, locales.BrowserClearLogs), b.Console.Clear),
				core.Show{When: func() bool { return len(b.Console.Errors()) > 0 }, Then: func(cx *core.Scope) core.Node {
					return phone.TextAction(cx, "browser-console-send", reviewdata.Saying(cx, locales.BrowserConsoleSendErrors), func() { b.Console.Quote(core.Untracked(cx, b.Console.Errors)) })
				}},
			}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				phone.Field{TestID: "browser-devtools-input", Exact: true, Value: b.script.Get, OnChange: b.script.Set, OnSubmit: func() { run(b.script.GetUntracked()) }, Placeholder: func() string { return "document.title" }, Mono: true},
				phone.Button{TestID: "browser-devtools-run", Text: reviewdata.Saying(cx, locales.BrowserEvalBtn), Disabled: func() bool { return strings.TrimSpace(b.script.Get()) == "" }, OnPress: func() { run(b.script.GetUntracked()) }},
			}},
		)}},
	}
}
