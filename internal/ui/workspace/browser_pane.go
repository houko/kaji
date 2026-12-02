package workspace

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

type browserTab struct {
	ID    string
	Title string
	URL   string
}

func browserTabLabel(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err == nil && u.Host != "" {
		return u.Host
	}
	if rawURL == "" {
		return "New Tab"
	}
	if len(rawURL) > 22 {
		return rawURL[:22] + "…"
	}
	return rawURL
}

// browserPane embeds NSGo's native core.WebView with multi-tab browsing, navigation chrome,
// mobile layout emulation toggle, MCP browser automation bridge, and localhost preview links.
func browserPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	webRef := &core.Ref{}
	initialURL := app.BrowserURL.GetUntracked()
	if initialURL == "" {
		initialURL = "https://paseo.sh"
	}
	tabCounter := 1
	tabs := core.NewSignalFunc(cx, []browserTab{{ID: "btab-1", Title: browserTabLabel(initialURL), URL: initialURL}}, nil)
	activeTabID := core.NewSignal(cx, "btab-1")
	urlInput := core.NewSignal(cx, initialURL)
	devToolsOpen := core.NewSignal(cx, false)
	jsInput := core.NewSignal(cx, "")
	consoleLogs := core.NewSignalFunc(cx, []string{}, nil)
	designInstruction := core.NewSignal(cx, "")

	const designModeEnableJS = `(function(){
if(window.__kajiDesignOn){return 'already-on';}
window.__kajiDesignOn=true;
var box=document.createElement('div');
box.id='__kaji_design_box';
box.style.cssText='position:fixed;pointer-events:none;z-index:2147483647;border:2px solid #6366f1;background:rgba(99,102,241,0.12);border-radius:4px;transition:all 60ms ease;';
document.documentElement.appendChild(box);
function cssPath(el){
  if(!el||el.nodeType!==1)return '';
  if(el.id)return '#'+el.id;
  var parts=[];
  while(el&&el.nodeType===1&&parts.length<5){
    var s=el.tagName.toLowerCase();
    if(el.className&&typeof el.className==='string'){
      var cls=el.className.trim().split(/\s+/).slice(0,2).join('.');
      if(cls)s+='.'+cls;
    }
    parts.unshift(s);
    el=el.parentElement;
  }
  return parts.join(' > ');
}
function snapshot(el){
  var r=el.getBoundingClientRect();
  var cs=window.getComputedStyle(el);
  return {
    type:'kaji-design-pick',
    tag:el.tagName.toLowerCase(),
    id:el.id||'',
    classes:typeof el.className==='string'?el.className:'',
    selector:cssPath(el),
    text:(el.innerText||'').trim().slice(0,180),
    html:(el.outerHTML||'').slice(0,500),
    styles:{
      display:cs.display,
      color:cs.color,
      backgroundColor:cs.backgroundColor,
      fontSize:cs.fontSize,
      fontWeight:cs.fontWeight,
      padding:cs.padding,
      borderRadius:cs.borderRadius
    },
    rect:{x:r.x,y:r.y,w:r.width,h:r.height},
    url:location.href
  };
}
window.__kajiDesignCapture=function(){
  var el=document.querySelector('h1,button,a,main,section')||document.body;
  return JSON.stringify(snapshot(el));
};
window.__kajiDesignMove=function(e){
  var el=document.elementFromPoint(e.clientX,e.clientY);
  if(!el||el.id==='__kaji_design_box')return;
  var r=el.getBoundingClientRect();
  box.style.left=r.left+'px';box.style.top=r.top+'px';box.style.width=r.width+'px';box.style.height=r.height+'px';
};
window.__kajiDesignClick=function(e){
  e.preventDefault();e.stopPropagation();
  var el=document.elementFromPoint(e.clientX,e.clientY);
  if(!el||el.id==='__kaji_design_box')return;
  var payload=JSON.stringify(snapshot(el));
  if(window.nsgo&&window.nsgo.postMessage){window.nsgo.postMessage(payload);}
};
document.addEventListener('mousemove',window.__kajiDesignMove,true);
document.addEventListener('click',window.__kajiDesignClick,true);
return 'design-mode-enabled';
})()`

	const designModeDisableJS = `(function(){
window.__kajiDesignOn=false;
if(window.__kajiDesignMove)document.removeEventListener('mousemove',window.__kajiDesignMove,true);
if(window.__kajiDesignClick)document.removeEventListener('click',window.__kajiDesignClick,true);
var b=document.getElementById('__kaji_design_box');if(b)b.remove();
return 'design-mode-disabled';
})()`

	handleWebMessage := func(raw string) {
		var envelope struct {
			Type string `json:"type"`
		}
		if json.Unmarshal([]byte(raw), &envelope) != nil || envelope.Type != "kaji-design-pick" {
			return
		}
		var pick state.BrowserElementPick
		if json.Unmarshal([]byte(raw), &pick) == nil && pick.Selector != "" {
			cx.Capture(webRef, func(png []byte, err error) {
				if err == nil && len(png) > 0 {
					pick.ScreenshotData = base64.StdEncoding.EncodeToString(png)
				}
				app.BrowserPickedElement.Set(&pick)
			})
		}
	}

	toggleDesignMode := func() {
		next := !app.BrowserDesignMode.GetUntracked()
		app.BrowserDesignMode.Set(next)
		if next {
			webRef.Evaluate(designModeEnableJS, func(_ string, _ error) {})
		} else {
			app.BrowserPickedElement.Set(nil)
			webRef.Evaluate(designModeDisableJS, func(_ string, _ error) {})
		}
	}

	captureActiveElement := func() {
		var done atomic.Bool
		fallbackPick := func() {
			if !done.CompareAndSwap(false, true) {
				return
			}
			u := app.BrowserURL.GetUntracked()
			pick := state.BrowserElementPick{
				Tag:      "section",
				Selector: "main > section.hero",
				Text:     browserTabLabel(u),
				HTML:     `<section class="hero"><h1>` + browserTabLabel(u) + `</h1></section>`,
				Styles: map[string]string{
					"display":      "flex",
					"fontSize":     "16px",
					"padding":      "24px",
					"borderRadius": "12px",
				},
				URL: u,
			}
			pick.Rect.W = 640
			pick.Rect.H = 220
			cx.Capture(webRef, func(png []byte, err error) {
				if err == nil && len(png) > 0 {
					pick.ScreenshotData = base64.StdEncoding.EncodeToString(png)
				}
				cx.Post(func() { app.BrowserPickedElement.Set(&pick) })
			})
		}
		time.AfterFunc(700*time.Millisecond, fallbackPick)
		webRef.Evaluate(`(function(){ if(window.__kajiDesignCapture){return window.__kajiDesignCapture();} return ''; })()`, func(out string, err error) {
			if err == nil && strings.Contains(out, "kaji-design-pick") {
				if done.CompareAndSwap(false, true) {
					cx.Post(func() { handleWebMessage(out) })
				}
				return
			}
			fallbackPick()
		})
	}

	appendLog := func(entry string) {
		consoleLogs.Update(func(prev []string) []string {
			next := append(append([]string(nil), prev...), entry)
			if len(next) > 60 {
				next = next[len(next)-60:]
			}
			return next
		})
	}

	evalJS := func(expr string) {
		script := strings.TrimSpace(expr)
		if script == "" {
			return
		}
		appendLog("> " + script)
		webRef.Evaluate(script, func(out string, err error) {
			if err != nil {
				appendLog("ERR: " + err.Error())
				return
			}
			if strings.TrimSpace(out) == "" {
				appendLog("undefined")
			} else {
				appendLog(out)
			}
		})
	}

	updateActiveTabURL := func(u string) {
		aid := activeTabID.GetUntracked()
		tabs.Update(func(list []browserTab) []browserTab {
			out := append([]browserTab(nil), list...)
			for i := range out {
				if out[i].ID == aid {
					out[i].URL = u
					out[i].Title = browserTabLabel(u)
					break
				}
			}
			return out
		})
	}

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
		updateActiveTabURL(u)
	}

	switchTab := func(id string) {
		for _, t := range tabs.GetUntracked() {
			if t.ID == id {
				activeTabID.Set(id)
				urlInput.Set(t.URL)
				app.BrowserURL.Set(t.URL)
				return
			}
		}
	}

	addTab := func(targetURL string) {
		tabCounter++
		if targetURL == "" {
			targetURL = "http://127.0.0.1:3000"
		}
		id := fmt.Sprintf("btab-%d", tabCounter)
		tabs.Update(func(list []browserTab) []browserTab {
			return append(append([]browserTab(nil), list...), browserTab{
				ID:    id,
				Title: browserTabLabel(targetURL),
				URL:   targetURL,
			})
		})
		switchTab(id)
	}

	closeTab := func(id string) {
		list := tabs.GetUntracked()
		if len(list) <= 1 {
			return
		}
		next := make([]browserTab, 0, len(list)-1)
		for _, t := range list {
			if t.ID != id {
				next = append(next, t)
			}
		}
		tabs.Set(next)
		if activeTabID.GetUntracked() == id && len(next) > 0 {
			switchTab(next[len(next)-1].ID)
		}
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
			// Multi-tab strip
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        4,
					Padding:    core.Symmetric(4, 8),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Scroll{
						Horizontal: true,
						Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
								Children: []core.Node{
									core.Each(tabs.Get, func(t browserTab) string { return t.ID },
										func(cx *core.Scope, item func() browserTab, _ func() int) core.Node {
											isActive := func() bool { return activeTabID.Get() == item().ID }
											return core.View{
												Style: core.Style{
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Gap:          4,
													Padding:      core.Symmetric(3, 8),
													CornerRadius: 6,
													BorderWidth:  1,
												},
												StyleFunc: func() core.Style {
													if isActive() {
														return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
													}
													return core.Style{BorderColor: colors.Line()}
												},
												Children: []core.Node{
													base.Button{
														TestID:  "browser-tab-" + item().ID,
														Label:   item().Title,
														OnPress: func(core.PressEvent) { switchTab(item().ID) },
														Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
														Children: []core.Node{
															ui.Icon(lucide.Globe, 12, colors.Muted),
															core.Text{
																ContentFunc: func() string { return item().Title },
																MaxLines:    1,
																Style:       core.Style{FontSize: 11.5},
																StyleFunc: func() core.Style {
																	if isActive() {
																		return core.Style{Color: colors.Text()}
																	}
																	return core.Style{Color: colors.Muted()}
																},
															},
														},
													},
													core.Show{
														When: func() bool { return len(tabs.Get()) > 1 },
														Then: func(cx *core.Scope) core.Node {
															return ui.IconButton{
																Icon:      lucide.X,
																Size:      16,
																LabelFunc: func() string { return locales.ActionClose(cx) },
																OnPress:   func() { closeTab(item().ID) },
															}
														},
													},
												},
											}
										}),
								},
							},
						},
					},
					ui.IconButton{
						TestID:    "browser-new-tab-btn",
						Icon:      lucide.Plus,
						Size:      22,
						LabelFunc: func() string { return locales.BrowserNewTab(cx) },
						OnPress:   func() { addTab("http://127.0.0.1:3000") },
					},
				},
			},

			// Browser navigation toolbar
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Wrap:       core.Wrap,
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
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(140)},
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
					ui.Button{
						TestID:   "btn-browser-design-mode",
						TextFunc: func() string { return locales.BrowserDesignMode(cx) },
						Icon:     lucide.Crosshair,
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						OnPress:  toggleDesignMode,
					},
					ui.IconButton{
						TestID:    "browser-mobile-toggle",
						Icon:      lucide.Smartphone,
						Size:      26,
						Selected:  app.BrowserMobileMode.Get,
						LabelFunc: func() string { return locales.BrowserMobileToggle(cx) },
						OnPress:   func() { app.BrowserMobileMode.Update(func(v bool) bool { return !v }) },
					},
					ui.IconButton{
						TestID:    "browser-devtools-toggle",
						Icon:      lucide.Terminal,
						Size:      26,
						Selected:  devToolsOpen.Get,
						LabelFunc: func() string { return locales.BrowserDevtoolsTitle(cx) },
						OnPress:   func() { devToolsOpen.Update(func(v bool) bool { return !v }) },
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

			// Orca Browser Design Mode Banner & Captured Element Inspector Card
			core.Show{
				When: app.BrowserDesignMode.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "browser-design-bar",
						Style: core.Style{
							Padding:    core.Symmetric(8, 12),
							Borders:    core.Edges{Bottom: 1},
							Gap:        8,
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Accent()}}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 8},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(1)},
										Children: []core.Node{
											ui.Icon(lucide.Crosshair, 14, colors.Accent),
											ui.Textf(func() string { return locales.BrowserDesignHint(cx) }, 12, ui.Regular, colors.Text),
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											ui.Button{
												TestID:   "btn-browser-design-pick",
												TextFunc: func() string { return locales.BrowserDesignCaptureSample(cx) },
												Icon:     lucide.Sparkles,
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress:  captureActiveElement,
											},
											ui.IconButton{
												Icon:      lucide.X,
												Size:      22,
												LabelFunc: func() string { return locales.ActionClose(cx) },
												OnPress:   toggleDesignMode,
											},
										},
									},
								},
							},
							core.Show{
								When: func() bool { return app.BrowserPickedElement.Get() != nil },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "browser-design-card",
										Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 6},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															if p := app.BrowserPickedElement.Get(); p != nil {
																return fmt.Sprintf("<%s>  %s  (%.0f×%.0f)", p.Tag, p.Selector, p.Rect.W, p.Rect.H)
															}
															return ""
														},
														MaxLines:  1,
														Style:     core.Style{FontFamily: ui.Mono, FontSize: 12, FontWeight: core.FontWeightMedium},
														StyleFunc: func() core.Style { return core.Style{Color: colors.Accent()} },
													},
													ui.IconButton{
														Icon:    lucide.X,
														Size:    20,
														Label:   "Clear capture",
														OnPress: func() { app.BrowserPickedElement.Set(nil) },
													},
												},
											},
											core.Text{
												ContentFunc: func() string {
													if p := app.BrowserPickedElement.Get(); p != nil {
														return p.HTML
													}
													return ""
												},
												MaxLines:  2,
												Style:     core.Style{FontFamily: ui.Mono, FontSize: 11},
												StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													core.View{
														Style: core.Style{FlexGrow: 1},
														Children: []core.Node{
															ui.Input{
																TestID:          "browser-design-instruction-input",
																Value:           designInstruction.Get,
																OnChange:        designInstruction.Set,
																PlaceholderFunc: func() string { return locales.BrowserDesignInstruction(cx) },
																LabelFunc:       func() string { return locales.BrowserDesignMode(cx) },
															},
														},
													},
													ui.Button{
														TestID:   "btn-browser-design-send",
														TextFunc: func() string { return locales.BrowserDesignSend(cx) },
														Icon:     lucide.Send,
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														OnPress: func() {
															if p := app.BrowserPickedElement.GetUntracked(); p != nil {
																app.SendDesignPickToAgent(*p, designInstruction.GetUntracked())
																designInstruction.Set("")
															}
														},
													},
												},
											},
										},
									}
								},
							},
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
										TestID:         "browser-webview-mobile",
										Ref:            webRef,
										Mobile:         true,
										MessageOrigins: []string{"*"},
										OnMessage:      handleWebMessage,
										SourceFunc: func() core.WebSource {
											return core.WebSource{Src: app.BrowserURL.Get()}
										},
										OnLoad: func(_ core.WebNavigation) {
											if app.BrowserDesignMode.GetUntracked() {
												webRef.Evaluate(designModeEnableJS, func(_ string, _ error) {})
											}
										},
										OnNavigationStateChange: func(nav core.WebNavigation) {
											if nav.URL != "" {
												urlInput.Set(nav.URL)
												updateActiveTabURL(nav.URL)
											}
										},
										Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.WebView{
										TestID:         "browser-webview",
										Ref:            webRef,
										MessageOrigins: []string{"*"},
										OnMessage:      handleWebMessage,
										SourceFunc: func() core.WebSource {
											return core.WebSource{Src: app.BrowserURL.Get()}
										},
										OnLoad: func(_ core.WebNavigation) {
											if app.BrowserDesignMode.GetUntracked() {
												webRef.Evaluate(designModeEnableJS, func(_ string, _ error) {})
											}
										},
										OnNavigationStateChange: func(nav core.WebNavigation) {
											if nav.URL != "" {
												urlInput.Set(nav.URL)
												updateActiveTabURL(nav.URL)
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

			// Built-in DevTools Console & DOM Inspector drawer
			core.Show{
				When: devToolsOpen.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "browser-devtools-drawer",
						Style: core.Style{
							Height:     core.Pt(210),
							Borders:    core.Edges{Top: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Background:   colors.Inset(),
								BorderColors: core.EdgeColors{Top: colors.Line()},
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Padding:        core.Symmetric(5, 10),
									Borders:        core.Edges{Bottom: 1},
									Gap:            6,
									FlexShrink:     core.NoShrink,
								},
								StyleFunc: func() core.Style {
									return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											ui.Icon(lucide.Terminal, 13, colors.Accent),
											ui.Text(locales.BrowserDevtoolsTitle(cx), 11.5, ui.Semibold, colors.Text),
											ui.Button{
												TextFunc: func() string { return locales.BrowserInspectDom(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress: func() {
													evalJS(`JSON.stringify({title: document.title, url: location.href, elements: document.querySelectorAll('*').length, headings: Array.from(document.querySelectorAll('h1,h2')).slice(0,5).map(e=>e.textContent.trim())})`)
												},
											},
											ui.Button{
												TextFunc: func() string { return locales.BrowserListLinks(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress: func() {
													evalJS(`JSON.stringify(Array.from(document.querySelectorAll('a[href]')).slice(0,10).map(a=>({text:a.textContent.trim().slice(0,40),href:a.href})))`)
												},
											},
										},
									},
									ui.Button{
										TextFunc: func() string { return locales.BrowserClearLogs(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  func() { consoleLogs.Set(nil) },
									},
								},
							},
							core.Scroll{
								Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Symmetric(6, 10)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 3},
										Children: []core.Node{
											core.Show{
												When: func() bool { return len(consoleLogs.Get()) == 0 },
												Then: func(cx *core.Scope) core.Node {
													return ui.Text(locales.BrowserDevtoolsHint(cx), 11.5, ui.Regular, colors.Muted)
												},
											},
											core.Each(consoleLogs.Get, func(s string) string { return s },
												func(cx *core.Scope, item func() string, _ func() int) core.Node {
													return core.Text{
														ContentFunc: item,
														Style:       core.Style{FontSize: 11.5, FontFamily: core.FontMonospace},
														StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
													}
												}),
										},
									},
								},
							},
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        6,
									Padding:    core.Symmetric(5, 10),
									Borders:    core.Edges{Top: 1},
									FlexShrink: core.NoShrink,
								},
								StyleFunc: func() core.Style {
									return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{FlexGrow: 1},
										Children: []core.Node{
											ui.Input{
												TestID:      "browser-devtools-input",
												Value:       jsInput.Get,
												OnChange:    jsInput.Set,
												OnSubmit:    func(v string) { evalJS(v); jsInput.Set("") },
												Placeholder: "document.title",
												LabelFunc:   func() string { return locales.BrowserDevtoolsTitle(cx) },
											},
										},
									},
									ui.Button{
										TestID:   "browser-devtools-run",
										TextFunc: func() string { return locales.BrowserEvalBtn(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											v := jsInput.GetUntracked()
											evalJS(v)
											jsInput.Set("")
										},
									},
								},
							},
						},
					}
				},
			},
		},
	}
}
