package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// Badge is a row's status, which its avatar shows once and nothing repeats in words.
type Badge uint8

const (
	NoBadge Badge = iota
	// Approve waits for a yes or no: a permission or a mission to accept.
	Approve
	// Question waits for an answer to a question or a plan.
	Question
	Failed
	Working
	Done
)

// Avatar is who or what a row is about: a person's initial in a circle, or an agent's or workspace's logo in a rounded square, with the status badge on its corner.
type Avatar struct {
	Name func() string
	// Logo draws a square with a mark in place of the initial.
	Logo  func() *core.SVG
	Size  core.Points
	Badge func() Badge
}

func (a Avatar) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	size := a.Size
	if size == 0 {
		size = avatarSize
	}
	face := core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}
	var mark core.Node
	if a.Logo != nil {
		face.CornerRadius = size / 4
		mark = theme.IconOf(a.Logo, size*21/40, colors.Text)
	} else {
		letter := Label(func() string { return Initial(a.Name()) }, core.Style{FontSize: size * 2 / 5, FontWeight: ui.Semibold}, colors.Muted, 1)
		letter.NoFontScaling = true
		mark = letter
	}
	return core.View{Style: face, StyleFunc: theme.Filled(colors.Raised), AccessibilityElementsHidden: func() bool { return true }, Children: []core.Node{
		mark,
		core.Show{When: func() bool { return a.Badge != nil && a.Badge() != NoBadge }, Then: func(cx *core.Scope) core.Node { return badge(cx, a.Badge) }},
	}}
}

// badge is a 16pt disc with a ring of the page's color round it.
func badge(cx *core.Scope, of func() Badge) core.Node {
	colors := ColorsOf(cx)
	return core.View{
		Style: core.Style{Position: core.Absolute, Right: core.Pt(-6), Bottom: core.Pt(-6), Width: core.Pt(20), Height: core.Pt(20), CornerRadius: 10, Padding: core.All(2)}, StyleFunc: theme.Filled(colors.Background),
		Children: []core.Node{core.View{Style: core.Style{Width: core.Pt(16), Height: core.Pt(16), CornerRadius: 8, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: func() core.Style {
			switch of() {
			case Approve, Question:
				return core.Style{Background: colors.WaitingFill()}
			case Failed:
				return core.Style{Background: colors.Danger()}
			case Done:
				return core.Style{Background: colors.Up()}
			}
			return core.Style{}
		}, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			mark := func(s string) core.Node {
				t := Label(func() string { return s }, core.Style{FontSize: 12, LineHeight: 16, FontWeight: ui.Bold}, colors.Background, 1)
				t.NoFontScaling = true
				return t
			}
			switch of() {
			case Approve:
				return mark("!")
			case Question:
				return mark("?")
			case Failed:
				return theme.Icon(lucide.X, 11, colors.Background)
			case Done:
				return theme.Icon(lucide.Check, 11, colors.Background)
			case Working:
				return ui.Spinner{Size: 14, LineWidth: 2, Tint: colors.Up}
			}
			return core.Group{}
		})}}},
	}
}

// Row is a line of any list: an avatar, a title with its place at the right, and what is going on under it. Below takes the row's width under its text, for an answer in place.
type Row struct {
	TestID    string
	LabelFunc func() string
	Avatar    Avatar
	Title     func() string
	Place     func() string
	// PlaceTint is the place's color, faint when nil.
	PlaceTint func() core.Color
	Detail    func() string
	// DetailTint is the second line's color, muted when nil.
	DetailTint func() core.Color
	DetailMono bool
	// Quiet sets the title in a lighter weight, for one who has nothing to do.
	Quiet func() bool
	// Roomy lets the second line wrap once, on a page with few rows.
	Roomy func() bool
	// DetailLines is how many lines the second line may take, 1 when nil.
	DetailLines func() int
	// End is at the right end of the second line.
	End core.Node
	// Action is a text action at the right end of the second line, whose target is the row's height.
	Action      *RowAction
	Below       core.Node
	OnPress     func()
	OnLongPress func(core.PressEvent)
}

// RowAction is a row's one text action.
type RowAction struct {
	TestID   string
	Text     func() string
	Shown    func() bool
	Disabled func() bool
	OnPress  func()
}

func (r Row) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	tint, placeTint := r.DetailTint, r.PlaceTint
	if tint == nil {
		tint = colors.Muted
	}
	if placeTint == nil {
		placeTint = colors.Faint
	}
	action := func() bool { return r.Action != nil && (r.Action.Shown == nil || r.Action.Shown()) }
	fill := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	title := Label(r.Title, TypeName.Merge(fill), colors.Text, 1)
	title.StyleFunc = func() core.Style {
		s := core.Style{Color: colors.Text()}
		if r.Quiet != nil && r.Quiet() {
			s.FontWeight = ui.Medium
		}
		return s
	}
	first := []core.Node{title}
	if r.Place != nil {
		first = append(first, Label(r.Place, TypeMeta.Merge(core.Style{MaxWidth: core.Pct(55), FlexShrink: core.NoShrink, TextAlign: core.TextAlignEnd}), placeTint, 1))
	}
	text := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10}, Children: first}}
	if r.Detail != nil {
		style := TypeBody
		if r.DetailMono {
			style = TypeMono.Merge(core.Style{LineHeight: 21})
		}
		lines := core.NewMemo(cx, func() int {
			n := 1
			if r.Roomy != nil && r.Roomy() {
				n = 2
			}
			if r.DetailLines != nil {
				n = max(n, r.DetailLines())
			}
			return n
		}).Get
		second := []core.Node{core.Dynamic(func(*core.Scope) core.Node { return Label(r.Detail, style.Merge(fill), tint, lines()) })}
		if r.End != nil {
			second = append(second, r.End)
		}
		text = append(text, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10}, StyleFunc: func() core.Style {
			if action() {
				return core.Style{Padding: core.Edges{Right: 88}}
			}
			return core.Style{}
		}, Children: second})
	}
	label := r.LabelFunc
	if label == nil {
		label = r.Title
	}
	main := base.Button{TestID: r.TestID, LabelFunc: label, OnPress: func(core.PressEvent) {
		if r.OnPress != nil {
			r.OnPress()
		}
	}, OnLongPress: r.OnLongPress,
		Style: core.Style{Direction: core.Row, Gap: 12, Padding: core.Edges{Top: 10, Left: Inset, Right: Inset, Bottom: 11}},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Inset()}, FocusVisible: ui.FocusRing(-2)}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Edges{Top: 1}}, Children: []core.Node{r.Avatar}},
			core.View{Style: fill, Children: text},
		}}
	kids := []core.Node{main}
	if r.Action != nil {
		a := r.Action
		kids = append(kids, core.Show{When: action, Then: func(cx *core.Scope) core.Node {
			off := func() bool { return a.Disabled != nil && a.Disabled() }
			return base.Button{TestID: a.TestID, LabelFunc: func() string { return a.Text() + ", " + r.Title() }, Disabled: a.Disabled, OnPress: func(core.PressEvent) { a.OnPress() },
				Style:     core.Style{Position: core.Absolute, Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0), MinWidth: core.Pt(96), Padding: core.Edges{Right: Inset, Bottom: 11}, AlignItems: core.AlignEnd, JustifyContent: core.JustifyEnd},
				StyleFunc: pressed(cx),
				Children: []core.Node{Label(a.Text, TypeButton, func() core.Color {
					if off() {
						return colors.Disabled()
					}
					return colors.AccentText()
				}, 1)}}
		}})
	}
	// The action overlays the pressable line only, not what the row holds under it.
	out := []core.Node{core.View{Children: kids}}
	if r.Below != nil {
		out = append(out, core.View{Style: core.Style{Padding: core.Edges{Left: TextEdge, Right: Inset}}, Children: []core.Node{r.Below}})
	}
	return core.View{Children: out}
}

func pressed(cx *core.Scope) func() core.Style {
	return func() core.Style {
		return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(2)}
	}
}

// Hairline separates rows from the text edge on. In a Section it hides after the last row.
func Hairline(cx *core.Scope, inset core.Points) core.Node {
	return core.View{Class: "last:hidden", Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Left: inset}, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(ColorsOf(cx).Line)}
}

// Lined is row and the hairline under it.
func Lined(cx *core.Scope, row core.Node) core.Node { return core.Group{row, Hairline(cx, TextEdge)} }

// SectionHeader names the rows under it, with their count when count is set.
func SectionHeader(cx *core.Scope, label func() string, count func() string) core.Node {
	colors := ColorsOf(cx)
	kids := []core.Node{core.Text{Role: core.RoleHeader, ContentFunc: label, MaxLines: 1, Style: TypeSection.Merge(core.Style{FlexShrink: core.Shrink(1)}), StyleFunc: theme.Colored(colors.Faint)}}
	if count != nil {
		kids = append(kids, Label(count, TypeMeta, colors.Faint, 1))
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 6, MinHeight: core.Pt(36), Padding: core.Edges{Left: Inset, Right: Inset, Bottom: 5}}, Children: kids}
}

// Icon is what an ActionRow and a header icon draw.
type Icon = func() *core.SVG

// ActionRow is a line that does or opens one thing: on an employee's page, in a sheet and in Settings.
type ActionRow struct {
	TestID string
	Icon   Icon
	// Leading replaces the icon.
	Leading   core.Node
	Text      func() string
	Value     func() string
	ValueMono bool
	// Push shows that it opens a page or a sheet, and Checked that it is the current choice.
	Push     bool
	Checked  func() bool
	Danger   bool
	Disabled func() bool
	OnPress  func()
}

func (r ActionRow) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	off := func() bool { return r.Disabled != nil && r.Disabled() }
	tone := func(normal func() core.Color) func() core.Color {
		return func() core.Color {
			switch {
			case off():
				return colors.Disabled()
			case r.Danger:
				return colors.Danger()
			}
			return normal()
		}
	}
	var kids []core.Node
	switch {
	case r.Leading != nil:
		kids = append(kids, core.View{Style: core.Style{Width: core.Pt(23), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{r.Leading}})
	case r.Icon != nil:
		kids = append(kids, core.View{Style: core.Style{Width: core.Pt(23), AlignItems: core.AlignStart, FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(r.Icon, 21, tone(colors.Muted))}})
	}
	kids = append(kids, Label(r.Text, TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), tone(colors.Text), 1))
	if r.Value != nil {
		style := TypeBody
		if r.ValueMono {
			style = TypeMono
		}
		kids = append(kids, Label(r.Value, style.Merge(core.Style{FlexShrink: core.Shrink(1), MaxWidth: core.Pct(55)}), colors.Faint, 1))
	}
	if r.Checked != nil {
		kids = append(kids, core.Show{When: r.Checked, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 18, colors.AccentText) }})
	}
	if r.Push {
		kids = append(kids, theme.Icon(lucide.ChevronRight, 18, colors.Border))
	}
	return base.Button{TestID: r.TestID, LabelFunc: r.Text, Selected: r.Checked, Disabled: r.Disabled, OnPress: func(core.PressEvent) { r.OnPress() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(48), Padding: core.Symmetric(6, Inset)},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Inset()}, FocusVisible: ui.FocusRing(-2)}
		},
		Children: kids}
}

// Actions is a list of ActionRows with the hairlines between them.
func Actions(cx *core.Scope, rows ...core.Node) core.Node {
	var kids []core.Node
	for _, r := range rows {
		if region, ok := core.WrapRegion(r, func(cx *core.Scope, built core.Node) core.Node {
			if built == nil {
				return nil
			}
			return core.Group{built, Hairline(cx, 51)}
		}); ok {
			kids = append(kids, region)
			continue
		}
		kids = append(kids, core.Group{r, Hairline(cx, 51)})
	}
	return core.View{Children: kids}
}
