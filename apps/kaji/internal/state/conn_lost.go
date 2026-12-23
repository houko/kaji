package state

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// watchLost keeps LostAt: when the active host's connection dropped, the zero time while it holds or before it first came up.
func (s *AppState) watchLost(cx *core.Scope) {
	host, up := "", false
	cx.Effect(func() {
		id, status := s.ActiveHostID.Get(), s.ConnStatus.Get()
		cx.Untrack(func() {
			if id != host {
				host, up = id, false
				s.LostAt.Set(time.Time{})
			}
			switch {
			case status == "connected":
				up = true
				s.LostAt.Set(time.Time{})
			case up:
				up = false
				s.LostAt.Set(cx.Now())
			}
		})
	})
}
