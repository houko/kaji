package state

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WatchAgentWorker loads the worker of the open session while cx lives: when another session opens and after each connect, as a new daemon may have taken over. Changes in between arrive as session.worker.update events.
func (s *AppState) WatchAgentWorker(cx *core.Scope) {
	cx.Effect(func() {
		id := s.SelectedSessionID.Get()
		_ = s.ConnGen.Get()
		if id == "" || s.ConnStatus.Get() != "connected" || !s.ServerInfo.Get().Features.AgentWorker {
			return
		}
		cl := s.Client()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			st, err := cl.AgentWorker(ctx, id)
			if err != nil {
				return
			}
			s.Scope.Post(func() {
				if s.Client() == cl {
					s.ApplyAgentWorker(st)
				}
			})
		}()
	})
}

func (s *AppState) handleAgentWorker(data json.RawMessage) {
	var st protocol.AgentWorkerStatus
	if json.Unmarshal(data, &st) == nil {
		s.Scope.Post(func() { s.ApplyAgentWorker(st) })
	}
}

// ApplyAgentWorker takes over what the host says about an agent's worker.
func (s *AppState) ApplyAgentWorker(st protocol.AgentWorkerStatus) {
	next := maps.Clone(s.agentWorkers.GetUntracked())
	if next == nil {
		next = make(map[string]protocol.AgentWorkerStatus)
	}
	next[st.SessionID] = st
	s.agentWorkers.Set(next)
}

// SelectedAgentWorker is the process that runs the open session's sessions, nil while it has none; known is false until the host said so (tracked).
func (s *AppState) SelectedAgentWorker() (w *protocol.AgentWorker, known bool) {
	st, ok := s.agentWorkers.Get()[s.SelectedSessionID.Get()]
	return st.Worker, ok
}
