//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// cliDaemon is an in-process daemon with a client that reads the state the commands leave behind.
type cliDaemon struct {
	*server.Daemon
	cl  *client.Client
	ctx context.Context
}

func startCLIDaemon(t *testing.T) cliDaemon {
	t.Helper()
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cliDaemon{Daemon: d, cl: cl, ctx: ctx}
}

func (d cliDaemon) workspace(t *testing.T, dir string) protocol.Workspace {
	t.Helper()
	res, err := d.cl.CreateWorkspace(d.ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: filepath.Base(dir)})
	if err != nil {
		t.Fatal(err)
	}
	return res.Workspace
}

func (d cliDaemon) readWorkspace(t *testing.T, id string) protocol.Workspace {
	t.Helper()
	list, err := d.cl.ListWorkspaces(d.ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range list {
		if w.ID == id {
			return w
		}
	}
	t.Fatalf("workspace %s is gone", id)
	return protocol.Workspace{}
}

// cliJSON runs a command that must succeed and decodes what it prints.
func cliJSON[T any](t *testing.T, addr string, args ...string) T {
	t.Helper()
	var v T
	out := runCLICapture(t, addr, args...)
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("kaji %v printed %q: %v", args, out, err)
	}
	return v
}

// cliFails runs a command that must fail with a message holding want.
func cliFails(t *testing.T, addr, want string, args ...string) {
	t.Helper()
	if err := runCLIError(addr, args...); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("kaji %v: got %v, want an error with %q", args, err, want)
	}
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(40 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func writeTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCLIOrganizeWorkspace(t *testing.T) {
	d := startCLIDaemon(t)
	addr, dir := d.Addr(), t.TempDir()
	ws := d.workspace(t, dir)

	runCLICapture(t, addr, "workspace", "pin", ws.ID)
	runCLICapture(t, addr, "workspace", "color", ws.ID, "Violet")
	if got := d.readWorkspace(t, ws.ID); !got.Pinned || got.Color != "violet" {
		t.Fatalf("after pin and color: pinned=%v color=%q", got.Pinned, got.Color)
	}
	runCLICapture(t, addr, "workspace", "pin", ws.ID, "--off")
	runCLICapture(t, addr, "workspace", "color", ws.ID, "none")
	if got := d.readWorkspace(t, ws.ID); got.Pinned || got.Color != "" {
		t.Fatalf("after undoing both: pinned=%v color=%q", got.Pinned, got.Color)
	}
	cliFails(t, addr, "ws-nosuch", "workspace", "pin", "ws-nosuch")
	cliFails(t, addr, "ws-nosuch", "workspace", "color", "ws-nosuch", "red")
	cliFails(t, addr, `unknown color "beige"`, "workspace", "color", ws.ID, "beige")

	// Labels: a rename reaches every workspace, a delete takes the label off it.
	if got := runCLICapture(t, addr, "workspace", "label", "ls"); strings.TrimSpace(got) != "[]" {
		t.Fatalf("label ls without labels printed %q", got)
	}
	runCLICapture(t, addr, "workspace", "label", "add", ws.ID, "urgent")
	runCLICapture(t, addr, "workspace", "label", "add", ws.ID, "later")
	cliFails(t, addr, `already called "later"`, "workspace", "label", "update", "urgent", "--name", "Later")
	cliFails(t, addr, "pass --name", "workspace", "label", "update", "urgent")
	cliFails(t, addr, "unknown color", "workspace", "label", "update", "urgent", "--color", "beige")
	cliFails(t, addr, "label not found: nosuch", "workspace", "label", "delete", "nosuch")
	runCLICapture(t, addr, "workspace", "label", "update", "URGENT", "--name", "Today", "--color", "red")
	runCLICapture(t, addr, "workspace", "label", "delete", "later")
	labels, err := d.cl.ListLabels(d.ctx)
	if err != nil || len(labels) != 1 || labels[0].Name != "today" || labels[0].Color != "red" {
		t.Fatalf("labels = %+v %v", labels, err)
	}
	if got := d.readWorkspace(t, ws.ID).LabelIDs; !slices.Equal(got, []string{labels[0].ID}) {
		t.Fatalf("workspace labels = %v, want only %s", got, labels[0].ID)
	}
}

func TestCLIMarkWorkspace(t *testing.T) {
	d := startCLIDaemon(t)
	addr, dir := d.Addr(), t.TempDir()
	ws := d.workspace(t, dir)
	cliFails(t, addr, "agent", "workspace", "mark-unread", ws.ID)
	runCLICapture(t, addr, "run", "--provider", "demo", "--workspace", ws.ID, "say hello")
	attention := func() bool {
		agents, err := d.cl.ListAgents(d.ctx, "", false)
		if err != nil || len(agents) != 1 {
			t.Fatalf("agents = %+v %v", agents, err)
		}
		return agents[0].AttentionRequired
	}
	runCLICapture(t, addr, "workspace", "mark-read", ws.ID)
	if attention() {
		t.Fatal("still unread after mark-read")
	}
	if res := cliJSON[protocol.WorkspaceMarkUnreadResponse](t, addr, "workspace", "mark-unread", ws.ID); res.MarkedAgentID == "" || !attention() {
		t.Fatalf("mark-unread = %+v, attention %v", res, attention())
	}
	if res := cliJSON[protocol.WorkspaceClearAttentionResponse](t, addr, "workspace", "mark-read", ws.ID); len(res.ClearedAgentIDs) != 1 || attention() {
		t.Fatalf("mark-read = %+v, attention %v", res, attention())
	}
	cliFails(t, addr, "ws-nosuch", "workspace", "mark-read", "ws-nosuch")
	cliFails(t, addr, "ws-nosuch", "workspace", "mark-unread", "ws-nosuch")
}

func TestCLIWorkspaceEnv(t *testing.T) {
	d := startCLIDaemon(t)
	addr, dir := d.Addr(), t.TempDir()
	ws := d.workspace(t, dir)
	dotenv := writeTestFile(t, dir, ".env", "FROM_FILE=1\n")

	runCLICapture(t, addr, "workspace", "env", "set", ws.ID, "MODE=a=b", "EMPTY=")
	runCLICapture(t, addr, "workspace", "env", "set", ws.ID, "PORT=1")
	got := d.readWorkspace(t, ws.ID).Env
	if len(got) != 3 || got["MODE"] != "a=b" || got["PORT"] != "1" {
		t.Fatalf("stored env = %v", got)
	}
	if b, _ := os.ReadFile(dotenv); string(b) != "FROM_FILE=1\n" {
		t.Fatalf(".env changed without --dotenv: %q", b)
	}
	if env := cliJSON[protocol.WorkspaceEnvResponse](t, addr, "workspace", "env", "ls", ws.ID).Env; env["FROM_FILE"] != "1" || env["MODE"] != "a=b" {
		t.Fatalf("env ls = %v", env)
	}
	cliFails(t, addr, "pass --dotenv", "workspace", "env", "unset", ws.ID, "FROM_FILE")
	cliFails(t, addr, "not NAME=value", "workspace", "env", "set", ws.ID, "MODE")
	cliFails(t, addr, "ws-nosuch", "workspace", "env", "ls", "ws-nosuch")
	cliFails(t, addr, "ws-nosuch", "workspace", "env", "set", "ws-nosuch", "A=1")

	runCLICapture(t, addr, "workspace", "env", "unset", ws.ID, "EMPTY", "PORT")
	runCLICapture(t, addr, "workspace", "env", "set", ws.ID, "ADDED=1", "--dotenv")
	b, _ := os.ReadFile(dotenv)
	for _, line := range []string{"FROM_FILE=1", "ADDED=1", "MODE="} {
		if !strings.Contains(string(b), line) {
			t.Errorf(".env lacks %s: %q", line, b)
		}
	}
	runCLICapture(t, addr, "workspace", "env", "unset", ws.ID, "FROM_FILE", "--dotenv")
	if b, _ := os.ReadFile(dotenv); strings.Contains(string(b), "FROM_FILE") || !strings.Contains(string(b), "ADDED=1") {
		t.Fatalf(".env after unset = %q", b)
	}
}

func TestCLIProjectSettings(t *testing.T) {
	d := startCLIDaemon(t)
	addr, dir := d.Addr(), t.TempDir()
	p := cliJSON[[]protocol.Project](t, addr, "project", "create", dir)[0]
	runCLICapture(t, addr, "project", "update", p.ID, "--setup", "make deps", "--shared-path", "node_modules", "--shared-path", ".cache", "--ship-mode", "trunk", "--color", "blue", "--cleanup", "off")
	read := func() protocol.Project { return cliJSON[protocol.Project](t, addr, "project", "show", p.ID) }
	got := read()
	if got.WorktreeSetup != "make deps" || !slices.Equal(got.SharedPaths, []string{"node_modules", ".cache"}) || got.ShipMode != protocol.ShipTrunk || got.IconColor != "blue" || got.Cleanup == nil || got.Cleanup.Mode != protocol.ProjectCleanupOff {
		t.Fatalf("project = %+v", got)
	}
	runCLICapture(t, addr, "project", "update", p.ID, "--setup", "", "--cleanup", "inherit")
	if got := read(); got.WorktreeSetup != "" || got.Cleanup != nil && got.Cleanup.Mode != protocol.ProjectCleanupInherit || len(got.SharedPaths) != 2 || got.IconColor != "blue" {
		t.Fatalf("project after clearing two settings = %+v", got)
	}
	cliFails(t, addr, "at least one setting", "project", "update", p.ID)
	cliFails(t, addr, "--ship-mode", "project", "update", p.ID, "--ship-mode", "sideways")
	cliFails(t, addr, "--cleanup", "project", "update", p.ID, "--cleanup", "always")
	cliFails(t, addr, "prj-nosuch", "project", "show", "prj-nosuch")
	cliFails(t, addr, "prj-nosuch", "project", "update", "prj-nosuch", "--color", "red")

	parent := t.TempDir()
	repo := filepath.Join(parent, "rocket")
	testGit(t, parent, "init", "-q", repo)
	dirs := cliJSON[[]protocol.DirectorySuggestion](t, addr, "project", "dirs", filepath.ToSlash(parent)+"/")
	if len(dirs) != 1 || filepath.Base(dirs[0].Path) != "rocket" || !dirs[0].IsGit {
		t.Fatalf("project dirs = %+v", dirs)
	}
}

func TestCLIArchiveDryRunAndKeptBranch(t *testing.T) {
	d := startCLIDaemon(t)
	addr := d.Addr()
	repo := filepath.Join(t.TempDir(), "rocket")
	testGit(t, t.TempDir(), "init", "-q", "-b", "main", repo)
	writeTestFile(t, repo, ".gitignore", "*.local\n")
	testGit(t, repo, "add", ".")
	testGit(t, repo, "commit", "-q", "-m", "Start")
	res, err := d.cl.CreateWorkspace(d.ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, BranchName: "feat/x", Title: "x"})
	if err != nil {
		t.Fatal(err)
	}
	ws := res.Workspace
	writeTestFile(t, ws.Cwd, "notes.local", "only here\n")
	writeTestFile(t, ws.Cwd, "work.txt", "work\n")
	risk := cliJSON[protocol.WorkspaceArchiveInspection](t, addr, "workspace", "archive", ws.ID, "--dry-run")
	if risk.LocalFiles.Total != 1 || !slices.Contains(risk.LocalFiles.Unsaved, "notes.local") {
		t.Fatalf("archive --dry-run = %+v", risk)
	}
	if d.readWorkspace(t, ws.ID).Archived {
		t.Fatal("--dry-run archived the workspace")
	}
	cliFails(t, addr, "ws-nosuch", "workspace", "archive", "ws-nosuch", "--dry-run")
	cliFails(t, addr, "feat/other", "workspace", "cleanup", "delete-branch", ws.ID, "feat/other")
	cliFails(t, addr, "feat/x", "workspace", "cleanup", "delete-branch", ws.ID, "feat/x")
	if out := testGit(t, repo, "branch", "--list", "feat/x"); !strings.Contains(out, "feat/x") {
		t.Fatal("a branch in use was deleted")
	}

	testGit(t, ws.Cwd, "add", ".")
	testGit(t, ws.Cwd, "commit", "-q", "-m", "Notes")
	testGit(t, repo, "worktree", "remove", "--force", ws.Cwd)
	if _, err := d.cl.ArchiveWorkspace(d.ctx, ws.ID, false, false); err != nil {
		t.Fatal(err)
	}
	runCLICapture(t, addr, "workspace", "cleanup", "delete-branch", ws.ID, "feat/x")
	if out := testGit(t, repo, "branch", "--list", "feat/x"); out != "" {
		t.Fatalf("branch after delete-branch: %q", out)
	}
}

func TestCLIFiles(t *testing.T) {
	d := startCLIDaemon(t)
	addr, dir, local := d.Addr(), t.TempDir(), t.TempDir()
	ws := d.workspace(t, dir)
	file := func(args ...string) []string {
		return append([]string{"file", "--workspace", ws.ID}, args...)
	}
	data := bytes.Repeat([]byte("kaji\x00"), 600_000)
	src := filepath.Join(local, "model.bin")
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}

	runCLICapture(t, addr, file("upload", src, "assets/")...)
	if got, err := os.ReadFile(filepath.Join(dir, "assets", "model.bin")); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("uploaded %d bytes, %v", len(got), err)
	}
	cliFails(t, addr, "--force", file("upload", src, "assets/model.bin")...)
	writeTestFile(t, local, "model.bin", "v2\n")
	runCLICapture(t, addr, file("upload", src, "assets/model.bin", "--force")...)
	if got, _ := os.ReadFile(filepath.Join(dir, "assets", "model.bin")); string(got) != "v2\n" {
		t.Fatalf("forced upload left %d bytes", len(got))
	}
	cliFails(t, addr, "no name", file("upload", "-")...)

	if err := os.WriteFile(filepath.Join(dir, "big.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	runCLICapture(t, addr, file("download", "big.bin", local)...)
	saved := filepath.Join(local, "big.bin")
	if got, err := os.ReadFile(saved); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("downloaded %d bytes, %v", len(got), err)
	}
	cliFails(t, addr, "--force", file("download", "assets/model.bin", saved)...)
	runCLICapture(t, addr, file("download", "assets/model.bin", saved, "--force")...)
	if got, _ := os.ReadFile(saved); string(got) != "v2\n" {
		t.Fatalf("forced download left %d bytes", len(got))
	}
	if got := runCLICapture(t, addr, file("download", "assets/model.bin", "-")...); got != "v2\n" {
		t.Fatalf("download to stdout printed %q", got)
	}
	missing := filepath.Join(local, "missing")
	if err := runCLIError(addr, file("download", "nosuch.txt", missing)...); err == nil {
		t.Error("downloading a missing file succeeded")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("a failed download left a file: %v", err)
	}

	if f := cliJSON[protocol.FileReadResponse](t, addr, file("cat", "assets/model.bin")...); f.Content != "v2\n" {
		t.Fatalf("cat = %+v", f)
	}
	cliFails(t, addr, "kaji file download", file("cat", "big.bin")...)
	list := cliJSON[[]protocol.FileEntry](t, addr, file("ls")...)
	if len(list) != 2 || !slices.ContainsFunc(list, func(e protocol.FileEntry) bool { return e.Path == "assets" && e.IsDir }) {
		t.Fatalf("ls = %+v", list)
	}

	writeTestFile(t, dir, "a.txt", "a")
	writeTestFile(t, dir, "b.txt", "b")
	cliFails(t, addr, "already exists", file("rename", "a.txt", "b.txt")...)
	if got, _ := os.ReadFile(filepath.Join(dir, "b.txt")); string(got) != "b" {
		t.Fatalf("a refused rename changed b.txt to %q", got)
	}
	runCLICapture(t, addr, file("rename", "a.txt", "assets/c.txt")...)
	if got, _ := os.ReadFile(filepath.Join(dir, "assets", "c.txt")); string(got) != "a" {
		t.Fatalf("renamed file holds %q", got)
	}
	runCLICapture(t, addr, file("delete", "b.txt")...)
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("b.txt after delete: %v", err)
	}
	if err := runCLIError(addr, file("delete", "b.txt")...); err == nil {
		t.Error("deleting a missing file succeeded")
	}
	cliFails(t, addr, "--recursive", file("delete", "assets")...)
	cliFails(t, addr, "workspace root", file("delete", ".", "--recursive")...)
	if _, err := os.Stat(filepath.Join(dir, "assets", "c.txt")); err != nil {
		t.Fatalf("refused deletes removed files: %v", err)
	}
	runCLICapture(t, addr, file("delete", "assets", "-r")...)
	if _, err := os.Stat(filepath.Join(dir, "assets")); !os.IsNotExist(err) {
		t.Fatalf("assets after delete: %v", err)
	}
	if err := runCLIError(addr, file("ls", "--cwd", dir)...); err == nil {
		t.Error("--cwd and --workspace together were accepted")
	}
	cliFails(t, addr, "ws-nosuch", "file", "ls", "--workspace", "ws-nosuch")
}

func TestCLIScripts(t *testing.T) {
	d := startCLIDaemon(t)
	addr, dir := d.Addr(), t.TempDir()
	ws := d.workspace(t, dir)
	health := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer health.Close()
	writeTestFile(t, dir, "kaji.yaml", "scripts:\n  - id: test\n    command: echo all good\n  - id: broken\n    command: exit 3\n  - id: web\n    type: service\n    command: sleep 60\n    healthUrl: "+health.URL+"\n")
	status := func(id string) protocol.ScriptStatus {
		t.Helper()
		list, configErr, err := d.cl.ListScripts(d.ctx, ws.ID, dir)
		if err != nil || configErr != "" {
			t.Fatalf("scripts: %v %s", err, configErr)
		}
		i := slices.IndexFunc(list, func(s protocol.ScriptStatus) bool { return s.ScriptID == id })
		if i < 0 {
			t.Fatalf("no script %s in %+v", id, list)
		}
		return list[i]
	}

	if st := cliJSON[protocol.ScriptStatus](t, addr, "script", "start", "test", "--cwd", dir, "--wait"); st.Running || st.WorkspaceID != ws.ID || !strings.Contains(st.OutputTail, "all good") {
		t.Fatalf("start test --wait = %+v", st)
	}
	if st := cliJSON[protocol.ScriptStatus](t, addr, "script", "logs", "test", "--workspace", ws.ID); !strings.Contains(st.OutputTail, "all good") {
		t.Fatalf("logs = %+v", st)
	}
	cliFails(t, addr, "exited with code 3", "script", "start", "broken", "--workspace", ws.ID, "--wait")
	cliFails(t, addr, `"nosuch"`, "script", "logs", "nosuch", "--workspace", ws.ID)
	cliFails(t, addr, "nosuch", "script", "start", "nosuch", "--workspace", ws.ID)
	cliFails(t, addr, "ws-nosuch", "script", "start", "test", "--workspace", "ws-nosuch")
	cliFails(t, addr, "no script runs here", "script", "stop", "--workspace", ws.ID)
	if got := runCLICapture(t, addr, "script", "running"); strings.TrimSpace(got) != "[]" {
		t.Fatalf("running printed %q", got)
	}

	// Without an ID the service is the one that runs the project.
	if st := cliJSON[protocol.ScriptStatus](t, addr, "script", "start", "--workspace", ws.ID, "--wait"); st.ScriptID != "web" || st.Health != protocol.ScriptHealthHealthy {
		t.Fatalf("start --wait = %+v", st)
	}
	running := cliJSON[[]protocol.ScriptStatus](t, addr, "script", "running")
	if len(running) != 1 || running[0].ScriptID != "web" || running[0].WorkspaceID != ws.ID || running[0].StartedAt == nil {
		t.Fatalf("running = %+v", running)
	}
	// An older run's start time must not stop the run that replaced it.
	_ = runCLIError(addr, "script", "stop", "web", "--workspace", ws.ID, "--started-at", running[0].StartedAt.Add(-time.Minute).Format(time.RFC3339Nano))
	if !status("web").Running {
		t.Fatal("the start time of another run stopped this one")
	}
	cliFails(t, addr, "--started-at", "script", "stop", "web", "--workspace", ws.ID, "--started-at", "noon")
	runCLICapture(t, addr, "script", "stop", "web", "--workspace", ws.ID, "--started-at", running[0].StartedAt.Format(time.RFC3339Nano))
	waitUntil(t, "web to stop", func() bool { return !status("web").Running })
	runCLICapture(t, addr, "script", "start", "web", "--workspace", ws.ID)
	runCLICapture(t, addr, "script", "stop", "--workspace", ws.ID)
	waitUntil(t, "web to stop again", func() bool { return !status("web").Running })
}

func TestCLITerminalResizeAndMachine(t *testing.T) {
	d := startCLIDaemon(t)
	addr, dir := d.Addr(), t.TempDir()
	ws := d.workspace(t, dir)
	term := cliJSON[protocol.TerminalInfo](t, addr, "terminal", "create", "--workspace", ws.ID)
	runCLICapture(t, addr, "terminal", "resize", term.ID, "91", "17")
	list, err := d.cl.ListTerminals(d.ctx, ws.ID)
	if err != nil || len(list) != 1 || list[0].Cols != 91 || list[0].Rows != 17 {
		t.Fatalf("terminals = %+v %v", list, err)
	}
	cliFails(t, addr, "columns must be", "terminal", "resize", term.ID, "0", "17")
	cliFails(t, addr, "rows must be", "terminal", "resize", term.ID, "80", "many")
	cliFails(t, addr, "nosuch", "terminal", "resize", "nosuch", "80", "24")
	if got := runCLICapture(t, addr, "terminal", "ls", "--workspace", "ws-other"); strings.TrimSpace(got) != "[]" {
		t.Fatalf("terminals of another workspace: %q", got)
	}

	if m := cliJSON[protocol.MachineStatus](t, addr, "machine", "status"); m.Cores < 1 || len(m.Disks) == 0 {
		t.Fatalf("machine status = %+v", m)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	hasPort := func(p protocol.ListeningPort) bool { return p.Port == port }
	if ports := cliJSON[[]protocol.ListeningPort](t, addr, "machine", "ports"); !slices.ContainsFunc(ports, hasPort) {
		t.Fatalf("machine ports lacks %d", port)
	}
	if ports := cliJSON[[]protocol.ListeningPort](t, addr, "machine", "ports", "--workspace", ws.ID); slices.ContainsFunc(ports, hasPort) {
		t.Fatalf("a port of no workspace is listed for %s", ws.ID)
	}
	cliFails(t, addr, "ws-nosuch", "machine", "ports", "--workspace", "ws-nosuch")

	usage := cliJSON[protocol.ResourcesSnapshot](t, addr, "machine", "usage").Usage
	if !slices.ContainsFunc(usage, func(u protocol.ResourceUsage) bool {
		return u.Kind == protocol.ResourceKindTerminal && u.ID == term.ID && u.PID > 0
	}) {
		t.Fatalf("machine usage lacks the terminal: %+v", usage)
	}
	cliFails(t, addr, "nosuch", "machine", "end", "terminal", "nosuch")
	cliFails(t, addr, `"browser"`, "machine", "end", "browser", term.ID)
	runCLICapture(t, addr, "machine", "end", "terminal", term.ID)
	waitUntil(t, "the terminal to end", func() bool {
		list, err := d.cl.ListTerminals(d.ctx, ws.ID)
		return err == nil && len(list) == 0
	})
}

func TestCLIPushWebhook(t *testing.T) {
	d := startCLIDaemon(t)
	addr := d.Addr()
	got := make(chan string, 4)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- string(b)
	}))
	defer hook.Close()

	dev := cliJSON[protocol.PushDevice](t, addr, "push", "add", hook.URL, "--name", "Pager")
	list, err := d.cl.ListPushDevices(d.ctx)
	if err != nil || len(list) != 1 || list[0].Token != dev.Token || list[0].EndpointURL != hook.URL {
		t.Fatalf("push devices = %+v %v", list, err)
	}
	runCLICapture(t, addr, "push", "test", "--title", "Build done")
	if body := <-got; !strings.Contains(body, "Build done") || !strings.Contains(body, dev.Token) {
		t.Fatalf("webhook got %s", body)
	}
	cliFails(t, addr, "http", "push", "add", "pager")
	cliFails(t, addr, "exists already", "push", "add", hook.URL, "--token", dev.Token)
	cliFails(t, addr, "push device not found: phone", "push", "rm", "phone")
	runCLICapture(t, addr, "push", "rm", "pager")
	if list, err := d.cl.ListPushDevices(d.ctx); err != nil || len(list) != 0 {
		t.Fatalf("push devices after rm = %+v %v", list, err)
	}
}

// linkHost connects remote to d as a host called name and waits until it is online.
func linkHost(t *testing.T, d, remote cliDaemon, name string) protocol.ConnectedHost {
	t.Helper()
	h, err := d.cl.AddHubHost(d.ctx, protocol.ConnectedHost{Name: name, URL: remote.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, name+" to come online", func() bool {
		var list []protocol.Workspace
		return d.cl.RouteCall(d.ctx, h.ID, protocol.MsgFetchWorkspacesReq, map[string]bool{"includeArchived": false}, &list) == nil
	})
	return h
}

func TestCLIOnConnectedHost(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	linkHost(t, d, remote, "Build Server")
	addr, dir, local := d.Addr(), t.TempDir(), t.TempDir()
	on := func(args ...string) []string { return append(args, "--on", "Build Server") }

	created := cliJSON[[]protocol.Workspace](t, addr, on("workspace", "create", "--path", dir)...)
	if list, _ := d.cl.ListWorkspaces(d.ctx, true); len(list) != 0 {
		t.Fatalf("the workspace was created on the local daemon: %+v", list)
	}
	ws := remote.readWorkspace(t, created[0].ID)
	runCLICapture(t, addr, on("workspace", "pin", ws.ID)...)
	if !remote.readWorkspace(t, ws.ID).Pinned {
		t.Fatal("the host's workspace is not pinned")
	}

	data := bytes.Repeat([]byte("0123456789abcdef"), 200_000)
	if err := os.WriteFile(filepath.Join(dir, "dump.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	runCLICapture(t, addr, on("file", "download", "dump.bin", local, "--workspace", ws.ID)...)
	if got, err := os.ReadFile(filepath.Join(local, "dump.bin")); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("saved %d bytes from the host, %v", len(got), err)
	}
	term := cliJSON[protocol.TerminalInfo](t, addr, on("terminal", "create", "--workspace", ws.ID)...)
	runCLICapture(t, addr, on("terminal", "resize", term.ID, "91", "17")...)
	if list, err := remote.cl.ListTerminals(remote.ctx, ws.ID); err != nil || len(list) != 1 || list[0].Cols != 91 {
		t.Fatalf("host terminals = %+v %v", list, err)
	}
	cliFails(t, addr, "nosuch", "workspace", "ls", "--on", "nosuch")
	cliFails(t, addr, "--on needs a directory", on("file", "ls")...)
	cliFails(t, addr, "--on needs a directory", on("script", "ls")...)
}

func TestCLIHostWaiting(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	h := linkHost(t, d, remote, "Build Server")
	addr := d.Addr()
	runCLICapture(t, addr, "run", "--provider", "demo", "--cwd", t.TempDir(), "say hello")
	runCLICapture(t, remote.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "please run shell check with permission")

	type wait struct{ WorkspaceID, AgentID, Reason string }
	type host struct {
		HostID, Name, Status, Error string
		Waiting                     []wait
	}
	hosts := cliJSON[[]host](t, addr, "host", "waiting")
	if len(hosts) != 2 || len(hosts[0].Waiting) != 0 || hosts[1].HostID != h.ID || hosts[1].Status != "online" || len(hosts[1].Waiting) != 1 || hosts[1].Waiting[0].Reason != "permission" {
		t.Fatalf("host waiting = %+v", hosts)
	}
	remote.Close()
	if hosts := cliJSON[[]host](t, addr, "host", "waiting"); hosts[1].Status == "online" || hosts[1].Error == "" || len(hosts[1].Waiting) != 0 {
		t.Fatalf("host waiting with the host gone = %+v", hosts)
	}
}

func TestCLIMirrorPause(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	base := t.TempDir()
	origin, source, checkout := filepath.Join(base, "rocket.git"), filepath.Join(base, "build"), filepath.Join(base, "laptop")
	testGit(t, base, "init", "-q", "--bare", "-b", "main", origin)
	testGit(t, base, "clone", "-q", origin, source)
	writeTestFile(t, source, "main.txt", "one\n")
	testGit(t, source, "add", ".")
	testGit(t, source, "commit", "-q", "-m", "Start")
	testGit(t, source, "push", "-q", "origin", "HEAD:main")
	testGit(t, base, "clone", "-q", origin, checkout)
	testGit(t, source, "switch", "-q", "-c", "feat/x")
	ws := remote.workspace(t, source)
	h := linkHost(t, d, remote, "Build Server")
	snap, err := d.cl.StartMirror(d.ctx, protocol.MirrorStartRequest{SourceHostID: h.ID, WorkspaceID: ws.ID, TargetDir: checkout, Mode: protocol.MirrorModeLive})
	if err != nil {
		t.Fatal(err)
	}
	state := func() string {
		list, err := d.cl.ListMirrors(d.ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("mirrors = %+v %v", list, err)
		}
		return list[0].State
	}
	waitUntil(t, "the mirror to go live", func() bool { return state() == protocol.MirrorLive })
	runCLICapture(t, d.Addr(), "mirror", "pause", snap.ID)
	if got := state(); got != protocol.MirrorPaused {
		t.Fatalf("state after pause = %s", got)
	}
	runCLICapture(t, d.Addr(), "mirror", "resume", snap.ID)
	waitUntil(t, "the mirror to go live again", func() bool { return state() == protocol.MirrorLive })
	if err := runCLIError(d.Addr(), "mirror", "pause", "mir-nosuch"); err == nil {
		t.Error("pausing an unknown mirror succeeded")
	}
	if err := d.cl.StopMirror(d.ctx, snap.ID, true); err != nil {
		t.Fatal(err)
	}
}
