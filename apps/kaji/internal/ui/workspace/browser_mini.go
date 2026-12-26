package workspace

import (
	"bytes"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	browserMiniWidth  core.Points = 248
	browserMiniHeight core.Points = 155
	// browserMiniEvery is how long a picture of the page stands before the next one is taken.
	browserMiniEvery = time.Second
)

// browserMini is a small view of the page a session works in, over the corner of its conversation, while neither the Browser pane nor the panel of a call shows. A press opens the pane there.
func browserMini(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	watched := func() []state.BrowserTab {
		if t, ok := app.Browser.WatchedTab(sessionID()); ok && app.Call.SessionID.Get() == "" {
			return []state.BrowserTab{t}
		}
		return nil
	}
	return core.Each(watched, func(t state.BrowserTab) string { return t.ID }, func(cx *core.Scope, tab func() state.BrowserTab, _ func() int) core.Node {
		colors := ui.ColorsOf(cx)
		picture := browserMiniPicture(cx, app, core.Untracked(cx, tab).ID)
		return core.View{
			TestID: "browser-mini",
			Style:  core.Style{Position: core.Absolute, Top: core.Pt(12), Right: core.Pt(16), Width: core.Pt(browserMiniWidth), ZIndex: 15, CornerRadius: 10, BorderWidth: 1, Overflow: core.Hidden, Shadows: []core.BoxShadow{ui.Shadow(0, 4, 18, 0, core.RGBA(0, .16))}},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Raised(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				motion.Button{
					TestID:    "browser-mini-open",
					LabelFunc: func() string { return locales.BrowserMiniOpen(cx, tab().Label()) },
					OnPress:   func(core.PressEvent) { app.Browser.ShowWatched(core.Untracked(cx, sessionID)) },
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(28), Padding: core.Edges{Left: 9, Right: 30}},
							Children: []core.Node{
								theme.Icon(lucide.Globe, 12, colors.Muted),
								theme.Textf(func() string { return tab().Label() }, 11.5, ui.Medium, colors.Text),
							},
						},
						// Where the system cannot render a page that is not on screen, the title says where the session is.
						core.Show{When: func() bool { return len(picture.Get()) > 0 }, Then: func(*core.Scope) core.Node {
							return core.Image{
								TestID:     "browser-mini-picture",
								SourceFunc: func() core.ImageSource { return core.ImageSource{Data: picture.Get()} },
								ResizeMode: core.Contain,
								Style:      core.Style{Width: core.Pct(100), Height: core.Pt(browserMiniHeight)},
								StyleFunc:  func() core.Style { return core.Style{Background: colors.Inset()} },
							}
						}},
					},
				},
				core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(4), Right: core.Pt(4)}, Children: []core.Node{
					motion.IconButton{TestID: "browser-mini-close", Icon: lucide.X, Size: 20, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: func() { app.Browser.HideWatched(core.Untracked(cx, sessionID)) }},
				}},
			},
		}
	})
}

// browserMiniPicture has a tab's web view render its page again and again, as long as cx lives and the window is in sight.
func browserMiniPicture(cx *core.Scope, app *state.AppState, id string) *core.Signal[[]byte] {
	picture := core.NewSignalFunc(cx, []byte(nil), bytes.Equal)
	hidden := func() bool { return cx.Env().Lifecycle() == core.LifecycleBackground }
	var take func()
	waits := false
	next := func() { cx.AfterFunc(browserMiniEvery, take) }
	take = func() {
		if waits = core.Untracked(cx, hidden); waits {
			return
		}
		page := app.Browser.WebViewRef(id)
		if page == nil {
			next()
			return
		}
		page.Snapshot(core.WebSnapshot{}, func(png []byte, err error) {
			if err == nil {
				picture.Set(png)
			}
			next()
		})
	}
	cx.AfterFunc(0, take)
	cx.Effect(func() {
		if !hidden() && waits {
			waits = false
			// A timer that the effect itself starts would end with its next run.
			cx.Post(take)
		}
	})
	return picture
}
