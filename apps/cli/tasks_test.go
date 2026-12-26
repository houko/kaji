package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLITasks(t *testing.T) {
	remote := startLoadedCLIDaemon(t, machineAt(10))
	d := startLoadedCLIDaemon(t, machineAt(10))
	addr := d.Addr()
	linkHost(t, d, remote, buildServer)
	start := func(on cliDaemon, prompt string) string {
		t.Helper()
		snap, err := on.cl.CreateSession(on.ctx, protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "demo"}, Cwd: t.TempDir(), Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		return snap.ID
	}
	here, there := start(d, "Say hello"), start(remote, "Say hello over there")
	list := func(args ...string) []string {
		t.Helper()
		res := cliJSON[protocol.TaskListResponse](t, addr, append([]string{"tasks", "list"}, args...)...)
		var ids []string
		for _, r := range res.Tasks {
			ids = append(ids, r.SessionID)
		}
		return ids
	}
	for deadline := time.Now().Add(30 * time.Second); len(list("--status", "done")) < 2; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("done: %v", list())
		}
	}
	// --host after the command names a host, and one that is an address the daemon to ask, as everywhere else.
	if got := list("--host", buildServer, "--since", "1h"); !slices.Equal(got, []string{there}) {
		t.Errorf("of the host: %v", got)
	}
	if out, err := runCLI(t, "tasks", "list", "--host", addr, "--host", buildServer); err != nil || !strings.Contains(out, "Say hello over there") || strings.Contains(out, "No task") {
		t.Errorf("the table is\n%s%v", out, err)
	}
	// The other daemon answers when it is named, before or after the command.
	for _, args := range [][]string{{"--host", remote.Addr(), "tasks", "list"}, {"tasks", "list", "--host", remote.Addr()}} {
		if out, err := runCLI(t, args...); err != nil || !strings.Contains(out, "Say hello over there") || strings.Contains(out, buildServer) {
			t.Errorf("%v is\n%s%v", args, out, err)
		}
	}
	if got := list("--status", "failed,needs_input"); len(got) != 0 {
		t.Errorf("failed: %v", got)
	}
	if got := list("--since", "2999-01-01"); len(got) != 0 {
		t.Errorf("of the future: %v", got)
	}
	cliFails(t, addr, "unknown task status", "tasks", "list", "--status", "idle")
	cliFails(t, addr, "no host", "tasks", "list", "--host", "nosuch")
	cliFails(t, addr, "--since", "tasks", "list", "--since", "soon")
	cliFails(t, addr, "no task", "tasks", "show", "tk-nosuch")

	r := cliJSON[protocol.TaskRecord](t, addr, "tasks", "show", there)
	if r.HostName != buildServer || r.Status != protocol.TaskDone || r.Prompt != "Say hello over there" || len(r.History) == 0 {
		t.Fatalf("record %+v", r)
	}
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "reject", r.ID, "--by", "QA", "--note", "says bye"); got.Acceptance == nil || got.Acceptance.Status != protocol.TaskRejected {
		t.Errorf("rejected: %+v", got)
	}
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "accept", here); got.Acceptance == nil || got.Acceptance.By == "" {
		t.Errorf("accepted: %+v", got)
	}
	out, err := runCLI(t, "--host", remote.Addr(), "tasks", "show", r.ID[:len(r.ID)-1])
	if err != nil || !strings.Contains(out, "rejected by QA") || !strings.Contains(out, "says bye") || !strings.Contains(out, "session.state") {
		t.Errorf("the record is\n%s%v", out, err)
	}
}
