package state

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func subagentTimelineKey(parentSessionID, subagentID string) string {
	return parentSessionID + "\x00" + subagentID
}

// SubagentTimelineSignal returns (creating if needed) the reactive transcript of a provider subagent.
func (s *AppState) SubagentTimelineSignal(parentSessionID, subagentID string) *core.Signal[[]protocol.TimelineRow] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subagentTimelines == nil {
		s.subagentTimelines = make(map[string]*core.Signal[[]protocol.TimelineRow])
	}
	key := subagentTimelineKey(parentSessionID, subagentID)
	if sig, ok := s.subagentTimelines[key]; ok {
		return sig
	}
	sig := core.NewSignalFunc(s.Scope, []protocol.TimelineRow(nil), nil)
	s.subagentTimelines[key] = sig
	return sig
}

// applySubagentStreamEvent merges a streamed provider subagent row into that subagent's transcript, never the parent's.
func (s *AppState) applySubagentStreamEvent(ev protocol.SessionStreamEvent) {
	if ev.Row == nil {
		return
	}
	sig := s.SubagentTimelineSignal(ev.SessionID, ev.SubagentID)
	rows := sig.GetUntracked()
	seq := ev.Row.Sequence
	n := len(rows)
	if n > 0 && rows[n-1].Sequence == seq {
		rows[n-1] = *ev.Row
		sig.Set(rows)
		return
	}
	if n == 0 || seq > rows[n-1].Sequence {
		sig.Set(append(rows, *ev.Row))
		return
	}
	if idx, found := slices.BinarySearchFunc(rows, seq, func(r protocol.TimelineRow, target int64) int {
		return cmp.Compare(r.Sequence, target)
	}); found {
		rows[idx] = *ev.Row
		sig.Set(rows)
		return
	}
	// Fallback linear scan in case rows were not strictly monotonic.
	for i := n - 1; i >= 0; i-- {
		if rows[i].Sequence == seq {
			rows[i] = *ev.Row
			sig.Set(rows)
			return
		}
	}
	sig.Set(append(rows, *ev.Row))
}

// LoadSubagentTimeline fetches a provider subagent's transcript from the daemon.
func (s *AppState) LoadSubagentTimeline(parentSessionID, subagentID string) {
	cl := s.Client()
	if cl == nil || parentSessionID == "" || subagentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var rows []protocol.TimelineRow
		var after int64
		var err error
		for {
			var resp protocol.ProviderSubagentTimelineResponse
			resp, err = cl.FetchProviderSubagentTimeline(ctx, protocol.ProviderSubagentTimelineRequest{ParentSessionID: parentSessionID, SubagentID: subagentID, AfterSequence: after, Limit: 500})
			if err != nil || len(resp.Rows) == 0 {
				break
			}
			rows = append(rows, resp.Rows...)
			after = resp.Rows[len(resp.Rows)-1].Sequence
			if !resp.HasMore {
				break
			}
		}
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			sig := s.SubagentTimelineSignal(parentSessionID, subagentID)
			// Keep rows that streamed in after the fetch read the store; they are newer than anything it returned.
			merged := append([]protocol.TimelineRow(nil), rows...)
			for _, r := range sig.GetUntracked() {
				if r.Sequence > after {
					merged = append(merged, r)
				}
			}
			sort.Slice(merged, func(i, j int) bool { return merged[i].Sequence < merged[j].Sequence })
			sig.Set(merged)
		})
	}()
}

// StopBackgroundWork stops one of a session's background work items. onFailed runs on the UI thread when the stop did not go through, so the caller can re-enable its control.
func (s *AppState) StopBackgroundWork(sessionID string, item protocol.BackgroundWorkItem, onFailed func()) {
	cl := s.Client()
	if cl == nil {
		if onFailed != nil {
			onFailed()
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := cl.StopBackgroundWork(ctx, sessionID, item.ID, item.StopToken)
		if err != nil {
			s.Scope.Post(func() {
				s.NotifyError(err.Error())
				if onFailed != nil {
					onFailed()
				}
			})
		}
	}()
}

// ArchiveFinishedSubagents archives the selected parent's finished child sessions and dismisses its finished provider subagents.
func (s *AppState) ArchiveFinishedSubagents(parentSessionID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.ArchiveFinishedSubagents(ctx, parentSessionID)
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

// ArchiveSubagent archives one finished child session.
func (s *AppState) ArchiveSubagent(sessionID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.ArchiveSession(ctx, sessionID, true)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
		})
	}()
}

// DismissProviderSubagent hides one finished provider subagent from its parent's subagent track.
func (s *AppState) DismissProviderSubagent(parentSessionID, subagentID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.DismissProviderSubagents(ctx, parentSessionID, []string{subagentID})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
		})
	}()
}

// DetachSubagent turns a child session into a standalone session and opens it.
func (s *AppState) DetachSubagent(sessionID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.DetachSession(ctx, sessionID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
			s.SelectSession(ag.ID)
		})
	}()
}

// SubagentRef addresses a provider subagent under its parent session.
type SubagentRef struct {
	ParentSessionID string
	SubagentID      string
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
func (s *AppState) OpenSubagentTranscript(parentSessionID, subagentID string) {
	s.SubagentViewer().Set(SubagentRef{ParentSessionID: parentSessionID, SubagentID: subagentID})
	s.LoadSubagentTimeline(parentSessionID, subagentID)
}
