package phone

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// Avatar is who or what a row is about where neither a portrait (FaceAvatar) nor a project's tile (TileAvatar) is known: an initial in a circle, or a mark in a rounded square.
type Avatar struct {
	Name func() string
	// Logo draws a square with a mark in place of the initial.
	Logo   func() *core.SVG
	Size   core.Points
	Badge  func() Badge
	Behind func() core.Color
}

func (a Avatar) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	size := a.Size
	if size == 0 {
		size = avatarSize
	}
	face := core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
	var mark core.Node
	if a.Logo != nil {
		face = face.Merge(Rounded(size * 28 / 100))
		mark = theme.IconOf(a.Logo, size*52/100, colors.Text)
	} else {
		letter := Label(func() string { return Initial(a.Name()) }, core.Style{FontSize: size * 2 / 5, FontWeight: ui.Semibold}, colors.Muted, 1)
		letter.NoFontScaling = true
		mark = letter
	}
	return avatar(cx, size, a.Badge, a.Behind, core.View{Style: face, StyleFunc: theme.Filled(colors.Raised), Children: []core.Node{mark}})
}

// Row is a line of any list: an avatar, a title with its place at the right, and what is going on under it. Below takes the row's width under its text, for an answer in place.
type Row struct {
	TestID    string
	LabelFunc func() string
	Avatar    core.Node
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
	title := Label(r.Title, TypeName.Merge(Grow), colors.Text, 1)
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
			style = TypeMono.Merge(core.Style{LineHeight: 22})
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
		second := []core.Node{core.Dynamic(func(*core.Scope) core.Node { return Label(r.Detail, style.Merge(Grow), tint, lines()) })}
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
		Style: core.Style{Direction: core.Row, Gap: 12, Padding: core.Edges{Top: 9, Left: Inset, Right: Inset, Bottom: 9}, MinHeight: core.Pt(68)},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Surface()}, FocusVisible: focusRingNeg2}
		},
		Children: []core.Node{
			r.Avatar,
			core.View{Style: Grow, Children: text},
		}}
	kids := []core.Node{main}
	if r.Action != nil {
		a := r.Action
		kids = append(kids, core.Show{When: action, Then: func(cx *core.Scope) core.Node {
			off := func() bool { return a.Disabled != nil && a.Disabled() }
			return base.Button{TestID: a.TestID, LabelFunc: func() string { return a.Text() + ", " + r.Title() }, Disabled: a.Disabled, OnPress: func(core.PressEvent) { a.OnPress() },
				Style:     core.Style{Position: core.Absolute, Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0), MinWidth: core.Pt(96), Padding: core.Edges{Right: Inset, Bottom: 11}, AlignItems: core.AlignEnd, JustifyContent: core.JustifyEnd},
				StyleFunc: Pressed(cx),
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

var (
	focusRing2       = ui.FocusRing(2)
	focusRingNeg2    = ui.FocusRing(-2)
	activeOpacity70  = &core.Style{Opacity: core.Alpha(.7)}
	hoverOpacity85   = &core.Style{Opacity: core.Alpha(.85)}
	pressedStyleVal  = core.Style{Hover: hoverOpacity85, Active: activeOpacity70, FocusVisible: focusRing2}
	pressedStyleFunc = func() core.Style { return pressedStyleVal }
)

// Pressed is how a target of the kit looks under a finger, under the pointer of a tablet and with the focus.
func Pressed(cx *core.Scope) func() core.Style {
	return pressedStyleFunc
}

// Hairline separates rows from the text edge on. In a Section it hides after the last row.
func Hairline(cx *core.Scope, inset core.Points) core.Node {
	return core.View{Class: "last:hidden", Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Left: inset}, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(ColorsOf(cx).Line)}
}

// Card is a surface that groups rows of one kind, each with a hairline from its label's edge (Actions). It stands Inset from the page's sides.
func Card(cx *core.Scope, id string, rows ...core.Node) core.Node {
	return core.View{TestID: id, Style: core.Style{Margin: core.Symmetric(0, Inset), Overflow: core.Hidden}.Merge(Rounded(RadiusCard)), StyleFunc: theme.Filled(ColorsOf(cx).Surface), Children: []core.Node{Actions(cx, rows...)}}
}

// CardTitle names the card under it, on the edge of its rows.
func CardTitle(cx *core.Scope, label func() string) core.Node {
	return core.Text{Role: core.RoleHeader, ContentFunc: label, MaxLines: 2, Style: TypeSection.Merge(core.Style{Margin: core.Edges{Top: 18, Bottom: 7}, Padding: core.Symmetric(0, 2*Inset)}), StyleFunc: theme.Colored(ColorsOf(cx).Muted)}
}

// Panel is a surface like Card, for what is not a list of rows.
func Panel(cx *core.Scope, id string, children ...core.Node) core.Node {
	return core.View{TestID: id, Style: core.Style{Margin: core.Symmetric(0, Inset), Padding: core.All(14)}.Merge(Rounded(RadiusCard)), StyleFunc: theme.Filled(ColorsOf(cx).Surface), Children: children}
}

// Lined is row and the hairline under it.
func Lined(cx *core.Scope, row core.Node) core.Node { return core.Group{row, Hairline(cx, TextEdge)} }

// SectionHeader names the rows under it, with their count when count is set.
func SectionHeader(cx *core.Scope, label func() string, count func() string) core.Node {
	colors := ColorsOf(cx)
	kids := []core.Node{core.Text{Role: core.RoleHeader, ContentFunc: label, MaxLines: 1, Style: TypeSection.Merge(core.Style{FlexShrink: core.Shrink(1)}), StyleFunc: theme.Colored(colors.Muted)}}
	if count != nil {
		kids = append(kids, Label(count, TypeMeta, colors.Faint, 1))
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 6, MinHeight: core.Pt(40), Padding: core.Edges{Left: Inset, Right: Inset, Bottom: 6}}, Children: kids}
}

// Icon is what an ActionRow and a header icon draw.
type Icon = func() *core.SVG

// ActionRow is a line that does or opens one thing: on an employee's page, in a sheet and in Settings.
type ActionRow struct {
	TestID string
	Icon   Icon
	// Leading replaces the icon.
	Leading core.Node
	Text    func() string
	// CutStart cuts a text that is too long at its start, for a path, whose end names the file.
	CutStart  bool
	Value     func() string
	ValueMono bool
	// End stands where the value does, for one of more than a text.
	End core.Node
	// Push shows that it opens a page or a sheet, and Checked that it is the current choice.
	Push     bool
	Checked  func() bool
	Danger   bool
	Disabled func() bool
	OnPress  func()
}

// Spoken is a row's label for assistive technology, which reads it instead of the texts in the row. It joins the parts that are not empty.
func Spoken(parts ...string) string {
	first := ""
	count := 0
	total := 0
	for _, p := range parts {
		if p == "" {
			continue
		}
		if count == 0 {
			first = p
		}
		count++
		total += len(p)
	}
	if count == 0 {
		return ""
	}
	if count == 1 {
		return first
	}
	var b strings.Builder
	b.Grow(total + (count-1)*2)
	wrote := false
	for _, p := range parts {
		if p == "" {
			continue
		}
		if wrote {
			b.WriteString(", ")
		}
		b.WriteString(p)
		wrote = true
	}
	return b.String()
}

// Edge is where the row's label starts.
func (r ActionRow) Edge() core.Points {
	if r.Icon == nil && r.Leading == nil {
		return Inset
	}
	return LabelEdge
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
		kids = append(kids, core.View{Style: core.Style{Width: core.Pt(21), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{r.Leading}})
	case r.Icon != nil:
		kids = append(kids, core.View{Style: core.Style{Width: core.Pt(21), AlignItems: core.AlignStart, FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(r.Icon, 21, tone(colors.Muted))}})
	}
	text := Label(r.Text, TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), tone(colors.Text), 1)
	if r.CutStart {
		text.EllipsizeMode = core.EllipsizeHead
	}
	kids = append(kids, text)
	if r.Value != nil {
		style := TypeBody
		if r.ValueMono {
			style = TypeMono
		}
		kids = append(kids, Label(r.Value, style.Merge(core.Style{FlexShrink: core.Shrink(1), MaxWidth: core.Pct(55)}), colors.Faint, 1))
	}
	if r.End != nil {
		kids = append(kids, r.End)
	}
	if r.Checked != nil {
		kids = append(kids, core.Show{When: r.Checked, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 18, colors.AccentText) }})
	}
	if r.Push {
		kids = append(kids, Push(cx))
	}
	// A button is read by its label alone, without the texts in it.
	label := func() string {
		if r.Value != nil {
			if value := r.Value(); value != "" {
				return r.Text() + ", " + value
			}
		}
		return r.Text()
	}
	return base.Button{TestID: r.TestID, LabelFunc: label, Selected: r.Checked, Disabled: r.Disabled, OnPress: func(core.PressEvent) { r.OnPress() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(6, Inset)},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Inset()}, FocusVisible: focusRingNeg2}
		},
		Children: kids}
}

// Push is the chevron of a row that opens a page.
func Push(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronRight, 18, ColorsOf(cx).Faint) }

// Actions is a list of ActionRows with the hairlines between them, each from the edge of the label over it.
func Actions(cx *core.Scope, rows ...core.Node) core.Node {
	var kids []core.Node
	for _, r := range rows {
		if region, ok := core.WrapRegion(r, func(cx *core.Scope, built core.Node) core.Node {
			if built == nil {
				return nil
			}
			return core.Group{built, Hairline(cx, rowEdge(built))}
		}); ok {
			kids = append(kids, region)
			continue
		}
		kids = append(kids, core.Group{r, Hairline(cx, rowEdge(r))})
	}
	return core.View{Children: kids}
}

func rowEdge(row core.Node) core.Points {
	if r, ok := row.(interface{ Edge() core.Points }); ok {
		return r.Edge()
	}
	return LabelEdge
}
