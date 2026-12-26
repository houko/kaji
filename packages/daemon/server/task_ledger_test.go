//go:build !js

package server

import (
	"database/sql"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func ledgerTask(t *testing.T, d *Daemon, ref string) protocol.TaskRecord {
	t.Helper()
	r, err := d.tasks.get(ref)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// waitTask waits until the ledger of d has a record of ref that ok accepts.
func waitTask(t *testing.T, d *Daemon, ref, what string, ok func(r protocol.TaskRecord) bool) protocol.TaskRecord {
	t.Helper()
	var r protocol.TaskRecord
	var err error
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if r, err = d.tasks.get(ref); err == nil && ok(r) {
			return r
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s: %+v, %v", what, r, err)
	return r
}

func hasStatus(status string) func(protocol.TaskRecord) bool {
	return func(r protocol.TaskRecord) bool { return r.Status == status }
}

func taskEvents(r protocol.TaskRecord) (types []string) {
	for _, ev := range r.History {
		types = append(types, ev.Type+":"+ev.Status)
	}
	return types
}

// A record follows its session from the first turn to the archive, and is still there after the session is deleted and the daemon restarted.
func TestTaskLedgerFollowsASession(t *testing.T) {
	home := t.TempDir()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	cwd := t.TempDir()
	snap, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo", Title: "Greet"}, Prompt: "ask me\na question"})
	if err != nil {
		t.Fatal(err)
	}
	r := waitTask(t, d, snap.ID, "the question", func(r protocol.TaskRecord) bool {
		return r.Status == protocol.TaskNeedsInput && len(r.Needs) == 1
	})
	if r.Prompt != "ask me a question" || r.Title != "Greet" || r.Provider != "demo" || r.Worktree != cwd || r.ServerID != d.ServerID() || r.HostName == "" || r.DispatchedBy.Kind == "" {
		t.Errorf("record %+v", r)
	}
	if n := r.Needs[0]; n.Kind != "question" || n.Text == "" || time.Since(n.Since) > time.Minute {
		t.Errorf("need %+v", n)
	}
	if err := d.sessions.Abort(snap.ID); err != nil {
		t.Fatal(err)
	}
	waitTask(t, d, snap.ID, "the end", hasStatus(protocol.TaskDone))
	if _, err := d.sessions.Archive(snap.ID, true); err != nil {
		t.Fatal(err)
	}
	r = waitTask(t, d, snap.ID, "the archive", hasStatus(protocol.TaskArchived))
	if r.Outcome != protocol.TaskDone || r.FinishedAt == nil || len(r.Needs) != 0 {
		t.Errorf("archived %+v", r)
	}
	for _, want := range []string{"session.state:running", "session.state:needs-input", "session.state:done", "session.state:archived"} {
		if !slices.Contains(taskEvents(r), want) {
			t.Errorf("no %s in %v", want, taskEvents(r))
		}
	}
	if err := d.sessions.Delete(snap.ID); err != nil {
		t.Fatal(err)
	}
	d.Close()

	d = startMockDaemon(t, home, "127.0.0.1:0")
	if again := ledgerTask(t, d, r.ID); again.Status != protocol.TaskArchived || again.Title != "Greet" || again.SessionID != snap.ID {
		t.Errorf("after the restart %+v", again)
	}
}

func TestTaskLedgerRecordsAFailure(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	id := runTurn(t, d, "hello")
	waitTask(t, d, id, "the first turn", hasStatus(protocol.TaskDone))
	snap, _ := d.sessions.Get(id)
	d.eventHooks.publish(protocol.HookEvent{Type: protocol.HookSessionFailed, Session: new(d.hookSession(snap)), Turn: &protocol.HookTurn{ID: "tu-1", Error: "the model\nrefused"}})
	r := waitTask(t, d, id, "the failure", func(r protocol.TaskRecord) bool { return slices.Contains(taskEvents(r), "session.failed:") })
	if ev := r.History[len(r.History)-1]; ev.Detail != "the model refused" {
		t.Errorf("event %+v", ev)
	}
}

// The states of a session: queued before its first turn, and the reason of a failed one stays in the archive.
func TestTaskLedgerStatusOfASnapshot(t *testing.T) {
	l := &taskLedger{}
	var r protocol.TaskRecord
	now := time.Now()
	snap := protocol.SessionSnapshot{ID: "se-1", Status: protocol.SessionStatusIdle}
	follow := func(want string) {
		t.Helper()
		l.follow(&r, snap, protocol.SessionHookState(snap), now)
		if r.Status != want {
			t.Fatalf("status %s, want %s", r.Status, want)
		}
	}
	follow(protocol.TaskQueued)
	l.apply(&r, protocol.HookEvent{Type: protocol.HookSessionState, State: protocol.HookStateWaitingInput, Time: now})
	follow(protocol.TaskQueued)
	snap.LastSequence, snap.Status = 3, protocol.SessionStatusRunning
	follow(protocol.TaskRunning)
	if r.Phase != string(protocol.ActivityWorking) {
		t.Errorf("phase %q", r.Phase)
	}
	// A paused goal goes on only when someone says so.
	snap.Status, snap.Goal = protocol.SessionStatusIdle, &protocol.SessionGoal{Status: protocol.GoalPaused}
	follow(protocol.TaskNeedsInput)
	snap.Goal = nil
	follow(protocol.TaskDone)
	snap.Status, snap.LastError = protocol.SessionStatusError, "out of quota"
	follow(protocol.TaskFailed)
	snap.Archived = true
	follow(protocol.TaskArchived)
	if r.Failure != "out of quota" || r.Outcome != protocol.TaskFailed {
		t.Errorf("archived %+v", r)
	}
	// One that is older than the ledger gets its outcome from the same snapshot.
	r = protocol.TaskRecord{}
	follow(protocol.TaskArchived)
	if r.Failure != "out of quota" || r.Outcome != protocol.TaskFailed {
		t.Errorf("backfilled %+v", r)
	}
}

func TestTaskLedgerBackfillsOldSessions(t *testing.T) {
	home := t.TempDir()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	done, archived := runTurn(t, d, "hello"), runTurn(t, d, "hello")
	waitTask(t, d, done, "the turn", hasStatus(protocol.TaskDone))
	waitTask(t, d, archived, "the turn", hasStatus(protocol.TaskDone))
	if _, err := d.sessions.Archive(archived, true); err != nil {
		t.Fatal(err)
	}
	empty, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	// As if an older version had written the database.
	dropTaskRecords(t, home)

	d = startMockDaemon(t, home, "127.0.0.1:0")
	for id, want := range map[string]string{done: protocol.TaskDone, archived: protocol.TaskArchived} {
		r := waitTask(t, d, id, "the backfill", hasStatus(want))
		snap, _ := d.sessions.Get(id)
		if r.Outcome != protocol.TaskDone || r.Prompt != "hello" || !r.CreatedAt.Equal(snap.CreatedAt) || !r.UpdatedAt.Equal(snap.UpdatedAt) || r.History[0].Type != protocol.TaskEventBackfilled {
			t.Errorf("backfilled %+v from %+v", r, snap)
		}
	}
	if r, err := d.tasks.get(empty.ID); err == nil {
		t.Errorf("a session without a message is a task: %+v", r)
	}
}

func dropTaskRecords(t *testing.T, home string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DROP TABLE task_records`); err != nil {
		t.Fatal(err)
	}
}

// Every daemon has the records of the others, also when their host is away or was removed, and a check reaches the record's own host.
func TestTaskLedgerAcrossHosts(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	homeA := t.TempDir()
	a, b := startMockDaemon(t, homeA, "127.0.0.1:0"), startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addrA := a.Addr()
	// One session is older than the link, the other is not.
	before := runTurn(t, a, "hello")
	watched := addControlHost(t, center, cl, "alpha", a)
	addControlHost(t, center, cl, "beta", b)
	after := runTurn(t, b, "hello")
	r := waitTask(t, center, before, "the record of alpha", hasStatus(protocol.TaskDone))
	if r.HostName != "alpha" || r.HostOffline || r.ServerID != a.ServerID() {
		t.Errorf("record %+v", r)
	}
	waitTask(t, center, after, "the record of beta", hasStatus(protocol.TaskDone))
	own := runTurn(t, center, "hello")
	waitTask(t, center, own, "its own record", hasStatus(protocol.TaskDone))

	list := func(req protocol.TaskListRequest) []string {
		t.Helper()
		res, err := cl.ListTasks(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, r := range res.Tasks {
			if r.History != nil {
				t.Error("a list has histories")
			}
			ids = append(ids, r.SessionID)
		}
		return ids
	}
	if got := list(protocol.TaskListRequest{}); len(got) != 3 || got[0] != own {
		t.Errorf("all: %v", got)
	}
	if got := list(protocol.TaskListRequest{Hosts: []string{"Alpha"}, Statuses: []string{"done"}}); !slices.Equal(got, []string{before}) {
		t.Errorf("of alpha: %v", got)
	}
	if got := list(protocol.TaskListRequest{Statuses: []string{"failed", "running"}}); len(got) != 0 {
		t.Errorf("failed: %v", got)
	}
	since := time.Now().Add(time.Minute)
	if got := list(protocol.TaskListRequest{Since: &since}); len(got) != 0 {
		t.Errorf("of the future: %v", got)
	}
	if res, err := cl.ListTasks(t.Context(), protocol.TaskListRequest{Limit: 1}); err != nil || len(res.Tasks) != 1 || res.Total != 3 || len(res.Hosts) != 3 || res.Hosts[1].SyncedAt == nil {
		t.Errorf("limited: %+v, %v", res, err)
	}
	if _, err := cl.ListTasks(t.Context(), protocol.TaskListRequest{Hosts: []string{"gamma"}}); err == nil {
		t.Error("an unknown host was taken")
	}

	got, err := cl.AcceptTask(t.Context(), protocol.TaskAcceptRequest{ID: r.ID, Status: protocol.TaskAccepted, By: "se-check", Note: "ran it"})
	if err != nil || got.Acceptance == nil || got.HostName != "alpha" {
		t.Fatalf("accepted: %+v, %v", got, err)
	}
	if own := ledgerTask(t, a, r.ID); own.Acceptance == nil || own.Acceptance.By != "se-check" {
		t.Errorf("alpha has %+v", own.Acceptance)
	}
	waitTask(t, center, r.ID, "the check to come back", func(r protocol.TaskRecord) bool { return r.Acceptance != nil && r.Acceptance.Note == "ran it" })
	if _, err := center.tasks.accept(t.Context(), protocol.TaskAcceptRequest{ID: r.ID, Status: protocol.TaskAccepted, By: "x"}, false); err == nil || !strings.Contains(err.Error(), "daemon.manage") {
		t.Errorf("a client without the links: %v", err)
	}

	a.Close()
	waitFor(t, 15*time.Second, "alpha to go offline", func() bool { return !watched() })
	waitTask(t, center, r.ID, "the offline mark", func(r protocol.TaskRecord) bool { return r.HostOffline && r.Status == protocol.TaskDone })
	check := protocol.TaskAcceptRequest{ID: r.ID, Status: protocol.TaskRejected, By: "me"}
	if _, err := cl.AcceptTask(t.Context(), check); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Errorf("a check while alpha is away: %v", err)
	}

	// What changed while the link was down is read once it is back.
	a = startMockDaemon(t, homeA, addrA)
	late := runTurn(t, a, "hello")
	waitTask(t, center, late, "the record made meanwhile", hasStatus(protocol.TaskDone))

	hosts, err := cl.ListHubHosts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts {
		if h.Name == "alpha" {
			if err := cl.RemoveHubHost(t.Context(), h.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	waitTask(t, center, r.ID, "the removal", func(r protocol.TaskRecord) bool { return r.HostOffline })
	if got, err := cl.AcceptTask(t.Context(), check); err != nil || got.Acceptance.Status != protocol.TaskRejected {
		t.Errorf("a check after the removal: %+v, %v", got, err)
	}
	if r := ledgerTask(t, center, r.ID); r.Acceptance.By != "me" || r.HostName == "" {
		t.Errorf("after the removal: %+v", r)
	}
}

// A registered task is recorded before it has a session, and says why when it gets none.
func TestTaskLedgerOfRegisteredTasks(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	res, err := cl.RegisterControlTask(t.Context(), taskRequest(t, "PROJ-1", "demo"))
	if err != nil {
		t.Fatal(err)
	}
	r := waitTask(t, d, "PROJ-1", "the end", hasStatus(protocol.TaskDone))
	if r.SessionID != res.Task.SessionID || r.Key != "PROJ-1" || r.History[0].Type != protocol.TaskEventDispatched || r.History[0].Status != protocol.TaskQueued || r.Prompt != "hello" {
		t.Errorf("record %+v", r)
	}
	if n, err := d.store.OwnTaskRecords(d.ServerID()); err != nil || len(n) != 1 {
		t.Errorf("%d records of one task, %v", len(n), err)
	}
	if _, err := cl.RegisterControlTask(t.Context(), taskRequest(t, "PROJ-2", "nosuch")); err == nil {
		t.Fatal("an unknown provider was taken")
	}
	r = waitTask(t, d, "PROJ-2", "the failure", hasStatus(protocol.TaskFailed))
	if r.Failure == "" || r.SessionID != "" || r.Title != "Task PROJ-2" {
		t.Errorf("record %+v", r)
	}
}

// A task that is placed on another host is one task, under one ID, wherever it is asked about.
func TestTaskLedgerOfForwardedWork(t *testing.T) {
	merged := mergeTaskRecords([]protocol.TaskRecord{
		{ID: "tk-1", ServerID: "desk", SessionID: "se-9", ContinuedOn: "mill", Key: "PROJ-1", Status: protocol.TaskRunning, CreatedAt: time.Unix(1, 0), UpdatedAt: time.Unix(9, 0), DispatchedBy: protocol.TaskDispatcher{Kind: "cli"}},
		{ID: "tk-1", ServerID: "mill", SessionID: "se-9", Status: protocol.TaskDone, CreatedAt: time.Unix(2, 0), UpdatedAt: time.Unix(5, 0)},
		{ID: "tk-2", ServerID: "desk", Status: protocol.TaskQueued},
		{ID: "tk-3", ServerID: "desk", SessionID: "se-1"},
		{ID: "tk-3", ServerID: "mill", SessionID: "se-1"},
	})
	if len(merged) != 4 {
		t.Fatalf("%d records: %+v", len(merged), merged)
	}
	if r := merged[0]; r.ServerID != "mill" || r.Status != protocol.TaskDone || r.Key != "PROJ-1" || r.DispatchedBy.Kind != "cli" || !r.CreatedAt.Equal(time.Unix(1, 0)) {
		t.Errorf("merged %+v", r)
	}

	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	req := protocol.CreateWorkspaceRequest{InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Build it", CreatedBy: protocol.ProvenanceCLI}
	cfg := req.InitialSession
	labelTask(&req, d.tasks.taskLabels(req))
	if cfg.Labels != nil {
		t.Error("the caller's request was changed")
	}
	id := d.tasks.dispatch(req)
	if r := ledgerTask(t, d, id); r.Status != protocol.TaskQueued || r.Prompt != "Build it" || r.DispatchedBy.Kind != "cli" {
		t.Errorf("queued %+v", r)
	}
	d.tasks.settle(id, protocol.CreateWorkspaceResponse{Session: &protocol.SessionSnapshot{ID: "se-far"}, Host: &protocol.PlacedHost{ServerID: "mill", Name: "mill"}}, nil)
	if r := ledgerTask(t, d, id); r.ContinuedOn != "mill" || r.SessionID != "se-far" || !r.HostOffline || r.Status != protocol.TaskRunning {
		t.Errorf("forwarded %+v", r)
	}
	d.tasks.reconcile()
	if r := ledgerTask(t, d, id); r.Status != protocol.TaskRunning {
		t.Errorf("after a restart %+v", r)
	}
}

// Work that a host was still looked for is not queued for ever after a restart.
func TestTaskLedgerSettlesInterruptedDispatch(t *testing.T) {
	home := t.TempDir()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	req := protocol.CreateWorkspaceRequest{InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Build it"}
	labelTask(&req, d.tasks.taskLabels(req))
	id := d.tasks.dispatch(req)
	d.Close()
	d = startMockDaemon(t, home, "127.0.0.1:0")
	if r := waitTask(t, d, id, "the failure", hasStatus(protocol.TaskFailed)); !strings.Contains(r.Failure, "stopped") {
		t.Errorf("record %+v", r)
	}
}

// A pull request is followed to its merge and to the version that carries it, also after its session was archived.
func TestTaskLedgerFollowsAMergeToItsRollout(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	repo, origin := t.TempDir(), t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(msg string) string {
		git(repo, "commit", "--quiet", "--allow-empty", "-m", msg)
		return git(repo, "rev-parse", "HEAD")
	}
	git(origin, "init", "--quiet", "--bare")
	git(repo, "init", "--quiet", "-b", "main")
	git(repo, "remote", "add", "origin", origin)
	commit("first")
	git(repo, "tag", "v0.2.0.9")
	merge := commit("the work")
	git(repo, "tag", "v0.2.0.10")
	build := commit("more")
	git(repo, "tag", "v0.2.0.11")
	later := commit("not rolled out yet")
	git(repo, "tag", "v0.2.0.12")
	git(repo, "push", "--quiet", "--tags", "origin", "main")
	git(repo, "tag", "-d", "v0.2.0.9", "v0.2.0.10", "v0.2.0.11", "v0.2.0.12")

	snap, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: repo, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, d, snap.ID, "the turn", hasStatus(protocol.TaskDone))
	urls := []string{"https://github.com/acme/widgets/pull/2", "https://github.com/acme/widgets/pull/3"}
	for _, u := range urls {
		ref, _ := protocol.ParseChangeRequestURL(u)
		if err := d.store.SaveSessionPRRef(protocol.SessionPRRef{SessionID: snap.ID, Origin: protocol.SessionPRRefCreated, FirstSeenAt: time.Now(), ChangeRequestRef: ref, Status: &protocol.ChangeRequestStatus{State: "open"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.sessions.Archive(snap.ID, true); err != nil {
		t.Fatal(err)
	}
	d.cr.syncPRRefs()
	if !d.cr.poller.Observed(prRefPollKey(urls[0])) {
		t.Error("the pull request of an archived session is not followed")
	}
	d.cr.applyPRRefStatus(urls[1], protocol.ChangeRequestStatus{State: "open", ChecksState: "failed"}, nil)
	waitTask(t, d, snap.ID, "the failed checks", func(r protocol.TaskRecord) bool {
		return slices.Contains(taskEvents(r), "pr.opened:") && slices.Contains(taskEvents(r), "pr.checks_failed:")
	})
	d.cr.applyPRRefStatus(urls[0], protocol.ChangeRequestStatus{State: protocol.PRChangeMerged, Title: "Add the work", MergeCommit: merge}, nil)
	d.cr.applyPRRefStatus(urls[1], protocol.ChangeRequestStatus{State: protocol.PRChangeMerged, Title: "More work", MergeCommit: later}, nil)
	waitTask(t, d, snap.ID, "the merges", func(r protocol.TaskRecord) bool {
		return len(r.PullRequests) == 2 && r.PullRequests[0].MergeCommit != "" && r.PullRequests[1].MergeCommit != "" && slices.Contains(taskEvents(r), "pr.merged:")
	})
	d.tasks.findRolloutsIn(build, "0.2.0.99", "https://github.com/acme/widgets/")
	r := ledgerTask(t, d, snap.ID)
	if p := r.PullRequests[0]; p.Number != 2 || p.Title != "Add the work" || p.State != "merged" || p.Rollout == nil || p.Rollout.Version != "0.2.0.10" {
		t.Errorf("carried %+v %+v", p, p.Rollout)
	}
	if p := r.PullRequests[1]; p.Rollout != nil {
		t.Errorf("a merge that is not in the build: %+v", p.Rollout)
	}
	if !slices.Contains(taskEvents(r), protocol.TaskEventRolledOut+":") {
		t.Errorf("events %v", taskEvents(r))
	}
	// A build of another repository, or of no release, still counts as the version that runs.
	d.tasks.findRolloutsIn(later, "0.2.0.99", "https://github.com/acme/widgets/")
	if r = ledgerTask(t, d, snap.ID); r.PullRequests[1].Rollout == nil || r.PullRequests[1].Rollout.Version != "0.2.0.12" {
		t.Errorf("after the next build: %+v", r.PullRequests[1])
	}
	// The links go with the session, the record keeps them.
	if err := d.sessions.Delete(snap.ID); err != nil {
		t.Fatal(err)
	}
	d.tasks.touch(snap.ID)
	d.tasks.flush()
	if r = ledgerTask(t, d, snap.ID); len(r.PullRequests) != 2 || r.PullRequests[0].Rollout == nil {
		t.Errorf("after the deletion: %+v", r)
	}
}

func TestTaskLedgerPermissions(t *testing.T) {
	types := []string{protocol.MsgTaskListReq, protocol.MsgTaskGetReq, protocol.MsgTaskSyncReq, protocol.MsgTaskAcceptReq}
	for perm, want := range map[protocol.DaemonPermission][]bool{
		protocol.PermWorkspaceRead:   {false, false, true, false},
		protocol.PermDaemonRead:      {true, true, false, false},
		protocol.PermWorkspaceManage: {false, false, false, true},
	} {
		perms := newSessionPermissions([]protocol.DaemonPermission{perm})
		for i, typ := range types {
			if got := perms.allowsInbound(typ); got != want[i] {
				t.Errorf("%s with %s: allowed = %v", typ, perm, got)
			}
		}
	}
}

// The page may be open to a network, so it gets no prompt, no text of a question and no path.
func TestTaskLedgerOnTheControlPage(t *testing.T) {
	d, _, _ := startControlCenter(t, "")
	id := runTurn(t, d, "ask me a question about Project Zebra")
	waitTask(t, d, id, "the question", func(r protocol.TaskRecord) bool { return len(r.Needs) == 1 && r.Needs[0].Text != "" })
	tasks, err := d.tasks.pageTasks()
	if err != nil || len(tasks) != 1 || tasks[0].Status != protocol.TaskNeedsInput || len(tasks[0].Needs) != 1 {
		t.Fatalf("page: %+v, %v", tasks, err)
	}
	raw, _ := json.Marshal(tasks)
	r := ledgerTask(t, d, id)
	for _, secret := range []string{r.Worktree, r.Needs[0].Text, `"prompt"`} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the page tells %q: %s", secret, raw)
		}
	}
}
