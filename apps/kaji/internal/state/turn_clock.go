package state

import (
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnClock remembers when each session and mission last had a turn event: it asked, finished, failed or started, or the user wrote. A snapshot only says when it last changed, which every line of output moves, and forgets a finish once it is read.
type TurnClock struct{ marks map[turnMarkKey]turnMark }

type turnMarkKey struct {
	scope string
	id    string
}

type turnMark struct {
	at      time.Time
	running bool
	turn    string
	wrote   string
	ask0    string // inline fast-path when a session has exactly 1 pending permission/question
	asks    []string
}

func (m *turnMark) askCount() int {
	if len(m.asks) > 0 {
		return len(m.asks)
	}
	if m.ask0 != "" {
		return 1
	}
	return 0
}

func (m *turnMark) hasAsk(id string) bool {
	if len(m.asks) > 0 {
		return slices.Contains(m.asks, id)
	}
	return m.ask0 != "" && m.ask0 == id
}

// NewTurnClock returns a clock that has seen nothing.
func NewTurnClock() *TurnClock { return &TurnClock{marks: map[turnMarkKey]turnMark{}} }

// session notes snapshot a of host hostID and returns the time of its last turn event.
func (c *TurnClock) session(hostID string, a protocol.SessionSnapshot) time.Time {
	return c.sessionPtr(hostID, &a)
}

func (c *TurnClock) sessionPtr(hostID string, a *protocol.SessionSnapshot) time.Time {
	key := turnMarkKey{scope: hostID, id: a.ID}
	was, known := c.marks[key]
	running := a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing
	m := turnMark{at: was.at, running: running, turn: a.ActiveTurnID, wrote: a.LastUserText}
	later := func(t time.Time) {
		if t.After(m.at) {
			m.at = t
		}
	}
	totalAsks := len(a.PendingPermissions) + len(a.PendingQuestions)
	sameAsks := totalAsks == was.askCount()
	if sameAsks && totalAsks == 1 {
		var curID string
		if len(a.PendingPermissions) == 1 {
			curID = a.PendingPermissions[0].ID
		} else {
			curID = a.PendingQuestions[0].ID
		}
		sameAsks = was.hasAsk(curID)
	} else if sameAsks && totalAsks > 1 {
		idx := 0
		for i := range a.PendingPermissions {
			if was.asks[idx] != a.PendingPermissions[i].ID {
				sameAsks = false
				break
			}
			idx++
		}
		if sameAsks {
			for i := range a.PendingQuestions {
				if was.asks[idx] != a.PendingQuestions[i].ID {
					sameAsks = false
					break
				}
				idx++
			}
		}
	}
	if sameAsks {
		m.ask0, m.asks = was.ask0, was.asks
	} else if totalAsks == 1 {
		if len(a.PendingPermissions) == 1 {
			p := &a.PendingPermissions[0]
			m.ask0 = p.ID
			if !was.hasAsk(p.ID) {
				later(p.CreatedAt)
			}
		} else {
			q := &a.PendingQuestions[0]
			m.ask0 = q.ID
			if !was.hasAsk(q.ID) {
				later(q.CreatedAt)
			}
		}
	} else if totalAsks > 1 {
		m.asks = make([]string, 0, totalAsks)
		for i := range a.PendingPermissions {
			p := &a.PendingPermissions[i]
			m.asks = append(m.asks, p.ID)
			if !was.hasAsk(p.ID) {
				later(p.CreatedAt)
			}
		}
		for i := range a.PendingQuestions {
			q := &a.PendingQuestions[i]
			m.asks = append(m.asks, q.ID)
			if !was.hasAsk(q.ID) {
				later(q.CreatedAt)
			}
		}
	}
	if a.AttentionRequired && a.AttentionTimestamp != nil {
		later(*a.AttentionTimestamp)
	}
	switch {
	case !known && m.at.IsZero(), known && m.running != was.running, m.running && m.turn != was.turn && m.turn != "" && known, known && m.wrote != was.wrote:
		later(a.UpdatedAt)
	}
	if !known || !sameAsks || !m.at.Equal(was.at) || m.running != was.running || m.turn != was.turn || m.wrote != was.wrote {
		c.marks[key] = m
	}
	return m.at
}

// mission notes mission it and returns the time its phase or its status last changed.
func (c *TurnClock) mission(it protocol.BotItem) time.Time {
	key := turnMarkKey{scope: "\x00mission", id: it.ID}
	was, known := c.marks[key]
	m := turnMark{at: was.at, turn: it.Studio.Phase, wrote: string(it.Status)}
	if !known || m.turn != was.turn || m.wrote != was.wrote {
		m.at = it.UpdatedAt
	}
	if !known || !m.at.Equal(was.at) || m.turn != was.turn || m.wrote != was.wrote {
		c.marks[key] = m
	}
	return m.at
}
