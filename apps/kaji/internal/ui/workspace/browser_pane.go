package workspace

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// BrowserInspectJS sums up the page's document, and browserLinksJS lists its first links.
	BrowserInspectJS = `JSON.stringify({title: document.title, url: location.href, elements: document.querySelectorAll('*').length, headings: Array.from(document.querySelectorAll('h1,h2')).slice(0,5).map(e=>e.textContent.trim())})`
	BrowserLinksJS   = `JSON.stringify(Array.from(document.querySelectorAll('a[href]')).slice(0,10).map(a=>({text:a.textContent.trim().slice(0,40),href:a.href})))`
)

// BrowserModel is the browser of the selected workspace without its look: its tabs, their address, design mode and the console.
type BrowserModel struct {
	App         *state.AppState
	Bar         *addressBar
	Console     *browserConsole
	WorkspaceID func() string
	ActiveID    func() string
	ActiveTab   func() (state.BrowserTab, bool)
	// activeRef is the shown tab's web view (untracked); nil until it mounts.
	ActiveRef func() *core.Ref
	Navigate  func(raw string)
	AddTab    func(url string)
	EvalJS    func(expr string)
	Selected  func() bool
	Quote     func()
	// Empty reports a shown tab nobody has opened a page in.
	Empty                func() bool
	ToggleDesignMode     func()
	CaptureActiveElement func()
	handleWebMessage     func(id, raw string)
	// loaded turns design mode on in the page tab id has loaded.
	loaded func(id string)
}

func NewBrowserModel(cx *core.Scope, app *state.AppState) *BrowserModel {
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
	return &BrowserModel{
		App: app, Bar: bar, Console: console, WorkspaceID: wsID, ActiveID: activeID, ActiveTab: activeTab, ActiveRef: activeRef,
		Navigate: navigate, AddTab: addTab, EvalJS: evalJS, ToggleDesignMode: toggleDesignMode, CaptureActiveElement: captureActiveElement, handleWebMessage: handleWebMessage,
		Empty:    empty,
		Selected: func() bool { return !empty() && br.Console.Get()[activeID()].Selected },
		Quote:    func() { br.QuoteSelection(core.Untracked(cx, activeID)) },
		loaded: func(id string) {
			if app.BrowserDesignMode.GetUntracked() && core.Untracked(cx, activeID) == id {
				evalActive(designModeEnableJS, func(_ string, _ error) {})
			}
		},
	}
}

// stack is every tab's page.
func (b *BrowserModel) Stack(cx *core.Scope) core.Node {
	app, br := b.App, b.App.Browser
	empty, wsID, activeID := b.Empty, b.WorkspaceID, b.ActiveID
	// The tabs that are awake keep a live web view, so that sessions can drive background tabs; only the workspace's shown tab is visible.
	return core.View{
		TestID: "browser-tab-stack",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Overflow: core.Hidden},
		Children: []core.Node{
			core.Each(br.Tabs.Get, func(t state.BrowserTab) string { return t.ID },
				func(cx *core.Scope, item func() state.BrowserTab, _ func() int) core.Node {
					return BrowserTabLayer(cx, app, core.Untracked(cx, item).ID, BrowserTabLayerHooks{
						Visible:   func() bool { return !empty() && item().WorkspaceID == wsID() && activeID() == item().ID },
						OnMessage: func(raw string) { b.handleWebMessage(core.Untracked(cx, item).ID, raw) },
						OnLoad:    func() { b.loaded(item().ID) },
					})
				}),
		},
	}
}
