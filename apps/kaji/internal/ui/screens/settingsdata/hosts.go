package settingsdata

import (
	"maps"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
)

type keyedHostState struct {
	sig  *core.Signal[hostview.State]
	refs int
}

// HostListIndex shares one MinuteClock, one O(N) duplicate-name set, one keyed per-host state dispatcher, and one O(1) active-host selector across every row of a paired-computers list.
type HostListIndex struct {
	scope     *core.Scope
	app       *state.AppState
	Now       *core.Signal[time.Time]
	DupNames  *core.Memo[map[string]struct{}]
	IsActive  func(string) bool
	stateSigs map[string]*keyedHostState
}

func resolveHostState(hostID, activeID, connStatus string, lostAt time.Time, remotes map[string]state.RemoteHost, dialing map[string]bool) hostview.State {
	if hostID == activeID {
		switch connStatus {
		case "connected":
			return hostview.State{Online: true}
		case "connecting":
			return hostview.State{Connecting: true}
		}
		return hostview.State{Since: lostAt}
	}
	remote, ok := remotes[hostID]
	switch {
	case ok && remote.Status == state.RemoteOnline:
		return hostview.State{Online: true}
	case dialing[hostID]:
		return hostview.State{Connecting: true}
	case remote.Hub:
		return hostview.State{Since: remote.Fetched}
	}
	return hostview.State{Since: remote.Lost}
}

func NewHostListIndex(cx *core.Scope, app *state.AppState) *HostListIndex {
	dupNames := core.NewMemoFunc(cx, func() map[string]struct{} {
		hosts := app.Hosts.Get()
		if len(hosts) < 2 {
			return nil
		}
		seen := make(map[string]bool, len(hosts))
		var dups map[string]struct{}
		for _, h := range hosts {
			name := hostview.Name(h)
			if seen[name] {
				if dups == nil {
					dups = make(map[string]struct{}, 4)
				}
				dups[name] = struct{}{}
			} else {
				seen[name] = true
			}
		}
		return dups
	}, maps.Equal)
	idx := &HostListIndex{
		scope:     cx,
		app:       app,
		Now:       usageview.MinuteClock(cx),
		DupNames:  dupNames,
		IsActive:  core.NewSelector(cx, app.ActiveHostID.Get),
		stateSigs: make(map[string]*keyedHostState, 16),
	}
	// Single effect fans out host status changes only to the specific host row(s) whose hostview.State changed.
	cx.Effect(func() {
		activeID := app.ActiveHostID.Get()
		connStatus := app.ConnStatus.Get()
		lostAt := app.LostAt.Get()
		remotes := app.RemoteSessions.Get()
		dialing := app.DialingHosts.Get()
		for hostID, entry := range idx.stateSigs {
			next := resolveHostState(hostID, activeID, connStatus, lostAt, remotes, dialing)
			if entry.sig.GetUntracked() != next {
				entry.sig.Set(next)
			}
		}
	})
	return idx
}

func (idx *HostListIndex) StateFor(rowScope *core.Scope, hostID string) func() hostview.State {
	entry := idx.stateSigs[hostID]
	if entry == nil {
		initial := resolveHostState(
			hostID,
			idx.app.ActiveHostID.GetUntracked(),
			idx.app.ConnStatus.GetUntracked(),
			idx.app.LostAt.GetUntracked(),
			idx.app.RemoteSessions.GetUntracked(),
			idx.app.DialingHosts.GetUntracked(),
		)
		entry = &keyedHostState{sig: core.NewSignal(idx.scope, initial)}
		idx.stateSigs[hostID] = entry
	}
	entry.refs++
	rowScope.Cleanup(func() {
		entry.refs--
		if entry.refs == 0 && idx.stateSigs[hostID] == entry {
			delete(idx.stateSigs, hostID)
		}
	})
	return entry.sig.Get
}
