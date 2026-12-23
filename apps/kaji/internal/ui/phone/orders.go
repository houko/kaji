package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// OrderRow is a Row for work rather than people: its title, a sentence somebody wrote, takes up to two lines.
type OrderRow struct {
	TestID    string
	LabelFunc func() string
	Avatar    core.Node
	Title     func() string
	Place     func() string
	Detail    func() string
	// DetailLines is how many lines Detail takes, 1 when 0.
	DetailLines int
	Selected    func() bool
	Action      *RowAction
	Below       core.Node
	OnPress     func()
}

func (r OrderRow) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	acts := func() bool { return r.Action != nil && (r.Action.Shown == nil || r.Action.Shown()) }
	first := []core.Node{Label(r.Title, TypeName.Merge(Grow), colors.Text, 2)}
	if r.Place != nil {
		first = append(first, Label(r.Place, TypeMeta.Merge(core.Style{MaxWidth: core.Pct(45), FlexShrink: core.NoShrink, Padding: core.Edges{Top: 3}}), colors.Faint, 1))
	}
	lines := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 10}, Children: first}}
	if r.Detail != nil {
		lines = append(lines, core.View{StyleFunc: func() core.Style {
			if acts() {
				return core.Style{Padding: core.Edges{Right: 88}}
			}
			return core.Style{}
		}, Children: []core.Node{Label(r.Detail, TypeBody, colors.Muted, max(1, r.DetailLines))}})
	}
	label := r.LabelFunc
	if label == nil {
		label = r.Title
	}
	kids := []core.Node{base.Button{TestID: r.TestID, LabelFunc: label, Selected: r.Selected, OnPress: func(core.PressEvent) { r.OnPress() },
		Style: core.Style{Direction: core.Row, Gap: 12, Padding: core.Edges{Top: 10, Left: Inset, Right: Inset, Bottom: 11}},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Surface()}, FocusVisible: ui.FocusRing(-2)}
		},
		Children: []core.Node{
			r.Avatar,
			core.View{Style: Grow, Children: lines},
		}}}
	if a := r.Action; a != nil {
		kids = append(kids, core.Show{When: acts, Then: func(cx *core.Scope) core.Node {
			return base.Button{TestID: a.TestID, LabelFunc: func() string { return a.Text() + ", " + r.Title() }, Disabled: a.Disabled, OnPress: func(core.PressEvent) { a.OnPress() },
				Style:     core.Style{Position: core.Absolute, Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0), MinWidth: core.Pt(96), Padding: core.Edges{Right: Inset, Bottom: 11}, AlignItems: core.AlignEnd, JustifyContent: core.JustifyEnd},
				StyleFunc: Pressed(cx),
				Children: []core.Node{Label(a.Text, TypeButton, func() core.Color {
					if a.Disabled != nil && a.Disabled() {
						return colors.Disabled()
					}
					return colors.AccentText()
				}, 1)}}
		}})
	}
	out := []core.Node{core.View{Children: kids}}
	if r.Below != nil {
		out = append(out, core.View{Style: core.Style{Padding: core.Edges{Left: TextEdge, Right: Inset, Bottom: 11}}, Children: []core.Node{r.Below}})
	}
	return core.View{Children: out}
}

// OrderAction is an ActionRow whose label wraps once, for the longer actions of a mission in a narrow window or another language.
type OrderAction struct {
	TestID   string
	Icon     Icon
	Text     func() string
	Value    func() string
	Push     bool
	Checked  func() bool
	Danger   bool
	Disabled func() bool
	OnPress  func()
}

func (a OrderAction) Edge() core.Points { return ActionRow{Icon: a.Icon}.Edge() }

func (a OrderAction) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	tone := func(normal func() core.Color) func() core.Color {
		return func() core.Color {
			switch {
			case a.Disabled != nil && a.Disabled():
				return colors.Disabled()
			case a.Danger:
				return colors.Danger()
			}
			return normal()
		}
	}
	var kids []core.Node
	if a.Icon != nil {
		kids = append(kids, core.View{Style: core.Style{Width: core.Pt(21), AlignItems: core.AlignStart, FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(a.Icon, 21, tone(colors.Muted))}})
	}
	text := TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)})
	if a.Value != nil {
		// The label keeps its words and the value, a name, is cut.
		text.FlexGrow, text.FlexShrink = 0, core.NoShrink
		text.MaxWidth = core.Pct(60)
	}
	kids = append(kids, Label(a.Text, text, tone(colors.Text), 2))
	if a.Value != nil {
		kids = append(kids, Label(a.Value, TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), TextAlign: core.TextAlignEnd}), colors.Faint, 1))
	}
	if a.Checked != nil {
		kids = append(kids, core.Show{When: a.Checked, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 18, colors.AccentText) }})
	}
	if a.Push {
		kids = append(kids, Push(cx))
	}
	return base.Button{TestID: a.TestID, LabelFunc: func() string {
		if a.Value != nil && a.Value() != "" {
			return a.Text() + ", " + a.Value()
		}
		return a.Text()
	}, Selected: a.Checked, Disabled: a.Disabled, OnPress: func(core.PressEvent) { a.OnPress() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(8, Inset)},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Inset()}, FocusVisible: ui.FocusRing(-2)}
		},
		Children: kids}
}

// OrderBleed takes rows that bring their own side padding to the edges of a padded page.
func OrderBleed(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Margin: core.Symmetric(0, -Inset)}, Children: children}
}

// OrderRule is a hairline across the page, between the parts of one.
func OrderRule(cx *core.Scope) core.Node {
	return core.View{Style: core.Style{Height: core.Pt(1), FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(ColorsOf(cx).Line)}
}

// OrderField is a Field under its name, which a placeholder shows only until the field has a value, and over a hint too long for one.
type OrderField struct {
	TestID   string
	Label    func() string
	Hint     func() string
	Value    func() string
	OnChange func(string)
	// Mono is for a command, Number for a count or an amount.
	Mono, Number bool
	Multiline    bool
}

func (f OrderField) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	style := core.Style{MinHeight: core.Pt(Target), FontSize: 16, Padding: core.Symmetric(10, 12)}.Merge(Rounded(radius))
	in := ui.Input{TestID: f.TestID, Value: f.Value, OnChange: f.OnChange, LabelFunc: f.Label, Multiline: f.Multiline}
	if f.Multiline {
		style.LineHeight, style.MaxHeight = 22, core.Pt(154)
	}
	if f.Mono {
		style.FontFamily, style.FontSize = ui.Mono, 14
		in.AutoCapitalize, in.NoAutoCorrect = core.AutoCapitalizeNone, true
	}
	if f.Number {
		in.KeyboardType = core.KeyboardDecimal
	}
	in.Style = style
	kids := []core.Node{Label(f.Label, TypeMeta, colors.Muted, 2), in}
	if f.Hint != nil {
		kids = append(kids, core.Show{When: func() bool { return f.Hint() != "" }, Then: func(*core.Scope) core.Node { return Label(f.Hint, TypeMeta, colors.Faint, 0) }})
	}
	return core.View{Style: core.Style{Gap: 6}, Children: kids}
}

// OrderSwitch is a choice that is on or off, with what it means under it.
type OrderSwitch struct {
	TestID   string
	Icon     Icon
	Text     func() string
	Note     func() string
	On       func() bool
	OnChange func(bool)
	Disabled func() bool
}

func (s OrderSwitch) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	var kids []core.Node
	if s.Icon != nil {
		kids = append(kids, core.View{Style: core.Style{Width: core.Pt(21), AlignItems: core.AlignStart, FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(s.Icon, 21, colors.Muted)}})
	}
	text := []core.Node{Label(s.Text, TypeLabel, colors.Text, 2)}
	if s.Note != nil {
		text = append(text, Label(s.Note, TypeMeta, colors.Faint, 0))
	}
	kids = append(kids, core.View{Style: Grow, Children: text}, base.Switch{TestID: s.TestID, LabelFunc: s.Text, Checked: s.On, OnChange: s.OnChange, Disabled: s.Disabled,
		Style: core.Style{Padding: core.All(8), Margin: core.All(-8), FlexShrink: core.NoShrink},
		TrackStyleFunc: func() core.Style {
			t := track(colors, s.On())
			if s.On() {
				t.AlignItems = core.AlignEnd
			}
			return t
		},
		ThumbStyleFunc: func() core.Style { return knob(colors, s.On()) },
	})
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(8, Inset)}, Children: kids}
}

func (s OrderSwitch) Edge() core.Points { return ActionRow{Icon: s.Icon}.Edge() }

// OrderFact is a line of a page that only says something: a name and its value.
func OrderFact(cx *core.Scope, id string, label, value func() string) core.Node {
	colors := ColorsOf(cx)
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(44), Padding: core.Symmetric(8, Inset)}, Children: []core.Node{
		Label(label, TypeLabel.Merge(Grow), colors.Text, 2),
		Label(value, TypeBody.Merge(core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pct(60)}), colors.Faint, 1),
	}}
}

// OrderPress is a line of a page that opens what it says.
func OrderPress(cx *core.Scope, id string, label func() string, style core.Style, press func(), children ...core.Node) core.Node {
	colors := ColorsOf(cx)
	return base.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { press() }, Style: style, StyleFunc: func() core.Style {
		return core.Style{Active: &core.Style{Background: colors.Surface()}, FocusVisible: ui.FocusRing(-2)}
	}, Children: children}
}

// MenuRow is the face of a menu that opens from a whole row, which looks like an ActionRow that pushes.
type MenuRow struct {
	TestID      string
	Icon        Icon
	Text, Value func() string
}

func (m MenuRow) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	return core.View{TestID: m.TestID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(8, Inset), FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(21), AlignItems: core.AlignStart, FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(m.Icon, 21, colors.Muted)}},
		Label(m.Text, TypeLabel.Merge(core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pct(60)}), colors.Text, 1),
		Label(m.Value, TypeBody.Merge(Grow).Merge(core.Style{TextAlign: core.TextAlignEnd}), colors.Faint, 1),
		Push(cx),
	}}
}
