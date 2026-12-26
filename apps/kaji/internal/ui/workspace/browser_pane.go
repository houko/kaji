package workspace

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// browserInspectJS sums up the page's document, and browserLinksJS lists its first links.
	browserInspectJS = `JSON.stringify({title: document.title, url: location.href, elements: document.querySelectorAll('*').length, headings: Array.from(document.querySelectorAll('h1,h2')).slice(0,5).map(e=>e.textContent.trim())})`
	browserLinksJS   = `JSON.stringify(Array.from(document.querySelectorAll('a[href]')).slice(0,10).map(a=>({text:a.textContent.trim().slice(0,40),href:a.href})))`
)

// browserModel is the browser of the selected workspace without its look: its tabs, their address, design mode and the console.
type browserModel struct {
	app       *state.AppState
	bar       *addressBar
	console   *browserConsole
	wsID      func() string
	activeID  func() string
	activeTab func() (state.BrowserTab, bool)
	// activeRef is the shown tab's web view (untracked); nil until it mounts.
	activeRef func() *core.Ref
	navigate  func(raw string)
	addTab    func(url string)
	evalJS    func(expr string)
	// empty reports a shown tab nobody has opened a page in.
	empty                func() bool
	toggleDesignMode     func()
	captureActiveElement func()
	handleWebMessage     func(id, raw string)
	// selected reports that text is selected in the shown page, and quote adds it to the message.
	selected func() bool
	quote    func()
	// loaded turns design mode on in the page tab id has loaded.
	loaded func(id string)
}

func newBrowserModel(cx *core.Scope, app *state.AppState) *browserModel {
	br := app.Browser
	wsID := func() string { return app.SelectedWorkspaceID.Get() }
	activeID := func() string { return br.ActiveTabID(wsID()) }
	activeTab := func() (state.BrowserTab, bool) {
		id := activeID()
		for _, t := range br.Tabs.Get() {
			if t.ID == id {
				return t, true
			}
		}
		return state.BrowserTab{}, false
	}
	// activeRef is the shown tab's web view (untracked); nil until it mounts.
	activeRef := func() *core.Ref {
		return br.WebViewRef(core.Untracked(cx, activeID))
	}
	evalActive := func(script string, done func(string, error)) {
		if ref := activeRef(); ref != nil {
			ref.Evaluate(script, done)
			return
		}
		done("", errors.New("no browser tab is shown"))
	}
	pageURL := func() string {
		if t, ok := activeTab(); ok && t.URL != "about:blank" {
			return t.URL
		}
		return ""
	}
	bar := newAddressBar(cx, app.BrowserURL.GetUntracked(), func() string { return core.Untracked(cx, pageURL) })
	console := newBrowserConsole(cx, app, activeID)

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

	handleWebMessage := func(id, raw string) {
		if br.NoteConsole(id, raw) {
			return
		}
		var envelope struct {
			Type string `json:"type"`
		}
		if json.Unmarshal([]byte(raw), &envelope) != nil || envelope.Type != "kaji-design-pick" {
			return
		}
		var pick state.BrowserElementPick
		if json.Unmarshal([]byte(raw), &pick) == nil && pick.Selector != "" {
			pick.URL = br.PageURL(core.Untracked(cx, activeID), pick.URL)
			cx.Capture(activeRef(), func(png []byte, err error) {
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
			evalActive(designModeEnableJS, func(_ string, _ error) {})
		} else {
			app.BrowserPickedElement.Set(nil)
			evalActive(designModeDisableJS, func(_ string, _ error) {})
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
				Text:     state.BrowserURLLabel(u),
				HTML:     `<section class="hero"><h1>` + state.BrowserURLLabel(u) + `</h1></section>`,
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
			cx.Capture(activeRef(), func(png []byte, err error) {
				if err == nil && len(png) > 0 {
					pick.ScreenshotData = base64.StdEncoding.EncodeToString(png)
				}
				cx.Post(func() { app.BrowserPickedElement.Set(&pick) })
			})
		}
		// The timer fires on its own goroutine, and fallbackPick reads the active tab's signals.
		time.AfterFunc(700*time.Millisecond, func() { cx.Post(fallbackPick) })
		evalActive(`(function(){ if(window.__kajiDesignCapture){return window.__kajiDesignCapture();} return ''; })()`, func(out string, err error) {
			// Evaluate answers with the result as JSON, and the capture returns its message already stringified: the message is the JSON string's value.
			var msg string
			if err == nil && json.Unmarshal([]byte(out), &msg) == nil && strings.Contains(msg, "kaji-design-pick") {
				if done.CompareAndSwap(false, true) {
					cx.Post(func() { handleWebMessage(core.Untracked(cx, activeID), msg) })
				}
				return
			}
			fallbackPick()
		})
	}

	evalJS := func(expr string) {
		script := strings.TrimSpace(expr)
		if script == "" {
			return
		}
		console.add("", "> "+script)
		evalActive(script, func(out string, err error) {
			if err != nil {
				console.add("error", "ERR: "+err.Error())
				return
			}
			if strings.TrimSpace(out) == "" {
				console.add("", "undefined")
			} else {
				console.add("", out)
			}
		})
	}

	// lastURL is the app-wide BrowserURL the pane last applied, so a change from elsewhere (Open in Browser, legacy navigate) loads in the shown tab.
	lastURL := app.BrowserURL.GetUntracked()

	navigate := func(raw string) {
		u := strings.TrimSpace(raw)
		if u == "" {
			return
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			u = "http://" + u
		}
		bar.sent(u)
		lastURL = u
		app.BrowserURL.Set(u)
		if id := core.Untracked(cx, activeID); id != "" {
			br.Navigate(id, u)
		}
	}

	bar.open = navigate
	bar.recent = func(query string) []state.RecentPage {
		t, _ := activeTab()
		return br.RecentPages(t.Profile, query, t.URL)
	}
	bar.forget = br.ForgetPage

	addTab := func(targetURL string) {
		if ws := app.SelectedWorkspaceID.GetUntracked(); ws != "" {
			// A tab beside one of a profile is most likely about the same account.
			profile := ""
			if t, ok := br.Tab(br.Active.GetUntracked()[ws]); ok && !t.BySession {
				profile = t.Profile
			}
			br.OpenTabIn(profile, ws, targetURL, true, false)
		}
	}

	// Every workspace shows at least one tab, once its browser is looked at: the pages of others may only be waiting under another pane.
	cx.Effect(func() {
		ws := wsID()
		if ws == "" || app.ActivePane.Get() != state.PaneBrowser && app.SplitPane.Get() != state.PaneBrowser {
			return
		}
		cx.Untrack(func() {
			if len(br.WorkspaceTabs(ws)) == 0 {
				initial := app.BrowserURL.GetUntracked()
				br.OpenTab(ws, initial, true, false)
			}
		})
	})

	// The address bar follows the shown tab.
	cx.Effect(func() {
		if t, ok := activeTab(); ok {
			u := pageURL()
			cx.Untrack(func() { bar.follow(t.ID, u) })
		}
	})

	cx.Effect(func() {
		u := app.BrowserURL.Get()
		cx.Untrack(func() {
			if u == "" || u == lastURL {
				return
			}
			lastURL = u
			// OpenURLInBrowser has loaded it already.
			if t, ok := activeTab(); ok && t.URL != u {
				br.Navigate(t.ID, u)
			}
		})
	})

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
				url := app.BrowserURL.GetUntracked()
				go func() {
					rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					_ = cl.SendBrowserResult(rctx, protocol.BrowserCommandResult{
						ID:     cmd.ID,
						OK:     ok,
						Result: res,
						URL:    url,
						Error:  errMsg,
					})
				}()
			}
			webRef := activeRef()
			if webRef == nil {
				reply(false, "", "no browser tab is shown")
				return
			}
			switch cmd.Action {
			case "navigate":
				navigate(cmd.URL)
				reply(true, app.BrowserURL.GetUntracked(), "")
			case "reload":
				app.Browser.Reload(core.Untracked(cx, activeID))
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

	empty := func() bool {
		t, ok := activeTab()
		return ok && t.SourceURL == "" && (t.URL == "" || t.URL == "about:blank") && !t.BySession
	}
	return &browserModel{
		app: app, bar: bar, console: console, wsID: wsID, activeID: activeID, activeTab: activeTab, activeRef: activeRef,
		navigate: navigate, addTab: addTab, evalJS: evalJS, toggleDesignMode: toggleDesignMode, captureActiveElement: captureActiveElement, handleWebMessage: handleWebMessage,
		empty:    empty,
		selected: func() bool { return !empty() && br.Console.Get()[activeID()].Selected },
		quote:    func() { br.QuoteSelection(core.Untracked(cx, activeID)) },
		loaded: func(id string) {
			if app.BrowserDesignMode.GetUntracked() && core.Untracked(cx, activeID) == id {
				evalActive(designModeEnableJS, func(_ string, _ error) {})
			}
		},
	}
}

// stack is every tab's page.
func (b *browserModel) stack(cx *core.Scope) core.Node {
	app, br := b.app, b.app.Browser
	empty, wsID, activeID := b.empty, b.wsID, b.activeID
	// The tabs that are awake keep a live web view, so that sessions can drive background tabs; only the workspace's shown tab is visible.
	return core.View{
		TestID: "browser-tab-stack",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Overflow: core.Hidden},
		Children: []core.Node{
			core.Each(br.Tabs.Get, func(t state.BrowserTab) string { return t.ID },
				func(cx *core.Scope, item func() state.BrowserTab, _ func() int) core.Node {
					return browserTabLayer(cx, app, core.Untracked(cx, item).ID, browserTabLayerHooks{
						visible:   func() bool { return !empty() && item().WorkspaceID == wsID() && activeID() == item().ID },
						onMessage: func(raw string) { b.handleWebMessage(core.Untracked(cx, item).ID, raw) },
						onLoad:    func() { b.loaded(item().ID) },
					})
				}),
		},
	}
}

// browserPane embeds NSGo's native core.WebView with multi-tab browsing, navigation chrome,
// mobile layout emulation toggle, MCP browser automation bridge, and localhost preview links.
func browserPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	br, b := app.Browser, newBrowserModel(cx, app)
	bar, console := b.bar, b.console
	wsID, activeID, activeTab, activeRef, empty := b.wsID, b.activeID, b.activeTab, b.activeRef, b.empty
	navigate, addTab, evalJS, toggleDesignMode, captureActiveElement := b.navigate, b.addTab, b.evalJS, b.toggleDesignMode, b.captureActiveElement
	devToolsOpen := console.open
	profiles := newBrowserProfiles(cx, b)
	jsInput := core.NewSignal(cx, "")
	designInstruction := core.NewSignal(cx, "")

	tab := core.NewMemo(cx, activeID)
	landing := func() bool {
		return empty() && !app.BrowserDesignMode.Get() && !devToolsOpen.Get() && len(br.WorkspaceTabs(wsID())) == 1
	}
	field := &core.Ref{}
	cx.Cleanup(br.OnEditAddress(func() {
		field.Focus()
		field.SetSelection(0, core.UTF16Len(bar.text.GetUntracked()))
	}))
	address := func() core.Node {
		return motion.Input{Ref: field, TestID: "browser-url-input", Value: bar.text.Get, OnChange: bar.typed, OnSubmit: bar.submit, PlaceholderFunc: func() string { return locales.BrowserUrlPlaceholder(cx) }, LabelFunc: func() string { return locales.PaneBrowser(cx) }}
	}
	goButton := func(variant ui.ButtonVariant) core.Node {
		return motion.Action{TestID: "browser-go-btn", TextFunc: func() string { return locales.BrowserGo(cx) }, Variant: variant, Size: ui.SizeSmall, OnPress: func() { bar.submit(bar.text.GetUntracked()) }}
	}

	return core.View{
		TestID: "pane-browser",
		Style:  core.Style{Animated: motion.Swap(cx, func() { tab.Get() }), FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Show{When: func() bool { return !landing() }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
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
											core.Each(func() []state.BrowserTab { return br.WorkspaceTabs(wsID()) }, func(t state.BrowserTab) string { return t.ID },
												func(cx *core.Scope, item func() state.BrowserTab, _ func() int) core.Node {
													isActive := func() bool { return activeID() == item().ID }
													tabIcon := lucide.Globe
													if core.Untracked(cx, item).BySession {
														tabIcon = lucide.Bot
													}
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
															motion.Button{
																TestID: fmt.Sprintf("browser-tab-%d", core.Untracked(cx, item).Seq),
																LabelFunc: func() string {
																	label := item().Label()
																	if item().Profile != "" {
																		label += " · " + br.ProfileName(item().Profile)
																	}
																	if item().BySession {
																		label += " · " + locales.BrowserSessionTab(cx)
																	}
																	return label
																},
																OnPress: func(core.PressEvent) { br.Activate(item().WorkspaceID, item().ID) },
																Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
																Children: []core.Node{
																	theme.Icon(tabIcon, 12, colors.Muted),
																	core.Text{
																		ContentFunc: func() string { return item().Label() },
																		MaxLines:    1,
																		Style:       core.Style{FontSize: 11.5, MaxWidth: core.Pt(180)},
																		StyleFunc: func() core.Style {
																			if isActive() {
																				return core.Style{Color: colors.Text()}
																			}
																			return core.Style{Color: colors.Muted()}
																		},
																	},
																	core.Show{When: func() bool { return item().Profile != "" }, Then: func(*core.Scope) core.Node {
																		return core.Text{ContentFunc: func() string { return br.ProfileName(item().Profile) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontWeight: ui.Medium, MaxWidth: core.Pt(100)}, StyleFunc: theme.Colored(colors.Accent)}
																	}},
																},
															},
															core.Show{
																When: func() bool { return len(br.WorkspaceTabs(wsID())) > 1 },
																Then: func(cx *core.Scope) core.Node {
																	return motion.IconButton{
																		Icon:      lucide.X,
																		Size:      16,
																		LabelFunc: func() string { return locales.ActionClose(cx) },
																		OnPress:   func() { br.CloseTab(item().ID) },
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
							motion.IconButton{
								TestID:    "browser-new-tab-btn",
								Icon:      lucide.Plus,
								Size:      22,
								LabelFunc: func() string { return locales.BrowserNewTab(cx) },
								OnPress:   func() { addTab("") },
							},
						},
					},

					// Browser navigation toolbar
					core.View{TestID: "browser-navigation",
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
							motion.IconButton{
								Icon:      lucide.ArrowLeft,
								Size:      26,
								LabelFunc: func() string { return locales.BrowserBack(cx) },
								OnPress: func() {
									if ref := activeRef(); ref != nil {
										ref.GoBack()
									}
								},
							},
							motion.IconButton{
								Icon:      lucide.ArrowRight,
								Size:      26,
								LabelFunc: func() string { return locales.BrowserForward(cx) },
								OnPress: func() {
									if ref := activeRef(); ref != nil {
										ref.GoForward()
									}
								},
							},
							motion.IconButton{
								Icon:      lucide.RotateCw,
								Size:      26,
								LabelFunc: func() string { return locales.BrowserReload(cx) },
								OnPress: func() {
									br.Reload(core.Untracked(cx, activeID))
								},
							},
							bar.around(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(190)},
								core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{address()}},
								goButton(ui.ButtonSecondary),
							),
							core.Show{When: b.selected, Then: func(cx *core.Scope) core.Node {
								return motion.Action{TestID: "btn-browser-quote", TextFunc: func() string { return locales.ComposerQuote(cx) }, Icon: lucide.TextQuote, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: b.quote}
							}},
							motion.Action{
								TestID:   "btn-browser-design-mode",
								TextFunc: func() string { return locales.BrowserDesignMode(cx) },
								Icon:     lucide.Crosshair,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  toggleDesignMode,
							},
							core.Show{
								When: func() bool {
									t, ok := activeTab()
									return ok && t.ViewportW > 0 && t.ViewportH > 0
								},
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID: "browser-viewport-reset",
										TextFunc: func() string {
											t, _ := activeTab()
											return fmt.Sprintf("%d × %d", t.ViewportW, t.ViewportH)
										},
										LabelFunc: func() string { return locales.BrowserViewportReset(cx) },
										Icon:      lucide.Minimize2,
										Variant:   ui.ButtonOutline,
										Size:      ui.SizeSmall,
										OnPress: func() {
											if t, ok := activeTab(); ok {
												br.SetViewport(t.ID, 0, 0)
											}
										},
									}
								},
							},
							profiles.menu(cx, false),
							motion.IconButton{
								TestID:    "browser-mobile-toggle",
								Icon:      lucide.Smartphone,
								Size:      26,
								Selected:  app.BrowserMobileMode.Get,
								LabelFunc: func() string { return locales.BrowserMobileToggle(cx) },
								OnPress:   func() { app.BrowserMobileMode.Update(func(v bool) bool { return !v }) },
							},
							motion.IconButton{
								TestID:    "browser-devtools-toggle",
								Icon:      lucide.Terminal,
								Size:      26,
								Selected:  devToolsOpen.Get,
								LabelFunc: func() string { return console.title(cx) },
								OnPress:   func() { devToolsOpen.Update(func(v bool) bool { return !v }) },
							},
							core.Show{When: func() bool { return console.errorCount() > 0 }, Then: func(cx *core.Scope) core.Node {
								return core.View{TestID: "browser-console-errors", Style: core.Style{Margin: core.Edges{Left: -4}}, Children: []core.Node{
									theme.Textf(func() string { return strconv.Itoa(console.errorCount()) }, 11, ui.Semibold, colors.Danger),
								}}
							}},
						},
					},
				}
			}},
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
							core.EachFunc(app.WorkspaceScripts.Get, func(sc protocol.ScriptStatus) string { return sc.ScriptID }, equalScriptStatus,
								func(cx *core.Scope, item func() protocol.ScriptStatus, _ func() int) core.Node {
									return core.Show{
										When: func() bool { return item().Running && item().Port > 0 },
										Then: func(cx *core.Scope) core.Node {
											sc := item()
											target := fmt.Sprintf("http://127.0.0.1:%d", sc.Port)
											return motion.Action{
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
											theme.Icon(lucide.Crosshair, 14, colors.Accent),
											theme.Textf(func() string { return locales.BrowserDesignHint(cx) }, 12, ui.Regular, colors.Text),
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											motion.Action{
												TestID:   "btn-browser-design-pick",
												TextFunc: func() string { return locales.BrowserDesignCaptureSample(cx) },
												Icon:     lucide.Sparkles,
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress:  captureActiveElement,
											},
											motion.IconButton{
												Icon:      lucide.X,
												Size:      22,
												LabelFunc: func() string { return locales.ActionClose(cx) },
												OnPress:   toggleDesignMode,
											},
										},
									},
								},
							},
							motion.Reveal{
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
													motion.IconButton{
														Icon:      lucide.X,
														Size:      20,
														LabelFunc: func() string { return locales.BrowserClearCapture(cx) },
														OnPress:   func() { app.BrowserPickedElement.Set(nil) },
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
															motion.Input{
																TestID:          "browser-design-instruction-input",
																Value:           designInstruction.Get,
																OnChange:        designInstruction.Set,
																PlaceholderFunc: func() string { return locales.BrowserDesignInstruction(cx) },
																LabelFunc:       func() string { return locales.BrowserDesignMode(cx) },
															},
														},
													},
													motion.Action{
														TestID:   "btn-browser-design-send",
														TextFunc: func() string { return locales.BrowserDesignSend(cx) },
														Icon:     lucide.Send,
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														OnPress: func() {
															if p := app.BrowserPickedElement.GetUntracked(); p != nil && app.SendDesignPickToSession(*p, designInstruction.GetUntracked()) {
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

			// Only an explicit address or a running service starts a page load.
			core.Show{When: empty, Then: func(cx *core.Scope) core.Node {
				return core.Scroll{TestID: "browser-compass", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 18, Padding: core.All(20)}, StyleFunc: func() core.Style { return core.Style{MinHeight: core.Pt(min(656, cx.Env().Window().Height*.7))} }, Children: []core.Node{
						motion.Dial(cx, "pane-browser"),
						theme.Textf(func() string { return locales.PaneBrowser(cx) }, 24, ui.Semibold, colors.Accent),
						core.Show{When: landing, Then: func(cx *core.Scope) core.Node {
							t, _ := activeTab()
							return core.View{Style: core.Style{Gap: 18, Width: core.Pct(100), MaxWidth: core.Pt(540)}, Children: []core.Node{
								core.View{TestID: fmt.Sprintf("browser-tab-%d", t.Seq), Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(10, 16), Gap: 12, CornerRadius: 28, BorderWidth: 1, BorderColor: motion.Gilt()}, StyleFunc: theme.Filled(colors.Inset), Children: []core.Node{
									motion.Crest(lucide.Compass, 32, nil),
									bar.around(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, FlexGrow: 1, MinWidth: core.Pt(0)},
										core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{address()}},
										goButton(ui.ButtonPrimary),
									),
								}},
								core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, Wrap: core.Wrap, Gap: 10}, Children: []core.Node{
									motion.Action{TestID: "browser-new-tab-btn", Icon: lucide.Plus, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.BrowserNewTab(cx) }, OnPress: func() { addTab("") }},
									motion.Action{TestID: "btn-browser-design-mode", Icon: lucide.Crosshair, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.BrowserDesignMode(cx) }, OnPress: toggleDesignMode},
									profiles.menu(cx, true),
									motion.IconButton{TestID: "browser-devtools-toggle", Icon: lucide.Terminal, Size: 30, LabelFunc: func() string { return locales.BrowserDevtoolsTitle(cx) }, OnPress: func() { devToolsOpen.Set(true) }},
								}},
							}}
						}},
					}},
				}}
			}},
			// Native WebView surface
			core.View{StyleFunc: func() core.Style {
				if empty() {
					// Behind the start page, hidden but full size: the background tabs a session drives keep a real viewport, where a collapsed surface would give their pages no height, so no element of theirs could ever be hit and every click or fill would wait for one until it timed out.
					return core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Overflow: core.Hidden, Visibility: core.VisibilityHidden}
				}
				return core.Style{FlexGrow: 1}
			},
				Style: core.Style{MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return cx.Env().HasWebView() },
						Then: func(cx *core.Scope) core.Node {
							return b.stack(cx)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8},
								Children: []core.Node{
									theme.Icon(lucide.Globe, 24, colors.Muted),
									theme.Textf(func() string { return locales.BrowserWebViewUnavailable(cx) }, 13, ui.Regular, colors.Muted),
								},
							}
						},
					},
				},
			},

			browserDownloads(cx, app),
			profiles.dialogs(cx),

			// Built-in DevTools Console & DOM Inspector drawer
			motion.Reveal{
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
											theme.Icon(lucide.Terminal, 13, colors.Accent),
											theme.Text(locales.BrowserDevtoolsTitle(cx), 11.5, ui.Semibold, colors.Text),
											motion.Action{
												TextFunc: func() string { return locales.BrowserInspectDom(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress: func() {
													evalJS(browserInspectJS)
												},
											},
											motion.Action{
												TextFunc: func() string { return locales.BrowserListLinks(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress: func() {
													evalJS(browserLinksJS)
												},
											},
										},
									},
									core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
										core.Show{When: func() bool { return len(console.errors()) > 0 }, Then: func(cx *core.Scope) core.Node {
											return motion.Action{TestID: "browser-console-send", Icon: lucide.TextQuote, TextFunc: func() string { return locales.BrowserConsoleSendErrors(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { console.quote(core.Untracked(cx, console.errors)) }}
										}},
										motion.Action{
											TextFunc: func() string { return locales.BrowserClearLogs(cx) },
											Variant:  ui.ButtonGhost,
											Size:     ui.SizeSmall,
											OnPress:  console.clear,
										},
									}},
								},
							},
							console.list(cx),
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
											motion.Input{
												TestID:      "browser-devtools-input",
												Value:       jsInput.Get,
												OnChange:    jsInput.Set,
												OnSubmit:    func(v string) { evalJS(v); jsInput.Set("") },
												Placeholder: "document.title",
												LabelFunc:   func() string { return locales.BrowserDevtoolsTitle(cx) },
											},
										},
									},
									motion.Action{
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
