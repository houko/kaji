//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The time a session finished has to survive everything the daemon writes about it afterwards, or it would never get old enough to be archived.
func TestSessionFinishKeepsItsTime(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { st.Close() }()
	save := func(a protocol.SessionSnapshot) protocol.SessionSnapshot {
		t.Helper()
		time.Sleep(time.Millisecond)
		saved, err := st.SaveSession(a)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}

	a := save(protocol.SessionSnapshot{ID: "se-1", Status: protocol.SessionStatusRunning, LastSequence: 2})
	if a.Finish != nil {
		t.Fatalf("a running session is finished: %+v", a.Finish)
	}
	a.Status = protocol.SessionStatusIdle
	a = save(a)
	if a.Finish == nil || !a.Finish.At.Equal(a.UpdatedAt) {
		t.Fatalf("finish = %+v, saved at %s", a.Finish, a.UpdatedAt)
	}
	at := a.Finish.At
	a.Title = "renamed"
	a = save(a)
	if !a.Finish.At.Equal(at) || !a.UpdatedAt.After(at) {
		t.Fatalf("a new title moved the finish from %s to %s", at, a.Finish.At)
	}

	// Why it is kept is no use of the session.
	used := a.UpdatedAt
	a.Finish = &protocol.SessionFinish{At: at, Kept: &protocol.SessionKept{Cause: protocol.KeepUnpushed, Commits: 2}}
	if a, err = st.SaveFinishedSession(a); err != nil || !a.UpdatedAt.Equal(used) {
		t.Fatalf("saved at %s, want %s (%v)", a.UpdatedAt, used, err)
	}
	st.Close()
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	a, ok, err := st.GetSession("se-1")
	if err != nil || !ok || a.Finish == nil || !a.Finish.At.Equal(at) || a.Finish.Kept == nil || a.Finish.Kept.Commits != 2 || !a.UpdatedAt.Equal(used) {
		t.Fatalf("after reopening: %+v, %v", a.Finish, err)
	}

	a.Archived, a.Finish = true, &protocol.SessionFinish{At: at, AutoArchived: true}
	if a, err = st.SaveFinishedSession(a); err != nil || a.Finish == nil || !a.Finish.AutoArchived {
		t.Fatalf("auto-archived: %+v, %v", a.Finish, err)
	}
	a.Archived = false
	a = save(a)
	if a.Finish == nil || a.Finish.AutoArchived || !a.Finish.At.Equal(a.UpdatedAt) {
		t.Fatalf("leaving the archive did not start the time anew: %+v", a.Finish)
	}
	a.Archived = true
	if a = save(a); a.Finish != nil {
		t.Fatalf("a session somebody archived has %+v", a.Finish)
	}
	a.Archived, a.Status = false, protocol.SessionStatusRunning
	if a = save(a); a.Finish != nil {
		t.Fatalf("a session that works again has %+v", a.Finish)
	}
}
