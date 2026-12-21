package state

import (
	"context"
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// refreshKeepAwake loads the keep-awake status of a newly connected host; a daemon without the RPC reports none.
func (s *AppState) refreshKeepAwake(cl *client.Client) {
	mark := s.keepAwakePushMark()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		st, err := cl.KeepAwake(ctx)
		if err != nil {
			st = protocol.KeepAwakeStatus{}
		}
		pushed := s.keepAwakePushMark() != mark
		s.Scope.Post(func() {
			if s.Client() == cl && !pushed {
				s.applyKeepAwake(st)
			}
		})
	}()
}

// keepAwakePushMark is the number of keep-awake pushes received so far.
func (s *AppState) keepAwakePushMark() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keepAwakePushes
}

// SetKeepAwakeMode changes the active host's keep-awake mode. The chosen mode shows at once: the selector ignores a choice equal to the mode it shows, so showing the old mode until the daemon answers would drop a quick switch back to it.
func (s *AppState) SetKeepAwakeMode(mode protocol.KeepAwakeMode) {
	cl := s.Client()
	if cl == nil {
		return
	}
	prev := s.Lifecycle.KeepAwake.GetUntracked()
	shown := prev
	shown.Mode = mode
	s.Lifecycle.KeepAwake.Set(shown)
	s.keepAwakeChoices++
	choice := s.keepAwakeChoices
	mark := s.keepAwakePushMark()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		st, err := cl.SetKeepAwake(ctx, mode)
		// A push read before this reply, such as the one a changed mode sends, or an agent starting right after, is as new or newer; the reply's Post could otherwise land after the push's.
		pushed := s.keepAwakePushMark() != mark
		s.Scope.Post(func() {
			// A later choice's reply, or a push, carries the status from here on.
			current := s.keepAwakeChoices == choice && !pushed
			if err != nil {
				s.NotifyError(err.Error())
				if current {
					s.Lifecycle.KeepAwake.Set(prev)
				}
				return
			}
			if current {
				s.applyKeepAwake(st)
			}
		})
	}()
}

// handleKeepAwakeChanged applies a daemon.keep_awake.changed push.
func (s *AppState) handleKeepAwakeChanged(data json.RawMessage) {
	var st protocol.KeepAwakeStatus
	if json.Unmarshal(data, &st) == nil {
		s.mu.Lock()
		s.keepAwakePushes++
		s.mu.Unlock()
		s.Scope.Post(func() { s.applyKeepAwake(st) })
	}
}

// applyKeepAwake records the status and mirrors its mode into DaemonConfig, so saving another daemon setting does not write back a stale mode.
func (s *AppState) applyKeepAwake(st protocol.KeepAwakeStatus) {
	s.Lifecycle.KeepAwake.Set(st)
	if st.Mode == "" {
		return
	}
	if s.DaemonConfig.GetUntracked().KeepAwake != st.Mode {
		s.mirrorDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.KeepAwake = st.Mode })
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
