package workspace

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// browserPane embeds NSGo's native core.WebView with navigation chrome,
// mobile layout emulation toggle, MCP browser automation bridge, and localhost preview links.
func browserPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	webRef := &core.Ref{}
	urlInput := core.NewSignal(cx, app.BrowserURL.GetUntracked())

	navigate := func(raw string) {
		u := strings.TrimSpace(raw)
		if u == "" {
			return
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			u = "http://" + u
		}
		urlInput.Set(u)
		app.BrowserURL.Set(u)
	}

	// Execute incoming MCP browser automation commands directly on the live NSGo WebView.
	cx.Effect(func() {
		cmd := app.ActiveBrowserCmd.Get()
		if cmd == nil {
			return
		}
		cx.Untrack(func() {
			app.ActiveBrowserCmd.Set(nil)
			reply := func(ok bool, res, errMsg string) {
				cl := app.Client()
				if cl == nil {
					return
				}
				go func() {
					rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					_ = cl.SendBrowserResult(rctx, protocol.BrowserCommandResult{
						ID:     cmd.ID,
						OK:     ok,
						Result: res,
						URL:    app.BrowserURL.GetUntracked(),
						Error:  errMsg,
					})
				}()
			}
			switch cmd.Action {
			case "navigate":
				navigate(cmd.URL)
				webRef.Load(core.WebSrc(app.BrowserURL.GetUntracked()))
				reply(true, app.BrowserURL.GetUntracked(), "")
			case "reload":
				webRef.Reload()
				reply(true, "reloaded", "")
			case "click":
				webRef.SendInput(core.WebClick(core.Points(cmd.X), core.Points(cmd.Y)))
				reply(true, "clicked", "")
			case "type":
				webRef.SendInput(core.WebText(cmd.Text))
				reply(true, "typed", "")
			case "key":
				webRef.SendInput(core.WebKey(cmd.Key))
				reply(true, "keyed", "")
			case "evaluate":
				webRef.Evaluate(cmd.Script, func(out string, err error) {
					if err != nil {
						reply(false, "", err.Error())
						return
					}
					reply(true, out, "")
				})
			default:
				reply(false, "", "unsupported browser action: "+cmd.Action)
			}
		})
	})

	return core.View{
		TestID: "pane-browser",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Browser navigation toolbar
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
					Padding:    core.Symmetric(6, 10),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					ui.IconButton{
						Icon:      lucide.ArrowLeft,
						Size:      26,
						LabelFunc: func() string { return locales.BrowserBack(cx) },
						OnPress:   func() { webRef.GoBack() },
					},
					ui.IconButton{
						Icon:      lucide.ArrowRight,
						Size:      26,
						LabelFunc: func() string { return locales.BrowserForward(cx) },
						OnPress:   func() { webRef.GoForward() },
					},
					ui.IconButton{
						Icon:      lucide.RotateCw,
						Size:      26,
						LabelFunc: func() string { return locales.BrowserReload(cx) },
						OnPress:   func() { webRef.Reload() },
					},
					core.View{
						Style: core.Style{FlexGrow: 1},
						Children: []core.Node{
							ui.Input{
								TestID:          "browser-url-input",
								Value:           urlInput.Get,
								OnChange:        urlInput.Set,
								OnSubmit:        func(v string) { navigate(v) },
								PlaceholderFunc: func() string { return locales.BrowserUrlPlaceholder(cx) },
								LabelFunc:       func() string { return locales.PaneBrowser(cx) },
							},
						},
					},
					ui.Button{
						TestID:   "browser-go-btn",
						TextFunc: func() string { return locales.BrowserGo(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { navigate(urlInput.GetUntracked()) },
					},
					ui.IconButton{
						TestID:    "browser-mobile-toggle",
						Icon:      lucide.Smartphone,
						Size:      26,
						Selected:  app.BrowserMobileMode.Get,
						LabelFunc: func() string { return locales.BrowserMobileToggle(cx) },
						OnPress:   func() { app.BrowserMobileMode.Update(func(v bool) bool { return !v }) },
					},
				},
			},

			// Quick localhost pills from running scripts
			core.Show{
				When: func() bool {
					for _, sc := range app.WorkspaceScripts.Get() {
						if sc.Running && sc.Port > 0 {
							return true
						}
					}
					return false
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        6,
							Padding:    core.Symmetric(4, 10),
							Borders:    core.Edges{Bottom: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							core.Each(app.WorkspaceScripts.Get, func(sc protocol.ScriptStatus) string { return sc.ScriptID },
								func(cx *core.Scope, item func() protocol.ScriptStatus, _ func() int) core.Node {
									return core.Show{
										When: func() bool { return item().Running && item().Port > 0 },
										Then: func(cx *core.Scope) core.Node {
											sc := item()
											target := fmt.Sprintf("http://127.0.0.1:%d", sc.Port)
											return ui.Button{
												Text:    fmt.Sprintf("%s :%d", sc.Name, sc.Port),
												Variant: ui.ButtonOutline,
												Size:    ui.SizeSmall,
												OnPress: func() { navigate(target) },
											}
										},
									}
								}),
						},
					}
				},
			},

			// Native WebView surface
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return cx.Env().HasWebView() },
						Then: func(cx *core.Scope) core.Node {
							return core.Show{
								When: app.BrowserMobileMode.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.WebView{
										TestID: "browser-webview-mobile",
										Ref:    webRef,
										Mobile: true,
										SourceFunc: func() core.WebSource {
											return core.WebSource{Src: app.BrowserURL.Get()}
										},
										OnNavigationStateChange: func(nav core.WebNavigation) {
											if nav.URL != "" {
												urlInput.Set(nav.URL)
											}
										},
										Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.WebView{
										TestID: "browser-webview",
										Ref:    webRef,
										SourceFunc: func() core.WebSource {
											return core.WebSource{Src: app.BrowserURL.Get()}
										},
										OnNavigationStateChange: func(nav core.WebNavigation) {
											if nav.URL != "" {
												urlInput.Set(nav.URL)
											}
										},
										Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
									}
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8},
								Children: []core.Node{
									ui.Icon(lucide.Globe, 24, colors.Muted),
									ui.Text("Built-in WebView is unavailable on this target", 13, ui.Regular, colors.Muted),
								},
							}
						},
					},
				},
			},
		},
	}
}
