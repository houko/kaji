package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIControlCenter(t *testing.T) {
	remote := startLoadedCLIDaemon(t, machineAt(10))
	cliFails(t, remote.Addr(), "control_center.enabled", "control", "status")
	cliFails(t, remote.Addr(), "control_center.listen", "control", "link")
	if list, err := remote.cl.ListPrincipals(remote.ctx); err != nil || len(list) != 0 {
		t.Errorf("a link nobody can use was made: %+v, %v", list, err)
	}

	posted := make(chan struct{}, 100)
	hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { posted <- struct{}{} }))
	defer hook.Close()
	home := t.TempDir()
	writeTestFile(t, home, "config.yaml", "control_center:\n  enabled: true\n  webhook_url: "+hook.URL+"\n  events: [host.offline]\n")
	center, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: machineAt(95)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(center.Close)
	cl := client.New(client.Options{URL: center.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(remote.ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	d, addr := cliDaemon{Daemon: center, cl: cl, ctx: remote.ctx}, center.Addr()

	repo, origin := newShipRepo(t)
	testGit(t, repo, "remote", "set-url", "origin", origin)
	testGit(t, repo, "push", "--quiet", "origin", "main")
	there := filepath.Join(t.TempDir(), "checkout")
	testGit(t, repo, "clone", "--quiet", "-b", "main", origin, there)
	if _, err := remote.cl.CreateProject(remote.ctx, protocol.CreateProjectRequest{Path: there}); err != nil {
		t.Fatal(err)
	}
	host := linkHost(t, d, remote, buildServer)

	// The least loaded host gets the task, and giving it out again starts nothing.
	register := func(args ...string) protocol.ControlTaskRegisterResponse {
		t.Helper()
		return cliJSON[protocol.ControlTaskRegisterResponse](t, addr, append([]string{"control", "register", "PROJ-1"}, args...)...)
	}
	first := register("Say hello", "--on", "auto", "--cwd", repo, "--title", "Greet", "--eta", "2h")
	if first.Existing || first.Task.HostID != host.ID || first.Task.Title != "Greet" || first.Task.ETA == nil || time.Until(*first.Task.ETA) < time.Hour {
		t.Fatalf("registered: %+v", first)
	}
	cliFails(t, addr, "lacks the label gpu=yes", "control", "register", "PROJ-2", "Say hello", "--on", "auto", "--cwd", repo, "--node-selector", "gpu=yes")
	if again := register("Say hello", "--on", "auto", "--cwd", repo); !again.Existing || again.Task.SessionID != first.Task.SessionID {
		t.Fatalf("registered again: %+v", again)
	}
	out, err := runCLI(t, "--host", addr, "control", "register", "PROJ-1")
	if err != nil || !strings.Contains(out, "already has session "+first.Task.SessionID) {
		t.Errorf("the table says %q, %v", out, err)
	}
	if list, err := remote.cl.ListSessions(remote.ctx, "", true); err != nil || len(list) != 1 {
		t.Errorf("the host has %d sessions, %v", len(list), err)
	}

	// --session takes the task to a session that exists, here one of this daemon.
	local, err := d.cl.CreateSession(d.ctx, protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "demo"}, Cwd: t.TempDir(), Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if moved := register("--session", local.ID, "--override"); moved.Existing || moved.Task.SessionID != local.ID || moved.Task.HostID != "" {
		t.Fatalf("bound: %+v", moved)
	}

	eventually(t, "the first turn to end", func() bool {
		s, err := d.cl.GetSession(d.ctx, local.ID)
		return err == nil && s.Status == protocol.SessionStatusIdle
	})
	// A session reports with the CLI, and the same facts come back for whoever manages the work.
	if out, err := runCLI(t, "--host", addr, "session", "progress", "blocked", "--session", local.ID, "--step", "2/5", "--need", "decision: A or B", "--tests-passed", "7"); err != nil || !strings.Contains(out, "blocked, step 2 of 5") {
		t.Errorf("progress says %q, %v", out, err)
	}
	cliFails(t, addr, "KIND: TEXT", "session", "progress", "--session", local.ID, "--need", "help")
	cliFails(t, addr, "such as 2/5", "session", "progress", "--session", local.ID, "--step", "2")
	reports := cliJSON[protocol.ControlSessionsResponse](t, addr, "control", "sessions")
	if len(reports.Sessions) != 2 || reports.Sessions[0].SessionID != local.ID || reports.Sessions[0].TaskKey != "PROJ-1" || reports.Sessions[0].Tests.Passed != 7 || reports.Sessions[1].HostName != buildServer {
		t.Errorf("sessions = %+v", reports)
	}
	if only := cliJSON[protocol.ControlSessionsResponse](t, addr, "control", "sessions", "--from", buildServer); len(only.Sessions) != 1 || only.Sessions[0].SessionID != first.Task.SessionID || !only.Sessions[0].Worktree {
		t.Errorf("sessions of the host = %+v", only)
	}
	if out, err := runCLI(t, "--host", addr, "control", "sessions"); err != nil || !strings.Contains(out, "Needs attention") || !strings.Contains(out, "Needs a decision for under 1m: A or B.") {
		t.Errorf("the table says\n%s%v", out, err)
	}
	if out, err := runCLI(t, "--host", addr, "control", "sessions", local.ID); err != nil || !strings.Contains(out, "7 passed") || !strings.Contains(out, "step 2 of 5") {
		t.Errorf("the details say\n%s%v", out, err)
	}

	out, err = runCLI(t, "--host", addr, "control", "status")
	if err != nil || !strings.Contains(out, buildServer) || !strings.Contains(out, "PROJ-1") || !strings.Contains(out, local.ID) || strings.Contains(out, "No webhook") || strings.Contains(out, "unknown") {
		t.Errorf("status is\n%s%v", out, err)
	}
	if !strings.Contains(out, "http://"+addr+"/control") || !strings.Contains(out, "control_center.listen") {
		t.Errorf("status does not say where the page is:\n%s", out)
	}
	if out, err = runCLI(t, "--host", addr, "daemon", "status"); err != nil || !strings.Contains(out, "http://"+addr+"/status") {
		t.Errorf("daemon status does not say where the page is:\n%s%v", out, err)
	}
	link := cliJSON[struct{ Link, Token string }](t, addr, "control", "link", "--name", "phone", "--url", "https://desk.example.ts.net/")
	if link.Token == "" || link.Link != "https://desk.example.ts.net/control#token="+link.Token {
		t.Errorf("link: %+v", link)
	}
	digest := cliJSON[protocol.ControlDigest](t, addr, "control", "digest", "--send")
	if len(digest.Tasks) != 1 || len(digest.Hosts) != 2 {
		t.Errorf("digest: %+v", digest)
	}
	select {
	case <-posted:
	case <-time.After(20 * time.Second):
		t.Error("the digest did not arrive")
	}

	for want, args := range map[string][]string{
		"--session names":      {"PROJ-2", "Say hello", "--session", local.ID},
		"--on takes only":      {"PROJ-2", "Say hello", "--on", buildServer},
		"--eta":                {"PROJ-2", "Say hello", "--eta", "soon"},
		"task key is required": {" ", "Say hello"},
		"has no session yet":   {"PROJ-2"},
		"already works on":     {"PROJ-2", "--session", local.ID},
	} {
		cliFails(t, addr, want, append([]string{"control", "register"}, args...)...)
	}
}
