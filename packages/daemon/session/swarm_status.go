//go:build !js

package session

import (
	"cmp"
	"slices"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SwarmStatus describes the swarms at work, oldest first, with their tasks in the order they were given.
func (m *Manager) SwarmStatus() []protocol.SwarmInfo {
	groups := map[string][]store.FinishSubscription{}
	swarms := []store.Swarm{}
	m.orch.mu.Lock()
	for _, sub := range m.orch.subs {
		if _, ok := m.orch.swarms[sub.GroupID]; ok {
			groups[sub.GroupID] = append(groups[sub.GroupID], sub)
		}
	}
	for id, subs := range groups {
		// All are done while the message about them is on its way.
		if slices.ContainsFunc(subs, func(s store.FinishSubscription) bool { return !s.Done }) {
			swarms = append(swarms, m.orch.swarms[id])
		}
	}
	m.orch.mu.Unlock()

	for _, subs := range groups {
		slices.SortFunc(subs, func(a, b store.FinishSubscription) int {
			return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
		})
	}
	// A swarm is as old as its first task.
	slices.SortFunc(swarms, func(a, b store.Swarm) int {
		return cmp.Or(groups[a.ID][0].CreatedAt.Compare(groups[b.ID][0].CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	out := make([]protocol.SwarmInfo, len(swarms))
	for i, sw := range swarms {
		tasks := make([]protocol.SwarmTaskState, len(groups[sw.ID]))
		for j, sub := range groups[sw.ID] {
			tasks[j] = m.swarmTaskState(sub)
		}
		out[i] = protocol.SwarmInfo{ID: sw.ID, CallerSessionID: sw.CallerSessionID, MaxWorkers: sw.MaxWorkers, Tasks: tasks, Budget: m.swarmBudget(sw, groups[sw.ID])}
	}
	return out
}

func (m *Manager) swarmTaskState(sub store.FinishSubscription) protocol.SwarmTaskState {
	st := protocol.SwarmTaskState{TaskID: sub.ID, State: protocol.SwarmStateRunning, Retries: sub.Retries, SessionID: startedWorker(sub)}
	if t := cmp.Or(sub.Queued, sub.Task); t != nil {
		st.Title, st.Priority = t.Title, t.Priority
	}
	if sub.Remote != nil {
		st.Host = sub.Remote.HostName
		st.Title = cmp.Or(st.Title, sub.Remote.Title)
	}
	if st.Title == "" {
		child, _ := m.Get(sub.ChildSessionID)
		st.Title = child.Title
	}
	switch {
	case sub.Done:
		st.State = protocol.SwarmStateDone
	case sub.Queued != nil:
		st.State = protocol.SwarmStateWaiting
		// The reason is from before room was found for a worker that is starting.
		if !sub.Queued.Starting {
			st.Reason, st.NotBefore = sub.Queued.Waiting, sub.Queued.NotBefore
		}
	}
	return st
}
