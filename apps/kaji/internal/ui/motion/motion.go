// Package motion coordinates Kaji's transitions on NSGo's display clock.
package motion

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	feedbackDuration = 110 * time.Millisecond
	swapDuration     = 180 * time.Millisecond
	reflowDuration   = 210 * time.Millisecond
)

// Track only the signals that identify the surface, never its changing contents. Skip the first render.
func onChange(cx *core.Scope, track, play func()) {
	mounted := false
	cx.Effect(func() {
		track()
		if mounted && !ui.ReduceMotion(cx) {
			cx.Untrack(play)
		}
		mounted = true
	})
}

// Swap brings in the new content on a stable host. The old tree can release its focus, subscriptions and native views immediately.
func Swap(cx *core.Scope, track func()) *core.AnimatedStyle {
	progress := core.NewAnimatedValue(cx, 1)
	// A new selection replaces the content immediately. Keep the running animation owned by a separate effect so a burst of selections shares one timeline.
	entering := core.NewSignal(cx, false)
	onChange(cx, track, func() { entering.Set(true) })
	cx.Effect(func() {
		if !entering.Get() {
			return
		}
		if cx.Env().ReduceMotion() {
			progress.Set(1)
			entering.Set(false)
			return
		}
		progress.Set(0)
		cx.StartAnimation(core.Timing(progress, 1, core.TimingConfig{
			Duration: swapDuration, Easing: core.BezierEasing(core.EaseOut),
		}), func(bool) { entering.Set(false) })
	})
	return &core.AnimatedStyle{
		Opacity:    core.Interpolate(progress, core.Interpolation{Input: []float64{0, 1}, Output: []float64{0.72, 1}}),
		TranslateY: core.Interpolate(progress, core.Interpolation{Input: []float64{0, 1}, Output: []float64{5, 0}}),
	}
}

// Layout animations apply to the whole commit. Move surviving views only, since a disclosure can change in the same commit as navigation and a deletion transition would retain the previous screen over the new one.
func Reflow(cx *core.Scope, track func()) {
	onChange(cx, track, func() {
		cx.AnimateLayout(core.LayoutAnimation{
			Update: &core.LayoutTransition{Curve: core.LayoutEaseInEaseOut, Duration: reflowDuration},
		})
	})
}

// Reveal is a Show for inline disclosures. Only a change of visibility moves its siblings.
type Reveal core.Show

func (r Reveal) Render(cx *core.Scope) core.Node {
	visible := core.NewMemo(cx, r.When)
	Reflow(cx, func() { visible.Get() })
	r.When = visible.Get
	return core.Show(r)
}
