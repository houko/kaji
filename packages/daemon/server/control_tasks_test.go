//go:build !js

package server

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func taskRequest(t *testing.T, key, provider string) protocol.ControlTaskRegisterRequest {
	t.Helper()
	return protocol.ControlTaskRegisterRequest{Key: key, Title: "Task " + key, Workspace: &protocol.CreateWorkspaceRequest{
		Cwd: t.TempDir(), InitialSession: &protocol.SessionConfig{Provider: provider}, InitialPrompt: "hello",
	}}
}

// The same key given out twice, or by several callers at once, starts one session.
func TestControlTaskStartsOnce(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	req := taskRequest(t, "PROJ-1", "demo")
	var wg sync.WaitGroup
	results := make([]protocol.ControlTaskRegisterResponse, 6)
	for i := range results {
		wg.Go(func() {
			var err error
			if results[i], err = cl.RegisterControlTask(t.Context(), req); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	first, started := results[0].Task, 0
	for _, r := range results {
		if !r.Existing {
			started++
		}
		if r.Task.SessionID == "" || r.Task.SessionID != first.SessionID {
			t.Errorf("task = %+v, want session %s", r.Task, first.SessionID)
		}
	}
	sessions := func() int { return len(d.sessions.List("", true)) }
	if started != 1 || sessions() != 1 {
		t.Fatalf("%d callers started one, and there are %d sessions", started, sessions())
	}

	// A new ETA is taken over without a new session, and the title stays.
	eta := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	again, err := cl.RegisterControlTask(t.Context(), protocol.ControlTaskRegisterRequest{Key: " PROJ-1 ", ETA: &eta})
	if err != nil || !again.Existing || again.Task.ETA == nil || !again.Task.ETA.Equal(eta) || again.Task.Title != "Task PROJ-1" {
		t.Fatalf("registered again: %+v, %v", again, err)
	}

	req.Override = true
	other, err := cl.RegisterControlTask(t.Context(), req)
	if err != nil || other.Existing || other.Task.SessionID == first.SessionID || sessions() != 2 {
		t.Fatalf("override: %+v, %v", other, err)
	}

	// An archived session leaves the key free.
	if _, err := d.sessions.Archive(other.Task.SessionID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RegisterControlTask(t.Context(), protocol.ControlTaskRegisterRequest{Key: "PROJ-1"}); err == nil || !strings.Contains(err.Error(), "has no session") {
		t.Errorf("neither a session nor a workspace: %v", err)
	}
	req.Override = false
	third, err := cl.RegisterControlTask(t.Context(), req)
	if err != nil || third.Existing || sessions() != 3 {
		t.Fatalf("after the archive: %+v, %v", third, err)
	}
}

// A refused start leaves nothing behind. One that failed halfway is continued, until it is overridden.
func TestControlTaskFailedStart(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	refused, bad, good := taskRequest(t, "PROJ-1", "demo"), taskRequest(t, "PROJ-1", "no-such-provider"), taskRequest(t, "PROJ-1", "demo")
	refused.Workspace.Cwd = ""
	if res, err := cl.RegisterControlTask(t.Context(), refused); err == nil {
		t.Fatalf("a workspace without a directory started %+v", res)
	}
	if task, ok := d.control.task("PROJ-1"); ok {
		t.Fatalf("the refused start left %+v", task)
	}
	first, err := cl.RegisterControlTask(t.Context(), good)
	if err != nil || first.Existing {
		t.Fatalf("after a refused start: %+v, %v", first, err)
	}
	refused.Override = true
	if _, err := cl.RegisterControlTask(t.Context(), refused); err == nil {
		t.Fatal("a workspace without a directory was accepted")
	}
	again, err := cl.RegisterControlTask(t.Context(), good)
	if err != nil || !again.Existing || again.Task.SessionID != first.Task.SessionID || again.Task.Pending {
		t.Fatalf("after a refused override: %+v, %v; want session %s", again, err, first.Task.SessionID)
	}

	// The workspace exists by the time the provider turns out to be missing.
	bad.Override = true
	if _, err := cl.RegisterControlTask(t.Context(), bad); err == nil || !strings.Contains(err.Error(), "overriding it starts over") {
		t.Fatalf("an unknown provider: %v", err)
	}
	workspaces := func() int {
		list, err := cl.ListWorkspaces(t.Context(), true)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	before := workspaces()
	if _, err := cl.RegisterControlTask(t.Context(), good); err == nil || workspaces() != before {
		t.Fatalf("a halfway start was not continued: %v, %d workspaces after %d", err, workspaces(), before)
	}
	good.Override = true
	if res, err := cl.RegisterControlTask(t.Context(), good); err != nil || res.Task.Pending || res.Task.SessionID == first.Task.SessionID {
		t.Fatalf("override: %+v, %v", res, err)
	}
}

// A creation whose answer was lost, to a restart for example, is found again instead of started a second time.
func TestControlTaskContinuesLostCreation(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	req := *taskRequest(t, "PROJ-1", "demo").Workspace
	req.IdempotencyKey = "control-lost"
	made, err := cl.CreateWorkspace(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	c := d.control
	creation := &store.ControlTaskCreation{Request: req, Title: "Lost"}
	if _, err := c.saveTask(store.ControlTask{Key: "PROJ-1", RegisteredAt: time.Now().UTC(), Pending: creation}); err != nil {
		t.Fatal(err)
	}
	st, err := cl.ControlStatus(t.Context())
	if err != nil || len(st.Tasks) != 1 || !st.Tasks[0].Pending || st.Tasks[0].Title != "Lost" {
		t.Fatalf("status = %+v, %v", st.Tasks, err)
	}
	if _, err := cl.RegisterControlTask(t.Context(), protocol.ControlTaskRegisterRequest{Key: "PROJ-1", SessionID: made.Session.ID}); err == nil {
		t.Error("a session was bound over a pending creation")
	}
	// What the second request asks for does not matter.
	res, err := cl.RegisterControlTask(t.Context(), taskRequest(t, "PROJ-1", "demo"))
	if err != nil || res.Task.SessionID != made.Session.ID || res.Task.Pending || len(d.sessions.List("", true)) != 1 {
		t.Fatalf("continued: %+v, %v; want session %s", res, err, made.Session.ID)
	}
}

// A task follows its session to another host, and stays registered while its host is away.
func TestControlTaskOnConnectedHosts(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	a, b := startMockDaemon(t, t.TempDir(), "127.0.0.1:0"), startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", a)
	betaWatched := addControlHost(t, center, cl, "beta", b)
	from, to := runTurn(t, a, "hello"), runTurn(t, b, "hello")
	waitFor(t, 30*time.Second, "both sessions to be idle for the center", func() bool {
		center.control.mu.Lock()
		defer center.control.mu.Unlock()
		idle := 0
		for _, h := range center.control.hosts {
			if h.sessions[from].State == protocol.HookStateIdle || h.sessions[to].State == protocol.HookStateIdle {
				idle++
			}
		}
		return idle == 2
	})
	register := func(req protocol.ControlTaskRegisterRequest) (protocol.ControlTaskRegisterResponse, error) {
		return cl.RegisterControlTask(t.Context(), req)
	}
	res, err := register(protocol.ControlTaskRegisterRequest{Key: "PROJ-1", SessionID: from})
	if err != nil {
		t.Fatal(err)
	}
	if res.Task.ServerID != a.ServerID() || res.Task.HostName != "alpha" {
		t.Fatalf("bound: %+v", res)
	}
	if _, err := register(protocol.ControlTaskRegisterRequest{Key: "PROJ-2", SessionID: from}); err == nil || !strings.Contains(err.Error(), "PROJ-1") {
		t.Errorf("one session for two tasks: %v", err)
	}
	if _, err := register(protocol.ControlTaskRegisterRequest{Key: "PROJ-2", SessionID: "se-unknown"}); err == nil {
		t.Error("an unknown session was bound")
	}

	if _, err := a.sessions.EndMove(from, protocol.SessionMoveLink(b.ServerID(), to), "beta"); err != nil {
		t.Fatal(err)
	}
	st, err := cl.ControlStatus(t.Context())
	if err != nil || len(st.Tasks) != 1 || st.Tasks[0].SessionID != to || st.Tasks[0].HostName != "beta" || st.Tasks[0].State != protocol.ControlStateDone {
		t.Fatalf("after the move: %+v, %v", st.Tasks, err)
	}

	b.Close()
	waitFor(t, 15*time.Second, "beta to go offline", func() bool { return !betaWatched() })
	res, err = register(taskRequest(t, "PROJ-1", "demo"))
	if err != nil || !res.Existing || res.Task.SessionID != to || !res.Task.HostOffline || len(center.sessions.List("", true)) != 0 {
		t.Fatalf("while the host is away: %+v, %v", res, err)
	}
}

// Following and reading need the access that shows the same data elsewhere, and only a manager of the daemon reaches its hosts.
func TestControlPermissions(t *testing.T) {
	types := []string{protocol.MsgControlWatchReq, protocol.MsgControlStatusReq, protocol.MsgControlDigestReq, protocol.MsgControlTaskRegisterReq}
	for _, tc := range []struct {
		perm protocol.DaemonPermission
		want [4]bool
	}{
		{protocol.PermWorkspaceRead, [4]bool{true, false, false, false}},
		{protocol.PermDaemonRead, [4]bool{false, true, true, false}},
		{protocol.PermWorkspaceManage, [4]bool{false, false, false, true}},
	} {
		perms := newSessionPermissions([]protocol.DaemonPermission{tc.perm})
		for i, typ := range types {
			if got := perms.allowsInbound(typ); got != tc.want[i] {
				t.Errorf("%s with %s: allowed = %v", typ, tc.perm, got)
			}
		}
	}

	center, cl, _ := startControlCenter(t, "")
	host := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", host)
	id := runTurn(t, host, "hello")
	req := protocol.ControlTaskRegisterRequest{SessionID: id}
	waitFor(t, 20*time.Second, "the session to be known", func() bool {
		_, err := center.control.bindTask(t.Context(), "managed", req, true)
		return err == nil
	})
	if task, err := center.control.bindTask(t.Context(), "member", req, false); err == nil || !strings.Contains(err.Error(), "has a session") {
		t.Errorf("bound over a link without daemon.manage: %+v, %v", task, err)
	}
}
