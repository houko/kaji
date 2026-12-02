package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/pkg/protocol"
)

func subagentTimelineKey(parentAgentID, subagentID string) string {
	return parentAgentID + "\x00" + subagentID
}

// SubagentTimelineSignal returns (creating if needed) the reactive transcript of a provider subagent.
func (s *AppState) SubagentTimelineSignal(parentAgentID, subagentID string) *core.Signal[[]protocol.TimelineRow] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subagentTimelines == nil {
		s.subagentTimelines = make(map[string]*core.Signal[[]protocol.TimelineRow])
	}
	key := subagentTimelineKey(parentAgentID, subagentID)
	if sig, ok := s.subagentTimelines[key]; ok {
		return sig
	}
	sig := core.NewSignalFunc(s.Scope, []protocol.TimelineRow(nil), nil)
	s.subagentTimelines[key] = sig
	return sig
}

// applySubagentStreamEvent merges a streamed provider subagent row into that subagent's transcript, never the parent's.
func (s *AppState) applySubagentStreamEvent(ev protocol.AgentStreamEvent) {
	if ev.Row == nil {
		return
	}
	sig := s.SubagentTimelineSignal(ev.AgentID, ev.SubagentID)
	rows := append([]protocol.TimelineRow(nil), sig.GetUntracked()...)
	for i := range rows {
		if rows[i].Sequence == ev.Row.Sequence {
			rows[i] = *ev.Row
			sig.Set(rows)
			return
		}
	}
	sig.Set(append(rows, *ev.Row))
}

// LoadSubagentTimeline fetches a provider subagent's transcript from the daemon.
func (s *AppState) LoadSubagentTimeline(parentAgentID, subagentID string) {
	cl := s.Client()
	if cl == nil || parentAgentID == "" || subagentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := cl.FetchProviderSubagentTimeline(ctx, protocol.ProviderSubagentTimelineRequest{ParentAgentID: parentAgentID, SubagentID: subagentID, Limit: 500})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.SubagentTimelineSignal(parentAgentID, subagentID).Set(resp.Rows)
		})
	}()
}

// StopBackgroundWork stops one of an agent's background work items.
func (s *AppState) StopBackgroundWork(agentID string, item protocol.BackgroundWorkItem) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := cl.StopBackgroundWork(ctx, agentID, item.ID, item.StopToken)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// ArchiveFinishedSubagents archives the selected parent's finished child agents and dismisses its finished provider subagents.
func (s *AppState) ArchiveFinishedSubagents(parentAgentID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.ArchiveFinishedSubagents(ctx, parentAgentID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			for _, f := range res.Failures {
				s.NotifyError(f)
			}
		})
	}()
}

// ArchiveSubagent archives one finished child agent.
func (s *AppState) ArchiveSubagent(agentID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.ArchiveAgent(ctx, agentID, true)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertAgent(ag)
		})
	}()
}

// DismissProviderSubagent hides one finished provider subagent from its parent's subagent track.
func (s *AppState) DismissProviderSubagent(parentAgentID, subagentID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.DismissProviderSubagents(ctx, parentAgentID, []string{subagentID})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertAgent(ag)
		})
	}()
}

// DetachSubagent turns a child agent into a standalone agent and opens it.
func (s *AppState) DetachSubagent(agentID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.DetachAgent(ctx, agentID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertAgent(ag)
			s.SelectAgent(ag.ID)
		})
	}()
}

// SubagentRef addresses a provider subagent under its parent agent.
type SubagentRef struct {
	ParentAgentID string
	SubagentID    string
}

// SubagentViewer is the provider subagent whose transcript is open; the zero value means none.
func (s *AppState) SubagentViewer() *core.Signal[SubagentRef] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subagentViewer == nil {
		s.subagentViewer = core.NewSignalFunc(s.Scope, SubagentRef{}, nil)
	}
	return s.subagentViewer
}

// OpenSubagentTranscript opens a provider subagent's transcript and loads it from the daemon.
func (s *AppState) OpenSubagentTranscript(parentAgentID, subagentID string) {
	s.SubagentViewer().Set(SubagentRef{ParentAgentID: parentAgentID, SubagentID: subagentID})
	s.LoadSubagentTimeline(parentAgentID, subagentID)
}
