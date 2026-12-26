package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What the rows of the Usage window's History tab stand for.
const (
	UsageByModel   = "model"
	UsageByProject = "project"
)

// UsageHistoryView is what the History tab last read: the usage of the days that begin at Starts.
type UsageHistoryView struct {
	Starts  []time.Time
	History protocol.UsageHistory
}

// UsageHistoryState holds the History tab of the Usage window for the active host.
type UsageHistoryState struct {
	app *AppState
	// Days is the length of the period, today included, and By what its rows stand for.
	Days *core.Signal[int]
	By   *core.Signal[string]
	// View is nil until the first answer. Err says why the last read failed; NeedsUpdate that the host's daemon keeps no history yet.
	View        *core.Signal[*UsageHistoryView]
	Err         *core.Signal[string]
	NeedsUpdate *core.Signal[bool]
	// asked numbers the reads, so a late answer to an older one is dropped. UI thread only.
	asked int
}

func newUsageHistoryState(cx *core.Scope, app *AppState) *UsageHistoryState {
	return &UsageHistoryState{
		app:         app,
		Days:        core.NewSignal(cx, 30),
		By:          core.NewSignal(cx, UsageByModel),
		View:        core.NewSignal(cx, (*UsageHistoryView)(nil)),
		Err:         core.NewSignal(cx, ""),
		NeedsUpdate: core.NewSignal(cx, false),
	}
}

// Refresh reads the period again.
func (u *UsageHistoryState) Refresh() {
	cl := u.app.Client()
	if cl == nil {
		return
	}
	u.asked++
	asked, starts := u.asked, protocol.UsageHistoryDays(time.Now(), u.Days.GetUntracked())
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		history, err := cl.UsageHistory(ctx, starts)
		u.app.Scope.Post(func() {
			if asked != u.asked || u.app.Client() != cl {
				return
			}
			u.NeedsUpdate.Set(protocol.IsUnsupportedRPCError(err))
			switch {
			case protocol.IsUnsupportedRPCError(err):
				u.Err.Set("")
			case err != nil:
				u.Err.Set(err.Error())
			default:
				u.Err.Set("")
				u.View.Set(&UsageHistoryView{Starts: starts, History: history})
			}
		})
	}()
}

// SetDays shows the last n days.
func (u *UsageHistoryState) SetDays(n int) {
	u.Days.Set(n)
	u.Refresh()
}
