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

// ReadMarks remembers on this device how far the user has read each session's conversation, per host, so the chat can show where the unread part begins. Reading a session on another device does not move them.
type ReadMarks struct {
	app            *AppState
	store          *core.Persisted[map[string]ReadMark]
	marks          map[string]ReadMark
	persistPending bool
}

func newReadMarks(cx *core.Scope, s *AppState) *ReadMarks {
	m := &ReadMarks{app: s, store: core.NewPersisted(cx, "kaji.readMarks", map[string]ReadMark{}, core.PersistOptions{})}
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
