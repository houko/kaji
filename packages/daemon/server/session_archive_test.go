//go:build !js

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/workflows"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// finishedIn runs a turn of a new session in cwd, changed by the options, and returns the session once it is done.
func finishedIn(t *testing.T, d *Daemon, cwd string, change ...func(*protocol.CreateSessionRequest)) protocol.SessionSnapshot {
	t.Helper()
	req := protocol.CreateSessionRequest{Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hello"}
	for _, c := range change {
		c(&req)
	}
	made, err := d.sessions.Create(req)
	if err != nil {
		t.Fatal(err)
	}
	var a protocol.SessionSnapshot
	waitFor(t, 30*time.Second, "the session to be done", func() bool {
		a, _ = d.sessions.Get(made.ID)
		return a.Finish != nil
	})
	return a
}

// remoteRepo is a repository on main whose origin has everything.
func remoteRepo(t *testing.T) string {
	t.Helper()
	repo, origin := seedCheckoutRepo(t), filepath.Join(t.TempDir(), "origin.git")
	gitCmd(t, repo, "init", "--bare", "-b", "main", origin)
	gitCmd(t, repo, "remote", "add", "origin", origin)
	gitCmd(t, repo, "push", "-u", "origin", "main")
	return repo
}

func archivePass(t *testing.T, d *Daemon, after time.Duration) {
	t.Helper()
	if err := d.archiveFinishedSessions(t.Context(), time.Now().Add(after)); err != nil {
		t.Fatal(err)
	}
}

func TestFinishedSessionsAreArchived(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	folder, local, clean, landed := finishedIn(t, d, t.TempDir()), finishedIn(t, d, seedCheckoutRepo(t)), remoteRepo(t), remoteRepo(t)
	onMain := finishedIn(t, d, clean)
	gitCmd(t, landed, "checkout", "-b", "feat/landed")
	writeFile(t, landed, "app.txt", "two\n")
	gitCmd(t, landed, "commit", "-am", "change")
	gitCmd(t, landed, "push", "-u", "origin", "feat/landed")
	gitCmd(t, landed, "push", "origin", "feat/landed:main")
	gitCmd(t, landed, "fetch", "origin")
	merged := finishedIn(t, d, landed)
	running, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if n := d.activeSessionCount(); n != 2 {
		t.Errorf("%d active sessions, want the running one and the one without a message", n)
	}

	archivePass(t, d, 23*time.Hour)
	if n := len(d.sessions.List("", false)); n != 6 {
		t.Fatalf("%d sessions left before the time has passed, want 6", n)
	}
	archivePass(t, d, 25*time.Hour)
	for name, a := range map[string]protocol.SessionSnapshot{"in a plain folder": folder, "in a repository without a remote": local, "on main": onMain, "on a landed branch": merged} {
		if got, _ := d.sessions.Get(a.ID); !got.Archived || !got.Finish.AutoArchived {
			t.Errorf("the session %s was not archived: %+v", name, got.Finish)
		}
	}
	for _, id := range []string{running.ID, fresh.ID} {
		if got, _ := d.sessions.Get(id); got.Archived {
			t.Errorf("session %s was archived although it is %s", id, protocol.SessionHookState(got))
		}
	}

	// Someone who unarchives a session keeps it for a whole period.
	if _, err := d.sessions.Archive(folder.ID, false); err != nil {
		t.Fatal(err)
	}
	archivePass(t, d, 23*time.Hour)
	if got, _ := d.sessions.Get(folder.ID); got.Archived {
		t.Error("an unarchived session was archived again at once")
	}
}

// What a finished session left behind keeps it in the list and says why, until the work is safe.
func TestUnfinishedWorkKeepsSession(t *testing.T) {
	bin := t.TempDir()
	gh := `#!/bin/sh
case "$1 $2" in
"api graphql") printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"repository":{"pullRequest":{"state":"OPEN","headRefOid":"abc","reviewDecision":null,"statusCheckRollup":null,"comments":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}}}}}\n' ;;
*) echo "unsupported: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	branch := func(name string) string {
		repo := remoteRepo(t)
		gitCmd(t, repo, "checkout", "-b", name)
		writeFile(t, repo, "app.txt", name+"\n")
		return repo
	}
	dirty := branch("feat/dirty")
	unpushed := branch("feat/unpushed")
	gitCmd(t, unpushed, "commit", "-am", "one")
	writeFile(t, unpushed, "app.txt", "again\n")
	gitCmd(t, unpushed, "commit", "-am", "two")
	main := remoteRepo(t)
	writeFile(t, main, "app.txt", "on main\n")
	gitCmd(t, main, "commit", "-am", "on main")
	pushed := branch("feat/pushed")
	gitCmd(t, pushed, "commit", "-am", "one")
	gitCmd(t, pushed, "push", "-u", "origin", "feat/pushed")
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: /nowhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sessions := map[string]protocol.SessionSnapshot{}
	for want, cwd := range map[string]string{"uncommitted changes": dirty, "2 commits on no remote": unpushed, "1 commit on no remote": main, "branch feat/pushed is not merged": pushed, "git could not be read": broken} {
		sessions[want] = finishedIn(t, d, cwd)
	}
	watched := finishedIn(t, d, t.TempDir())
	if _, err := d.cr.watches.Subscribe(t.Context(), watched.ID, "https://github.com/o/r/pull/12"); err != nil {
		t.Fatal(err)
	}
	sessions["pull request #12 is open"] = watched

	archivePass(t, d, 25*time.Hour)
	for want, a := range sessions {
		got, _ := d.sessions.Get(a.ID)
		if got.Archived || got.Finish == nil || got.Finish.Kept == nil || got.Finish.Kept.Text() != want {
			t.Errorf("want %q, got archived = %v, %+v", want, got.Archived, got.Finish)
		}
		if !got.UpdatedAt.Equal(a.UpdatedAt) {
			t.Errorf("%s: the note counts as use of the session", want)
		}
	}

	gitCmd(t, dirty, "checkout", "--", "app.txt")
	archivePass(t, d, 25*time.Hour)
	if got, _ := d.sessions.Get(sessions["uncommitted changes"].ID); !got.Archived {
		t.Errorf("the session stays although its work is safe: %+v", got.Finish)
	}

	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ArchiveFinishedAfter = "off" }); err != nil {
		t.Fatal(err)
	}
	archivePass(t, d, 1000*time.Hour)
	for want := range sessions {
		if got, _ := d.sessions.Get(sessions[want].ID); want != "uncommitted changes" && (got.Archived || got.Finish.Kept != nil) {
			t.Errorf("%s: switched off, but archived = %v, %+v", want, got.Archived, got.Finish)
		}
	}
}

// A session something comes back to is left alone, without a reason beside it, as nothing is asked of the user.
func TestSessionsInUseAreNotArchived(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	label := func(key, value string) func(*protocol.CreateSessionRequest) {
		return func(r *protocol.CreateSessionRequest) { r.Config.Labels = map[string]string{key: value} }
	}
	inWorkspace := func(change func(*protocol.Workspace)) string {
		t.Helper()
		ws, err := d.store.SaveWorkspace(protocol.Workspace{ID: "ws-" + strings.ReplaceAll(filepath.Base(t.TempDir()), "/", ""), Cwd: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		a := finishedIn(t, d, ws.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID })
		if _, _, err := d.store.UpdateWorkspace(ws.ID, func(w *protocol.Workspace) bool { change(w); return true }); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	later := time.Now().Add(100 * time.Hour)
	heartbeat, over := finishedIn(t, d, t.TempDir()), finishedIn(t, d, t.TempDir())
	for id, done := range map[string]bool{heartbeat.ID: false, over.ID: true} {
		if _, err := d.store.SaveSchedule(protocol.Schedule{ID: "sc-" + id, Name: "beat", EveryMs: int64(1000 * time.Hour / time.Millisecond), NextRunAt: &later, TargetSessionID: id, Completed: done}); err != nil {
			t.Fatal(err)
		}
	}
	parent := finishedIn(t, d, t.TempDir())
	side, err := d.sessions.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	inUse := map[string]string{
		"pinned":    inWorkspace(func(w *protocol.Workspace) { w.Pinned = true }),
		"snoozed":   inWorkspace(func(w *protocol.Workspace) { w.SnoozedUntil = &later }),
		"bot":       finishedIn(t, d, t.TempDir(), label("kaji.bot_id", "bot-1")).ID,
		"heartbeat": heartbeat.ID,
	}
	plain := inWorkspace(func(*protocol.Workspace) {})
	run := finishedIn(t, d, t.TempDir(), label(workflows.LabelWorkflowRun, "run-gone")).ID

	archivePass(t, d, 25*time.Hour)
	for name, id := range inUse {
		if got, _ := d.sessions.Get(id); got.Archived || got.Finish == nil || got.Finish.Kept != nil {
			t.Errorf("%s: archived = %v, %+v", name, got.Archived, got.Finish)
		}
	}
	for name, id := range map[string]string{"in a workspace": plain, "target of a completed schedule": over.ID, "of a workflow run that ended": run, "beside an unused side chat": parent.ID, "unused side chat": side.ID} {
		if got, _ := d.sessions.Get(id); !got.Archived {
			t.Errorf("the session %s was not archived", name)
		}
	}
}

func TestArchiveFinishedAfterOverTheWire(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	cfg := d.cfgMgr.Config()
	cfg.ArchiveFinishedAfter = "3d"
	if got, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil || got.ArchiveFinishedAfter != "3d" {
		t.Fatalf("set: %q, %v", got.ArchiveFinishedAfter, err)
	}
	cfg.ArchiveFinishedAfter = "-1h"
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "archive_finished_after") {
		t.Fatalf("a negative time: %v", err)
	}
	if got := d.cfgMgr.Config().ArchiveFinishedAfter; got != "3d" {
		t.Fatalf("after a refused change: %q", got)
	}
}

// The control center shows why a session is kept without a webhook event about it, leaves finished sessions out of its digest, and keeps the task of a session the daemon archived.
func TestControlCenterFollowsAutoArchive(t *testing.T) {
	center, cl, events := startControlCenter(t, "[session.state]")
	host := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", host)
	repo := remoteRepo(t)
	writeFile(t, repo, "app.txt", "changed\n")
	a := finishedIn(t, host, repo)
	seen := func() (protocol.ControlSession, bool) {
		center.control.mu.Lock()
		defer center.control.mu.Unlock()
		for _, h := range center.control.hosts {
			if s, ok := h.sessions[a.ID]; ok {
				return s, true
			}
		}
		return protocol.ControlSession{}, false
	}
	nextControlEvent(t, events, "the session to be done", func(ev protocol.HookEvent) bool { return ev.State == protocol.HookStateDone })
	if _, err := cl.RegisterControlTask(t.Context(), protocol.ControlTaskRegisterRequest{Key: "PROJ-1", SessionID: a.ID}); err != nil {
		t.Fatal(err)
	}

	archivePass(t, host, 25*time.Hour)
	waitFor(t, 15*time.Second, "the center to hear why the session is kept", func() bool {
		s, ok := seen()
		return ok && s.State == protocol.HookStateDone && s.Kept != nil && s.Kept.Cause == protocol.KeepUncommitted
	})
	digest, err := cl.ControlDigest(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range digest.Hosts {
		if len(h.Sessions) != 0 {
			t.Errorf("host %s counts %v", h.Name, h.Sessions)
		}
	}

	gitCmd(t, repo, "checkout", "--", "app.txt")
	archivePass(t, host, 25*time.Hour)
	// The event of the archiving is the next one, so the note sent none.
	select {
	case ev := <-events:
		if ev.State != protocol.HookStateArchived || ev.PreviousState != protocol.HookStateDone {
			t.Fatalf("event %s from %q to %q", ev.Type, ev.PreviousState, ev.State)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("no event of the archiving")
	}
	res, err := cl.RegisterControlTask(t.Context(), taskRequest(t, "PROJ-1", "demo"))
	if err != nil || !res.Existing || res.Task.SessionID != a.ID {
		t.Fatalf("the finished task was started again: %+v, %v", res, err)
	}

	// Somebody who archives the session gives the key up.
	if _, err := host.sessions.Archive(a.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := host.sessions.Archive(a.ID, true); err != nil {
		t.Fatal(err)
	}
	res, err = cl.RegisterControlTask(t.Context(), taskRequest(t, "PROJ-1", "demo"))
	if err != nil || res.Existing || res.Task.SessionID == a.ID {
		t.Fatalf("after archiving by hand: %+v, %v", res, err)
	}
}
