//go:build !js

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/sessioncmd"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const buildServer = "Build Server"

func onBuildServer(args ...string) []string { return append(args, "--on", buildServer) }

func TestCLIAnswersSessionOnConnectedHost(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	h := linkHost(t, d, remote, buildServer)
	addr := d.Addr()
	type host struct {
		HostID  string
		Waiting []struct{ SessionID, Reason, Command string }
	}
	for _, c := range []struct{ prompt, status, list, hint, want string }{
		{"please run shell check with permission", "permission", "permit", "kaji permit allow ", "permission"},
		{"please ask a question", "question", "question", "kaji question answer ", "PostgreSQL"},
		{"write a plan", "question", "question", "kaji question approve ", "Plan approved"},
	} {
		run := cliJSON[sessioncmd.RunResult](t, addr, onBuildServer("run", "--provider", "demo", "--cwd", t.TempDir(), c.prompt)...)
		if run.Status != c.status {
			t.Fatalf("%s: run = %+v", c.prompt, run)
		}
		if list, err := d.cl.ListSessions(d.ctx, "", true); err != nil || len(list) != 0 {
			t.Fatalf("%s: the session runs on the local daemon: %+v %v", c.prompt, list, err)
		}
		// The message has to name a command that reaches the session.
		wait := cliJSON[sessioncmd.WaitResult](t, addr, onBuildServer("wait", strings.TrimPrefix(run.SessionID, "se-"))...)
		if wait.SessionID != run.SessionID || !strings.Contains(wait.Message, c.hint+run.SessionID+" --on 'Build Server'") {
			t.Fatalf("%s: wait = %+v", c.prompt, wait)
		}
		if out := runCLICapture(t, addr, onBuildServer(c.list, "ls")...); !strings.Contains(out, run.SessionID) {
			t.Fatalf("%s ls --on = %s", c.list, out)
		}
		if out := strings.TrimSpace(runCLICapture(t, addr, c.list, "ls")); out != "[]" {
			t.Fatalf("%s ls on the local daemon = %s", c.list, out)
		}

		hosts := cliJSON[[]host](t, addr, "host", "waiting")
		if len(hosts) != 2 || hosts[1].HostID != h.ID || len(hosts[1].Waiting) != 1 || hosts[1].Waiting[0].Reason != c.status {
			t.Fatalf("%s: host waiting = %+v", c.prompt, hosts)
		}
		answer := strings.Fields(strings.Replace(hosts[1].Waiting[0].Command, "<answer>", "2", 1))
		if answer[0] != "kaji" || !strings.HasPrefix(hosts[1].Waiting[0].Command, c.hint) {
			t.Fatalf("%s: command = %v", c.prompt, answer)
		}
		runCLICapture(t, addr, answer[1:]...)
		wait = cliJSON[sessioncmd.WaitResult](t, addr, onBuildServer("wait", run.SessionID, "--timeout", "30s")...)
		if wait.Status != "idle" || !strings.Contains(wait.Message, c.want) {
			t.Fatalf("%s: after the answer: %+v", c.prompt, wait)
		}
	}

	runCLICapture(t, d.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "please run shell check with permission")
	if hosts := cliJSON[[]host](t, addr, "host", "waiting"); len(hosts[0].Waiting) != 1 || strings.Contains(hosts[0].Waiting[0].Command, "--on") {
		t.Fatalf("host waiting for the daemon itself = %+v", hosts)
	}

	for _, group := range []string{"permit", "question"} {
		cliFails(t, addr, `connected host "nosuch" not found`, group, "ls", "--on", "nosuch")
	}
	remote.Close()
	waitUntil(t, "the link to drop", func() bool {
		list, err := d.cl.ListHubHosts(d.ctx)
		return err == nil && len(list) == 1 && list[0].Status != "online"
	})
	cliFails(t, addr, "not online: "+buildServer, onBuildServer("permit", "ls")...)
}

func TestCLISessionsOnConnectedHost(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	linkHost(t, d, remote, buildServer)
	addr, dir := d.Addr(), t.TempDir()
	remoteSession := func(id string) protocol.SessionSnapshot {
		t.Helper()
		a, err := remote.cl.GetSession(remote.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	// The image is on this computer; the session gets its contents.
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "shot.png"), []byte("\x89PNG\r\n\x1a\nkaji"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	run := cliJSON[sessioncmd.RunResult](t, addr, onBuildServer("run", "--provider", "demo", "--cwd", dir, "--image", "shot.png", "say hello")...)
	if run.Status != "completed" || remoteSession(run.SessionID).Cwd != dir {
		t.Fatalf("run = %+v", run)
	}
	page, err := remote.cl.FetchTimeline(remote.ctx, protocol.FetchTimelineRequest{SessionID: run.SessionID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	images := 0
	for _, r := range page.Rows {
		for _, a := range r.Item.Attachments {
			if a.Name == "shot.png" {
				images++
			}
		}
	}
	if images != 1 {
		t.Fatalf("the session on the host has %d images", images)
	}

	// The group and its shortcuts find the session by a prefix of its ID there, and only there.
	prefix := strings.TrimPrefix(run.SessionID, "se-")[:8]
	for _, args := range [][]string{{"inspect", prefix}, {"session", "inspect", prefix}, {"logs", prefix}, {"session", "queue", "ls", prefix}, {"session", "limits", prefix}, {"session", "prompts", prefix}, {"session", "brief", prefix}} {
		runCLICapture(t, addr, onBuildServer(args...)...)
		cliFails(t, addr, "session not found", args...)
	}
	cliFails(t, addr, "kaji ls -a --on 'Build Server'", onBuildServer("inspect", "nosuch")...)
	if list := cliJSON[[]protocol.SessionSnapshot](t, addr, onBuildServer("ls", "--cwd", filepath.Dir(dir))...); len(list) != 1 || list[0].ID != run.SessionID {
		t.Fatalf("ls = %+v", list)
	}
	if list := cliJSON[[]protocol.SessionSnapshot](t, addr, onBuildServer("ls", "--cwd", work)...); len(list) != 0 {
		t.Fatalf("ls of another directory = %+v", list)
	}
	if res := cliJSON[sessioncmd.WaitResult](t, addr, onBuildServer("send", prefix, "please run shell check with permission")...); res.Status != "permission" {
		t.Fatalf("send = %+v", res)
	}
	runCLICapture(t, addr, onBuildServer("stop", prefix)...)
	waitUntil(t, "the turn on the host to stop", func() bool { return remoteSession(run.SessionID).Status != protocol.SessionStatusRunning })

	// This computer's directories say nothing about the host.
	for _, args := range [][]string{{"run", "--provider", "demo", "hello"}, {"session", "import", "s1", "--provider", "demo"}} {
		cliFails(t, addr, "--on needs a directory", onBuildServer(args...)...)
	}
	for _, args := range [][]string{
		{"run", "--provider", "demo", "--cwd", "sub", "hello"},
		{"ls", "--cwd", "."},
		{"session", "import", "s1", "--provider", "demo", "--cwd", "~/app"},
		{"delete", "--cwd", "."},
	} {
		cliFails(t, addr, "--on needs an absolute path", onBuildServer(args...)...)
	}
	ws := remote.workspace(t, work)
	cliFails(t, addr, "project not found: .", onBuildServer("session", "preferences", "--project", ".", "--worktree", "on")...)
	runCLICapture(t, addr, onBuildServer("session", "preferences", "--project", ws.ProjectID, "--worktree", "on")...)

	runCLICapture(t, addr, onBuildServer("archive", prefix)...)
	if !remoteSession(run.SessionID).Archived {
		t.Fatal("the session on the host is not archived")
	}
	runCLICapture(t, addr, onBuildServer("delete", "--cwd", dir)...)
	if list, err := remote.cl.ListSessions(remote.ctx, "", true); err != nil || len(list) != 0 {
		t.Fatalf("sessions on the host after delete: %+v %v", list, err)
	}
}

// A session of this daemon that runs a command for a connected host is unknown there.
func TestCLIOnConnectedHostFromSession(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	linkHost(t, d, remote, buildServer)
	caller := cliJSON[sessioncmd.RunResult](t, d.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "say hello").SessionID
	target := cliJSON[sessioncmd.RunResult](t, remote.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "say hello").SessionID
	t.Setenv("KAJI_HOST", d.Addr())
	t.Setenv("KAJI_SESSION_ID", caller)
	t.Setenv("KAJI_WORKSPACE_ID", "ws-local")
	cli := func(args ...string) (string, error) {
		return runCLI(t, onBuildServer(append([]string{"-o", "json"}, args...)...)...)
	}
	if _, err := cli("send", target, "hello", "--notify"); err == nil || !strings.Contains(err.Error(), "--notify cannot be used with --on") {
		t.Fatalf("send --notify = %v", err)
	}
	if out, err := cli("send", target, "hello"); err != nil {
		t.Fatalf("send: %v\n%s", err, out)
	}
	if out, err := cli("run", "--provider", "demo", "hello"); err == nil || !strings.Contains(err.Error(), "--on needs a directory") {
		t.Fatalf("run without a directory: %v\n%s", err, out)
	}
	if out, err := cli("run", "--provider", "demo", "--cwd", t.TempDir(), "hello"); err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	list, err := remote.cl.ListSessions(remote.ctx, "", true)
	if err != nil || len(list) != 2 {
		t.Fatalf("sessions on the host = %+v %v", list, err)
	}
	for _, a := range list {
		if a.ParentSessionID != "" {
			t.Fatalf("%s is a subagent of %s, which the host does not have", a.ID, a.ParentSessionID)
		}
	}
	if out, err := cli("review", "--workspace", list[0].WorkspaceID); err == nil || !strings.Contains(err.Error(), "--session") {
		t.Fatalf("review: %v\n%s", err, out)
	}
	if out, err := cli("review", "checks"); err == nil || !strings.Contains(err.Error(), "--workspace") {
		t.Fatalf("review checks: %v\n%s", err, out)
	}
}

func TestCLIFollowsSessionOnConnectedHost(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	linkHost(t, d, remote, buildServer)
	session := cliJSON[sessioncmd.RunResult](t, remote.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "say hello").SessionID
	clients := func() map[string]bool {
		snap, err := remote.cl.ListConnectedClients(remote.ctx, true, false)
		if err != nil {
			t.Fatal(err)
		}
		ids := map[string]bool{}
		for _, s := range snap.Sessions {
			ids[s.SessionID] = true
		}
		return ids
	}
	before := clients()
	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := runCLI(t, onBuildServer("--host", d.Addr(), "-o", "json", "logs", session, "--follow", "--tail", "0")...)
		done <- result{out, err}
	}()
	waitUntil(t, "logs to reach the host", func() bool {
		// The session of the run above may still be there, or end meanwhile.
		for id := range clients() {
			if !before[id] {
				return true
			}
		}
		return false
	})
	if _, err := remote.cl.SendMessage(remote.ctx, protocol.SendSessionMessageRequest{SessionID: session, Text: "please ask a question about storage"}); err != nil {
		t.Fatal(err)
	}
	var pending []protocol.SessionQuestionRequest
	waitUntil(t, "the question", func() bool {
		a, err := remote.cl.GetSession(remote.ctx, session)
		pending = a.PendingQuestions
		return err == nil && len(pending) == 1
	})
	// Only the stream can bring what the session writes after this answer.
	if err := remote.cl.AnswerQuestion(remote.ctx, protocol.QuestionAnswerRequest{SessionID: session, QuestionID: pending[0].ID, Approved: true, Answers: map[string]string{"Storage": "PostgreSQL"}}); err != nil {
		t.Fatal(err)
	}
	if res, err := remote.cl.WaitForFinish(remote.ctx, session, 60000); err != nil || !strings.Contains(res.LastMessage, "PostgreSQL") {
		t.Fatalf("the session on the host: %+v %v", res, err)
	}
	remote.Close()
	res := <-done
	if res.err == nil {
		t.Error("logs --follow ended without an error although the host went away")
	}
	if !strings.Contains(res.out, "PostgreSQL") {
		t.Fatalf("logs --follow printed %s", res.out)
	}
}

func TestCLIGitOnConnectedHost(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	linkHost(t, d, remote, buildServer)
	addr := d.Addr()
	repo, _ := newShipRepo(t)
	writeTestFile(t, repo, "main.txt", "one\n")
	at := func(args ...string) []string { return onBuildServer(append(args, "--cwd", repo)...) }

	if st := cliJSON[protocol.CheckoutStatus](t, addr, at("checkout", "status")...); st.Branch != "main" || st.Untracked != 1 {
		t.Fatalf("status = %+v", st)
	}
	testGit(t, repo, "config", "user.name", "Test")
	testGit(t, repo, "config", "user.email", "test@example.com")
	runCLICapture(t, addr, at("checkout", "commit", "--all", "-m", "Add main")...)
	if got := testGit(t, repo, "log", "-1", "--format=%s"); got != "Add main" {
		t.Fatalf("last commit = %s", got)
	}
	if list := cliJSON[[]protocol.WorktreeEntry](t, addr, at("worktree", "ls")...); len(list) != 1 {
		t.Fatalf("worktrees = %+v", list)
	}
	runCLICapture(t, addr, onBuildServer("pr", "refs")...)
	ws := remote.workspace(t, repo)
	runCLICapture(t, addr, onBuildServer("review", "ls", "--workspace", ws.ID)...)
	runCLICapture(t, addr, onBuildServer("review", "note", "ls", "--workspace", ws.ID)...)

	// The current directory is the repository, but on the wrong computer.
	t.Chdir(repo)
	for _, args := range [][]string{
		{"checkout", "status"},
		{"checkout", "discard", "--all"},
		{"checkout", "stash", "push"},
		{"worktree", "ls"},
		{"worktree", "create", "--branch", "x"},
		{"worktree", "archive", "x"},
		{"worktree", "rm", "x"},
		{"forge", "info"},
		{"pr", "checkout", "1"},
		{"pr", "timeline", "1"},
		{"pr", "create", "--title", "t", "--body", "b"},
	} {
		cliFails(t, addr, "--on needs a directory", onBuildServer(args...)...)
		cliFails(t, addr, "--on needs an absolute path", onBuildServer(append(args, "--cwd", ".")...)...)
	}
	cliFails(t, addr, "pass --workspace", onBuildServer("review", "ls")...)
}

// A command that an error suggests has to reach the host the failed one was meant for.
func TestCLIHintsNameConnectedHost(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	linkHost(t, d, remote, buildServer)
	addr, dir := d.Addr(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data.bin"), []byte{0, 1, 2, 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	ws := remote.workspace(t, dir)
	plan := cliJSON[sessioncmd.RunResult](t, addr, onBuildServer("run", "--provider", "demo", "--cwd", dir, "write a plan")...).SessionID
	for want, args := range map[string][]string{
		"kaji provider ls":          {"run", "--provider", "nosuch", "--cwd", dir, "hello"},
		"kaji provider models demo": {"run", "--provider", "demo/nosuch", "--cwd", dir, "hello"},
		"kaji session prompts":      {"session", "rewind", plan, "--to", "0", "-y"},
		"kaji question approve":     {"question", "answer", plan, "yes"},
		"kaji file download":        {"file", "cat", "data.bin", "--workspace", ws.ID},
		"kaji terminal ls":          {"terminal", "kill", "nosuch"},
	} {
		cliFails(t, addr, want+" --on 'Build Server'", onBuildServer(args...)...)
	}

	runCLICapture(t, addr, onBuildServer("provider", "models", "demo")...)
	if out := runCLICapture(t, addr, onBuildServer("provider", "ls")...); !strings.Contains(out, `"demo"`) {
		t.Fatalf("provider ls --on = %s", out)
	}
	cliFails(t, addr, "pass --project", onBuildServer("board", "ls")...)
	board := cliJSON[protocol.Board](t, addr, onBuildServer("board", "create", "Backlog", "--project", ws.ProjectID)...)
	if list, err := remote.cl.ListBoards(remote.ctx, ws.ProjectID); err != nil || !slices.ContainsFunc(list, func(b protocol.Board) bool { return b.ID == board.ID }) {
		t.Fatalf("boards of the host = %+v %v", list, err)
	}
}
