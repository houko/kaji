package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// settingsRowHeight is an ActionRow's height in Settings, whose list is longer than a sheet's.
const settingsRowHeight core.Points = 44

// SettingsRow is an ActionRow of Settings' list. With Open set it folds the rows of its group in and out under it instead of opening a page.
type SettingsRow struct {
	ActionRow
	Open func() bool
}

func (r SettingsRow) Render(cx *core.Scope) core.Node {
	row := r.ActionRow.Render(cx).(base.Button)
	row.Style.MinHeight = core.Pt(settingsRowHeight)
	if r.Open != nil {
		row.Expanded = r.Open
		row.Children = append(row.Children, theme.IconOf(func() *core.SVG {
			if r.Open() {
				return lucide.ChevronDown()
			}
			return lucide.ChevronRight()
		}, 18, ColorsOf(cx).Border))
	}
	return row
}

// NoIcon keeps a row's text on the edge of its neighbours' when it has no icon of its own, as the rows of an open group have.
func NoIcon() core.Node { return core.View{} }

// IconMenuFace is the face of a header icon that opens a menu, as large as an IconButton.
func IconMenuFace(cx *core.Scope, icon Icon) core.Node {
	return core.View{Style: core.Style{Width: core.Pt(Target), Height: core.Pt(Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.IconOf(icon, 22, ColorsOf(cx).Muted)}}
}

// Empty fills a page that has nothing to list yet: what is missing, why, and what to do about it.
func Empty(cx *core.Scope, id string, icon Icon, title, detail func() string, actions ...core.Node) core.Node {
	colors := ColorsOf(cx)
	kids := []core.Node{
		core.View{Style: core.Style{Width: core.Pt(52), Height: core.Pt(52), CornerRadius: 13, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Margin: core.Edges{Bottom: 8}}, StyleFunc: theme.Filled(colors.Raised), Children: []core.Node{theme.IconOf(icon, 26, colors.Muted)}},
		Label(title, TypeName.Merge(core.Style{TextAlign: core.TextAlignCenter}), colors.Text, 0),
	}
	if detail != nil {
		kids = append(kids, Label(detail, TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(300)}), colors.Muted, 0))
	}
	if len(actions) > 0 {
		kids = append(kids, core.View{Style: core.Style{Gap: 8, Margin: core.Edges{Top: 14}, Width: core.Pct(100), MaxWidth: core.Pt(300)}, Children: actions})
	}
	return core.View{TestID: id, Style: Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 4, Padding: core.All(32)}), Children: kids}
}

// Editor is a page's text file: mono, tall enough to read and scrolling inside itself. Its height is fixed, as a MaxHeight that cuts a long text leaves its container as tall as the whole text.
type Editor struct {
	TestID      string
	Value       func() string
	OnChange    func(string)
	Label       func() string
	Placeholder func() string
	Height      core.Points
}

func (e Editor) Render(cx *core.Scope) core.Node {
	height := e.Height
	if height == 0 {
		height = 220
	}
	return ui.Input{TestID: e.TestID, Value: e.Value, OnChange: e.OnChange, LabelFunc: e.Label, PlaceholderFunc: e.Placeholder, Multiline: true,
		Style: core.Style{Height: core.Pt(height), FontFamily: ui.Mono, FontSize: 14, CornerRadius: radius, Padding: core.Symmetric(10, 12)}}
}

// MonoBox shows a whole command, scrolling inside itself past twelve lines.
func MonoBox(cx *core.Scope, id string, text func() string) core.Node {
	colors := ColorsOf(cx)
	return core.Scroll{TestID: id, Style: core.Style{MaxHeight: core.Pt(12*21 + 24), CornerRadius: radius, BorderWidth: 1, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
	}, Children: []core.Node{core.Text{ContentFunc: text, Selectable: core.SelectableOn, Style: TypeMonoBox.Merge(core.Style{Padding: core.Symmetric(11, 14)}), StyleFunc: theme.Colored(colors.Text)}}}
}

// DangerAction is a text button that stops or removes something.
func DangerAction(cx *core.Scope, id string, text func() string, disabled func() bool, press func()) core.Node {
	colors := ColorsOf(cx)
	return base.Button{TestID: id, LabelFunc: text, Disabled: disabled, OnPress: func(core.PressEvent) { press() }, Style: core.Style{MinHeight: core.Pt(Target), Padding: core.Symmetric(0, 8), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: pressed(cx),
		Children: []core.Node{Label(text, TypeButton, func() core.Color {
			if disabled != nil && disabled() {
				return colors.Disabled()
			}
			return colors.Danger()
		}, 1)}}
}

// Pad gives what a Column holds besides rows and headers the page's side padding.
func Pad(gap core.Points, children ...core.Node) core.Node {
	return core.View{Style: core.Style{Gap: gap, Padding: core.Symmetric(0, Inset)}, Children: children}
}

// TabStrip is Segments whose widths follow their names, for a page's tabs, which are too long in some languages to share a narrow phone equally.
func TabStrip(cx *core.Scope, id string, options func() []ui.Option[string], current func() string, set func(string)) core.Node {
	colors := ColorsOf(cx)
	return core.View{TestID: id, Role: core.RoleTabList, Style: core.Style{Direction: core.Row, Padding: core.All(3), CornerRadius: radius}, StyleFunc: theme.Filled(colors.Raised), Children: []core.Node{
		core.Each(options, func(o ui.Option[string]) string { return o.Value }, func(cx *core.Scope, item func() ui.Option[string], _ func() int) core.Node {
			label := func() string { return item().Label }
			on := func() bool { return current() == item().Value }
			name := Label(label, TypeButton.Merge(core.Style{FontWeight: ui.Medium}), nil, 1)
			name.StyleFunc = func() core.Style {
				s := core.Style{Color: colors.Muted()}
				if on() {
					s.Color = colors.Text()
				}
				if cx.Env().Window().Width < 360 {
					s.FontSize = TypeTab.FontSize
				}
				return s
			}
			return base.Button{Role: core.RoleTab, TestID: item().TestID, LabelFunc: label, Selected: on, OnPress: func(core.PressEvent) { set(item().Value) },
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Height: core.Pt(38), Padding: core.Symmetric(0, 6), CornerRadius: 6, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				StyleFunc: func() core.Style {
					if on() {
						return core.Style{Background: colors.Border()}
					}
					return core.Style{}
				},
				Children: []core.Node{name}}
		}),
	}}
}
