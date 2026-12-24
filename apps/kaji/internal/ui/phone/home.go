package phone

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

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
