package screens

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

func TestRemotePad(t *testing.T) {
	var did []string
	var held func()
	pad := &remotePad{
		slide: func(dx, dy float64) { did = append(did, fmt.Sprintf("slide %.1f,%.1f", dx, dy)) },
		click: func(clicks int) { did = append(did, fmt.Sprintf("click %d", clicks)) },
		hold:  func(down bool) { did = append(did, fmt.Sprintf("hold %v", down)) },
		after: func(_ time.Duration, f func()) func() bool {
			held = f
			return func() bool { held = nil; return true }
		},
	}
	touch := func(phase core.TouchPhase, at time.Duration, x core.Points) {
		pad.handle(core.TouchEvent{Phase: phase, Time: at, Touches: []core.Touch{{ID: 1, Position: core.Point{X: x}, Changed: true}}}, false)
	}
	for _, c := range []struct {
		name string
		do   func()
		want []string
	}{
		{"a tap, and one soon after", func() {
			touch(core.TouchStart, 0, 10)
			touch(core.TouchEnd, 50*time.Millisecond, 12)
			touch(core.TouchStart, 150*time.Millisecond, 10)
			touch(core.TouchEnd, 200*time.Millisecond, 10)
		}, []string{"click 1", "click 2"}},
		{"a slow move and a fast one", func() {
			touch(core.TouchStart, time.Second, 10)
			touch(core.TouchMove, time.Second+100*time.Millisecond, 20)
			touch(core.TouchMove, time.Second+110*time.Millisecond, 70)
			touch(core.TouchEnd, 2*time.Second, 70)
		}, []string{"slide 6.2,0.0", "slide 125.0,0.0"}},
		{"held still, it drags", func() {
			touch(core.TouchStart, 3*time.Second, 10)
			held()
			touch(core.TouchMove, 4*time.Second, 11)
			touch(core.TouchEnd, 4*time.Second, 11)
		}, []string{"hold true", "slide 0.5,0.0", "hold false"}},
		{"a second finger lets go", func() {
			touch(core.TouchStart, 5*time.Second, 10)
			held()
			pad.handle(core.TouchEvent{Phase: core.TouchStart, Time: 5 * time.Second, Touches: []core.Touch{{ID: 1}, {ID: 2, Changed: true}}}, true)
			touch(core.TouchMove, 5*time.Second, 90)
			touch(core.TouchEnd, 5*time.Second, 90)
		}, []string{"hold true", "hold false"}},
		{"then taps as before", func() {
			touch(core.TouchStart, 7*time.Second, 10)
			touch(core.TouchEnd, 7*time.Second, 10)
		}, []string{"click 1"}},
	} {
		did = nil
		c.do()
		if !slices.Equal(did, c.want) {
			t.Errorf("%s: %q, want %q", c.name, did, c.want)
		}
		if held != nil {
			t.Errorf("%s: still waiting for the finger to hold", c.name)
			held = nil
		}
	}
}
