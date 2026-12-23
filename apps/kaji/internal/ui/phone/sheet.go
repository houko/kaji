package phone

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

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
		Style:     core.Style{Gap: 4, MaxHeight: core.Pct(90), CornerRadii: core.Corners{TopLeft: 14, TopRight: 14}, Borders: core.Edges{Top: 1}},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Border()}} },
		Children:  []core.Node{core.Scroll{Style: core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Margin: core.Symmetric(0, -Inset)}, Children: []core.Node{core.View{Children: kids}}}},
	}
}
