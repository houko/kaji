//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

func TestComposerHistorySwipe(t *testing.T) {
	for _, tc := range []struct {
		name    string
		delta   core.Point
		touches int
		elapsed time.Duration
		active  bool
		up      bool
		ok      bool
	}{
		{name: "up", delta: core.Point{Y: -64}, touches: 1, elapsed: 200 * time.Millisecond, active: true, up: true, ok: true},
		{name: "down", delta: core.Point{Y: 64}, touches: 1, elapsed: 200 * time.Millisecond, active: true, up: false, ok: true},
		{name: "horizontal", delta: core.Point{X: 64, Y: -64}, touches: 1, elapsed: 200 * time.Millisecond, active: true, ok: false},
		{name: "short", delta: core.Point{Y: -47}, touches: 1, elapsed: 200 * time.Millisecond, active: true, ok: false},
		{name: "slow", delta: core.Point{Y: -64}, touches: 1, elapsed: 501 * time.Millisecond, active: true, ok: false},
		{name: "multi-touch", delta: core.Point{Y: -64}, touches: 2, elapsed: 200 * time.Millisecond, active: true, ok: false},
		{name: "draft-edited", delta: core.Point{Y: -64}, touches: 1, elapsed: 200 * time.Millisecond, active: false, ok: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up, ok := composerHistorySwipe(tc.delta, tc.touches, tc.elapsed, tc.active)
			if up != tc.up || ok != tc.ok {
				t.Fatalf("composerHistorySwipe(%+v, %d, %s, %t) = (%t, %t), want (%t, %t)", tc.delta, tc.touches, tc.elapsed, tc.active, up, ok, tc.up, tc.ok)
			}
		})
	}
}
