package state

import (
	"maps"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// ReadMark is the last row of a conversation the user has read. Epoch is the version of its history: a rewind starts a new one, whose sequences mean other rows.
type ReadMark struct {
	Epoch int   `json:"epoch,omitempty"`
	Seq   int64 `json:"seq"`
}

// ReadVisit is one opening of a session's conversation: how far it was read before, and the last row it had then. Rows after Opened arrive in front of the reader.
type ReadVisit struct {
	Host, Session string
	Read          ReadMark
	Opened        int64
}

// ReadMarks remembers on this device how far the user has read each session's conversation, per host, so the chat can show where the unread part begins. Reading a session on another device does not move them.
type ReadMarks struct {
	app   *AppState
	store *core.Persisted[map[string]ReadMark]
	marks map[string]ReadMark
	// visits are the last conversations opened, by the place of the window that shows them.
	visits         map[string]ReadVisit
	persistPending bool
}

func newReadMarks(cx *core.Scope, s *AppState) *ReadMarks {
	m := &ReadMarks{app: s, store: core.NewPersisted(cx, "kaji.readMarks", map[string]ReadMark{}, core.PersistOptions{}), visits: make(map[string]ReadVisit)}
	m.marks = maps.Clone(core.Untracked(cx, m.store.Get))
	if m.marks == nil {
		m.marks = make(map[string]ReadMark)
	}
	return m
}

func (m *ReadMarks) key(sessionID string) string {
	return hostDraftKey(m.app.ActiveHostID.GetUntracked(), "session:"+sessionID)
}

// At is how far the session's conversation was read, zero for one never read.
func (m *ReadMarks) At(sessionID string) ReadMark { return m.marks[m.key(sessionID)] }

// Set remembers that the session's conversation was read as far as mark.
func (m *ReadMarks) Set(sessionID string, mark ReadMark) {
	key := m.key(sessionID)
	if m.marks[key] == mark {
		return
	}
	m.marks[key] = mark
	m.schedulePersist()
}

// Open is the visit of the session's conversation as place shows it with last as its last row. It is the visit before when that was the same session's and nothing has arrived since, as after a look at another page.
func (m *ReadMarks) Open(place, sessionID string, last ReadMark) ReadVisit {
	v := ReadVisit{Host: m.app.ActiveHostID.GetUntracked(), Session: sessionID, Read: m.At(sessionID), Opened: last.Seq}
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
