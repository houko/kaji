package state

import (
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnClock remembers when each agent and mission last had a turn event: it asked, finished, failed or started, or the user wrote. A snapshot only says when it last changed, which every line of output moves, and forgets a finish once it is read.
type TurnClock struct{ marks map[string]turnMark }

type turnMark struct {
	at      time.Time
	running bool
	turn    string
	wrote   string
	asks    []string
	// guessed is set while at is not the start of the turn that runs: the clock first saw the agent in the middle of it.
	guessed bool
}

// NewTurnClock returns a clock that has seen nothing.
func NewTurnClock() *TurnClock { return &TurnClock{marks: map[string]turnMark{}} }

// agent notes snapshot a of host hostID and returns the time of its last turn event.
func (c *TurnClock) agent(hostID string, a protocol.AgentSnapshot) time.Time {
	key := RemoteHostKey(hostID, a.ID)
	was, known := c.marks[key]
	m := turnMark{at: was.at, running: a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing, turn: a.ActiveTurnID, wrote: a.LastUserText}
	later := func(t time.Time) {
		if t.After(m.at) {
			m.at = t
		}
	}
	for _, p := range a.PendingPermissions {
		if m.asks = append(m.asks, p.ID); !slices.Contains(was.asks, p.ID) {
			later(p.CreatedAt)
		}
	}
	for _, q := range a.PendingQuestions {
		if m.asks = append(m.asks, q.ID); !slices.Contains(was.asks, q.ID) {
			later(q.CreatedAt)
		}
	}
	if a.AttentionRequired && a.AttentionTimestamp != nil {
		later(*a.AttentionTimestamp)
	}
	switch {
	case !known && m.at.IsZero(), known && m.running != was.running, m.running && m.turn != was.turn && m.turn != "" && known, known && m.wrote != was.wrote:
		later(a.UpdatedAt)
	}
	started := known && (m.running != was.running || m.running && m.turn != was.turn && m.turn != "")
	m.guessed = !started && (was.guessed || !known && m.running)
	c.marks[key] = m
	return m.at
}

// turnStart is when the turn of agent a began, which agent noted before: as its computer says, or as the clock saw it start. It is zero when neither knows.
func (c *TurnClock) turnStart(hostID string, a protocol.AgentSnapshot) time.Time {
	if a.ActiveTurnStartedAt != nil {
		return *a.ActiveTurnStartedAt
	}
	if m := c.marks[RemoteHostKey(hostID, a.ID)]; !m.guessed {
		return m.at
	}
	return time.Time{}
}

// mission notes mission it and returns the time its phase or its status last changed.
func (c *TurnClock) mission(it protocol.BotItem) time.Time {
	key := "mission:" + it.ID
	was, known := c.marks[key]
	m := turnMark{at: was.at, turn: it.Studio.Phase, wrote: string(it.Status)}
	if !known || m.turn != was.turn || m.wrote != was.wrote {
		m.at = it.UpdatedAt
	}
	c.marks[key] = m
	return m.at
}
