package pet

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// The size a frame shows at, which art/build.py renders at twice as many pixels.
const (
	width  core.Points = 170
	height core.Points = 200
)

// clip is how a sprite sheet plays: its frames at an even pace, then the first one held for rest, so that a pet nobody looks at asks for almost no drawing.
type clip struct {
	name   string
	frames int
	pace   time.Duration
	rest   time.Duration
	// loops is how often it plays before it stays on its first frame, 0 for without end.
	loops int
	// still is the frame that says the mood by itself, shown in place of the clip where motion is reduced.
	still int
}

// clips are the clips by mood.
var clips = [...]clip{
	state.PetIdle:    {name: "idle", frames: 10, pace: 125 * time.Millisecond, rest: 9 * time.Second},
	state.PetWorking: {name: "working", frames: 12, pace: 125 * time.Millisecond, rest: 2 * time.Second},
	state.PetWaiting: {name: "waiting", frames: 14, pace: 85 * time.Millisecond, rest: 4 * time.Second, still: 11},
	state.PetDone:    {name: "done", frames: 14, pace: 85 * time.Millisecond, rest: 1200 * time.Millisecond, loops: 2},
	state.PetFailed:  {name: "failed", frames: 10, pace: 170 * time.Millisecond, rest: 6 * time.Second},
}

// after returns the frame that follows frame of loop and how long it stays; more is false once the clip has played out and stays on it.
func (c clip) after(frame, loop int) (next, nextLoop int, wait time.Duration, more bool) {
	if frame+1 < c.frames {
		return frame + 1, loop, c.pace, true
	}
	if loop++; c.loops > 0 && loop >= c.loops {
		return 0, loop, 0, false
	}
	return 0, loop, c.pace + c.rest, true
}
