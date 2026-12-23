package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	ailogo "github.com/yldm-tech/ai-logo/nsgo"
)

// The parts the Spaces page adds to the kit: a section header that folds, a hairline that follows a nested row, the small marks under a row, notices, and a list's empty state.

// SectionToggle is a SectionHeader that folds the rows under it. Only while folded does it count them, beside a chevron. Its target reaches over the end of the row above by its real size, since a view's hit slop ends at its parent's bounds.
func SectionToggle(cx *core.Scope, id string, label, count func() string, folded func() bool, press func()) core.Node {
	colors := ColorsOf(cx)
	return base.Button{TestID: id, LabelFunc: label, Expanded: func() bool { return !folded() }, OnPress: func(core.PressEvent) { press() }, StyleFunc: pressed(cx),
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 6, MinHeight: core.Pt(Target), Margin: core.Edges{Top: 36 - Target}, Padding: core.Edges{Left: Inset, Right: Inset, Bottom: 5}},
		Children: []core.Node{
			Label(label, TypeSection.Merge(core.Style{FlexShrink: core.Shrink(1)}), colors.Faint, 1),
			core.Show{When: folded, Then: func(*core.Scope) core.Node {
				return core.Group{Label(count, TypeMeta, colors.Faint, 1), core.View{Style: core.Style{Height: core.Pt(18), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(lucide.ChevronRight, 14, colors.Faint)}}}
			}},
		}}
}

// HairlineAt is a Hairline whose inset follows a row that moves between levels of a tree.
func HairlineAt(cx *core.Scope, inset func() core.Points) core.Node {
	line := ColorsOf(cx).Line
	return core.View{Class: "last:hidden", Style: core.Style{Height: core.Pt(1), FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{Background: line(), Margin: core.Edges{Left: inset()}}
	}}
}

// AgentLogo is a provider's mark for an Avatar's square. Codex's colored mark brings a white tile of its own, which would be a square in the square, so there it takes the text's color.
func AgentLogo(provider, extends string, dark bool) *core.SVG {
	if provider == "codex" || extends == "codex" {
		if svg, err := ailogo.Parse("codex", ailogo.Mono); err == nil {
			return svg
		}
	}
	return theme.ProviderIconSVG(provider, extends, dark)
}

// Mark is a small button on the line under a row's text. It takes 22 points of the layout and 44 of a finger's.
func Mark(cx *core.Scope, id string, label func() string, expanded func() bool, press func(), children ...core.Node) core.Node {
	return base.Button{TestID: id, LabelFunc: label, Expanded: expanded, OnPress: func(core.PressEvent) { press() }, StyleFunc: pressed(cx),
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(Target), MinHeight: core.Pt(Target), Margin: core.Symmetric((22-Target)/2, 0), FlexShrink: core.Shrink(1)},
		Children: children}
}

// Marks lays the marks of a row out on as many lines as they need.
func Marks(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 14, RowGap: 2}, Children: children}
}

// Swatch is a dot in a color the user picked, such as a label's.
func Swatch(tint func() core.Color) core.Node {
	return core.View{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(tint)}
}

// Notice says something about the computer over a list: an icon in the avatars' column, what happened, and under it what it means and what can be done.
type Notice struct {
	TestID string
	Icon   Icon
	Tint   func() core.Color
	Title  func() string
	// End closes or hides it, in a target of its own.
	End      core.Node
	Children []core.Node
}

func (n Notice) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	head := []core.Node{
		core.View{Style: core.Style{Width: core.Pt(avatarSize), Height: core.Pt(Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(n.Icon, 22, n.Tint)}},
		Label(n.Title, TypeName.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.Symmetric(11, 0)}), colors.Text, 3),
	}
	right := Inset
	if n.End != nil {
		// The close icon's target reaches past the margin its icon stands on.
		right, head = 4, append(head, n.End)
	}
	return core.View{TestID: n.TestID, Style: core.Style{Padding: core.Edges{Bottom: 8}}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Gap: 12, Padding: core.Edges{Left: Inset, Right: right}}, Children: head},
		core.View{Style: core.Style{Padding: core.Edges{Left: TextEdge, Right: Inset}}, Children: n.Children},
	}}
}

// EmptyList stands in the middle of a page whose list has nothing: an icon, what is missing and what to do about it.
func EmptyList(cx *core.Scope, icon Icon, text func() string, actions ...core.Node) core.Node {
	colors := ColorsOf(cx)
	return core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 14, Padding: core.Edges{Top: 120, Left: 32, Right: 32, Bottom: 32}}, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(52), Height: core.Pt(52), CornerRadius: 13, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: theme.Filled(colors.Raised), Children: []core.Node{theme.IconOf(icon, 26, colors.Muted)}},
		Label(text, TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter}), colors.Muted, 0),
		core.View{Style: core.Style{Gap: 4, Margin: core.Edges{Top: 4}, MaxWidth: core.Pct(100)}, Children: actions},
	}}
}

// FilterField narrows the list under it as the user types, and clears.
func FilterField(cx *core.Scope, id string, value func() string, change func(string), placeholder func() string, clear func()) core.Node {
	colors := ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Top: 4, Left: Inset, Right: 4, Bottom: 4}, FlexShrink: core.NoShrink, Width: core.Pct(100), MaxWidth: core.Pt(MaxWidth), AlignSelf: core.AlignCenter}, Children: []core.Node{
		ui.Input{TestID: id, Value: value, OnChange: change, AutoFocus: true, PlaceholderFunc: placeholder, LabelFunc: placeholder, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Height: core.Pt(Target), FontSize: 16, CornerRadius: radius}},
		IconButton{TestID: id + "-close", Icon: lucide.X, Size: 20, Label: func() string { return locales.ActionClose(cx) }, Tint: colors.Muted, OnPress: clear},
	}}
}
