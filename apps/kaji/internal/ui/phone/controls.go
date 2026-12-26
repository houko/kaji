package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// buttonHeight is a button's and a dock's field.
const buttonHeight core.Points = 46

// Kind is a button's weight. Only the action that moves work forward is Primary.
type Kind uint8

const (
	Secondary Kind = iota
	Primary
	// Plain is a label alone.
	Plain
)

// Button is 46 points high. Grow shares a row's width with its neighbours.
type Button struct {
	TestID    string
	Text      func() string
	LabelFunc func() string
	Icon      Icon
	Kind      Kind
	Grow      bool
	Disabled  func() bool
	Busy      func() bool
	OnPress   func()
}

func (b Button) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	off := func() bool { return b.Disabled != nil && b.Disabled() }
	busy := func() bool { return b.Busy != nil && b.Busy() }
	tint := func() core.Color {
		switch b.Kind {
		case Primary:
			return colors.OnAccent()
		case Plain:
			return colors.Muted()
		}
		return colors.Text()
	}
	style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 7, MinHeight: core.Pt(buttonHeight), Padding: core.Symmetric(4, 10), MinWidth: core.Pt(Target)}.Merge(Rounded(radius))
	if b.Grow {
		style.FlexGrow, style.FlexShrink = 1, core.Shrink(1)
	}
	text := TypeButton
	if b.Kind == Plain {
		text.FontWeight = ui.Medium
	}
	label := b.LabelFunc
	if label == nil {
		label = b.Text
	}
	return base.Button{TestID: b.TestID, LabelFunc: label, Busy: b.Busy, Disabled: func() bool { return off() || busy() }, OnPress: func(core.PressEvent) { b.OnPress() },
		Style: style,
		StyleFunc: func() core.Style {
			s := core.Style{FocusVisible: focusRing2, Active: activeOpacity70}
			switch b.Kind {
			case Plain:
			case Primary:
				s.Background = colors.AccentFill()
				s.Active = &core.Style{Background: colors.Now().AccentPressed}
			default:
				s.Background = colors.Raised()
			}
			if off() {
				s.Opacity, s.Active = core.Alpha(.4), nil
			}
			return s
		},
		Children: []core.Node{core.Show{When: busy, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: tint} }, Else: func(*core.Scope) core.Node {
			var kids core.Group
			if b.Icon != nil {
				kids = append(kids, theme.IconOf(b.Icon, 18, tint))
			}
			if b.Text != nil {
				kids = append(kids, Label(b.Text, text.Merge(core.Style{TextAlign: core.TextAlignCenter, FlexShrink: core.Shrink(1)}), tint, 2))
			}
			return kids
		}}},
	}
}

// Buttons lays answers out side by side, each by the length of its label, and wraps the ones that do not fit.
func Buttons(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8}, Children: children}
}

// textAction is what a button that is only a text takes up.
var textAction = core.Style{MinWidth: core.Pt(Target), MinHeight: core.Pt(Target), Padding: core.Symmetric(0, 8), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}

// TextAction is a text button in the accent's color.
func TextAction(cx *core.Scope, id string, text func() string, press func()) core.Node {
	return base.Button{TestID: id, LabelFunc: text, OnPress: func(core.PressEvent) { press() }, Style: textAction, StyleFunc: Pressed(cx),
		Children: []core.Node{Label(text, TypeButton, ColorsOf(cx).AccentText, 1)}}
}

// IconButton is an icon in a finger's target.
type IconButton struct {
	TestID   string
	Icon     Icon
	Size     core.Points
	Label    func() string
	Tint     func() core.Color
	Disabled func() bool
	OnPress  func()
}

func (b IconButton) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	size, tint := b.Size, b.Tint
	if size == 0 {
		size = 22
	}
	if tint == nil {
		tint = colors.Muted
	}
	return base.Button{TestID: b.TestID, LabelFunc: b.Label, Disabled: b.Disabled, OnPress: func(core.PressEvent) { b.OnPress() },
		Style: core.Style{Width: core.Pt(Target), Height: core.Pt(Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}.Merge(Rounded(radius)), StyleFunc: Pressed(cx),
		Children: []core.Node{theme.IconOf(b.Icon, size, func() core.Color {
			if b.Disabled != nil && b.Disabled() {
				return colors.Disabled()
			}
			return tint()
		})}}
}

// PickerFace shows a choice that opens a menu or a sheet: an icon, the choice and a chevron.
func PickerFace(cx *core.Scope, icon Icon, text func() string, style core.Style) core.Node {
	colors := ColorsOf(cx)
	var kids []core.Node
	if icon != nil {
		kids = append(kids, theme.IconOf(icon, 18, colors.Muted))
	}
	kids = append(kids,
		Label(text, core.Style{FontSize: 15, LineHeight: 22, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}.Merge(style), colors.Text, 1),
		theme.Icon(lucide.ChevronDown, 14, colors.Faint))
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, MinHeight: core.Pt(Target), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: kids}
}

// Picker is a PickerFace that runs press.
func Picker(cx *core.Scope, id string, icon Icon, text func() string, style core.Style, press func()) core.Node {
	return base.Button{TestID: id, LabelFunc: text, OnPress: func(core.PressEvent) { press() }, Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: Pressed(cx), Children: []core.Node{PickerFace(cx, icon, text, style)}}
}

// segmentBar holds the choices of Segments and TabStrip.
var segmentBar = core.Style{Direction: core.Row, Padding: core.All(3)}.Merge(Rounded(radius))

// Segments picks one of a few choices of equal weight.
func Segments[T comparable](cx *core.Scope, idPrefix string, values []T, label func(T) string, id func(T) string, current func() T, set func(T)) core.Node {
	var kids []core.Node
	for _, v := range values {
		kids = append(kids, segment(cx, idPrefix+id(v), func() string { return label(v) }, func() bool { return current() == v }, core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.Symmetric(0, 4)}, func() { set(v) }))
	}
	return core.View{Role: core.RoleTabList, Style: segmentBar, StyleFunc: theme.Filled(ColorsOf(cx).CodeFill), Children: kids}
}

func segment(cx *core.Scope, id string, label func() string, on func() bool, width core.Style, press func()) core.Node {
	colors := ColorsOf(cx)
	name := Label(label, TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter, MaxWidth: core.Pct(100)}), nil, 1)
	name.StyleFunc = func() core.Style {
		if on() {
			return core.Style{Color: colors.Text(), FontWeight: ui.Semibold}
		}
		return core.Style{Color: colors.Muted(), FontWeight: ui.Medium}
	}
	name.AdjustsFontSizeToFit, name.MinimumFontScale = true, .8
	return base.Button{Role: core.RoleTab, TestID: id, LabelFunc: label, Selected: on, OnPress: func(core.PressEvent) { press() },
		Style: width.Merge(core.Style{Height: core.Pt(Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}).Merge(Rounded(9)),
		StyleFunc: func() core.Style {
			s := core.Style{FocusVisible: focusRingNeg2}
			if on() {
				s.Background = colors.TabFill()
			}
			return s
		},
		Children: []core.Node{name}}
}

// Field is a text field on the surface color that grows with its lines.
type Field struct {
	TestID      string
	Value       func() string
	OnChange    func(string)
	OnSubmit    func()
	Placeholder func() string
	// Label is the field's name for a screen reader, for one whose placeholder is an example. By default it is the placeholder.
	Label     func() string
	Disabled  func() bool
	Mono      bool
	Multiline bool
	// Exact takes the text as typed, as an address or the name of a branch or a variable needs: nothing is corrected or capitalized. Mono text is exact as well.
	Exact bool
	// Masked hides what is typed, as a secret needs.
	Masked   bool
	Keyboard core.KeyboardType
}

func (f Field) Render(cx *core.Scope) core.Node {
	style := core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MinHeight: core.Pt(Target), FontSize: 16}.Merge(Rounded(radius))
	if f.Mono {
		style.FontFamily, style.FontSize = ui.Mono, 14
	}
	if f.Multiline {
		// One line sits in the middle of the target.
		style.MaxHeight, style.LineHeight, style.Padding = core.Pt(132), 22, core.Symmetric(10, 12)
	}
	label := f.Label
	if label == nil {
		label = f.Placeholder
	}
	in := ui.Input{TestID: f.TestID, Value: f.Value, OnChange: f.OnChange, PlaceholderFunc: f.Placeholder, LabelFunc: label, Disabled: f.Disabled, Multiline: f.Multiline, Masked: f.Masked, KeyboardType: f.Keyboard, Style: style}
	if f.Mono || f.Exact {
		in.NoAutoCorrect, in.AutoCapitalize = true, core.AutoCapitalizeNone
	}
	if f.OnSubmit != nil {
		in.OnSubmit = func(string) { f.OnSubmit() }
	}
	return in
}

// SendButton sends the text beside it, faded until there is one.
func SendButton(cx *core.Scope, id string, label func() string, disabled func() bool, press func()) core.Node {
	colors := ColorsOf(cx)
	return base.Button{TestID: id, LabelFunc: label, Disabled: disabled, OnPress: func(core.PressEvent) { press() },
		Style: core.Style{Width: core.Pt(Target), Height: core.Pt(Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			if disabled() {
				return core.Style{Opacity: core.Alpha(.4)}
			}
			return core.Style{Active: activeOpacity70}
		},
		Children: []core.Node{core.View{Style: core.Style{Width: core.Pt(42), Height: core.Pt(42), CornerRadius: 21, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: theme.Filled(colors.AccentFill), Children: []core.Node{theme.Icon(lucide.ArrowUp, 21, colors.OnAccent)}}}}
}

// Dock holds a field at the page's foot.
func Dock(cx *core.Scope, children ...core.Node) core.Node {
	colors := ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 8, Padding: core.Symmetric(8, Inset), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}, Background: colors.Background()}
	}, Children: children}
}
