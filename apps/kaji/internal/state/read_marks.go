package state

import (
	"maps"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// ReadVisit is one opening of a session's conversation: Read is the sequence of the last row the user had read before, 0 for none, and Opened that of the last row it had then. Later rows arrive in front of the reader.
type ReadVisit struct {
	Host, Session string
	Read, Opened  int64
}

// ReadMarks remembers on this device, as the sequence of a row, how far the user has read each session's conversation, per host, so the chat can show where the unread part begins. Reading a session on another device does not move them.
type ReadMarks struct {
	app   *AppState
	store *core.Persisted[map[string]int64]
	marks map[string]int64
	// visits are the last conversations opened, by the place of the window that shows them.
	visits         map[string]ReadVisit
	persistPending bool
	// Single-entry cache for active host+session key to avoid allocating on every streaming token. UI thread only.
	lastHost    string
	lastSession string
	lastKey     string
}

func newReadMarks(cx *core.Scope, s *AppState) *ReadMarks {
	m := &ReadMarks{app: s, store: core.NewPersisted(cx, "kaji.readMarks", map[string]int64{}, core.PersistOptions{}), visits: make(map[string]ReadVisit)}
	m.marks = maps.Clone(core.Untracked(cx, m.store.Get))
	if m.marks == nil {
		m.marks = make(map[string]int64)
	}
	return m
}

func (m *ReadMarks) key(sessionID string) string {
	host := m.app.ActiveHostID.GetUntracked()
	if m.lastKey != "" && m.lastHost == host && m.lastSession == sessionID {
		return m.lastKey
	}
	k := host + "/session:" + sessionID
	m.lastHost = host
	m.lastSession = sessionID
	m.lastKey = k
	return k
}

// At is the last row of the session's conversation that was read, 0 for one never read.
func (m *ReadMarks) At(sessionID string) int64 { return m.marks[m.key(sessionID)] }

// Set remembers that the session's conversation was read as far as row seq.
func (m *ReadMarks) Set(sessionID string, seq int64) {
	key := m.key(sessionID)
	if m.marks[key] == seq {
		return
	}
	m.marks[key] = seq
	m.schedulePersist()
}

// Enter ends the visit place still has of another session's conversation, also when the one it shows now has nothing to read.
func (m *ReadMarks) Enter(place, sessionID string) {
	if v := m.visits[place]; v.Session != sessionID || v.Host != m.app.ActiveHostID.GetUntracked() {
		delete(m.visits, place)
	}
}

// Open is the visit of the session's conversation as place shows it with last as its last row. It is the visit before when that was the same session's and nothing has arrived since, as after a look at another page.
func (m *ReadMarks) Open(place, sessionID string, last int64) ReadVisit {
	v := ReadVisit{Host: m.app.ActiveHostID.GetUntracked(), Session: sessionID, Read: m.At(sessionID), Opened: last}
	if before := m.visits[place]; before.Host == v.Host && before.Session == v.Session && v.Read == last {
		return before
	}
	m.visits[place] = v
	return v
}

// forget drops the mark of a session that is gone.
func (m *ReadMarks) forget(sessionID string) {
	key := m.key(sessionID)
	if _, ok := m.marks[key]; ok {
		delete(m.marks, key)
		m.schedulePersist()
	}
}

// schedulePersist batches the rows a turn adds into one storage write.
func (m *ReadMarks) schedulePersist() {
	if m.persistPending {
		return
	}
	m.persistPending = true
	time.AfterFunc(draftPersistDelay, func() {
		m.app.Scope.Post(func() {
			m.persistPending = false
			_ = m.store.Set(maps.Clone(m.marks))
		})
	})
}
