package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	composerHistoryMinDistance core.Points = 48
	ComposerHistoryMaxDuration             = 500 * time.Millisecond
)

// ComposerHistorySwipe accepts only a short, unambiguous vertical swipe while the recall state can act on the draft.
func ComposerHistorySwipe(delta core.Point, touches int, elapsed time.Duration, active bool) (up, ok bool) {
	if !active || touches != 1 || elapsed < 0 || elapsed > ComposerHistoryMaxDuration {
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
