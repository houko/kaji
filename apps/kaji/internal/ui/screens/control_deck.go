package screens

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	// controlSwipe is how far a card is dragged to the left to go on to the next, and controlFlick how fast when it is not dragged as far, in points per second.
	controlSwipe core.Points = 90
	controlFlick core.Points = 500
)

// rowOf follows the row that request r belongs to, and keeps its last one when it leaves.
func (c *controlPage) rowOf(cx *core.Scope, r state.ControlRequest) func() state.ControlRow {
	kept := state.ControlRow{Key: r.Row, Mission: r.Mission, Session: r.Card.Session}
	return core.NewMemoFunc(cx, func() state.ControlRow {
		if row, ok := c.app.Control.Row(r.Row); ok {
			kept = row
		}
		return kept
	}, nil).Get
}

// controlPlain is row without a status, for an avatar whose card says it.
func controlPlain(row func() state.ControlRow) func() state.ControlRow {
	return func() state.ControlRow { r := row(); r.Kind = state.AttentionIdle; return r }
}

// card is one request of the deck. The one in front has what stands behind it at its right, and gives way to it when it is swiped to the left.
func (c *controlPage) card(cx *core.Scope, item func() state.ControlRequest, _ func() int) core.Node {
	req := core.Untracked(cx, item)
	row := c.rowOf(cx, req)
	queue := core.NewMemoFunc(cx, func() []state.ControlRequest {
		v := c.view()
		if v.Stacked || len(v.Deck) < 2 {
			return nil
		}
		i := slices.IndexFunc(v.Deck, func(r state.ControlRequest) bool { return r.Key == req.Key })
		if i < 0 {
			return nil
		}
		return append(slices.Clone(v.Deck[i+1:]), v.Deck[:i]...)
	}, func(a, b []state.ControlRequest) bool {
		return slices.EqualFunc(a, b, func(a, b state.ControlRequest) bool { return a.Key == b.Key })
	}).Get
	next := func() {
		if q := core.Untracked(cx, queue); len(q) > 0 {
			cx.PlayHaptic(core.HapticSelection)
			c.app.Control.DeckAt.Set(q[0].Key)
		}
	}
	card := phone.RequestCard{App: c.app, Request: req, Place: phone.InDeck,
		Avatar: phone.RowAvatar(cx, c.app, controlPlain(row), phone.AvatarDeck, c.colors.Surface),
		Name:   func() string { return phone.RowName(row()) },
		Work:   func() string { return phone.RowWork(row()) },
		Queue: core.Show{When: func() bool { return len(queue()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return c.queue(cx, queue, next)
		}},
		OnOpen: func() {
			if req.Kind == state.ControlAccept {
				c.app.Shell.OpenStudioOrder(req.Mission.ID)
				return
			}
			c.app.Control.Open(core.Untracked(cx, row))
		},
	}

	// A card that takes the place of another comes in from the right.
	enter, fade := core.NewAnimatedValue(cx, 0), core.NewAnimatedValue(cx, 1)
	timing := core.TimingConfig{Duration: controlSlide, Easing: core.BezierEasing(core.EaseOut)}
	if c.dealt && !core.Untracked(cx, func() bool { return c.view().Stacked }) {
		if core.Untracked(cx, func() bool { return ui.ReduceMotion(cx) }) {
			fade.Set(0)
			cx.StartAnimation(core.Timing(fade, 1, timing), nil)
		} else {
			enter.Set(float64(core.Untracked(cx, cx.Env().Window).Width))
			cx.StartAnimation(core.Timing(enter, 0, timing), nil)
		}
	}
	c.dealt = true
	// The card follows the finger while another waits behind it. Nothing lies on its other side, so there it barely moves.
	drag, follows := core.NewAnimatedValue(cx, 0), core.NewAnimatedValue(cx, 0)
	cx.Effect(func() {
		v := 0.0
		if len(queue()) > 0 {
			v = 1
		}
		cx.Untrack(func() { follows.Set(v) })
	})
	dragged := core.Interpolate(drag, core.Interpolation{Input: []float64{-1, 0, 6}, Output: []float64{-1, 0, 1}, ExtrapolateLeft: core.ExtrapolateExtend, ExtrapolateRight: core.ExtrapolateExtend})
	return core.View{TestID: "control-card-" + req.Key, Children: []core.Node{card},
		Style:         core.Style{Margin: core.Edges{Top: 4, Left: phone.DeckInset, Right: phone.DeckInset, Bottom: 6}, Animated: &core.AnimatedStyle{TranslateX: core.Add(enter, core.Mul(dragged, follows)), Opacity: fade}},
		PanValues:     core.AnimatedXY{X: drag},
		PanActivation: core.PanActivation{ActiveOffsetX: 16, FailOffsetY: 10},
		OnPan: func(e core.PanEvent) {
			switch e.Phase {
			case core.GestureEnded:
				if len(core.Untracked(cx, queue)) > 0 && (e.Translation.X < -controlSwipe || e.Translation.X < -phone.Target/2 && e.Velocity.X < -controlFlick) {
					next()
					return
				}
				cx.StartAnimation(core.Timing(drag, 0, timing), nil)
			case core.GestureCancelled:
				cx.StartAnimation(core.Timing(drag, 0, timing), nil)
			}
		}}
}

// queue is who waits behind the card in front, and goes on to the first of them. On the narrowest phones it is their number, which leaves the card's own words their room.
func (c *controlPage) queue(cx *core.Scope, waiting func() []state.ControlRequest, next func()) core.Node {
	const size, overlap, ring = phone.AvatarQueue, core.Points(9), core.Points(2)
	face := func(i int) core.Node {
		return core.Show{When: func() bool { return len(waiting()) > i }, Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				q := waiting()
				if len(q) <= i {
					return core.Group{}
				}
				row := c.rowOf(cx, q[i])
				round := size/2 + ring
				if core.Untracked(cx, row).Staff.Name == "" {
					round = size*28/100 + ring
				}
				return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(-ring), Left: core.Pt(core.Points(i)*(size-overlap) - ring), Padding: core.All(ring)}.Merge(phone.Rounded(round)), StyleFunc: theme.Filled(c.colors.Surface), Children: []core.Node{
					phone.RowAvatar(cx, c.app, controlPlain(row), size, c.colors.Surface),
				}}
			})
		}}
	}
	narrow := func() bool { return cx.Env().Window().Width < 360 }
	// edge is how far the target reaches into the card's padding on a narrow phone.
	const edge core.Points = 10
	return base.Button{TestID: "control-deck-next", LabelFunc: func() string {
		return locales.PhoneNextRequest(cx) + ", " + locales.PhoneWaitingElsewhere(cx, len(waiting()))
	}, OnPress: func(core.PressEvent) { next() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 2, MinWidth: core.Pt(phone.Target), Height: core.Pt(phone.Target), FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			s := core.Style{Active: &core.Style{Opacity: core.Alpha(.6)}, FocusVisible: ui.FocusRing(0)}
			if narrow() {
				s.Margin, s.Padding = core.Edges{Right: -edge}, core.Edges{Right: edge}
			}
			return s
		},
		Children: []core.Node{
			core.Show{When: narrow, Then: func(*core.Scope) core.Node {
				return phone.Label(func() string { return strconv.Itoa(len(waiting())) }, phone.TypeButton, c.colors.Text, 1)
			}, Else: func(*core.Scope) core.Node {
				// The first stands over the second.
				return core.View{Style: core.Style{Height: core.Pt(size)}, StyleFunc: func() core.Style {
					if len(waiting()) > 1 {
						return core.Style{Width: core.Pt(2*size - overlap)}
					}
					return core.Style{Width: core.Pt(size)}
				}, Children: []core.Node{face(1), face(0)}}
			}},
			theme.Icon(lucide.ChevronRight, 18, c.colors.Text),
		}}
}
