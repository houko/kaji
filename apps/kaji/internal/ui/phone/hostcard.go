package phone

import (
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// LoadCard is a computer with its live load. The whole card is one target that opens it, so nothing in Meters or Foot takes a press. A computer without readings is a short card.
type LoadCard struct {
	TestID string
	Name   func() string
	// Status says in words what StatusTint shows, and Detail follows it, on a line of its own where both do not fit.
	Status     func() string
	Detail     func() string
	StatusTint func() core.Color
	Meters     []core.Node
	HasMeters  func() bool
	// Foot holds the lines under the meters.
	Foot []core.Node
	// Current marks the computer the app works on.
	Current func() bool
	OnPress func()
	// Label is all that assistive technology reads of the card, the name with its status when nil.
	Label func() string
}

func (c LoadCard) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	tint := c.StatusTint
	if tint == nil {
		tint = colors.Muted
	}
	label := c.Label
	if label == nil {
		label = func() string { return Spoken(c.Name(), Told(c.Status), Told(c.Detail)) }
	}
	name := []core.Node{Label(c.Name, TypeName.Merge(core.Style{LineHeight: 22, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 1)}
	if c.Current != nil {
		name = append(name, core.Show{When: c.Current, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(lucide.Check, 17, colors.AccentText)}}
		}})
	}
	words := func(text func() string, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return Told(text) != "" }, Then: func(*core.Scope) core.Node {
			return Label(text, TypeMeta.Merge(core.Style{Margin: core.Edges{Right: 8}, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), tint, 1)
		}}
	}
	kids := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(40), Height: core.Pt(40), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}.Merge(Rounded(RadiusBox)), StyleFunc: theme.Filled(colors.Raised), Children: []core.Node{
			theme.Icon(lucide.Monitor, 21, colors.Text),
			// The ring in the card's color cuts the dot out of the tile.
			core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(-4), Bottom: core.Pt(-4), Width: core.Pt(15), Height: core.Pt(15), CornerRadius: 7.5, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5}, StyleFunc: theme.Filled(tint)},
			}},
		}},
		core.View{Style: Grow, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: name},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap}, Children: []core.Node{words(c.Status, tint), words(c.Detail, colors.Faint)}},
		}},
		core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{Push(cx)}},
	}}}
	if len(c.Meters) > 0 {
		row := func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Gap: 12}, Children: c.Meters}
		}
		if c.HasMeters == nil {
			kids = append(kids, core.Func(row))
		} else {
			kids = append(kids, core.Show{When: c.HasMeters, Then: row})
		}
	}
	kids = append(kids, c.Foot...)
	return base.Button{TestID: c.TestID, LabelFunc: label, Selected: c.Current, OnPress: func(core.PressEvent) { c.OnPress() },
		Style:     core.Style{Padding: core.All(14), Gap: 14, MinHeight: core.Pt(68)}.Merge(Rounded(RadiusCard)),
		StyleFunc: func() core.Style { return Pressed(cx)().Merge(core.Style{Background: colors.Surface()}) },
		Children:  kids}
}

// Fact is a short text, at most two lines, behind the icon that says what it counts. An empty text hides both.
type Fact struct {
	Icon Icon
	Text func() string
}

// Facts lays facts out in a line that wraps. It takes no room while all of them are empty.
func Facts(cx *core.Scope, facts ...Fact) core.Node {
	shown := func(f Fact) bool { return f.Text() != "" }
	return core.Show{When: func() bool { return slices.ContainsFunc(facts, shown) }, Then: func(cx *core.Scope) core.Node {
		colors := ColorsOf(cx)
		var kids []core.Node
		for _, f := range facts {
			kids = append(kids, core.Show{When: func() bool { return shown(f) }, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(f.Icon, 14, colors.Faint)}},
					Label(f.Text, TypeMeta.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Muted, 2),
				}}
			}})
		}
		return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 14, RowGap: 4}, Children: kids}
	}}
}
