package state

import (
	"errors"
	"net"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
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

// reconnectGrace is how long after a drop failed retries still count as reconnecting, so that a daemon that restarts does not show an error.
const reconnectGrace = 5 * time.Second

// dialReason is err as the user reads it in one line. When the network failed, that is what the system said, without the layers that passed it on, which would push it out of sight.
func dialReason(err error) string {
	var op *net.OpError
	if errors.As(err, &op) {
		return op.Error()
	}
	var unreachable *anytls.UnreachableError
	if errors.As(err, &unreachable) {
		return unreachable.Error()
	}
	return err.Error()
}

// connFailed shows why attempt of dial seq failed; again tells whether the app keeps trying. A retry it made by itself shows the failure only once the host has been away for reconnectGrace.
func (s *AppState) connFailed(seq uint64, help, detail string, attempt int, again bool) {
	if s.shownDial != seq {
		return
	}
	s.ConnHelp.Set(help)
	s.ConnError.Set(detail)
	s.connStopped = !again
	if lost := s.LostAt.GetUntracked(); again && attempt > 0 && !lost.IsZero() && s.Scope.Now().Sub(lost) < reconnectGrace {
		return
	}
	s.ConnStatus.Set("error")
}

// retryStopped dials a host that only the user can bring back once more whenever they come back to the app: they may have fixed it meanwhile.
func (s *AppState) retryStopped(cx *core.Scope) {
	away := false
	cx.Effect(func() {
		// On a computer the app that loses the focus, as to a terminal, is inactive and not in the background.
		leaves := cx.Env().Lifecycle() != core.LifecycleActive
		cx.Untrack(func() {
			if away && !leaves && s.connStopped {
				s.redial(1)
			}
			away = leaves
		})
	})
}

// probeLimit is how long a computer may take to answer once this one woke up or changed its network.
const probeLimit = 5 * time.Second

// checkAfterWake checks the connections whenever this computer wakes up or changes its network, and when the app comes back from the background, where a phone suspends it. A connection that died meanwhile would otherwise count as connected for up to 40 seconds.
func (s *AppState) checkAfterWake(cx *core.Scope) {
	check := func() {
		// Without a network nothing answers. The check runs once it is back, which it takes a moment to be after a sleep.
		if cx.Env().Network().Online {
			s.checkConnections()
		}
	}
	cx.OnNetworkChange(func(core.Network) { check() })
	wakes, hidden := 0, false
	cx.Effect(func() {
		n, hides := desktop.SystemWakes(cx), cx.Env().Lifecycle() == core.LifecycleBackground
		cx.Untrack(func() {
			if n != wakes || hidden && !hides {
				check()
			}
			wakes, hidden = n, hides
		})
	})
}

// checkConnections asks the connected computers for an answer, so that a dead connection is dialed again, and dials those at once that wait for their next try. A running dial goes on, and a host that needs the user is left alone.
func (s *AppState) checkConnections() {
	s.mu.Lock()
	cl, local := s.client, s.clientHostID == localHostID
	waiting := s.retrySeq != 0 && s.retrySeq == s.reconnectSeq
	// The next check, which can follow at once, leaves the dial alone that this one starts.
	s.retrySeq = 0
	s.mu.Unlock()
	if waiting {
		s.redial(1)
	} else if cl != nil && !local {
		cl.Probe(probeLimit)
	}
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	for id, b := range s.hostExt.bg {
		switch {
		case b.cli == nil:
			select {
			case b.wake <- struct{}{}:
			default:
			}
		case id != localHostID:
			b.cli.Probe(probeLimit)
		}
	}
}
