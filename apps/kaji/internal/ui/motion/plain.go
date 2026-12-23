package motion

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// plainRowPad is what ui.FormRow keeps free at its sides.
const plainRowPad core.Points = 12

// plainPagePad is a phone page's side padding.
const plainPagePad core.Points = 16

// plainSection is a FormSection of the compact layout: a small header over full width rows, without a card. The rows reach over the page's side padding by their own, so their text lines up with everything else on the page and their hairlines run to its edge.
func plainSection(cx *core.Scope, s FormSection) core.Node {
	colors := ui.ColorsOf(cx)
	text := func(fixed string, of func() string, style core.Style, tint func() core.Color, role core.Role) core.Node {
		if of == nil {
			of = func() string { return fixed }
		}
		return core.Show{When: func() bool { return of() != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{Role: role, ContentFunc: of, Style: core.Style{FontSize: 13, LineHeight: 18}.Merge(style), StyleFunc: theme.Colored(tint)}
		}}
	}
	rows := make([]core.Node, len(s.Children))
	for i, child := range s.Children {
		rows[i] = plainDivided(colors, child)
	}
	return core.View{TestID: s.TestID, Style: core.Style{MinWidth: core.Pt(0)}.Merge(s.Style), Children: []core.Node{
		text(s.Title, s.TitleFunc, core.Style{FontWeight: core.FontWeightSemibold, Padding: core.Edges{Top: 6, Bottom: 4}}, colors.Faint, core.RoleHeader),
		core.View{Style: core.Style{Margin: core.Symmetric(0, -plainRowPad)}.Merge(s.CardStyle), StyleFunc: s.CardStyleFunc, Children: rows},
		text(s.Footer, s.FooterFunc, core.Style{Padding: core.Edges{Top: 6}}, colors.Muted, core.RoleNone),
	}}
}

// plainDivided is a section's child with a hairline under each row it renders, which the section's last row hides. ui.FormSection's own hairlines stop short of the page's edge and double where a Reveal shows nothing.
func plainDivided(colors ui.Colors, node core.Node) core.Node {
	switch n := node.(type) {
	case nil:
		return nil
	case core.Group:
		out := make(core.Group, len(n))
		for i, child := range n {
			out[i] = plainDivided(colors, child)
		}
		return out
	case Reveal:
		show, _ := core.WrapRegion(core.Show(n), func(_ *core.Scope, built core.Node) core.Node { return plainDivided(colors, built) })
		if region, ok := show.(core.Show); ok {
			return Reveal(region)
		}
	}
	if region, ok := core.WrapRegion(node, func(_ *core.Scope, built core.Node) core.Node { return plainDivided(colors, built) }); ok {
		return region
	}
	node, inset := plainRow(node)
	return core.Group{node, core.View{Class: "last:hidden", Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Left: inset, Right: plainRowPad - plainPagePad}}, StyleFunc: theme.Filled(colors.Line)}}
}

// plainRow is a section's row with its sides on the text edge, whatever padding a row that is not a FormRow gives itself, and where the hairline under it starts. A settings item wraps its row in a View of its own.
func plainRow(node core.Node) (core.Node, core.Points) {
	switch n := node.(type) {
	case FormRow:
		if n.Icon != nil || n.Leading != nil {
			return n, plainRowPad + max(plainRowIcon, n.LeadingWidth) + 10
		}
	case core.View:
		if pad := &n.Style.Padding; pad.Left != 0 || pad.Right != 0 {
			pad.Left, pad.Right = plainRowPad, plainRowPad
			return n, plainRowPad
		}
		if len(n.Children) == 1 {
			child, inset := plainRow(n.Children[0])
			n.Children = []core.Node{child}
			return n, inset
		}
	}
	return node, plainRowPad
}

// plainLimit is how much of a row's width what stands at its end may take.
func plainLimit(cx *core.Scope) core.Points {
	return core.Untracked(cx, func() core.Points { return cx.Env().Window().Width }) * .44
}

// resizable is a field whose width a compact row decides, as rows on a phone have no room for the 200 points a Select takes by itself.
type resizable interface {
	// across fills its container.
	across() core.Node
	// within is at most limit wide.
	within(limit core.Points) core.Node
}

func (s Select[T]) across() core.Node {
	s.Style.Width = core.Pct(100)
	return s
}

func (s Select[T]) within(limit core.Points) core.Node {
	if s.Style.Width == (core.Length{}) {
		s.Style.Width = core.Pt(200)
	}
	s.Style.MaxWidth = core.Pt(limit)
	return s
}

// Under is a row's control that a compact row shows under its text instead, across the row: a wide field or a line of buttons. Width is the control's own width in a wide window, the node's when zero.
type Under struct {
	Width core.Points
	Node  core.Node
}

func (u Under) Render(*core.Scope) core.Node {
	if u.Width == 0 {
		return u.Node
	}
	return core.View{Style: core.Style{Width: core.Pt(u.Width)}, Children: []core.Node{u.Node}}
}

func (u Under) across() core.Node {
	return core.View{Style: core.Style{Width: core.Pct(100)}, Children: []core.Node{u.Node}}
}

func (u Under) within(core.Points) core.Node { return u.across() }
