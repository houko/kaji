package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// Tone is what a thread's second line says, which is its color.
type Tone uint8

const (
	// ToneRead is a result the user has seen, ToneUnread one they have not, with a blue dot and time.
	ToneRead Tone = iota
	ToneUnread
	ToneRunning
	ToneFailed
	ToneWaiting
	// ToneQueued is a message of the user's that has not left the phone.
	ToneQueued
)

// SwipeAction is an action behind a thread. No action answers a request.
type SwipeAction struct {
	TestID string
	Text   func() string
	Icon   Icon
	// Stops marks the one that ends work.
	Stops   bool
	OnPress func()
}

// ThreadRow is one conversation of the Control list: who, on what, when something last happened in it, and what it says now.
type ThreadRow struct {
	TestID    string
	LabelFunc func() string
	Avatar    core.Node
	// Name is a person's name, with what they work on in Work, or a session's task without Work, with its project in Project.
	Name, Work, Project func() string
	Time                func() string
	Tone                func() Tone
	Preview             func() string
	// Lines is how many lines the preview may take, 1 when nil.
	Lines func() int
	// Action is the one thing to do about it from the list.
	Action *RowAction
	// Swipe are the actions behind the row's end, of which Group keeps one row's open. Menu is what holding the row opens.
	Swipe func() []SwipeAction
	Group *ui.SwipeActionsGroup
	Menu  []core.Node
	// Unlined leaves out the hairline, under the last row.
	Unlined func() bool
	// Shown marks the conversation that stands beside the list.
	Shown   func() bool
	OnPress func()
}

func (r ThreadRow) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	ground := func() core.Color {
		if r.Shown != nil && r.Shown() {
			return colors.Surface()
		}
		return colors.Background()
	}
	menu := core.NewSignal(cx, false)
	row := r.line(cx, func() {
		if len(r.Menu) > 0 {
			menu.Set(true)
		}
	})
	if r.Swipe != nil {
		row = base.SwipeActions{Group: r.Group, FullSwipeDisabled: true, NoContextMenu: true, ActionWidth: 78, Child: row, ContentStyleFunc: theme.Filled(ground),
			TrailingFunc: func() []base.SwipeAction {
				acts := r.Swipe()
				out := make([]base.SwipeAction, len(acts))
				for i, a := range acts {
					fill, tint := colors.Surface3, colors.Text
					if i > 0 {
						fill = colors.Surface2
					}
					if a.Stops {
						fill, tint = colors.Danger, colors.Background
					}
					out[i] = base.SwipeAction{Name: a.TestID, TestID: a.TestID, LabelFunc: a.Text, OnPress: a.OnPress, StyleFunc: theme.Filled(fill),
						Content: core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 3, Padding: core.Symmetric(0, 6)}, Children: []core.Node{
							theme.IconOf(a.Icon, 21, tint), Label(a.Text, TypeTab, tint, 1),
						}}}
				}
				return out
			}}
	}
	if len(r.Menu) == 0 {
		return row
	}
	return ui.ContextMenu{Open: menu.Get, OnOpenChange: func(o bool, _ base.Reason) { menu.Set(o) }, Trigger: row, Children: r.Menu}
}

func (r ThreadRow) line(cx *core.Scope, hold func()) core.Node {
	colors := ColorsOf(cx)
	tone := func() Tone {
		if r.Tone == nil {
			return ToneRead
		}
		return r.Tone()
	}
	acts := func() bool { return r.Action != nil && (r.Action.Shown == nil || r.Action.Shown()) }
	shrink := core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	first := []core.Node{Label(r.Name, TypeName.Merge(shrink), colors.Text, 1)}
	if r.Work != nil {
		// The name keeps its letters and what they work on is cut.
		first = []core.Node{Label(r.Name, TypeName.Merge(core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pct(60)}), colors.Text, 1), Label(r.Work, TypeWork.Merge(shrink), colors.Muted, 1)}
	}
	when := Label(r.Time, TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink, Margin: core.Edges{Left: 6}, AutoMargin: core.SideLeft}), nil, 1)
	when.StyleFunc = func() core.Style {
		if tone() == ToneUnread {
			return core.Style{Color: colors.Unread(), FontWeight: ui.Semibold}
		}
		return core.Style{Color: colors.Faint()}
	}
	says := func() core.Color {
		switch tone() {
		case ToneUnread:
			return colors.Text()
		case ToneRunning:
			return colors.Up()
		case ToneFailed:
			return colors.Danger()
		case ToneWaiting:
			return colors.Waiting()
		case ToneQueued:
			return colors.Muted()
		}
		return colors.Faint()
	}
	project := func() string {
		if r.Project == nil {
			return ""
		}
		return r.Project()
	}
	named := core.NewMemo(cx, func() bool { return project() != "" }).Get
	lines := core.NewMemo(cx, func() int {
		if r.Lines == nil {
			return 1
		}
		return r.Lines()
	}).Get
	preview := core.Dynamic(func(*core.Scope) core.Node {
		n := lines()
		line := Label(r.Preview, TypeBody.Merge(Grow), says, n)
		if !named() {
			return line
		}
		if n > 1 {
			// The lines after the first start under the project.
			line.ContentFunc = nil
			line.SpansFunc = func() []core.Span {
				return []core.Span{{Content: project(), Style: core.Style{FontWeight: ui.Medium, Color: colors.Muted(), Padding: core.Edges{Right: 14}}}, {Content: r.Preview()}}
			}
			return line
		}
		return core.View{Style: Grow.Merge(core.Style{Direction: core.Row, Gap: 14}), Children: []core.Node{
			Label(project, TypeBody.Merge(core.Style{FontWeight: ui.Medium, MaxWidth: core.Pct(45), FlexShrink: core.NoShrink}), colors.Muted, 1), line,
		}}
	})
	second := []core.Node{core.Show{When: func() bool { return tone() == ToneQueued }, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.ClockArrowUp, 15, colors.Muted) }}}
	second = append(second, preview, core.Show{When: func() bool { return tone() == ToneUnread }, Then: func(*core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5, FlexShrink: core.NoShrink, Margin: core.Edges{Top: 6}}, StyleFunc: theme.Filled(colors.Unread)}
	}})
	label := r.LabelFunc
	if label == nil {
		label = r.Name
	}
	kids := []core.Node{base.Button{TestID: r.TestID, LabelFunc: label, OnPress: func(core.PressEvent) { r.OnPress() }, OnLongPress: func(core.PressEvent) { hold() },
		Style: core.Style{Direction: core.Row, Gap: 12, Padding: core.Edges{Top: 9, Left: Inset}},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Surface()}, FocusVisible: focusRingNeg2}
		},
		Children: []core.Node{
			r.Avatar,
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.Edges{Right: Inset, Bottom: 13}, MinHeight: core.Pt(60), Borders: core.Edges{Bottom: 1}}, StyleFunc: func() core.Style {
				if r.Unlined != nil && r.Unlined() {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Background()}}
				}
				return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 7}, Children: append(first, when)},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8}, StyleFunc: func() core.Style {
					if acts() {
						return core.Style{Padding: core.Edges{Right: 76}}
					}
					return core.Style{}
				}, Children: second},
			}},
		}}}
	if a := r.Action; a != nil {
		kids = append(kids, core.Show{When: acts, Then: func(cx *core.Scope) core.Node { return rowAction(cx, a, r.Name) }})
	}
	return core.View{Children: kids}
}

// rowAction is a row's text action, whose target is the last 96 points of the row at its full height.
func rowAction(cx *core.Scope, a *RowAction, of func() string) core.Node {
	colors := ColorsOf(cx)
	return base.Button{TestID: a.TestID, LabelFunc: func() string { return a.Text() + ", " + of() }, Disabled: a.Disabled, OnPress: func(core.PressEvent) { a.OnPress() },
		Style:     core.Style{Position: core.Absolute, Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0), MinWidth: core.Pt(96), Padding: core.Edges{Right: Inset, Bottom: 13}, AlignItems: core.AlignEnd, JustifyContent: core.JustifyEnd},
		StyleFunc: Pressed(cx),
		Children: []core.Node{Label(a.Text, TypeButton, func() core.Color {
			if a.Disabled != nil && a.Disabled() {
				return colors.Disabled()
			}
			return colors.AccentText()
		}, 1)}}
}
