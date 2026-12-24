package phone

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// sheetCorners is a sheet's top.
var sheetCorners = core.Style{CornerRadii: core.Corners{TopLeft: RadiusSheet, TopRight: RadiusSheet}, BorderCurve: core.BorderCurveContinuous}

// Sheet is a bottom sheet whose content brings its own side padding, as a page's does. Title names it for assistive technology and shows as its first row unless NoTitle.
type Sheet struct {
	TestID  string
	Open    func() bool
	OnClose func()
	Title   func() string
	NoTitle bool
	// Trailing stands at the end of the title's row.
	Trailing core.Node
	// Fill gives the sheet its full height and leaves scrolling to Children, one of which has to take the room that is left (Fill).
	Fill     bool
	Children []core.Node
}

func (s Sheet) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	kids := s.Children
	if !s.NoTitle {
		title := core.Style{MinHeight: core.Pt(Target), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, Inset), FlexShrink: core.NoShrink}
		row := []core.Node{core.Text{Role: core.RoleHeader, ContentFunc: s.Title, MaxLines: 1, Style: TypeName, StyleFunc: theme.Colored(colors.Text)}}
		if s.Trailing != nil {
			// The targets of what ends the row reach past the margin it stands on.
			title.Direction, title.AlignItems, title.JustifyContent, title.Padding = core.Row, core.AlignCenter, core.JustifyStart, core.Edges{Left: Inset, Right: 5}
			row = []core.Node{core.View{Style: Grow, Children: row}, s.Trailing}
		}
		kids = append([]core.Node{core.View{Style: title, Children: row}}, kids...)
	}
	style := core.Style{Gap: 4, MaxHeight: core.Pct(90)}.Merge(sheetCorners)
	// The sheet's own side padding would keep rows from its edges.
	content := core.Node(core.View{Style: Fill.Merge(core.Style{Margin: core.Symmetric(0, -Inset)}), Children: kids})
	if s.Fill {
		style.Height = core.Pct(90)
	} else {
		content = sheetScroll(cx, kids)
	}
	return ui.Sheet{TestID: s.TestID, Open: s.Open, OnClose: s.OnClose, CloseOnSwipe: true, LabelFunc: s.Title, Style: style, Children: []core.Node{content}}
}

// sheetScroll scrolls what a sheet holds once that is higher than the sheet. While all of it fits, it stays at its top: on iOS the scroll view is still where the keyboard comes up when it makes room for the focused field, and would keep that room and its offset after the sheet has moved above the keyboard.
func sheetScroll(cx *core.Scope, kids []core.Node) core.Node {
	height, content := core.NewSignal(cx, core.Points(0)), core.NewSignal(cx, core.Points(0))
	fits := core.NewMemo(cx, func() bool { return content.Get() <= height.Get()+1 })
	scroll := &core.Ref{}
	return core.Scroll{Ref: scroll, Style: core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Margin: core.Symmetric(0, -Inset)},
		OnLayout: func(b core.Bounds) { height.Set(b.Size.Height) },
		BehaviorFunc: func() core.ScrollBehavior {
			b := Typing
			b.NoScroll = fits.Get()
			return b
		},
		OnScroll: func(e core.ScrollEvent) {
			if e.Offset.Y > 0 && fits.GetUntracked() {
				scroll.ScrollTo(core.Point{}, false)
			}
		},
		Children: []core.Node{core.View{OnLayout: func(b core.Bounds) { content.Set(b.Size.Height) }, Children: kids}}}
}
