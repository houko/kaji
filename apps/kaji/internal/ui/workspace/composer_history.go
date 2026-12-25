package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	composerHistoryMinDistance core.Points = 48
	composerHistoryMaxDuration             = 500 * time.Millisecond
)

// composerHistorySwipe accepts only a short, unambiguous vertical swipe while the recall state can act on the draft.
func composerHistorySwipe(delta core.Point, touches int, elapsed time.Duration, active bool) (up, ok bool) {
	if !active || touches != 1 || elapsed < 0 || elapsed > composerHistoryMaxDuration {
		return false, false
	}
	dx, dy := absPoints(delta.X), absPoints(delta.Y)
	if dy < composerHistoryMinDistance || dy <= dx*3/2 {
		return false, false
	}
	return delta.Y < 0, true
}

func absPoints(v core.Points) core.Points {
	if v < 0 {
		return -v
	}
	return v
}

func (c *phoneComposer) promptRecall(cx *core.Scope, app *state.AppState, timeline func() []protocol.TimelineRow) core.Node {
	cx.Effect(func() {
		app.SelectedSessionID.Get()
		c.recall.Reset()
	})
	key := func(up bool) {
		text, ok := c.recall.Key(up, app.ComposerDraft.GetUntracked(), func() []string { return chatview.SentMessages(timeline()) })
		if ok {
			app.ComposerDraft.Set(text)
		}
	}
	return core.Show{
		When: func() bool { return c.focused.Get() && c.recall.Active(app.ComposerDraft.Get()) },
		Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways}, func() { key(true) })
			cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways}, func() { key(false) })
			return core.View{}
		},
	}
}

// historyInput wraps input to take the swipes. While the composer is closed they share a row with its buttons, and the wrapper takes what is left of it.
func (c *phoneComposer) historyInput(app *state.AppState, open func() bool, input core.Node) core.Node {
	var start time.Duration
	var tracking, claimed, multi bool
	var up bool
	reset := func() {
		tracking, claimed, multi = false, false, false
		up = false
	}
	onTouch := func(e core.TouchEvent) {
		if e.Phase == core.TouchStart {
			start, tracking = e.Time, true
			claimed, multi, up = false, false, false
		}
	}
	active := func() bool { return c.recall.Active(app.ComposerDraft.GetUntracked()) }
	responder := &core.Responder{
		Claims: []core.TouchClaim{{OnMove: true, LetNative: true, Ask: func(e core.ResponderEvent) bool {
			if !tracking {
				return false
			}
			candidate, ok := composerHistorySwipe(e.Gesture.Delta, e.Gesture.Touches, e.Time-start, active())
			if ok {
				up = candidate
			}
			return ok
		}}},
		OnGrant: func(core.ResponderEvent) { claimed = true },
		OnStart: func(e core.ResponderEvent) {
			if e.Gesture.Touches != 1 {
				multi = true
			}
		},
		OnMove: func(e core.ResponderEvent) {
			if e.Gesture.Touches != 1 {
				multi = true
			}
		},
		OnRelease: func(e core.ResponderEvent) {
			if claimed && !multi && e.Time-start <= composerHistoryMaxDuration && active() {
				if text, ok := c.recall.Key(up, app.ComposerDraft.GetUntracked(), func() []string { return chatview.SentMessages(c.t.Timeline.GetUntracked()) }); ok {
					app.ComposerDraft.Set(text)
					c.editor.Focus()
				}
			}
			reset()
		},
		OnTerminate: func(core.ResponderEvent) { reset() },
	}
	return core.View{OnTouch: onTouch, Responder: responder, Style: core.Style{MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
		if open() {
			return core.Style{}
		}
		return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0)}
	}, Children: []core.Node{input}}
}
