package thread

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// quotePull is how far left a finger pulls a reply to quote it, and quoteGive how far the reply follows.
	quotePull = 64
	quoteGive = 72
	// quoteStart is what a finger moves sideways before the reply follows it. A wide code block or table under the finger starts to scroll sooner and keeps the touch, and quoteFail is where the transcript has it.
	quoteStart core.Points = 20
	quoteFail  core.Points = 12
	quoteMark  core.Points = 34
)

// quote puts what a reply says, as it shows, over the next message and hands the keyboard to the composer.
func (t *phoneThread) quote(cx *core.Scope, row protocol.TimelineRow) {
	said := workspace.TranslationOf(t.App, t.SessionID, func() protocol.TimelineRow { return row }, readableReply).Text
	t.App.AttachResponseQuote(core.Untracked(cx, t.SessionID), row.Item.ID, core.Untracked(cx, said))
	t.App.Shell.FocusComposer.Set(true)
}

// quotable lets a pull to the left quote a reply. The mark that appears beside it fills once letting go quotes.
func (t *phoneThread) quotable(cx *core.Scope, row func() protocol.TimelineRow, reply core.Node) core.Node {
	pull, armed, at := core.NewAnimatedValue(cx, 0), core.NewSignal(cx, false), core.NewSignal(cx, core.Points(0))
	settle := func() {
		armed.Set(false)
		if core.Untracked(cx, cx.Env().ReduceMotion) {
			pull.Set(0)
			return
		}
		cx.StartAnimation(core.Spring(pull, 0, core.SpringConfig{Stiffness: 320, Damping: 32, Mass: 1}), nil)
	}
	return core.View{
		PanValues: core.AnimatedXY{X: pull}, PanActivation: core.PanActivation{ActiveOffsetX: quoteStart, FailOffsetY: quoteFail},
		OnPan: func(e core.PanEvent) {
			switch e.Phase {
			case core.GestureBegan:
				at.Set(max(e.Position.Y-quoteMark/2, 0))
			case core.GestureChanged:
				// A reply that is still written has no words to quote yet.
				on := e.Translation.X <= -quotePull && !core.Untracked(cx, row).Item.Streaming
				if on != armed.GetUntracked() {
					armed.Set(on)
					if on {
						cx.PlayHaptic(core.HapticMedium)
					} else {
						cx.PlayHaptic(core.HapticLight)
					}
				}
			case core.GestureEnded:
				quotes := armed.GetUntracked()
				settle()
				if quotes {
					t.quote(cx, core.Untracked(cx, row))
				}
			case core.GestureCancelled:
				settle()
			}
		},
		Children: []core.Node{
			core.View{AccessibilityElementsHidden: func() bool { return true }, PointerEvents: core.PointerEventsNone,
				Style: core.Style{Position: core.Absolute, Right: core.Pt(0), Width: core.Pt(quoteMark), Height: core.Pt(quoteMark), CornerRadius: quoteMark / 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
					Animated: &core.AnimatedStyle{Opacity: core.Interpolate(pull, core.Interpolation{Input: []float64{-quotePull, -float64(quoteStart), 0}, Output: []float64{1, 0, 0}})}},
				StyleFunc: func() core.Style {
					fill := t.colors.Surface2()
					if armed.Get() {
						fill = t.colors.AccentFill()
					}
					return core.Style{Top: core.Pt(at.Get()), Background: fill}
				}, Children: []core.Node{theme.Icon(lucide.TextQuote, 18, func() core.Color {
					if armed.Get() {
						return t.colors.OnAccent()
					}
					return t.colors.Muted()
				})}},
			core.View{Style: core.Style{Animated: &core.AnimatedStyle{TranslateX: core.Interpolate(pull, core.Interpolation{Input: []float64{-240, -quotePull, 0}, Output: []float64{-quoteGive, -quotePull * .75, 0}})}}, Children: []core.Node{reply}},
		},
	}
}
