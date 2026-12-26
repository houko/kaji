package motion

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

const (
	awayAfter = time.Minute
	awayRate  = 10
)

// RestWhileAway draws loop's scene awayRate times a second once nobody has used the computer for awayAfter, until somebody does. The updates keep their rate, so people in the scene walk as fast as before. Phones do not tell how long nobody touched them, and turn the screen off by themselves.
func RestWhileAway(cx *core.Scope, loop *gameloop.Loop) {
	desktop.WatchIdle(cx, awayAfter, func(away bool) {
		loop.DrawRate = 0
		if away {
			loop.DrawRate = awayRate
		}
		loop.MarkDirty()
	})
}
