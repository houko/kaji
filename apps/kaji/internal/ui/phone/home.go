package phone

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// commandLines is how much of a command a list shows before it is a page's to show.
const commandLines = 3

// AskRow is a Row that waits on the user: what it asks wraps, a command shows under it in the monospaced font, and Below holds the answers. Everything but the answers opens it.
type AskRow struct {
	TestID       string
	LabelFunc    func() string
	Avatar       Avatar
	Title, Place func() string
	// Detail is what it asks, cut after DetailLines, and in the text's color when Strong.
	Detail      func() string
	DetailLines int
	Strong      bool
	// Command is the command or the file it asks for, "" for none. OnFits hears whether all of it shows.
	Command func() string
	OnFits  func(bool)
	// Faded sets the command back once it is answered.
	Faded func() bool
	// Nested sets a row that belongs to the one above back by a smaller avatar.
	Nested bool
	// Action is a faint text at the right end of the second line, whose target is the height of both lines.
	Action  *RowAction
	Below   core.Node
	OnPress func()
}

func (r AskRow) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	fill := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	action := func() bool { return r.Action != nil && (r.Action.Shown == nil || r.Action.Shown()) }
	tint := colors.Muted
	if r.Strong {
		tint = colors.Text
	}
	first := []core.Node{Label(r.Title, TypeName.Merge(fill), colors.Text, 1)}
	if r.Place != nil {
		first = append(first, Label(r.Place, TypeMeta.Merge(core.Style{MaxWidth: core.Pct(55), FlexShrink: core.NoShrink, TextAlign: core.TextAlignEnd}), colors.Faint, 1))
	}
	lines := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10}, Children: first},
		core.View{StyleFunc: func() core.Style {
			if action() {
				return core.Style{Padding: core.Edges{Right: 88}}
			}
			return core.Style{}
		}, Children: []core.Node{Label(r.Detail, TypeBody, tint, r.DetailLines)}},
	}
	if r.Command != nil {
		lines = append(lines, core.Show{When: func() bool { return r.Command() != "" }, Then: func(*core.Scope) core.Node {
			text := func() core.Color {
				if r.Faded != nil && r.Faded() {
					return colors.Faint()
				}
				return colors.Text()
			}
			return core.View{Style: core.Style{Margin: core.Edges{Top: 3}}, Children: []core.Node{Label(r.Command, TypeMono, text, commandLines), r.measure()}}
		}})
	}
	size := r.Avatar.Size
	if size == 0 {
		size = avatarSize
	}
	if r.Nested {
		size = 28
	}
	r.Avatar.Size = size
	label := r.LabelFunc
	if label == nil {
		label = r.Title
	}
	kids := []core.Node{base.Button{TestID: r.TestID, LabelFunc: label, OnPress: func(core.PressEvent) { r.OnPress() },
		Style: core.Style{Direction: core.Row, Gap: 12, Padding: core.Edges{Top: 10, Left: Inset, Right: Inset, Bottom: 9}},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Surface()}, FocusVisible: ui.FocusRing(cx, -2)}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(avatarSize), AlignItems: core.AlignEnd, Padding: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, Children: []core.Node{r.Avatar}},
			core.View{Style: fill, Children: lines},
		}}}
	if a := r.Action; a != nil {
		kids = append(kids, core.Show{When: action, Then: func(cx *core.Scope) core.Node {
			return base.Button{TestID: a.TestID, LabelFunc: func() string { return a.Text() + ", " + r.Title() }, OnPress: func(core.PressEvent) { a.OnPress() },
				Style:     core.Style{Position: core.Absolute, Right: core.Pt(0), Top: core.Pt(0), Height: core.Pt(56), MinWidth: core.Pt(96), Padding: core.Edges{Right: Inset, Bottom: 3}, AlignItems: core.AlignEnd, JustifyContent: core.JustifyEnd},
				StyleFunc: pressed(cx),
				Children:  []core.Node{Label(a.Text, TypeBody, colors.Faint, 1)}}
		}})
	}
	out := []core.Node{core.View{Children: kids}}
	if r.Below != nil {
		out = append(out, core.View{Style: core.Style{Padding: core.Edges{Left: TextEdge, Right: Inset, Bottom: 11}}, Children: []core.Node{r.Below}})
	}
	return core.View{Children: out}
}

// measure lays the command out again without a limit, unseen, as platforms report the last of a cut text's lines as if it held the rest.
func (r AskRow) measure() core.Node {
	if r.OnFits == nil {
		return nil
	}
	// A line holds at least 26 characters on the narrowest phone, so a short command needs no second layout.
	long := func() bool {
		s := r.Command()
		return utf8.RuneCountInString(s) > 60 || strings.Contains(s, "\n")
	}
	return core.Show{When: long, Then: func(*core.Scope) core.Node {
		t := core.Text{ContentFunc: r.Command, Style: TypeMono, OnTextLayout: func(lines []core.TextLine) { r.OnFits(len(lines) <= commandLines) }}
		return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Opacity: core.Alpha(0)}, PointerEvents: core.PointerEventsNone,
			AccessibilityElementsHidden: func() bool { return true }, ImportantForAccessibility: core.ImportantNoHideDescendants, Children: []core.Node{t}}
	}}
}

// narrow is the window width under which two buttons of equal width are too narrow for their labels.
const narrow core.Points = 360

// Halves shares a line between buttons of equal width, for answers of equal standing. On the narrowest phones each is as wide as its label asks, so that none wraps.
func Halves(cx *core.Scope, children ...core.Node) core.Node {
	env := cx.Env()
	kids := make([]core.Node, len(children))
	for i, c := range children {
		kids[i] = core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style {
			if env.Window().Width < narrow {
				return core.Style{}
			}
			return core.Style{FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
		}, Children: []core.Node{c}}
	}
	return core.View{Style: core.Style{Direction: core.Row, Gap: 8, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: kids}
}

// Outcome stands in for the answers once one is given, at their height.
func Outcome(cx *core.Scope, id string, text func() string) core.Node {
	colors := ColorsOf(cx)
	shown := core.NewAnimatedValue(cx, 1)
	if !ui.ReduceMotion(cx) {
		shown.Set(0)
		cx.StartAnimation(core.Timing(shown, 1, core.TimingConfig{Duration: 120 * time.Millisecond}), nil)
	}
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(buttonHeight), Animated: &core.AnimatedStyle{Opacity: shown}}, Children: []core.Node{
		ui.Icon(lucide.Check, 18, colors.Up), Label(text, TypeBody, colors.Muted, 1),
	}}
}

// MenuIcon is the face of a header's menu, in a finger's target.
func MenuIcon(cx *core.Scope, icon Icon, size core.Points, width core.Points) core.Node {
	return core.View{Style: core.Style{Width: core.Pt(width), Height: core.Pt(Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{ui.IconOf(icon, size, ColorsOf(cx).Muted)}}
}

// Switch is on or off, in the size the compact layout draws on every platform.
type Switch struct {
	TestID   string
	Label    func() string
	Checked  func() bool
	Disabled func() bool
	OnChange func(bool)
}

func (s Switch) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	move := core.Transition{Duration: 160 * time.Millisecond, Easing: core.EaseOut, Properties: core.TransitionBackground | core.TransitionTransform}
	if ui.ReduceMotion(cx) {
		move = core.Transition{}
	}
	return base.Switch{TestID: s.TestID, LabelFunc: s.Label, Checked: s.Checked, Disabled: s.Disabled, OnChange: s.OnChange,
		Style: core.Style{Padding: core.Symmetric(8, 4), Margin: core.Symmetric(-8, -4)},
		TrackStyleFunc: func() core.Style {
			return track(colors, s.Checked()).Merge(core.Style{Transition: move})
		},
		ThumbStyleFunc: func() core.Style {
			k := knob(colors, s.Checked()).Merge(core.Style{Transition: move})
			if s.Checked() {
				k.Transform = core.Transform{TranslateX: 18}
			}
			return k
		}}
}

// track and knob are a switch's parts: the ink under a knob of the ground while it is on.
func track(colors Colors, on bool) core.Style {
	s := core.Style{Width: core.Pt(46), Height: core.Pt(28), CornerRadius: 14, Padding: core.All(2), Background: colors.Surface3()}
	if on {
		s.Background = colors.AccentFill()
	}
	return s
}

func knob(colors Colors, on bool) core.Style {
	s := core.Style{Width: core.Pt(24), Height: core.Pt(24), CornerRadius: 12, Background: core.RGB(0xFFFFFF)}
	if on {
		s.Background = colors.OnAccent()
	}
	return s
}

// WriteSheet is a bottom sheet to write in: it sits on the keyboard, and as its text grows up to 60 points below the status bar, what is above and under the text stays. Its text must be able to shrink.
type WriteSheet struct {
	TestID   string
	Open     func() bool
	OnClose  func()
	Label    func() string
	Children []core.Node
}

func (s WriteSheet) Render(cx *core.Scope) core.Node {
	env := cx.Env()
	return ui.Sheet{TestID: s.TestID, Open: s.Open, OnClose: s.OnClose, CloseOnSwipe: true, LabelFunc: s.Label,
		Style: sheetCorners,
		StyleFunc: func() core.Style {
			return core.Style{MaxHeight: core.Pt(max(240, env.Window().Height-env.SafeArea().Top-60-env.KeyboardHeight()))}
		},
		// The sheet's own side padding would keep a hairline from its edges, and its gap under the grabber the first row from the top. A Gap of 0 leaves the default.
		Children: []core.Node{core.View{Style: core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Margin: core.Edges{Top: -12, Left: -Inset, Right: -Inset, Bottom: -6}}, Children: s.Children}},
	}
}
