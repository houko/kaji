package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// visual is an HTML page a session published with render_visual, which the daemon stored in the workspace. The desktop's card and the phone's share it.
type visual struct {
	cx     *core.Scope
	app    *state.AppState
	item   protocol.TimelineItem
	height core.Points
	// page is "" until it is read, and failed is on when its file is gone, as in an archived worktree.
	page   *core.Signal[string]
	failed *core.Signal[bool]
	// link is what a press in the page asks to open.
	link *core.Signal[string]
}

// newVisual reads the page through file.read, so every client can show it.
func newVisual(cx *core.Scope, app *state.AppState, item protocol.TimelineItem) visual {
	v := visual{cx: cx, app: app, item: item, height: core.Points(protocol.ClampVisualHeight(item.VisualHeight)), page: core.NewSignal(cx, ""), failed: core.NewSignal(cx, false), link: core.NewSignal(cx, "")}
	ws, cl := core.Untracked(cx, app.SelectedWorkspace), app.Client()
	if cl == nil || ws == nil || item.VisualID == "" {
		v.failed.Set(true)
		return v
	}
	cwd := ws.Cwd
	// The read is the card's: unmounting it cancels the transfer and drops the result.
	parent := cx.Context()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		res, err := cl.ReadFile(ctx, cwd, protocol.VisualPath(item.VisualID))
		cx.Post(func() {
			if err != nil || res.Binary || res.Content == "" {
				v.failed.Set(true)
				return
			}
			v.page.Set(res.Content)
		})
	}()
	return v
}

func (v visual) ready() bool    { return v.page.Get() != "" }
func (v visual) notReady() bool { return !v.ready() }

// shows reports whether the page can be on screen: it is read, and the platform has a web view.
func (v visual) shows() bool { return v.ready() && v.cx.Env().HasWebView() }

// away says why the page never shows, "" while it loads.
func (v visual) away() string {
	switch {
	case v.failed.Get():
		return locales.VisualUnavailable(v.cx)
	case v.ready():
		return locales.EditorWebPreviewUnavailable(v.cx)
	}
	return ""
}

// openLink asks about a link the page posts. A page's own scripts can post too, so every link waits for the user's confirmation, one at a time.
func (v visual) openLink(data string) {
	var msg visualLinkMessage
	if json.Unmarshal([]byte(data), &msg) != nil || v.link.GetUntracked() != "" {
		return
	}
	if u, err := url.Parse(msg.URL); err == nil && (u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "mailto") {
		v.link.Set(msg.URL)
	}
}

func (v visual) followLink() {
	u := v.link.GetUntracked()
	v.link.Set("")
	v.cx.OpenURL(u, nil)
}

func (v visual) copy() {
	v.cx.SetClipboard(v.page.GetUntracked())
	v.app.NotifyInfo(locales.VisualCopied(v.cx))
}

func (v visual) save() {
	v.cx.SaveFile(core.SaveOptions{Name: visualFileName(v.item.Title), MIME: "text/html", Data: []byte(v.page.GetUntracked())}, func(_ bool, _ string, err error) {
		if err != nil {
			v.app.NotifyError(err.Error())
		}
	})
}

// visualTimelineCard shows a visual (t3code html-renders) in a sandboxed web view with expand, copy and save actions, and a placeholder when its file is gone.
func visualTimelineCard(cx *core.Scope, app *state.AppState, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	item := itemFn().Item
	v := newVisual(cx, app, item)
	expanded := core.NewSignal(cx, false)
	height, title := v.height, item.Title

	card := core.View{
		TestID:    "timeline-visual-" + item.VisualID,
		Style:     core.Style{CornerRadius: 8, BorderWidth: 1, Overflow: core.Hidden},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line(), Background: colors.Surface()} },
		Children: []core.Node{
			core.View{
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Left: 10, Right: 4, Top: 4, Bottom: 4}, Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
				Children: []core.Node{
					theme.Icon(lucide.ChartColumn, 13, colors.Muted),
					core.Text{
						Content:   title,
						Style:     core.Style{FontSize: 12.5, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
					},
					motion.IconButton{
						TestID:    "visual-copy-" + item.VisualID,
						Icon:      lucide.Copy,
						Size:      26,
						LabelFunc: func() string { return locales.VisualCopyHtml(cx) },
						Disabled:  v.notReady,
						OnPress:   v.copy,
					},
					motion.IconButton{
						TestID:    "visual-save-" + item.VisualID,
						Icon:      lucide.Download,
						Size:      26,
						LabelFunc: func() string { return locales.VisualSaveAs(cx) },
						Disabled:  v.notReady,
						OnPress:   v.save,
					},
					motion.IconButton{
						TestID:    "visual-expand-" + item.VisualID,
						Icon:      lucide.Maximize2,
						Size:      26,
						LabelFunc: func() string { return locales.VisualExpand(cx) },
						Disabled:  v.notReady,
						OnPress:   func() { expanded.Set(true) },
					},
				},
			},
			core.Show{
				When: v.shows,
				Then: func(cx *core.Scope) core.Node {
					return visualWebView(cx, "visual-webview-"+item.VisualID, v.page.Get, func() core.Style {
						return core.Style{Height: core.Pt(height), Width: core.Pct(100)}
					}, v.openLink)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Padding: core.All(12)},
						StyleFunc: func() core.Style {
							if v.away() != "" {
								return core.Style{Background: colors.Inset()}
							}
							// Hold the visual's height while it loads so the chat does not jump.
							return core.Style{Background: colors.Inset(), Height: core.Pt(height)}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return v.away() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "visual-unavailable-" + item.VisualID,
										Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											theme.Icon(lucide.ImageOff, 13, colors.Muted),
											core.Text{
												ContentFunc: v.away,
												Style:       core.Style{FontSize: 12},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
											},
										},
									}
								},
							},
						},
					}
				},
			},
		},
	}

	return core.Group{
		card,
		motion.Dialog{
			TestID:       "visual-expanded-" + item.VisualID,
			Open:         expanded.Get,
			Title:        title,
			OnOpenChange: func(open bool, _ base.Reason) { expanded.Set(open) },
			// The dialog takes most of the window; it keeps its inset from the edges.
			StyleFunc: func() core.Style {
				if win := cx.Env().Window(); win.Width > 0 {
					return core.Style{Width: core.Pt(min(win.Width-120, 1200))}
				}
				return core.Style{Width: core.Pt(960)}
			},
			Children: []core.Node{
				core.Show{
					When: v.shows,
					Then: func(cx *core.Scope) core.Node {
						return visualWebView(cx, "visual-expanded-webview-"+item.VisualID, v.page.Get, func() core.Style {
							h := core.Points(640)
							if win := cx.Env().Window(); win.Height > 0 {
								h = max(win.Height-220, 200)
							}
							return core.Style{Width: core.Pct(100), Height: core.Pt(h), CornerRadius: 6}
						}, v.openLink)
					},
				},
			},
			Footer: []core.Node{
				motion.Action{
					TextFunc: func() string { return locales.ActionClose(cx) },
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					OnPress:  func() { expanded.Set(false) },
				},
			},
		},
		motion.AlertDialog{
			TestID:          "visual-link-dialog-" + item.VisualID,
			Open:            func() bool { return v.link.Get() != "" },
			TitleFunc:       func() string { return locales.VisualOpenLinkTitle(cx) },
			DescriptionFunc: v.link.Get,
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					v.link.Set("")
				}
			},
			Actions: []ui.AlertAction{
				{
					TextFunc: func() string { return locales.ActionCancel(cx) },
					Role:     core.AlertCancel,
					Variant:  ui.ButtonGhost,
					OnPress:  func() { v.link.Set("") },
				},
				{
					TextFunc: func() string { return locales.VisualOpenLink(cx) },
					Variant:  ui.ButtonPrimary,
					TestID:   "visual-link-open-" + item.VisualID,
					OnPress:  v.followLink,
				},
			},
		},
	}
}

// visualAccess holds a visual's page to its own document: it may not navigate anywhere at the top level or open windows, so links leave only through the link message and the user's confirmation. What the page loads is limited by the CSP the daemon put in it, which allows by kind of resource where core.WebView.Subresources allows by host alone (the daemon's visualCSP).
type visualAccess struct{}

func (visualAccess) Allows(core.AccessRequest) bool { return true }
func (visualAccess) WebHosts() []string             { return nil }
func (visualAccess) WebSchemes() []string           { return nil }

// visualLinkMessage is what the link script posts for a pressed link.
type visualLinkMessage struct {
	URL string `json:"kajiVisualLink"`
}

// visualWebView shows a visual's page in an incognito web view held to visualAccess, with the theme and link script running before the page's own.
func visualWebView(cx *core.Scope, testID string, page func() string, style func() core.Style, onMessage func(string)) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		cx.ProvideAccess(visualAccess{})
		return core.WebView{
			TestID:                              testID,
			Incognito:                           true,
			SourceFunc:                          func() core.WebSource { return core.WebSource{HTML: page()} },
			InjectedJavaScriptBeforeContentFunc: visualPageScript(cx),
			OnMessage:                           onMessage,
			StyleFunc:                           style,
		}
	})
}

// visualThemeVars are the CSS variables a visual styles itself with, from the current Kaji theme, in a stable order.
func visualThemeVars(cx *core.Scope) [][2]string {
	colors := ui.ColorsOf(cx)
	hex := func(c core.Color) string { return fmt.Sprintf("#%08x", uint32(c)) }
	return [][2]string{
		{"--kaji-bg", hex(colors.Background())},
		{"--kaji-surface", hex(colors.Surface())},
		{"--kaji-inset", hex(colors.Inset())},
		{"--kaji-text", hex(colors.Text())},
		{"--kaji-muted", hex(colors.Muted())},
		{"--kaji-accent", hex(colors.Accent())},
		{"--kaji-border", hex(colors.Line())},
	}
}

// visualScript sets the root's data-theme and a stylesheet of theme variables before the page's own markup, so the page's styles follow them and win over the defaults, and posts link presses to the app as visualLinkMessage, as the page may not navigate or open windows itself.
const visualScript = `(function(){var theme=%s,css=%s;
function apply(root){root.setAttribute('data-theme',theme);var s=document.createElement('style');s.textContent=css;root.insertBefore(s,root.firstChild);}
if(document.documentElement){apply(document.documentElement);}else{new MutationObserver(function(_,o){if(document.documentElement){o.disconnect();apply(document.documentElement);}}).observe(document,{childList:true});}
document.addEventListener('click',function(e){var a=e.target&&e.target.closest?e.target.closest('a[href]'):null;if(!a)return;var h=a.getAttribute('href')||'';if(h.charAt(0)==='#'||/^javascript:/i.test(h))return;e.preventDefault();if(window.nsgo)window.nsgo.postMessage(JSON.stringify({kajiVisualLink:a.href}));},true);})();`

// visualPageScript follows the theme: when it changes, the web view loads the page again with the new script.
func visualPageScript(cx *core.Scope) func() string {
	return func() string {
		theme := "light"
		if cx.Dark() {
			theme = "dark"
		}
		var css strings.Builder
		css.WriteString(":root{color-scheme:" + theme + ";background:var(--kaji-surface);color:var(--kaji-text);")
		for _, v := range visualThemeVars(cx) {
			css.WriteString(v[0] + ":" + v[1] + ";")
		}
		css.WriteString("}")
		themeJSON, _ := json.Marshal(theme)
		cssJSON, _ := json.Marshal(css.String())
		return fmt.Sprintf(visualScript, themeJSON, cssJSON)
	}
}

// visualFileName suggests a file name for saving a visual from its title.
func visualFileName(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 60 {
			break
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		name = "visual"
	}
	return name + ".html"
}
