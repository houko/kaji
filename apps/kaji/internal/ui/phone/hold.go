package phone

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// holdTap is how long after a finger is up a list may move again: the press it made is still on its way.
	holdTap = 120 * time.Millisecond
	// holdScroll is the same after a scroll: the reader has just found the row and is about to tap it.
	holdScroll = 800 * time.Millisecond
)

// ListHold tells a list that sorts itself when the user has a hand on it, so that no row moves under the finger. The hand is on it from the first touch until it is up and the list has come to rest, and a moment longer.
type ListHold struct {
	cx *core.Scope
	// set hears that the hand came and that it is gone.
	set func(held bool)
	// touch, drag and glide are a finger on the list, the user scrolling it and it gliding on. scrolled is true once the hand has moved the list.
	touch, drag, glide, scrolled bool
	held                         bool
	stop                         func() bool
}

// NewListHold has set hear when the user's hand comes to the list and leaves it, while cx lives.
func NewListHold(cx *core.Scope, set func(held bool)) *ListHold { return &ListHold{cx: cx, set: set} }

// OnTouch hears the touches of the list, as its OnTouchCapture.
func (h *ListHold) OnTouch(e core.TouchEvent) {
	switch e.Phase {
	case core.TouchStart:
		if !h.touch {
			// A finger that stops a gliding list was scrolling.
			h.scrolled = h.glide
		}
		h.touch = true
	case core.TouchEnd, core.TouchCancel:
		h.touch = false
	default:
		return
	}
	h.change()
}

// Scrolls returns s, the list's scroll view, with its scrolls heard.
func (h *ListHold) Scrolls(s core.Scroll) core.Scroll {
	dragged := s.OnScrollDragStart
	s.OnScrollDragStart = func(e core.ScrollEvent) {
		h.drag, h.scrolled = true, true
		h.change()
		if dragged != nil {
			dragged(e)
		}
	}
	s.OnScrollDragEnd = func(core.ScrollEvent) { h.drag = false; h.change() }
	s.OnMomentumStart = func(core.ScrollEvent) { h.glide, h.scrolled = true, true; h.change() }
	s.OnMomentumEnd = func(core.ScrollEvent) { h.glide = false; h.change() }
	return s
}

func (h *ListHold) change() {
	if h.stop != nil {
		h.stop()
		h.stop = nil
	}
	if h.touch || h.drag || h.glide {
		if !h.held {
			h.held = true
			h.set(true)
		}
		return
	}
	if !h.held {
		return
	}
	wait := holdTap
	if h.scrolled {
		wait = holdScroll
	}
	// Under the page: a timer armed by the handler of a row would stop with the row.
	h.cx.Run(func() {
		h.stop = h.cx.AfterFunc(wait, func() {
			h.stop, h.held = nil, false
			h.set(false)
		})
	})
}
