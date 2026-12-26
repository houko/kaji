package preferences

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// SettingsPlain is a text that explains the control beside it, which only a wide page has room to say.
func SettingsPlain(cx *core.Scope, text core.Node) core.Node {
	if motion.Look.Use(cx) != nil {
		return core.Group{}
	}
	return text
}

// SettingsLine is a row of a settings card. Its title takes as many lines as it needs, as the phone's own settings do, and what stands at its end keeps to its half.
type SettingsLine struct {
	TestID        string
	Icon          phone.Icon
	Leading       core.Node
	Title, Detail func() string
	// Label names the row for assistive technology, its title and value when nil.
	Label  func() string
	Value  func() string
	End    core.Node
	Below  []core.Node
	Push   bool
	Danger bool
	Accent bool
	// Mono is for a title nobody reads as words, and Lines cuts one off, zero for none.
	Mono  bool
	Lines int
	// DetailLines cuts the second line off, zero for none: a skill describes itself in a paragraph meant for sessions.
	DetailLines int
	// Checked marks the current one of several.
	Checked  func() bool
	Disabled func() bool
	Role     core.Role
	OnPress  func()
}

// Edge is where the row's text starts.
func (l SettingsLine) Edge() core.Points {
	if l.Icon != nil || l.Leading != nil {
		return phone.LabelEdge
	}
	return phone.Inset
}

func (l SettingsLine) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	off := func() bool { return l.Disabled != nil && l.Disabled() }
	tint := func() core.Color {
		switch {
		case off():
			return colors.Disabled()
		case l.Danger:
			return colors.Danger()
		case l.Accent:
			return colors.AccentText()
		}
		return colors.Text()
	}
	var kids []core.Node
	slot := core.Style{Width: core.Pt(21), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}
	switch {
	case l.Leading != nil:
		kids = append(kids, core.View{Style: slot, Children: []core.Node{l.Leading}})
	case l.Icon != nil:
		kids = append(kids, core.View{Style: slot, Children: []core.Node{theme.IconOf(l.Icon, 21, func() core.Color {
			if off() || l.Danger || l.Accent {
				return tint()
			}
			return colors.Muted()
		})}})
	}
	face := phone.TypeLabel
	if l.Mono {
		face = face.Merge(core.Style{FontFamily: ui.Mono, FontSize: 14})
	}
	texts := []core.Node{phone.Label(l.Title, face, tint, l.Lines)}
	// Large text leaves a title and its value no room beside each other.
	stacked := func() bool { return cx.Env().FontScale() >= 1.3 }
	if l.Value != nil {
		texts = append(texts, core.Show{When: func() bool { return stacked() && l.Value() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(l.Value, phone.TypeBody, colors.Faint, 0) }})
	}
	if l.Detail != nil {
		texts = append(texts, core.Show{When: func() bool { return l.Detail() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(l.Detail, phone.TypeMeta, colors.Faint, l.DetailLines) }})
	}
	kids = append(kids, core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 1}, Children: texts})
	if l.Value != nil {
		kids = append(kids, core.Show{When: func() bool { return !stacked() }, Then: func(*core.Scope) core.Node {
			return phone.Label(l.Value, phone.TypeBody.Merge(core.Style{FlexShrink: core.Shrink(1), MaxWidth: core.Pct(50), TextAlign: core.TextAlignRight}), colors.Faint, 2)
		}})
	}
	if l.End != nil {
		kids = append(kids, core.View{Style: core.Style{FlexShrink: core.Shrink(1), MaxWidth: core.Pct(50), AlignItems: core.AlignEnd}, Children: []core.Node{l.End}})
	}
	if l.Checked != nil {
		kids = append(kids, core.Show{When: l.Checked, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 18, colors.AccentText) }})
	}
	if l.Push && l.OnPress != nil {
		kids = append(kids, phone.Push(cx))
	}
	style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(8, phone.Inset)}
	label := l.Label
	if label == nil {
		label = func() string {
			if l.Value != nil {
				if v := l.Value(); v != "" {
					return l.Title() + ", " + v
				}
			}
			return l.Title()
		}
	}
	id := l.TestID
	if len(l.Below) > 0 {
		id = ""
	}
	var head core.Node
	switch {
	case l.OnPress == nil:
		head = core.View{TestID: id, Style: style, Children: kids}
	case l.Role == core.RoleRadio:
		head = base.Radio{TestID: id, LabelFunc: label, Checked: l.Checked, Disabled: l.Disabled, OnChange: func(bool) { l.OnPress() }, Style: style, StyleFunc: settingsPressed(cx), Children: kids}
	default:
		head = base.Button{TestID: id, LabelFunc: label, Selected: l.Checked, Disabled: l.Disabled, OnPress: func(core.PressEvent) { l.OnPress() }, Style: style, StyleFunc: settingsPressed(cx), Children: kids}
	}
	if len(l.Below) == 0 {
		return head
	}
	return core.View{TestID: l.TestID, Children: []core.Node{head, core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Left: l.Edge(), Right: phone.Inset, Bottom: 10}}, Children: l.Below}}}
}

// SettingsPress is a surface that opens something, in the pressed color of a card's row.
func SettingsPress(cx *core.Scope, id string, label func() string, style core.Style, press func(), children ...core.Node) core.Node {
	return base.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { press() }, Style: style, StyleFunc: settingsPressed(cx), Children: children}
}

func settingsPressed(cx *core.Scope) func() core.Style {
	inset := phone.ColorsOf(cx).Inset
	return func() core.Style {
		return core.Style{Active: &core.Style{Background: inset()}, FocusVisible: ui.FocusRing(-2)}
	}
}
