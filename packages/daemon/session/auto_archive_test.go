//go:build !js

package session

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func finishedSession(t *testing.T, mgr *Manager) protocol.SessionSnapshot {
	t.Helper()
	a, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}, Prompt: "work"})
	if err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, a.ID)
	a, _ = mgr.Get(a.ID)
	if a.Finish == nil {
		t.Fatalf("a session that ended its turn is not finished: %+v", a)
	}
	return a
}

func TestAutoArchivedSessionComesBack(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	a := finishedSession(t, mgr)
	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	archived := func(id string) bool {
		s, _ := mgr.Get(id)
		return s.Archived
	}

	// The session did something between the look at it and the archiving.
	if ok, err := mgr.ArchiveFinished(a.ID, a.Finish.At.Add(-time.Second)); ok || err != nil || archived(a.ID) {
		t.Fatalf("archived for an old finish: %v, %v", ok, err)
	}
	if ok, err := mgr.ArchiveFinished(a.ID, a.Finish.At); !ok || err != nil || !archived(a.ID) || !archived(side.ID) {
		t.Fatalf("archived = %v, %v", ok, err)
	}
	if ok, _ := mgr.ArchiveFinished(a.ID, a.Finish.At); ok {
		t.Fatal("archived twice")
	}

	// Unarchiving starts the time anew.
	back, err := mgr.Archive(a.ID, false)
	if err != nil || back.Finish == nil || !back.Finish.At.After(a.Finish.At) || back.Finish.AutoArchived {
		t.Fatalf("unarchived: %+v, %v", back.Finish, err)
	}

	// So does a message, which works like one to a session that is still in the list.
	if ok, err := mgr.ArchiveFinished(a.ID, back.Finish.At); !ok || err != nil {
		t.Fatalf("archived = %v, %v", ok, err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: a.ID, Text: "one more thing"}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, a.ID)
	if again, _ := mgr.Get(a.ID); again.Archived || again.Finish == nil || !again.Finish.At.After(back.Finish.At) || archived(side.ID) {
		t.Fatalf("after a message: %+v", again)
	}
}

func TestKeepFinished(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	a := finishedSession(t, mgr)
	kept := &protocol.SessionKept{Cause: protocol.KeepUnpushed, Commits: 2}
	if err := mgr.KeepFinished(a.ID, a.Finish.At, kept); err != nil {
		t.Fatal(err)
	}
	got, _ := mgr.Get(a.ID)
	if got.Archived || got.Finish.Kept == nil || *got.Finish.Kept != *kept || !got.Finish.At.Equal(a.Finish.At) || !got.UpdatedAt.Equal(a.UpdatedAt) || a.Finish.Kept != nil {
		t.Fatalf("kept: %+v", got.Finish)
	}
	seq := got.Sequence
	if err := mgr.KeepFinished(a.ID, a.Finish.At, &protocol.SessionKept{Cause: protocol.KeepUnpushed, Commits: 2}); err != nil {
		t.Fatal(err)
	}
	if got, _ = mgr.Get(a.ID); got.Sequence != seq {
		t.Fatal("the same reason was saved again")
	}

	// New work is not kept for the reason of the old.
	sp.gate(a.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: a.ID, Text: "go on"}); err != nil {
		t.Fatal(err)
	}
	if got, _ = mgr.Get(a.ID); got.Finish != nil {
		t.Fatalf("a running session has %+v", got.Finish)
	}
	if ok, _ := mgr.ArchiveFinished(a.ID, a.Finish.At); ok {
		t.Fatal("a running session was archived")
	}
	sp.release(a.ID)
	waitSettled(t, mgr, a.ID)
	if got, _ = mgr.Get(a.ID); got.Finish == nil || got.Finish.Kept != nil {
		t.Fatalf("after new work: %+v", got.Finish)
	}
}

// Sessions of the daemon before this one get the time of their last change, and a restart does not move it.
func TestFinishOfOldRecords(t *testing.T) {
	home := t.TempDir()
	var a protocol.SessionSnapshot
	restart := func() protocol.SessionSnapshot {
		t.Helper()
		st, err := store.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		reg := providers.NewRegistry(protocol.DaemonConfig{})
		reg.Register(newScriptedProvider())
		next, err := NewManager(st, reg)
		if err != nil {
			t.Fatal(err)
		}
		if a.ID == "" {
			return finishedSession(t, next)
		}
		got, ok := next.Get(a.ID)
		if !ok || got.Finish == nil {
			t.Fatalf("after a restart: %+v", got)
		}
		return got
	}
	a = restart()
	if got := restart(); !got.Finish.At.Equal(a.Finish.At) {
		t.Fatalf("a restart moved the finish from %s to %s", a.Finish.At, got.Finish.At)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE sessions SET data = json_remove(data, '$.finish')`); err != nil {
		t.Fatal(err)
	}
	if got := restart(); !got.Finish.At.Equal(got.UpdatedAt) || !got.UpdatedAt.Equal(a.UpdatedAt) {
		t.Fatalf("an old record finished at %s, want %s", got.Finish.At, a.UpdatedAt)
	}
}

func TestNeededSessions(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead, worker := finishedSession(t, mgr), finishedSession(t, mgr)
	if needed, err := mgr.NeededSessions(); err != nil || len(needed) != 0 {
		t.Fatalf("needed = %v, %v", needed, err)
	}
	sp.gate(worker.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: worker.ID, Text: "work"}); err != nil {
		t.Fatal(err)
	}
	mgr.SubscribeFinish(lead.ID, worker.ID)
	if needed, err := mgr.NeededSessions(); err != nil || !needed[lead.ID] || !needed[worker.ID] {
		t.Fatalf("needed = %v, %v", needed, err)
	}
	sp.release(worker.ID)
	waitSettled(t, mgr, worker.ID)
}
