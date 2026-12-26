//go:build !js

package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/projectcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/sessioncmd"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- end-to-end against an in-process daemon ---

var stdoutMu sync.Mutex

// runCLI executes the kaji root command with args and returns captured stdout.
func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	stdoutMu.Lock()
	defer stdoutMu.Unlock()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	origErr := os.Stderr
	os.Stdout = w
	devnull, _ := os.Open(os.DevNull)
	os.Stderr = devnull
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	root := newRootCmd()
	root.SetArgs(args)
	root.SilenceUsage = true
	root.SilenceErrors = true
	runErr := root.Execute()
	w.Close()
	os.Stdout = orig
	os.Stderr = origErr
	devnull.Close()
	return <-done, runErr
}

func TestCLIDaemonStorage(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	out, err := runCLI(t, "--host", d.WSURL(), "daemon", "storage")
	if err != nil || !strings.Contains(out, "database") || !strings.Contains(out, "total") || !strings.Contains(out, "Free on the disk") {
		t.Fatalf("daemon storage = %q %v", out, err)
	}
	out, err = runCLI(t, "--host", d.WSURL(), "-o", "json", "daemon", "storage", "--tidy")
	var tidied protocol.StorageTidied
	if err != nil || json.Unmarshal([]byte(out), &tidied) != nil || tidied.Usage.Total == 0 {
		t.Fatalf("daemon storage --tidy = %q %v", out, err)
	}
}

func TestCLISessionOpsEndToEnd(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	host := d.WSURL()
	dir := t.TempDir()

	out, err := runCLI(t, "--host", host, "-o", "json", "run", "--provider", "demo", "--cwd", dir, "--title", "CLI demo", "--label", "team=core", "--env", "DEMO_FLAG=1", "--wait-timeout", "30s", "inspect the repo")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var res sessioncmd.RunResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("run output %q: %v", out, err)
	}
	if res.Status != "completed" || res.Title != "CLI demo" {
		t.Fatalf("run result = %+v", res)
	}
	sessionID := res.SessionID

	out, err = runCLI(t, "--host", host, "-q", "ls", "--label", "team=core")
	if err != nil || strings.TrimSpace(out) != sessionID {
		t.Fatalf("ls -q = %q %v", out, err)
	}

	out, err = runCLI(t, "--host", host, "-o", "yaml", "inspect", strings.TrimPrefix(sessionID, "se-")[:4])
	if err != nil || !strings.Contains(out, "id: "+sessionID) || !strings.Contains(out, "team: core") {
		t.Fatalf("inspect yaml = %q %v", out, err)
	}

	out, err = runCLI(t, "--host", host, "logs", sessionID, "--filter", "text", "--tail", "1")
	if err != nil || !strings.Contains(out, "Analysis for") {
		t.Fatalf("logs = %q %v", out, err)
	}

	out, err = runCLI(t, "--host", host, "-o", "json", "session", "update", sessionID, "--name", "Renamed", "--label", "team=,owner=ops")
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	var upd protocol.SessionSnapshot
	_ = json.Unmarshal([]byte(out), &upd)
	if upd.Title != "Renamed" || upd.Labels["owner"] != "ops" || upd.Labels["team"] != "" {
		t.Fatalf("update result = %+v", upd)
	}

	if out, err = runCLI(t, "--host", host, "session", "mode", sessionID, "plan"); err != nil || !strings.Contains(out, "plan") {
		t.Fatalf("mode = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "-o", "json", "session", "reload", sessionID); err != nil || !strings.Contains(out, `"reloaded"`) {
		t.Fatalf("reload = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "session", "detach", sessionID); err != nil || !strings.Contains(out, "has no parent") {
		t.Fatalf("detach = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "permit", "ls"); err != nil || !strings.Contains(out, "No pending permissions") {
		t.Fatalf("permit ls = %q %v", out, err)
	}

	// Structured output: the demo provider never answers with conforming JSON, so the retry loop must give up with a schema error.
	_, err = runCLI(t, "--host", host, "run", "--provider", "demo", "--cwd", dir, "--output-schema", `{"type":"object","properties":{"verdict":{"type":"string"}},"required":["verdict"],"additionalProperties":false}`, "review")
	if err == nil || !strings.Contains(err.Error(), "did not match") {
		t.Fatalf("expected schema failure, got %v", err)
	}

	if out, err = runCLI(t, "--host", host, "archive", sessionID); err != nil || !strings.Contains(out, "Archived") {
		t.Fatalf("archive = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "-q", "ls"); err != nil || strings.Contains(out, sessionID) {
		t.Fatalf("archived session still listed: %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "delete", sessionID); err != nil || !strings.Contains(out, "Deleted") {
		t.Fatalf("delete = %q %v", out, err)
	}

	// Project and workspace CRUD.
	out, err = runCLI(t, "--host", host, "-o", "json", "project", "create", dir)
	if err != nil {
		t.Fatalf("project create: %v", err)
	}
	var projs []protocol.Project
	if err := json.Unmarshal([]byte(out), &projs); err != nil || len(projs) != 1 {
		t.Fatalf("project create output %q: %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "project", "rename", projs[0].ID, "Demo Project"); err != nil || !strings.Contains(out, "Demo Project") {
		t.Fatalf("project rename = %q %v", out, err)
	}
	out, err = runCLI(t, "--host", host, "-q", "workspace", "create", "--path", dir, "--title", "scratch")
	if err != nil {
		t.Fatalf("workspace create: %v", err)
	}
	wsID := strings.TrimSpace(out)
	if out, err = runCLI(t, "--host", host, "workspace", "rename", wsID, "--reset"); err != nil || strings.Contains(out, "scratch") {
		t.Fatalf("workspace rename --reset = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "workspace", "archive", wsID); err != nil || !strings.Contains(out, wsID+"  archived") {
		t.Fatalf("workspace archive = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "project", "delete", projs[0].ID); err != nil || !strings.Contains(out, "Deleted project") {
		t.Fatalf("project delete = %q %v", out, err)
	}
}

func TestCLIPermitFlow(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	host := d.WSURL()

	out, err := runCLI(t, "--host", host, "-o", "json", "run", "--provider", "demo", "--cwd", t.TempDir(), "please run shell check with permission")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var res sessioncmd.RunResult
	_ = json.Unmarshal([]byte(out), &res)
	if res.Status != "permission" {
		t.Fatalf("expected run to stop on a permission request, got %+v", res)
	}

	out, err = runCLI(t, "--host", host, "-o", "json", "permit", "ls")
	if err != nil {
		t.Fatal(err)
	}
	var pending []projectcmd.PendingPermission
	if err := json.Unmarshal([]byte(out), &pending); err != nil || len(pending) != 1 || pending[0].SessionID != res.SessionID {
		t.Fatalf("permit ls = %q %v", out, err)
	}

	if out, err = runCLI(t, "--host", host, "permit", "deny", res.SessionID, "--all", "--message", "read-only please"); err != nil || !strings.Contains(out, "denied") {
		t.Fatalf("permit deny = %q %v", out, err)
	}
	out, err = runCLI(t, "--host", host, "-o", "json", "wait", res.SessionID, "--timeout", "20s")
	if err != nil {
		t.Fatal(err)
	}
	var wr sessioncmd.WaitResult
	_ = json.Unmarshal([]byte(out), &wr)
	if wr.Status != "done" || !strings.Contains(wr.Message, "denied") {
		t.Fatalf("wait after deny = %+v", wr)
	}
	out, err = runCLI(t, "--host", host, "logs", res.SessionID, "--filter", "tools")
	if err != nil || !strings.Contains(out, "Denied by user: read-only please") && !strings.Contains(out, "[Tool: Bash] canceled") {
		t.Fatalf("logs tools = %q %v", out, err)
	}
}

func TestCLISendToBusySessionWaitsForItsOwnTurn(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	host := d.WSURL()

	out, err := runCLI(t, "--host", host, "-o", "json", "run", "--no-wait", "--provider", "demo", "--cwd", t.TempDir(), "first task")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var res sessioncmd.RunResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("run output %q: %v", out, err)
	}

	// The first turn is still running, so this message is queued behind it; send must report the reply to this message, not the first turn's.
	out, err = runCLI(t, "--host", host, "-o", "json", "send", res.SessionID, "second task", "--timeout", "30s")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	var wr sessioncmd.WaitResult
	if err := json.Unmarshal([]byte(out), &wr); err != nil {
		t.Fatalf("send output %q: %v", out, err)
	}
	if wr.Status != "done" || !strings.Contains(wr.Message, "second task") {
		t.Fatalf("send result = %+v", wr)
	}
}

func TestRunWaitFlagFalseMeansNoWait(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	out, err := runCLI(t, "--host", d.WSURL(), "-o", "json", "run", "--wait=false", "--provider", "demo", "--cwd", t.TempDir(), "please run shell check with permission")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var res sessioncmd.RunResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("run output %q: %v", out, err)
	}
	if res.Status != "running" && res.Status != "created" {
		t.Fatalf("--wait=false should return without waiting, got %+v", res)
	}
}

func TestCLIAllowsOneCommandForTheSession(t *testing.T) {
	d := startCLIDaemon(t)
	run := cliJSON[sessioncmd.RunResult](t, d.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "please run shell check with permission")
	if run.Status != "permission" {
		t.Fatalf("run = %+v, want a permission request", run)
	}
	if err := runCLIError(d.Addr(), "permit", "allow", run.SessionID, "--scope", "command"); err == nil || !strings.Contains(err.Error(), "--always") {
		t.Errorf("--scope without --always: %v", err)
	}
	if err := runCLIError(d.Addr(), "permit", "allow", run.SessionID, "--always", "--scope", "everything"); err == nil || !strings.Contains(err.Error(), "everything") {
		t.Errorf("an unknown scope: %v", err)
	}
	runCLICapture(t, d.Addr(), "permit", "allow", run.SessionID, "--always", "--scope", "command")
	cliJSON[sessioncmd.WaitResult](t, d.Addr(), "wait", run.SessionID, "--timeout", "20s")

	rules := cliJSON[[]protocol.PermissionRule](t, d.Addr(), "permit", "rules", run.SessionID)
	if len(rules) != 1 || rules[0].Command != "git status" || rules[0].Exact {
		t.Fatalf("rules = %+v, want git status", rules)
	}
	if out, err := runCLI(t, "--host", d.WSURL(), "permit", "rules", run.SessionID); err != nil || !strings.Contains(out, "git status") || !strings.Contains(out, "with any arguments") {
		t.Errorf("permit rules = %q %v", out, err)
	}
	if err := runCLIError(d.Addr(), "permit", "revoke", run.SessionID); err == nil {
		t.Error("revoke without a rule or --all succeeded")
	}
	if left := cliJSON[[]protocol.PermissionRule](t, d.Addr(), "permit", "revoke", run.SessionID, rules[0].ID); len(left) != 0 {
		t.Errorf("rules after revoke = %+v", left)
	}
}

// The list says the state in the same words with every output format, and refuses one that no session can have.
func TestListSaysTheState(t *testing.T) {
	d := startCLIDaemon(t)
	made, err := d.cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	host := d.Addr()
	out, err := runCLI(t, "--host", host, "-o", "json", "ls")
	var rows []struct{ ID, State, Status string }
	if err != nil || json.Unmarshal([]byte(out), &rows) != nil || len(rows) != 1 || rows[0].ID != made.Session.ID || rows[0].State != protocol.HookStateWaitingInput || rows[0].Status != string(protocol.SessionStatusIdle) {
		t.Fatalf("ls -o json = %s, %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "-o", "yaml", "ls"); err != nil || !strings.Contains(out, "state: waiting_input") || !strings.Contains(out, "id: "+made.Session.ID) {
		t.Fatalf("ls -o yaml = %s, %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "-q", "ls"); err != nil || strings.TrimSpace(out) != made.Session.ID {
		t.Fatalf("ls -q = %q, %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "ls"); err != nil || !strings.Contains(out, protocol.HookStateWaitingInput) || strings.Contains(out, "idle") {
		t.Fatalf("ls = %s, %v", out, err)
	}
	if _, err = runCLI(t, "--host", host, "ls", "--status", "idle"); err == nil || !strings.Contains(err.Error(), "waiting_input") {
		t.Fatalf("--status idle: %v", err)
	}
}

func TestConfigSetArchiveFinishedAfter(t *testing.T) {
	home := t.TempDir()
	set := func(value string) error {
		_, err := runCLI(t, "--home", home, "daemon", "config", "set", "archive_finished_after", value)
		return err
	}
	for _, value := range []string{"off", "0", "3d"} {
		if err := set(value); err != nil {
			t.Errorf("%s: %v", value, err)
		}
	}
	if err := set("soon"); err == nil || !strings.Contains(err.Error(), "archive_finished_after") {
		t.Errorf("soon: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(home, "config.yaml")); err != nil || !strings.Contains(string(b), "archive_finished_after: 3d") {
		t.Errorf("config.yaml = %s, %v", b, err)
	}
}
