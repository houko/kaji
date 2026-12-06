package state

import (
	"context"
	"encoding/json"
	"time"

	"github.com/yldm/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

// refreshKeepAwake loads the keep-awake status of a newly connected host; a daemon without the RPC reports none.
func (s *AppState) refreshKeepAwake(cl *client.Client) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		st, err := cl.KeepAwake(ctx)
		if err != nil {
			st = protocol.KeepAwakeStatus{}
		}
		s.Scope.Post(func() {
			if s.Client() == cl {
				s.applyKeepAwake(st)
			}
		})
	}()
}

// SetKeepAwakeMode changes the active host's keep-awake mode.
func (s *AppState) SetKeepAwakeMode(mode protocol.KeepAwakeMode) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		st, err := cl.SetKeepAwake(ctx, mode)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.applyKeepAwake(st)
		})
	}()
}

// handleKeepAwakeChanged applies a daemon.keep_awake.changed push.
func (s *AppState) handleKeepAwakeChanged(data json.RawMessage) {
	var st protocol.KeepAwakeStatus
	if json.Unmarshal(data, &st) == nil {
		s.Scope.Post(func() { s.applyKeepAwake(st) })
	}
}

// applyKeepAwake records the status and mirrors its mode into DaemonConfig, so saving another daemon setting does not write back a stale mode.
func (s *AppState) applyKeepAwake(st protocol.KeepAwakeStatus) {
	s.Lifecycle.KeepAwake.Set(st)
	if st.Mode == "" {
		return
	}
	if cfg := s.DaemonConfig.GetUntracked(); cfg.KeepAwake != st.Mode {
		cfg.KeepAwake = st.Mode
		s.DaemonConfig.Set(cfg)
	}
}

// AgentsStoppedByQuit counts the running agents that quitting the app would stop: those of the local daemon while it runs inside the app, or is managed by it without keep-running. Agents are known only while the local host is the active one.
func (s *AppState) AgentsStoppedByQuit() int {
	lc := s.Lifecycle
	switch lc.Mode.GetUntracked() {
	case string(localdaemon.ModeEmbedded):
	case string(localdaemon.ModeManaged):
		if keep, _ := lc.prefs(); keep {
			return 0
		}
	default:
		return 0
	}
	if s.ActiveHostID.GetUntracked() != "local" {
		return 0
	}
	n := 0
	for _, a := range s.Agents.GetUntracked() {
		if !a.Archived && (a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing) {
			n++
		}
	}
	return n
}
