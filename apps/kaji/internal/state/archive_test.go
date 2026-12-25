package state

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// archiveReq is one archive request the fake daemon received.
type archiveReq struct {
	ID             string `json:"workspaceId"`
	RemoveWorktree bool   `json:"removeWorktree"`
	Force          bool   `json:"force"`
}

// fakeArchiveDaemon is a relay.Transport that archives and restores the workspaces it holds, or refuses to with refuse.
type fakeArchiveDaemon struct {
	toClient chan []byte
	done     chan struct{}
	once     sync.Once

	mu         sync.Mutex
	workspaces map[string]protocol.Workspace
	refuse     string
	archives   []archiveReq
	restores   []string
}

func (d *fakeArchiveDaemon) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case b := <-d.toClient:
		return websocket.MessageText, b, nil
	case <-d.done:
		return 0, nil, errors.New("closed")
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (d *fakeArchiveDaemon) Close(websocket.StatusCode, string) error {
	d.once.Do(func() { close(d.done) })
	return nil
}

func (d *fakeArchiveDaemon) send(kind protocol.EnvelopeType, payload any) {
	raw, _ := json.Marshal(payload)
	b, _ := json.Marshal(protocol.Envelope{Type: kind, Payload: raw})
	d.toClient <- b
}

func (d *fakeArchiveDaemon) Write(_ context.Context, _ websocket.MessageType, data []byte) error {
	var env protocol.Envelope
	if json.Unmarshal(data, &env) != nil {
		return nil
	}
	if env.Type == protocol.EnvelopeHello {
		d.send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "fake"})
		return nil
	}
	var sm protocol.SessionMessage
	if env.Type != protocol.EnvelopeSession || json.Unmarshal(env.Payload, &sm) != nil {
		return nil
	}
	reply := protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: sm.RequestID, Error: "not supported"}
	d.mu.Lock()
	switch sm.Type {
	case protocol.MsgArchiveWorkspaceReq:
		var req archiveReq
		_ = json.Unmarshal(sm.Data, &req)
		d.archives = append(d.archives, req)
		if reply.Error = d.refuse; d.refuse == "" {
			reply = d.setArchived(sm.RequestID, req.ID, true)
		}
	case protocol.MsgUndoArchiveReq:
		var req archiveReq
		_ = json.Unmarshal(sm.Data, &req)
		d.restores = append(d.restores, req.ID)
		reply = d.setArchived(sm.RequestID, req.ID, false)
	}
	d.mu.Unlock()
	d.send(protocol.EnvelopeSession, reply)
	return nil
}

func (d *fakeArchiveDaemon) setArchived(requestID, id string, archived bool) protocol.SessionMessage {
	w := d.workspaces[id]
	w.Archived = archived
	d.workspaces[id] = w
	raw, _ := json.Marshal(w)
	return protocol.SessionMessage{Type: protocol.MsgWorkspaceUpdateEvent, RequestID: requestID, Data: raw}
}

// removals are the workspaces whose worktree the client asked to delete.
func (d *fakeArchiveDaemon) removals() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var ids []string
	for _, r := range d.archives {
		if r.RemoveWorktree {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

func (d *fakeArchiveDaemon) restored() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.restores)
}

// startArchiveApp is an app connected to a fakeArchiveDaemon with worktree workspaces of the given IDs, every one of them waiting for the user.
func startArchiveApp(t *testing.T, ids ...string) (*nsgotest.App, *AppState, *fakeArchiveDaemon) {
	t.Helper()
	d := &fakeArchiveDaemon{toClient: make(chan []byte, 64), done: make(chan struct{}), workspaces: map[string]protocol.Workspace{}}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		// Without a URL the app would connect to the daemon that runs on this machine, and archive there.
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		s.Toasts.Limit = 20
		return ui.Toasts{Toaster: s.Toasts}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	cl := client.New(client.Options{Dialer: func(context.Context) (relay.Transport, error) { return d, nil }}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	var list []protocol.Workspace
	var sessions []protocol.SessionSnapshot
	for i, id := range ids {
		w := protocol.Workspace{ID: id, Title: id, Kind: protocol.WorkspaceKindWorktree, CheckoutStatus: &protocol.CheckoutStatus{Dirty: true}, UpdatedAt: time.Now().Add(-time.Duration(i) * time.Hour)}
		d.workspaces[id] = w
		list = append(list, w)
		sessions = append(sessions, protocol.SessionSnapshot{ID: "session-" + id, WorkspaceID: id, Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UpdatedAt: w.UpdatedAt})
	}
	s.mu.Lock()
	s.client = cl
	s.mu.Unlock()
	s.Workspaces.Set(list)
	s.Sessions.Set(sessions)
	app.Settle()
	return app, s, d
}

func TestArchiveNowRemovesTheWorktreeOnlyOnceUndoIsGone(t *testing.T) {
	for _, tc := range []struct {
		name           string
		removeWorktree bool
		undo           bool
		want           []string
	}{
		{"delete the worktree", true, false, []string{"a"}},
		{"keep the worktree", false, false, nil},
		{"undone", true, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, s, d := startArchiveApp(t, "a")
			s.SelectWorkspace("a")
			s.Shell.ArchiveWorkspacesNow(s.Workspaces.GetUntracked(), tc.removeWorktree, true)
			app.WaitUntil(5*time.Second, func() bool { return s.Shell.undo != nil })
			if got := d.removals(); len(got) != 0 {
				t.Fatalf("the worktree of %v went while Undo was offered", got)
			}
			if tc.undo {
				s.Shell.UndoLast()
				app.WaitUntil(5*time.Second, func() bool { return !s.workspaceByID("a").Archived })
				if got := d.restored(); !slices.Equal(got, []string{"a"}) {
					t.Fatalf("restored %v", got)
				}
			}
			app.Advance(undoWindow + time.Second)
			if len(tc.want) > 0 {
				app.WaitUntil(5*time.Second, func() bool { return len(d.removals()) > 0 })
			} else {
				// Nothing tells that a request will not come, so give one that is on its way the time to.
				time.Sleep(200 * time.Millisecond)
			}
			if got := d.removals(); !slices.Equal(got, tc.want) {
				t.Fatalf("asked to delete the worktrees of %v, want %v", got, tc.want)
			}
		})
	}
}

// Undo on the toast of an earlier archive must keep that worktree, although a later archive is the last step now.
func TestUndoOnAnEarlierArchiveKeepsItsWorktree(t *testing.T) {
	app, s, d := startArchiveApp(t, "a", "b")
	for _, id := range []string{"a", "b"} {
		seq := s.Shell.undoSeq
		s.Shell.ArchiveWorkspacesNow([]protocol.Workspace{*s.workspaceByID(id)}, true, true)
		app.WaitUntil(5*time.Second, func() bool { return s.Shell.undoSeq > seq })
		app.Settle()
	}
	app.Press("id:toast-1-action")
	app.WaitUntil(5*time.Second, func() bool { return !s.workspaceByID("a").Archived })
	app.Advance(undoWindow + time.Second)
	app.WaitUntil(5*time.Second, func() bool { return len(d.removals()) > 0 })
	if got := d.removals(); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("asked to delete the worktrees of %v, want only the one that was not undone", got)
	}
}

// The toast of an archive that mod+z took back stays, and its end must not cut short the Undo of the next archive of the same workspace.
func TestArchivingAgainAfterUndoOffersUndoInFull(t *testing.T) {
	app, s, d := startArchiveApp(t, "a")
	archive := func() {
		seq := s.Shell.undoSeq
		s.Shell.ArchiveWorkspacesNow([]protocol.Workspace{*s.workspaceByID("a")}, true, true)
		app.WaitUntil(5*time.Second, func() bool { return s.Shell.undoSeq > seq })
	}
	archive()
	app.Advance(undoWindow * 3 / 5)
	s.Shell.UndoLast()
	app.WaitUntil(5*time.Second, func() bool { return !s.workspaceByID("a").Archived })
	archive()
	app.Advance(undoWindow * 3 / 5)
	time.Sleep(200 * time.Millisecond)
	if got := d.removals(); s.Shell.undo == nil || len(got) != 0 {
		t.Fatalf("the worktrees of %v went while Undo was offered", got)
	}
}

// The undo window outlives a move to another computer, which must not be asked about workspaces it does not have.
func TestUndoOnAnotherHostAsksItForNothing(t *testing.T) {
	app, s, d := startArchiveApp(t, "a")
	s.Shell.ArchiveWorkspacesNow(s.Workspaces.GetUntracked(), true, true)
	app.WaitUntil(5*time.Second, func() bool { return s.Shell.undo != nil })
	s.ActiveHostID.Set("other")
	s.Workspaces.Set(nil)
	s.Shell.UndoLast()
	app.WaitFor("text:"+locales.DaemonNotConnected(s.Scope), 5*time.Second)
	if got := d.restored(); len(got) != 0 {
		t.Fatalf("asked the other computer to restore %v", got)
	}
}

// A worktree that was to go once the undo window closed stays when the app has moved to another computer by then, which has to be said.
func TestArchiveSaysTheWorktreeStaysOnTheHostTheAppLeft(t *testing.T) {
	app, s, d := startArchiveApp(t, "a")
	s.Shell.ArchiveWorkspacesNow(s.Workspaces.GetUntracked(), true, true)
	app.WaitUntil(5*time.Second, func() bool { return s.Shell.undo != nil })
	s.ActiveHostID.Set("other")
	s.Workspaces.Set(nil)
	app.Advance(undoWindow + time.Second)
	title := "text:" + locales.WorktreeRemovalFailed(s.Scope, "a")
	app.WaitFor(title, 5*time.Second)
	app.Settle()
	app.Press("text:" + locales.CleanupRetry(s.Scope))
	app.WaitFor("text:"+locales.DaemonNotConnected(s.Scope), 5*time.Second)
	time.Sleep(200 * time.Millisecond)
	if got := d.removals(); len(got) != 0 {
		t.Fatalf("asked the other computer to delete the worktrees of %v", got)
	}
}

func TestArchiveNowSaysWhyItFailed(t *testing.T) {
	app, s, d := startArchiveApp(t, "a", "b")
	d.refuse = "disk full"
	s.SelectWorkspace("a")
	s.Shell.ArchiveWorkspacesNow(s.Workspaces.GetUntracked()[:1], true, true)
	app.WaitFor("text:a: disk full", 5*time.Second)
	if s.workspaceByID("a").Archived || s.SelectedWorkspaceID.GetUntracked() != "a" || s.ActiveNav.GetUntracked() != NavWorkspace || s.Shell.undo != nil {
		t.Fatal("a refused archive took the workspace away")
	}
}

func TestArchiveNowSaysThereIsNoConnection(t *testing.T) {
	app, s, d := startArchiveApp(t, "a")
	s.mu.Lock()
	s.client = nil
	s.mu.Unlock()
	s.Shell.ArchiveWorkspacesNow(s.Workspaces.GetUntracked(), true, true)
	app.WaitFor("text:"+locales.DaemonNotConnected(s.Scope), 5*time.Second)
	if len(d.archives) != 0 {
		t.Fatalf("archived %v without a connection", d.archives)
	}
}

func TestArchivingTheOpenWorkspaceGoesOn(t *testing.T) {
	// archive opens open in turn, shows nav, archives gone and returns where the app is then.
	archive := func(t *testing.T, open []int, nav NavSection, gone ...int) (order []string, at NavSection, selected string) {
		app, s, _ := startArchiveApp(t, "a", "b", "c")
		order = s.Shell.untrackedNeedsOrder()
		if len(order) != 3 {
			t.Fatalf("%v need the user, want all three", order)
		}
		for _, i := range open {
			s.SelectWorkspace(order[i])
		}
		s.ActiveNav.Set(nav)
		app.Settle()
		var targets []protocol.Workspace
		for _, i := range gone {
			targets = append(targets, *s.workspaceByID(order[i]))
		}
		s.Shell.ArchiveWorkspacesNow(targets, true, true)
		app.WaitUntil(5*time.Second, func() bool { return s.Shell.undo != nil })
		app.Settle()
		return order, s.ActiveNav.GetUntracked(), s.SelectedWorkspaceID.GetUntracked()
	}
	if order, nav, id := archive(t, []int{1}, NavWorkspace, 1); nav != NavWorkspace || id != order[2] {
		t.Errorf("after the open one of %v: %s %s, want the next that needs the user", order, nav, id)
	}
	if order, nav, id := archive(t, []int{1}, NavWorkspace, 1, 2); nav != NavWorkspace || id != order[0] {
		t.Errorf("after the last two of %v: %s %s, want the one left", order, nav, id)
	}
	if order, nav, id := archive(t, []int{2, 0, 1}, NavWorkspace, 1, 0); nav != NavWorkspace || id != order[2] {
		t.Errorf("after two of three tabs of %v: %s %s, want the tab left", order, nav, id)
	}
	if _, nav, _ := archive(t, []int{0}, NavWorkspace, 0, 1, 2); nav != NavHome {
		t.Errorf("after all of them: %s, want Home", nav)
	}
	if _, nav, _ := archive(t, []int{2, 0}, NavFleet, 0); nav != NavFleet {
		t.Errorf("archiving from Fleet left it for %s", nav)
	}
}

func TestWorktreeRemovalFailureIsToldOnce(t *testing.T) {
	app, s, d := startArchiveApp(t, "a")
	w := *s.workspaceByID("a")
	w.Archived = true
	fail := func(at time.Time, partial bool) {
		w.WorktreeRemovalError = &protocol.WorktreeRemovalError{Message: "teardown command failed: stop-db\none\ntwo\nthree\nfour\ndatabase still running", Partial: partial, Force: true, At: at}
		s.upsertWorkspace(w)
		app.Settle()
	}
	title := "text:" + locales.WorktreeRemovalFailed(s.Scope, "a")
	first := time.Now().UTC()
	fail(first, false)
	app.WaitFor(title, 3*time.Second)
	app.WaitFor("text:teardown command failed: stop-db\n…\nfour\ndatabase still running", 3*time.Second)

	if got, want := removalReason("teardown command failed: "+strings.Repeat("stop-db ", 20)+"\ndatabase still running"), "database still running"; !strings.HasSuffix(got, "\n"+want) || len([]rune(got)) > 90 {
		t.Errorf("the reason with a long command is %q", got)
	}

	// Trying again asks for the same as before.
	app.Press("text:" + locales.CleanupRetry(s.Scope))
	app.WaitUntil(5*time.Second, func() bool { return len(d.removals()) == 1 })
	d.mu.Lock()
	if got := d.archives[len(d.archives)-1]; got != (archiveReq{ID: "a", RemoveWorktree: true, Force: true}) {
		t.Errorf("retry sent %+v", got)
	}
	d.mu.Unlock()
	app.Advance(removalNoticeDuration + time.Second)

	fail(first, false)
	if app.Exists(title) {
		t.Fatal("the same failure was told twice")
	}
	fail(first.Add(time.Minute), true)
	app.WaitFor(title, 3*time.Second)

	// Restoring takes the notice back, and says that files may be missing.
	w.Archived, w.WorktreeRemovalError = false, nil
	s.upsertWorkspace(w)
	app.WaitForGone(title, 3*time.Second)
	app.WaitFor("text:"+locales.WorkspaceRestoredPartial(s.Scope, "a"), 3*time.Second)
}

func TestArchiveSaysWhenTheWorktreeCannotBeDeleted(t *testing.T) {
	app, s, d := startArchiveApp(t, "a")
	s.Shell.ArchiveWorkspacesNow(s.Workspaces.GetUntracked(), true, true)
	app.WaitUntil(5*time.Second, func() bool { return s.Shell.undo != nil })
	d.mu.Lock()
	d.refuse = "disk detached"
	d.mu.Unlock()
	app.Advance(undoWindow + time.Second)
	app.WaitFor("text:"+locales.WorktreeRemovalFailed(s.Scope, "a"), 5*time.Second)
	app.WaitFor("text:disk detached", 3*time.Second)
}
