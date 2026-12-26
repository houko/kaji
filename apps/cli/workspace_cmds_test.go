//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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

func startCLIDaemon(t *testing.T) cliDaemon { return startLoadedCLIDaemon(t, nil) }

// startLoadedCLIDaemon starts a daemon whose machine is as busy as load says.
func startLoadedCLIDaemon(t *testing.T, load func() protocol.MachineStatus) cliDaemon {
	t.Helper()
	return startCLIDaemonWith(t, server.Options{MachineLoad: load})
}

func startCLIDaemonWith(t *testing.T, opts server.Options) cliDaemon {
	t.Helper()
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	opts.HomeDir, opts.ListenAddr = t.TempDir(), "127.0.0.1:0"
	d, err := server.Start(opts)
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
	cliFails(t, addr, "session", "workspace", "mark-unread", ws.ID)
	runCLICapture(t, addr, "run", "--provider", "demo", "--workspace", ws.ID, "say hello")
	attention := func() bool {
		sessions, err := d.cl.ListSessions(d.ctx, "", false)
		if err != nil || len(sessions) != 1 {
			t.Fatalf("sessions = %+v %v", sessions, err)
		}
		return sessions[0].AttentionRequired
	}
	runCLICapture(t, addr, "workspace", "mark-read", ws.ID)
	if attention() {
		t.Fatal("still unread after mark-read")
	}
	if res := cliJSON[protocol.WorkspaceMarkUnreadResponse](t, addr, "workspace", "mark-unread", ws.ID); res.MarkedSessionID == "" || !attention() {
		t.Fatalf("mark-unread = %+v, attention %v", res, attention())
	}
	if res := cliJSON[protocol.WorkspaceClearAttentionResponse](t, addr, "workspace", "mark-read", ws.ID); len(res.ClearedSessionIDs) != 1 || attention() {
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
	if out := runCLICapture(t, addr, "workspace", "env", "set", ws.ID, "PORT=1", "-o", "table"); !strings.Contains(out, "PORT") || strings.Contains(out, "MODE") || strings.Contains(out, "=") {
		t.Fatalf("env set printed %q, want only the name it set", out)
	}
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
	cliFails(t, addr, "neither in Kaji nor in .env", "workspace", "env", "unset", ws.ID, "NOPE", "--dotenv")
	cliFails(t, addr, "not NAME=value", "workspace", "env", "set", ws.ID, "MODE")
	cliFails(t, addr, "ws-nosuch", "workspace", "env", "ls", "ws-nosuch")
	cliFails(t, addr, "ws-nosuch", "workspace", "env", "set", "ws-nosuch", "A=1")

	if res := cliJSON[struct{ Names []string }](t, addr, "workspace", "env", "unset", ws.ID, "EMPTY", "PORT"); !slices.Equal(res.Names, []string{"EMPTY", "PORT"}) {
		t.Fatalf("env unset = %+v", res)
	}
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

	writeTestFile(t, dir, ".env", "TOKEN=v2\n")
	runCLICapture(t, addr, "workspace", "env", "set", ws.ID, "X=3", "--dotenv")
	if b, _ := os.ReadFile(dotenv); string(b) != "TOKEN=v2\nX=3\n" {
		t.Fatalf(".env after an edit by hand = %q", b)
	}
	const broken = "TOKEN=precious\nthis line is broken\n"
	writeTestFile(t, dir, ".env", broken)
	cliFails(t, addr, "nothing was changed", "workspace", "env", "set", ws.ID, "X=4", "--dotenv")
	if b, _ := os.ReadFile(dotenv); string(b) != broken {
		t.Fatalf("a broken .env was replaced with %q", b)
	}
	cliFails(t, addr, "valid variable name", "workspace", "env", "set", ws.ID, "A B=2")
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
	web := t.TempDir()
	testGit(t, web, "init", "-q", "-b", "main")
	writeTestFile(t, web, "pnpm-lock.yaml", "")
	writeTestFile(t, web, "package.json", "{}")
	r := cliJSON[[]protocol.Project](t, addr, "project", "create", web)[0]
	const install = "pnpm install --frozen-lockfile"
	if got := cliJSON[protocol.ProjectSetupSuggestResponse](t, addr, "project", "suggest-setup", r.ID); got.Command != install {
		t.Fatalf("suggested setup = %+v", got)
	}
	if got := cliJSON[protocol.Project](t, addr, "project", "show", r.ID); got.WorktreeSetup != "" {
		t.Fatalf("a suggestion was saved: %q", got.WorktreeSetup)
	}
	if got := cliJSON[protocol.Project](t, addr, "project", "suggest-setup", r.ID, "--use"); got.WorktreeSetup != install {
		t.Fatalf("setup after --use = %q", got.WorktreeSetup)
	}
	cliFails(t, addr, "no setup command", "project", "suggest-setup", p.ID, "--use")
	if err := os.Mkdir(filepath.Join(dir, "a,b"), 0o755); err != nil {
		t.Fatal(err)
	}
	runCLICapture(t, addr, "project", "update", p.ID, "--shared-path", "a,b")
	if got := read(); !slices.Equal(got.SharedPaths, []string{"a,b"}) {
		t.Fatalf("a shared path with a comma = %q", got.SharedPaths)
	}
	cliFails(t, addr, "inside the main checkout", "project", "update", p.ID, "--shared-path", "../outside")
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
	work := writeTestFile(t, ws.Cwd, "work.txt", "work\n")
	risk := cliJSON[protocol.WorkspaceArchiveInspection](t, addr, "workspace", "archive", ws.ID, "--dry-run")
	if !risk.UncommittedChanges || risk.LocalFiles.Total != 1 || !slices.Contains(risk.LocalFiles.Unsaved, "notes.local") {
		t.Fatalf("archive --dry-run = %+v", risk)
	}
	if d.readWorkspace(t, ws.ID).Archived {
		t.Fatal("--dry-run archived the workspace")
	}
	cliFails(t, addr, "ws-nosuch", "workspace", "archive", "ws-nosuch", "--dry-run")

	if err := os.Remove(filepath.Join(ws.Cwd, "notes.local")); err != nil {
		t.Fatal(err)
	}
	cliFails(t, addr, "uncommitted changes", "workspace", "archive", ws.ID, "--remove-worktree")
	if _, err := os.Stat(work); err != nil || d.readWorkspace(t, ws.ID).Archived {
		t.Fatalf("a refused archive changed the workspace: %v", err)
	}
	// Git refuses a locked worktree only once it is asked to remove it.
	testGit(t, repo, "worktree", "lock", ws.Cwd)
	cliFails(t, addr, "still at", "workspace", "archive", ws.ID, "--remove-worktree", "--force")
	if _, err := os.Stat(work); err != nil || !d.readWorkspace(t, ws.ID).Archived {
		t.Fatalf("after a failed removal: %v", err)
	}
	retry := "kaji workspace archive " + ws.ID + " --remove-worktree --force"
	if st := cliJSON[protocol.WorkspaceRecoveryState](t, addr, "workspace", "recovery", ws.ID); st.WorktreeRemovalError == nil || st.WorktreeRemovalError.Message == "" {
		t.Fatalf("recovery = %+v, want why the worktree is still there", st)
	}
	if out := runCLICapture(t, addr, "workspace", "recovery", ws.ID, "-o", "table"); !strings.Contains(out, "could not be deleted: ") || !strings.Contains(out, retry) {
		t.Fatalf("recovery printed %q", out)
	}
	for all, want := range map[string]bool{"--all": true, "--all=false": false} {
		if notes := captureStderr(t, func() { runCLICapture(t, addr, "workspace", "ls", all, "-o", "table") }); strings.Contains(notes, retry) != want {
			t.Fatalf("ls %s says on stderr %q", all, notes)
		}
	}
	testGit(t, repo, "worktree", "unlock", ws.Cwd)
	runCLICapture(t, addr, "workspace", "archive", ws.ID, "--remove-worktree", "--force")
	if _, err := os.Stat(ws.Cwd); !os.IsNotExist(err) {
		t.Fatalf("archive returned before the worktree was gone: %v", err)
	}
}

func TestCLIArchiveSaysThatAnOpenedFolderStays(t *testing.T) {
	d := startCLIDaemon(t)
	addr, dir := d.Addr(), t.TempDir()
	ws := d.workspace(t, dir)
	note := captureStderr(t, func() {
		if got := cliJSON[protocol.Workspace](t, addr, "workspace", "archive", ws.ID, "--remove-worktree"); !got.Archived {
			t.Errorf("workspace = %+v", got)
		}
	})
	if !strings.Contains(note, ws.Cwd+" stays") || !strings.Contains(note, "kaji worktree archive") {
		t.Errorf("archive --remove-worktree of an opened folder says %q", note)
	}
}

// captureStderr returns what fn writes to standard error.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = old }()
	fn()
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCLISetupStatusShowsTheFailedLog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	d := startCLIDaemon(t)
	addr := d.Addr()
	repo := filepath.Join(t.TempDir(), "rocket")
	testGit(t, t.TempDir(), "init", "-q", "-b", "main", repo)
	writeTestFile(t, repo, "paseo.json", `{"worktree": {"setup": ["echo fine", "echo no database; exit 3"]}}`)
	testGit(t, repo, "add", ".")
	testGit(t, repo, "commit", "-q", "-m", "Start")
	res, err := d.cl.CreateWorkspace(d.ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, BranchName: "feat/x"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	runCLICapture(t, addr, "workspace", "setup", id)
	waitUntil(t, "the setup to fail", func() bool {
		st := cliJSON[protocol.WorkspaceSetupStatusResponse](t, addr, "workspace", "setup-status", id)
		return st.Snapshot != nil && st.Snapshot.Status == protocol.SetupFailed
	})
	if out := runCLICapture(t, addr, "workspace", "setup-status", id, "-o", "table"); !strings.Contains(out, "   | no database\n") || strings.Contains(out, "| fine") {
		t.Fatalf("setup-status printed %q", out)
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

// Git checks a branch out only once, so a workspace for a branch in use gets a new branch, which the command says.
func TestCLIWorkspaceOfABranchInUse(t *testing.T) {
	c, _ := startAreaDaemon(t, "")
	repo := areaRepo(t)
	testGit(t, repo, "branch", "free")
	for _, step := range []struct{ asked, branch, note string }{
		{"free", "free", ""},
		{"main", "main-1", "Branch main is checked out elsewhere, so the workspace is on main-1"},
	} {
		var list []protocol.Workspace
		notes := captureStderr(t, func() { c.run(&list, "workspace", "create", "--path", repo, "--branch", step.asked) })
		if len(list) != 1 || list[0].Branch != step.branch || !strings.Contains(notes, step.note) || step.note == "" && strings.Contains(notes, "elsewhere") {
			t.Fatalf("--branch %s gave %+v and said %q", step.asked, list, notes)
		}
	}
}

func TestCLIScriptLogsFollow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	d := startCLIDaemon(t)
	addr, dir := d.Addr(), t.TempDir()
	ws := d.workspace(t, dir)
	// The lines are all alike and more than the 4000 bytes that logs prints.
	writeTestFile(t, dir, "kaji.yaml", "scripts:\n  - id: ticks\n    command: for i in $(seq 1 2000); do echo tick; done; while [ ! -f go ]; do sleep 0.05; done; echo all done; exit 3\n")
	cliFails(t, addr, "not been started", "script", "logs", "ticks", "--follow", "--workspace", ws.ID)
	for _, args := range [][]string{{"script", "logs", "ticks", "--follow", "--workspace", ws.ID}, {"logs", "nosuch", "--follow"}, {"attach", "nosuch"}} {
		cliFails(t, addr, "but not yaml", append(args, "-o", "yaml")...)
	}
	runCLICapture(t, addr, "script", "start", "ticks", "--workspace", ws.ID)

	// The script goes on only once its first output has been printed.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	printed := make(chan string)
	go func() {
		var out strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			out.Write(buf[:n])
			if strings.Contains(out.String(), "tick") {
				_ = os.WriteFile(filepath.Join(dir, "go"), nil, 0o644)
			}
			if err != nil {
				printed <- out.String()
				return
			}
		}
	}()
	root := newRootCmd()
	root.SetArgs([]string{"--host", addr, "script", "logs", "ticks", "-f", "--workspace", ws.ID})
	var followErr error
	notes := captureStderr(t, func() { followErr = root.Execute() })
	os.Stdout = old
	_ = w.Close()
	if out := <-printed; followErr != nil || out != strings.Repeat("tick\n", 2000)+"all done\n" || !strings.Contains(notes, "ended with code 3") {
		t.Fatalf("logs -f: %v, %d bytes that end with %q, notes %q", followErr, len(out), out[max(0, len(out)-40):], notes)
	}

	var output strings.Builder
	for line := range strings.Lines(runCLICapture(t, addr, "script", "logs", "ticks", "-f", "--workspace", ws.ID)) {
		var piece protocol.ScriptOutputResponse
		if err := json.Unmarshal([]byte(line), &piece); err != nil {
			t.Fatalf("logs -f --json printed %q: %v", line, err)
		}
		output.WriteString(piece.Output)
	}
	if !strings.HasSuffix(output.String(), "tick\nall done\n") {
		t.Fatalf("logs -f --json of an ended run = %q", output.String())
	}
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
	cliFails(t, addr, "ws-other", "terminal", "ls", "--workspace", "ws-other")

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
	cliFails(t, addr, "exists already", "push", "add", hook.URL, "--device-token", dev.Token)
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

	type wait struct{ WorkspaceID, SessionID, Reason string }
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

// The daemon keeps the password it signs in to a host with, and the app reads it there, but no command prints it.
func TestCLIHostPasswordsStayStored(t *testing.T) {
	d := startCLIDaemon(t)
	addr := d.Addr()
	const password = "h0st-passw0rd"
	h := cliJSON[protocol.ConnectedHost](t, addr, "host", "add", "127.0.0.1:1", "--label", "Build", "--auth-token", password)
	if h.URL != "ws://127.0.0.1:1/ws" || h.AuthToken != "" {
		t.Fatalf("host add = %+v", h)
	}
	for _, args := range [][]string{{"host", "ls"}, {"host", "update", h.ID, "--label", "Renamed"}, {"host", "probe"}, {"hub", "status"}} {
		if out := runCLICapture(t, addr, args...); !strings.Contains(out, h.ID) || strings.Contains(out, password) {
			t.Errorf("kaji %v printed %s", args, out)
		}
	}
	const serverPassword = "s3rver-passw0rd"
	home := cliJSON[protocol.ConnectedHost](t, addr, "host", "add", "anytls://"+serverPassword+"@127.0.0.1:1/?daemon=127.0.0.1:2", "--label", "Home")
	for _, args := range [][]string{{"host", "ls"}, {"host", "update", home.ID, "--label", "Home box"}, {"hub", "status"}} {
		if out := fmt.Sprint(home) + runCLICapture(t, addr, args...); !strings.Contains(out, home.ID) || strings.Contains(out, serverPassword) {
			t.Errorf("kaji %v printed %s", args, out)
		}
	}
	runCLICapture(t, addr, "host", "rm", home.ID)
	cliFails(t, addr, "a host needs an address", "host", "add", "not-a-url")
	cliFails(t, addr, "a host needs an address", "host", "update", h.ID, "--url", "ftp://build:21")
	if list, err := d.cl.ListHubHosts(d.ctx); err != nil || len(list) != 1 || list[0].Name != "Renamed" || list[0].AuthToken != password || list[0].URL != h.URL {
		t.Fatalf("stored hosts = %+v %v", list, err)
	}
}

func TestCLIHostAddUsesThePairingLink(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	inv, err := remote.cl.CreateInvitation(remote.ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	cliJSON[protocol.ConnectedHost](t, d.Addr(), "host", "add", inv.Link, "--label", "Desk")
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		paired, err := remote.cl.ListPrincipals(remote.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(paired) == 1 && paired[0].Online && protocol.PresetFor(paired[0].Permissions) == protocol.PresetOperator {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the link did not pair: %+v", paired)
		}
	}
}

func TestCLIDuplicateHost(t *testing.T) {
	d, remote := startCLIDaemon(t), startCLIDaemon(t)
	h := linkHost(t, d, remote, "Build Server")
	addr := d.Addr()
	if _, err := d.cl.AddHubHost(d.ctx, protocol.ConnectedHost{Name: "Twin", URL: remote.WSURL()}); err != nil {
		t.Fatal(err)
	}
	const reason = "duplicate of connected host"
	waitUntil(t, "the second host to be refused", func() bool {
		return strings.Contains(fmt.Sprint(runCLIError(addr, "workspace", "ls", "--on", "Twin")), "not online: Twin: "+reason)
	})
	type host struct{ Name, Status, Error string }
	for _, row := range cliJSON[[]host](t, addr, "host", "waiting") {
		if refused := strings.Contains(row.Error, reason); refused != (row.Name == "Twin") || refused == (row.Status == "online") {
			t.Fatalf("host waiting = %+v", row)
		}
	}
	runCLICapture(t, addr, "host", "rm", h.ID)
	waitUntil(t, "the second host to connect in place of the first", func() bool {
		return runCLIError(addr, "workspace", "ls", "--on", "Twin") == nil
	})
}

func TestCLIErrorsHoldNoSecret(t *testing.T) {
	d := startCLIDaemon(t)
	addr, plugin := d.Addr(), t.TempDir()
	ws := d.workspace(t, t.TempDir())
	writeTestFile(t, plugin, "kaji-plugin.yaml", "id: plg\nname: Plg\nversion: 1.0.0\nsettings:\n  - {key: token, type: secret}\n")
	runCLICapture(t, addr, "plugin", "install", plugin)
	const value = "s3cr3t-value"
	for _, args := range [][]string{
		{"workspace", "env", "set", ws.ID, "TOKEN", value},
		{"workspace", "env", "set", ws.ID, "=" + value},
		{"workspace", "env", "unset", ws.ID, "TOKEN=" + value},
		{"secret", "set", "TOKEN=" + value},
		{"secret", "rm", "TOKEN=" + value},
		{"plugin", "settings", "set", "plg", "token", value},
		{"plugin", "settings", "set", "plg", "=" + value},
		{"plugin", "settings", "set", "plg", "--unset", "token=" + value},
		{"plugin", "settings", "set", "plg", "--secret", "token=" + value},
		{"plugin", "call", "plg", "status", value},
	} {
		if err := runCLIError(addr, args...); err == nil || strings.Contains(err.Error(), value) {
			t.Errorf("kaji %v: %v", args, err)
		}
	}
	cliFails(t, addr, "the value is empty", "plugin", "settings", "set", "plg", "token=x", "--secret", "")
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

func TestCLIHubSyncPaths(t *testing.T) {
	d := startCLIDaemon(t)
	addr, work := d.Addr(), t.TempDir()
	for _, dir := range []string{"src", "dst"} {
		if err := os.Mkdir(filepath.Join(work, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(work, "src"), "a.txt", "a")
	writeTestFile(t, filepath.Join(work, "dst"), "extra.txt", "x")
	t.Chdir(work)
	// The daemon runs in this process too, so what the request holds is what tells whose directory a relative path starts at; the daemon refuses relative ones.
	res := cliJSON[protocol.DirectorySyncResult](t, addr, "hub", "sync", "src", "dst", "--delete")
	if !slices.Equal(res.Copied, []string{"a.txt"}) || !slices.Equal(res.Deleted, []string{"extra.txt"}) {
		t.Fatalf("sync = %+v", res)
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		if err := os.Chmod(writeTestFile(t, filepath.Join(work, "dst"), "locked.txt", "x"), 0); err != nil {
			t.Fatal(err)
		}
		if note := captureStderr(t, func() { runCLICapture(t, addr, "hub", "sync", "src", "dst", "--delete") }); !strings.Contains(note, "could not be read") {
			t.Errorf("sync says of a file it cannot read %q", note)
		}
	}
	cliFails(t, addr, "both directories", "hub", "sync", "", "dst", "--delete")
	cliFails(t, addr, "--peer", "hub", "sync", "src", "dst", "--peer", "")
	cliFails(t, addr, "push or pull", "hub", "sync", "src", "dst", "--direction", "pul")
}

func TestCLIBlankTargetsAreRefused(t *testing.T) {
	addr := startCLIDaemon(t).Addr()
	cliFails(t, addr, "workspace not found: nope", "terminal", "create", "--workspace", "nope", "--cwd", t.TempDir())
	cliFails(t, addr, "--on", "machine", "status", "--on", "")
	cliFails(t, addr, "--on", "machine", "end", "script", "web", "--on", " ")
	cliFails(t, addr, "--workspace", "file", "delete", "x", "--workspace", "")
	cliFails(t, addr, "--workspace", "script", "stop", "dev", "--workspace", "")
	cliFails(t, addr, "--workspace", "secret", "rm", "API_KEY", "--workspace", "")
	cliFails(t, addr, "--project", "secret", "set", "API_KEY", "--project", "")
	cliFails(t, addr, "--project", "secret", "ls", "--project", " ")
	// A flag left out after one that was given acts on the daemon itself again.
	cliFails(t, addr, "nosuch", "machine", "status", "--on", "nosuch")
	runCLICapture(t, addr, "machine", "status")
}

func TestCLIDeleteLinkToFolder(t *testing.T) {
	// The trash is the one of this home.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	d := startCLIDaemon(t)
	dir, shared := t.TempDir(), t.TempDir()
	ws := d.workspace(t, dir)
	kept := writeTestFile(t, shared, "kept.txt", "x")
	if err := os.Symlink(shared, filepath.Join(dir, "deps")); err != nil {
		t.Skip(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	cliFails(t, d.Addr(), "--recursive", "file", "delete", "real", "--workspace", ws.ID)
	runCLICapture(t, d.Addr(), "file", "delete", "deps", "--workspace", ws.ID)
	if _, err := os.Lstat(filepath.Join(dir, "deps")); !os.IsNotExist(err) {
		t.Fatalf("link after delete: %v", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatal(err)
	}
	gone := writeTestFile(t, dir, "gone.txt", "x")
	runCLICapture(t, d.Addr(), "file", "delete", "gone.txt", "--permanent", "--workspace", ws.ID)
	if _, err := os.Lstat(gone); !os.IsNotExist(err) {
		t.Fatalf("file after --permanent: %v", err)
	}
}

func TestCLIScriptsOutsideWorkspaces(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sleep")
	}
	addr := startCLIDaemon(t).Addr()
	one, two := t.TempDir(), t.TempDir()
	for _, dir := range []string{one, two} {
		writeTestFile(t, dir, "kaji.yaml", "scripts:\n  - id: dev\n    command: sleep 30\n")
	}
	runCLICapture(t, addr, "script", "start", "dev", "--cwd", one)
	if list := cliJSON[[]protocol.ScriptStatus](t, addr, "script", "ls", "--cwd", two); len(list) != 1 || list[0].Running {
		t.Fatalf("the other directory lists %+v", list)
	}
	cliFails(t, addr, "not been started", "script", "stop", "dev", "--cwd", two)
	runCLICapture(t, addr, "script", "start", "dev", "--cwd", two)
	running := cliJSON[[]protocol.ScriptStatus](t, addr, "script", "running")
	if len(running) != 2 || running[0].Cwd == "" || running[0].Cwd == running[1].Cwd {
		t.Fatalf("running = %+v", running)
	}
	cliFails(t, addr, "choose one with --workspace", "machine", "end", "script", "dev")
	runCLICapture(t, addr, "machine", "end", "script", "dev", "--workspace", running[0].Cwd)
	waitUntil(t, "one script to end", func() bool {
		left := cliJSON[[]protocol.ScriptStatus](t, addr, "script", "running")
		return len(left) == 1 && left[0].Cwd == running[1].Cwd
	})
	runCLICapture(t, addr, "script", "stop", "dev", "--cwd", running[1].Cwd)
}

func TestCLIQuiet(t *testing.T) {
	d := startCLIDaemon(t)
	addr, dir, local := d.Addr(), t.TempDir(), t.TempDir()
	ws := d.workspace(t, dir)
	writeTestFile(t, dir, "kaji.yaml", "scripts:\n  - id: build\n    command: echo built\n")
	src := writeTestFile(t, local, "a.txt", "a")
	quiet := func(want string, args ...string) {
		t.Helper()
		if got := strings.TrimSpace(runCLICapture(t, addr, append(args, "-o", "table", "-q")...)); got != want {
			t.Errorf("kaji %v -q printed %q, want %q", args, got, want)
		}
	}
	quiet("build", "script", "ls", "--workspace", ws.ID)
	quiet("build", "script", "start", "build", "--wait", "--workspace", ws.ID)
	quiet("built", "script", "logs", "build", "--workspace", ws.ID)
	quiet("", "script", "running")
	quiet("sub/a.txt", "file", "upload", src, "sub/", "--workspace", ws.ID)
	quiet("sub\nkaji.yaml", "file", "ls", "--workspace", ws.ID)
	quiet("a", "file", "cat", "sub/a.txt", "--workspace", ws.ID)
	saved := filepath.Join(local, "b.txt")
	quiet(saved, "file", "download", "sub/a.txt", saved, "--workspace", ws.ID)
	quiet("", "host", "waiting")
	quiet("", "schedule", "runtime")
	quiet("", "push", "ls")
	if _, err := d.cl.RegisterPushDevice(d.ctx, protocol.PushDevice{Token: "tok-1", Platform: "webhook", EndpointURL: "http://127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	quiet("tok-1", "push", "ls")
	term, err := d.cl.CreateTerminal(d.ctx, protocol.CreateTerminalRequest{WorkspaceID: ws.ID, Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	quiet(term.ID, "machine", "usage")

	id := strings.TrimSpace(runCLICapture(t, addr, "schedule", "create", "tick", "--provider", "demo", "--every", "1d", "--cwd", dir, "-o", "table", "-q"))
	if list, err := d.cl.ListSchedules(d.ctx); err != nil || len(list) != 1 || list[0].ID != id {
		t.Errorf("schedule create -q printed %q for %+v %v", id, list, err)
	}
	quiet(id, "schedule", "update", id, "--name", "Tick")
	bot := cliJSON[protocol.Bot](t, addr, "bot", "create", "Ann", "--provider", "demo")
	group := cliJSON[protocol.BotGroup](t, addr, "bot", "group", "create", "Team", "--member", bot.ID)
	quiet("notes.txt", "bot", "group", "file", "write", group.ID, "notes.txt", "hello")
	plugin := t.TempDir()
	writeTestFile(t, plugin, "kaji-plugin.yaml", "id: plg\nname: Plg\nversion: 1.0.0\n")
	runCLICapture(t, addr, "plugin", "install", plugin)
	quiet("plg", "plugin", "remove", "plg")
	if _, err := d.cl.SetSecret(d.ctx, protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "TOKEN", Value: "a long secret value"}); err != nil {
		t.Fatal(err)
	}
	quiet("TOKEN", "secret", "rm", "TOKEN")
	withStdin(t, "a long secret value\n", func() { quiet("TOKEN", "secret", "set", "TOKEN") })
}
