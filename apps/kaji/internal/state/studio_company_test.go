package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestStudioCompanyReadIsAuthoritative: a host whose data was reset reads back at a lower revision than the client holds. The read replaces the cached company so the next save carries the host's revision and setup is due again, while a stale push still loses to a newer profile.
func TestStudioCompanyReadIsAuthoritative(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	c := newStudioCompanyState(cx, &AppState{Scope: cx})
	saved := protocol.DefaultStudioProfile()
	saved.Revision, saved.Floors = 4, 2
	c.apply(saved)

	stale := saved
	stale.Revision, stale.Floors = 3, 3
	c.apply(stale)
	if got := c.Profile.GetUntracked(); got.Revision != 4 || got.Floors != 2 {
		t.Fatalf("a stale push replaced the company: %+v", got)
	}

	reset := protocol.DefaultStudioProfile()
	c.adopt(protocol.StudioOperations{Profile: reset, Limits: protocol.StudioLimits{Revision: 1, DailyTurns: 40}})
	if got := c.Profile.GetUntracked(); got.Revision != 0 || got.Floors != protocol.StudioFloors || !c.Loaded.GetUntracked() {
		t.Fatalf("the read of a reset host kept the old company: %+v", got)
	}
	if c.limits.Revision != 1 || c.limits.DailyTurns != 40 {
		t.Fatalf("the read kept the old limits: %+v", c.limits)
	}
}
