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
	TestID   string
	Open     func() bool
	OnClose  func()
	Title    func() string
	NoTitle  bool
	Children []core.Node
}

func (s Sheet) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	kids := s.Children
	if !s.NoTitle {
		kids = append([]core.Node{core.View{Style: core.Style{MinHeight: core.Pt(Target), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, Inset), FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Text{Role: core.RoleHeader, ContentFunc: s.Title, MaxLines: 1, Style: TypeName, StyleFunc: theme.Colored(colors.Text)},
		}}}, kids...)
	}
	return ui.Sheet{TestID: s.TestID, Open: s.Open, OnClose: s.OnClose, CloseOnSwipe: true, LabelFunc: s.Title,
		// The sheet's own side padding would keep rows from its edges.
		Style:    core.Style{Gap: 4, MaxHeight: core.Pct(90)}.Merge(sheetCorners),
		Children: []core.Node{sheetScroll(cx, kids)},
	}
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
