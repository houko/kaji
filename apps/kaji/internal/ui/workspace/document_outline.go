package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	// outlineMinHeadings is how many headings make a document long enough for an outline.
	outlineMinHeadings = 3
	outlineWidth       = core.Points(200)
	// outlineMinPane is the narrowest pane with room for the outline beside the document.
	outlineMinPane = core.Points(620)
	// outlineReach is how far below the top of the view a heading may be to count as the one being read.
	outlineReach = core.Points(24)
)

// DocumentOutline is the outline of the Markdown document on screen: its headings, which of them is being read, and the way to each.
type DocumentOutline struct {
	// Separate is set by a viewer with its own outline sheet.
	Separate bool
	app      *state.AppState
	Headings *textview.Headings
	// scroll is the document's scroll view.
	scroll *core.Ref
	// current is the anchor of the heading of the section being read.
	Current *core.Signal[string]
	// chosen says that current was picked rather than scrolled to: the last sections of a document are too short to reach the top. The reader's next scrolling ends it.
	chosen bool
	// landed is where the scrolling to the chosen heading ended.
	landed *core.Points
	// shown is whether the outline stands beside a document that has one.
	shown *core.Persisted[bool]
}

func NewDocumentOutline(cx *core.Scope, app *state.AppState) *DocumentOutline {
	return &DocumentOutline{
		app:      app,
		Headings: textview.NewHeadings(cx),
		scroll:   &core.Ref{},
		Current:  core.NewSignal(cx, ""),
		shown:    core.NewPersisted(cx, "kaji.documentOutline", true, core.PersistOptions{}),
	}
}

// available reports, tracked, whether the document on screen has an outline.
func (o *DocumentOutline) Available() bool {
	return activeView(o.app) == viewMarkdown && len(o.Headings.All()) >= outlineMinHeadings
}

// open scrolls to the heading with anchor.
func (o *DocumentOutline) Open(anchor string) {
	r := o.Headings.Ref(anchor)
	if r == nil {
		return
	}
	o.chosen, o.landed = true, nil
	o.Current.Set(anchor)
	r.Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart})
}

// follow finds the section being read after the document scrolled.
func (o *DocumentOutline) follow(e core.ScrollEvent) {
	if o.chosen {
		y := e.Offset.Y
		if o.landed == nil {
			o.landed = &y
		}
		if *o.landed == y {
			return
		}
		o.chosen = false
	}
	view, ok := o.scroll.Bounds()
	if !ok {
		return
	}
	at := ""
	for _, h := range core.Untracked(o.app.Scope, o.Headings.All) {
		b, ok := o.Headings.Ref(h.Anchor).Bounds()
		if !ok {
			continue
		}
		if at != "" && b.Origin.Y > view.Origin.Y+outlineReach {
			break
		}
		at = h.Anchor
	}
	o.Current.Set(at)
}

// OutlineLevel is how deep h is among hs, whose highest heading is at 0.
func OutlineLevel(hs []textview.Heading, h textview.Heading) int {
	top := 6
	for _, x := range hs {
		top = min(top, x.Level)
	}
	return h.Level - top
}

// toggle shows and hides the outline beside a document that has one.
func (o *DocumentOutline) toggle(cx *core.Scope) core.Node {
	return core.Show{When: o.Available, Then: func(cx *core.Scope) core.Node {
		return motion.IconButton{
			TestID:    "editor-outline-toggle",
			Icon:      lucide.ListTree,
			Size:      26,
			Selected:  o.shown.Get,
			LabelFunc: func() string { return locales.DocumentOutline(cx) },
			OnPress:   func() { _ = o.shown.Set(!o.shown.GetUntracked()) },
		}
	}}
}

// beside stands the outline beside document while there is room for both.
func (o *DocumentOutline) beside(cx *core.Scope, document core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	width := core.NewSignal(cx, core.Points(0))
	return core.View{
		Style:    core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		OnLayout: func(b core.Bounds) { width.Set(b.Size.Width) },
		Children: []core.Node{
			document,
			core.Show{When: func() bool { return o.shown.Get() && width.Get() >= outlineMinPane && o.Available() }, Then: func(cx *core.Scope) core.Node {
				return core.Scroll{
					TestID: "editor-outline",
					Style:  core.Style{Width: core.Pt(outlineWidth), FlexShrink: core.NoShrink, MinHeight: core.Pt(0), Borders: core.Edges{Left: 1}},
					StyleFunc: func() core.Style {
						return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}}
					},
					Children: []core.Node{core.View{Role: core.RoleNavigation, LabelFunc: func() string { return locales.DocumentOutline(cx) }, Style: core.Style{Padding: core.Symmetric(12, 8)}, Children: []core.Node{
						core.Each(o.Headings.All, func(h textview.Heading) string { return h.Anchor }, func(cx *core.Scope, h func() textview.Heading, _ func() int) core.Node {
							return o.row(cx, h)
						}),
					}}},
				}
			}},
		},
	}
}

func (o *DocumentOutline) row(cx *core.Scope, h func() textview.Heading) core.Node {
	colors := ui.ColorsOf(cx)
	anchor := core.Untracked(cx, h).Anchor
	text := func() string { return textview.PlainText(h().Content) }
	reading := func() bool { return o.Current.Get() == anchor }
	row := &core.Ref{}
	// The outline of a long document follows the reader.
	cx.Effect(func() {
		if reading() {
			row.Reveal(core.RevealOptions{})
		}
	})
	return base.Button{
		TestID:    "editor-outline-" + anchor,
		Ref:       row,
		LabelFunc: text,
		Selected:  reading,
		OnPress:   func(core.PressEvent) { o.Open(anchor) },
		Style:     core.Style{CornerRadius: 6, MinHeight: core.Pt(26), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			s := core.Style{Padding: core.Edges{Left: 8 + 12*core.Points(OutlineLevel(o.Headings.All(), h())), Right: 8, Top: 3, Bottom: 3}, FocusVisible: ui.FocusRing(-2)}
			if reading() {
				s.Background = colors.Inset()
			}
			return s
		},
		Children: []core.Node{core.Text{ContentFunc: text, MaxLines: 2, Style: ui.TypeCaption, StyleFunc: func() core.Style {
			if reading() {
				return core.Style{Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		}}},
	}
}
