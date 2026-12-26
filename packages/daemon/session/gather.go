//go:build !js

package session

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// GatherFinish joins what callerID hears about the end of several sessions into one message, sent once all of them are done. An idle session the caller hears nothing about any more counts as done. It returns the sessions still at work.
func (m *Manager) GatherFinish(callerID string, sessionIDs []string) ([]string, error) {
	var ids []string
	for _, id := range sessionIDs {
		id = strings.TrimSpace(id)
		if id == "" || slices.Contains(ids, id) {
			continue
		}
		if id == callerID {
			return nil, errors.New("you cannot wait for yourself")
		}
		if snap, ok := m.Get(id); !ok || snap.Archived {
			return nil, fmt.Errorf("session %q not found", id)
		}
		if slices.ContainsFunc(m.subsForChild(id), func(s store.FinishSubscription) bool { return s.CallerSessionID == callerID && s.Queued != nil }) {
			// Outside its swarm nobody would let it go on.
			return nil, fmt.Errorf("session %q is a worker of your swarm that waits to go on; the message about the swarm tells of it", id)
		}
		ids = append(ids, id)
	}
	if len(ids) < 2 {
		return nil, errors.New("name at least two sessions; a single one reports its end by itself")
	}

	groupID, joined, added, left := m.joinFinishGroup(callerID, ids)
	// A session that runs reports its end itself. One that is idle never will when the caller had no subscription until now, or subscribed on creating it and has given it no work since.
	for _, sub := range joined {
		child, ok := m.Get(sub.ChildSessionID)
		if !ok {
			m.dropSubscription(sub.ID)
			continue
		}
		if child.Status == protocol.SessionStatusRunning || child.Status == protocol.SessionStatusInitializing || len(child.QueuedMessages) > 0 {
			continue
		}
		n := finishNotice{reason: "finished", event: protocol.SessionNotificationFinished}
		switch rows, _, err := m.store.FetchTimelineTail(child.ID, 1, false); {
		case child.Status == protocol.SessionStatusError:
			n = finishNotice{reason: "errored", event: protocol.SessionNotificationErrored}
		case err == nil && len(rows) == 0:
			n.reason = "has had no work yet"
		case !added[sub.ID]:
			// Its turn is just ending, or it waits for a lock.
			continue
		}
		m.endSubscription(sub, child, n, "")
	}
	// Sessions that moved here from an earlier group may have been the last it waited for, or all be done already.
	for id := range left {
		m.deliverGathered(id)
	}
	m.deliverGathered(groupID)

	waiting := []string{}
	m.orch.mu.Lock()
	for _, sub := range joined {
		if cur, ok := m.orch.subs[sub.ID]; ok && !cur.Done {
			waiting = append(waiting, sub.ChildSessionID)
		}
	}
	m.orch.mu.Unlock()
	return waiting, nil
}

// joinFinishGroup subscribes callerID to the end of sessionIDs as one new group. It returns the group's subscriptions, which of them (by ID) are new, and the groups that sessions were taken from.
func (m *Manager) joinFinishGroup(callerID string, sessionIDs []string) (groupID string, joined []store.FinishSubscription, added, left map[string]bool) {
	groupID = "fg-" + uuid.NewString()[:8]
	left = make(map[string]bool)
	added = make(map[string]bool)
	m.orch.mu.Lock()
	for _, id := range sessionIDs {
		sub := store.FinishSubscription{ID: "fs-" + uuid.NewString()[:8], CallerSessionID: callerID, ChildSessionID: id, CreatedAt: time.Now().UTC()}
		known := false
		for _, subID := range m.orch.subsByChild[id] {
			cur := m.orch.subs[subID]
			if cur.CallerSessionID == callerID {
				sub, known = cur, true
				break
			}
		}
		if sub.GroupID != "" {
			left[sub.GroupID] = true
		}
		sub.GroupID = groupID
		m.orch.putSubLocked(sub)
		joined = append(joined, sub)
		added[sub.ID] = !known
	}
	m.orch.mu.Unlock()
	for _, sub := range joined {
		_ = m.store.SaveFinishSubscription(sub)
	}
	return groupID, joined, added, left
}

// endSubscription reports that a child is done and ends the subscription. turnID is the turn that ended, which needs no message when the child reported it itself. The report of a gathered child waits for the others of its group, except that an error is also told at once.
func (m *Manager) endSubscription(sub store.FinishSubscription, child protocol.SessionSnapshot, n finishNotice, turnID string) {
	if n.work == "" && sub.Branch != "" {
		n.work = fmt.Sprintf("Its work is on branch %s of your repository.", sub.Branch)
	}
	if n.work != "" && sub.Earlier != "" {
		n.work += " "
	}
	n.work += sub.Earlier
	if n.event == protocol.SessionNotificationErrored {
		n.retries = sub.Retries
	}
	report := formatFinishNotificationBody(child, n, m.lastTurnReply(child.ID, turnID))
	cost := m.workerCost(sub, child)
	m.orch.mu.Lock()
	cur, ok := m.orch.subs[sub.ID]
	if !ok || cur.Done {
		m.orch.mu.Unlock()
		return
	}
	if cur.GroupID == "" {
		m.orch.mu.Unlock()
		n.turnID = turnID
		m.deliverTurnNotice(cur, child, n)
		m.dropSubscription(cur.ID)
		return
	}
	othersWait := false
	for id, o := range m.orch.subs {
		othersWait = othersWait || (id != cur.ID && o.GroupID == cur.GroupID && !o.Done)
	}
	tellNow := othersWait && n.event == protocol.SessionNotificationErrored
	if tellNow {
		report = fmt.Sprintf("Session %s (%s) %s, as you were told before.", child.ID, child.Title, n.reason)
	}
	cur.Done, cur.Report, cur.FollowingSince, cur.Pausing, cur.CostUSD = true, report, nil, nil, cost
	m.orch.subs[cur.ID] = cur
	m.stopFollowTimerLocked(cur.ID)
	m.orch.mu.Unlock()
	_ = m.store.SaveFinishSubscription(cur)
	m.noteSwarmEnd(cur, child, n)
	m.tellSwarm(cur.GroupID, cur.ChildSessionID)
	if tellNow {
		m.deliverNotice(cur, child, n)
	}
	m.sendGathered(cur.GroupID, n.wait)
}

// deliverGathered sends the caller the reports of a group and ends its subscriptions, once every child of it is done.
func (m *Manager) deliverGathered(groupID string) { m.sendGathered(groupID, false) }

// sendGathered is deliverGathered; wait is that of tellCaller.
func (m *Manager) sendGathered(groupID string, wait bool) {
	var group []store.FinishSubscription
	m.orch.mu.Lock()
	for _, sub := range m.orch.subs {
		if sub.GroupID != groupID {
			continue
		}
		if !sub.Done {
			m.orch.mu.Unlock()
			return
		}
		group = append(group, sub)
	}
	for _, sub := range group {
		m.orch.deleteSubLocked(sub.ID)
	}
	m.orch.mu.Unlock()
	if len(group) == 0 {
		m.forgetSwarm(groupID)
		return
	}
	slices.SortFunc(group, func(a, b store.FinishSubscription) int { return a.CreatedAt.Compare(b.CreatedAt) })
	var reports []string
	if len(group) > 1 {
		reports = append(reports, fmt.Sprintf("All %d sessions you gathered are done.", len(group)))
	}
	if stop, _ := m.swarmStop(groupID); stop != nil {
		reports = append(reports, stop.Text()+". What the reports below call finished is done; the rest is not. Tell the user what is missing. Only the user may raise the limit, in Settings > Models & permissions > Limits or with `kaji daemon config set "+swarmLimitKey(stop)+"`, so ask before you start another swarm for the rest.")
	}
	titles := make([]string, len(group))
	for i, sub := range group {
		reports = append(reports, shareOfReports(sub.Report, len(group)))
		child, _ := m.Get(sub.ChildSessionID)
		titles[i] = child.Title
		if sub.Remote != nil {
			titles[i] = sub.Remote.Title
		} else if t := cmp.Or(sub.Queued, sub.Task); t != nil {
			titles[i] = t.Title
		}
		if titles[i] == "" {
			titles[i] = sub.ChildSessionID
		}
	}
	if caller, ok := m.Get(group[0].CallerSessionID); ok && !caller.Archived && caller.Status != protocol.SessionStatusClosed {
		m.tellCaller(caller.ID, strings.Join(reports, "\n\n"), &protocol.SessionMessageSource{
			Kind:      protocol.SessionMessageKindNotification,
			SessionID: group[len(group)-1].ChildSessionID,
			Title:     strings.Join(titles, ", "),
			Event:     protocol.SessionNotificationFinished,
		}, wait)
	}
	// Forgotten only now, so a daemon that stops before the message is out sends it after the restart.
	for _, sub := range group {
		_ = m.store.DeleteFinishSubscription(sub.ID)
	}
	m.forgetSwarm(groupID)
}

// shareOfReports shortens one of n reports that go out in one message, as the reports of more than a dozen sessions share the space of a dozen full ones.
func shareOfReports(report string, n int) string {
	if n <= 12 {
		return report
	}
	limit := max(600, 12*finishNotificationMessageLimit/n)
	if len(report) <= limit {
		return report
	}
	count := 0
	for i := range report {
		if count == limit {
			return report[:i] + "\n[shortened; use get_session_activity for the full response]"
		}
		count++
	}
	return report
}
