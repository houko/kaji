//go:build !js

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestUsageErrorIsLeftToMain(t *testing.T) {
	for _, args := range [][]string{{"attach"}, {"ls", "--nosuch"}, {"nosuch"}} {
		root := newRootCmd()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		err := root.Execute()
		if err == nil || strings.Contains(out.String(), err.Error()) {
			t.Fatalf("kaji %v: %v is printed by cobra and again by main:\n%s", args, err, out.String())
		}
	}
}

func TestExtraArgumentsFail(t *testing.T) {
	for _, args := range [][]string{{"ls", "x"}, {"daemon", "status", "x"}, {"skill", "update", "x"}, {"checkout", "diff", "x"}} {
		if err := runCLIError("127.0.0.1:1", args...); err == nil || !strings.Contains(err.Error(), "unknown command") {
			t.Fatalf("kaji %v: %v", args, err)
		}
	}
}

func TestCLIContract(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: filepath.Join(t.TempDir(), "home"), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	dir := t.TempDir()

	for _, args := range [][]string{
		{"bot", "access", "remove", "nosuch"},
		{"bot", "connector", "remove", "nosuch"},
		{"bot", "group", "delete", "nosuch"},
		{"bot", "group", "messages", "nosuch"},
		{"bot", "item", "delete", "nosuch"},
		{"host", "rm", "nosuch"},
		{"plugin", "remove", "nosuch"},
		{"provider", "commands", "nosuch"},
		{"schedule", "logs", "nosuch"},
		{"script", "stop", "nosuch"},
		{"workflow", "delete", "nosuch"},
		{"workspace", "setup-status", "nosuch"},
	} {
		if err := runCLIError(d.Addr(), args...); err == nil || !strings.Contains(err.Error(), "nosuch") {
			t.Errorf("kaji %v: got %v, want an error that names the ID", args, err)
		}
	}
	if err := runCLIError(d.Addr(), "file", "version", "--cwd", dir, "../outside"); err == nil {
		t.Error("file version succeeded outside the workspace")
	}

	// Whether a directory exists is up to the daemon, which may run on another computer.
	if err := runCLIError(d.Addr(), "open", filepath.Join(dir, "nosuch")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("open: got %v, want the daemon's refusal", err)
	}

	for _, args := range [][]string{{"heartbeat", "ls"}, {"permit", "ls"}, {"workflow", "ls"}, {"script", "ls", "--cwd", dir}, {"studio", "ls"}} {
		if out := strings.TrimSpace(runCLICapture(t, d.Addr(), args...)); out != "[]" {
			t.Errorf("kaji %v: an empty list prints %s", args, out)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte("scripts:\n  - id: web\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runCLIError(d.Addr(), "script", "ls", "--cwd", dir); err == nil || !strings.Contains(err.Error(), `kaji.yaml: script "web" has no command`) {
		t.Errorf("script ls: got %v, want what is wrong with kaji.yaml", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte("scripts:\n  - id: web\n    name: web\n    command: sleep 30\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var st protocol.ScriptStatus
	if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "script", "start", "web", "--cwd", dir)), &st); err != nil || !st.Running {
		t.Fatalf("script start: %+v %v", st, err)
	}
	var host protocol.ConnectedHost
	if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "host", "add", "ws://127.0.0.1:1/ws")), &host); err != nil {
		t.Fatal(err)
	}
	repo, _ := newShipRepo(t)
	testGit(t, repo, "remote", "remove", "origin")
	testGit(t, repo, "switch", "-q", "-c", "work")
	var run struct {
		AgentID string `json:"agentId"`
	}
	if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "run", "--provider", "demo", "--cwd", dir, "hello")), &run); err != nil || run.AgentID == "" {
		t.Fatalf("run: %+v %v", run, err)
	}
	for _, args := range [][]string{
		{"script", "stop", "web", "--cwd", dir},
		{"host", "rm", host.ID},
		{"checkout", "merge-from-base", "--cwd", repo, "--base", "main"},
		{"checkout", "rename-branch", "--cwd", repo, "renamed"},
		{"stop", strings.TrimPrefix(run.AgentID, "ag-")[:6]},
	} {
		if out := runCLICapture(t, d.Addr(), args...); !json.Valid([]byte(out)) {
			t.Errorf("kaji %v prints no JSON: %s", args, out)
		}
	}
}

// config.yaml is edited on this computer, so with --host it would change the wrong daemon and claim success.
func TestDaemonConfigRefusesHost(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KAJI_HOME", home)
	for _, args := range [][]string{{"get"}, {"set", "keep_awake", "off"}, {"unset", "keep_awake"}} {
		if err := runCLIError("127.0.0.1:1", append([]string{"daemon", "config"}, args...)...); err == nil || !strings.Contains(err.Error(), "--home") {
			t.Fatalf("daemon config %v --host: %v", args, err)
		}
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("the local home was changed: %v %v", files, err)
	}
}

// These commands change files of this computer's home, which is not the one $KAJI_HOST names.
func TestLocalCommandsHeedKajiHost(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	t.Setenv("KAJI_HOME", "")
	t.Setenv("PASEO_HOME", "")
	t.Setenv("KAJI_HOST", "127.0.0.1:1")
	for _, args := range [][]string{{"set-password", "s3cret"}, {"config", "set", "keep_awake", "off"}, {"awake", "off"}, {"logs"}, {"stop", "--force"}, {"stop", "--when-idle"}} {
		if out, err := runCLI(t, append([]string{"daemon"}, args...)...); err == nil {
			t.Errorf("daemon %v with $KAJI_HOST succeeded: %s", args, out)
		}
	}
	if files, err := os.ReadDir(user); err != nil || len(files) != 0 {
		t.Fatalf("the local home was changed: %v %v", files, err)
	}
	if err := runCLIError("127.0.0.1:1", "daemon", "set-password", "s3cret"); err == nil || !strings.Contains(err.Error(), "--home") {
		t.Fatalf("daemon set-password --host: %v", err)
	}
}

// withStdin gives the commands of fn text as their standard input.
func withStdin(t *testing.T, text string, fn func()) {
	t.Helper()
	f, err := os.Open(writeTestFile(t, t.TempDir(), "stdin", text))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = old }()
	fn()
}

func TestSetPasswordFromStdin(t *testing.T) {
	home := t.TempDir()
	withStdin(t, "\n", func() {
		if out, err := runCLI(t, "--home", home, "daemon", "set-password"); err == nil || !strings.Contains(err.Error(), "no password") {
			t.Fatalf("an empty password: %v\n%s", err, out)
		}
	})
	withStdin(t, "s3cret\n", func() {
		if out, err := runCLI(t, "--home", home, "daemon", "set-password"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	})
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if !mgr.PasswordConfigured() || !mgr.VerifyPassword("s3cret") || mgr.VerifyPassword("other") {
		t.Fatal("the password from standard input was not saved")
	}
}

func TestOpenReportsFailure(t *testing.T) {
	// Without PATH the desktop app cannot be launched by accident.
	t.Setenv("PATH", t.TempDir())
	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "nosuch")} {
		if err := runCLIError("127.0.0.1:1", "open", dir); err == nil {
			t.Fatalf("kaji open %s succeeded without a daemon or an app", dir)
		}
	}
}

// The app that macOS would pick for "Kaji" may use another daemon than the chosen one.
func TestOpenLeavesOtherAppsAlone(t *testing.T) {
	c, cl := startAreaDaemon(t, "")
	bin, dir := t.TempDir(), t.TempDir()
	called := filepath.Join(bin, "called")
	if err := os.WriteFile(filepath.Join(bin, "open"), []byte("#!/bin/sh\necho \"$@\" > '"+called+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var done map[string]string
	c.run(&done, "open", dir)
	if args, err := os.ReadFile(called); err == nil {
		t.Fatalf("the directory was handed to an app: open %s", args)
	}
	if list, err := cl.ListWorkspaces(t.Context(), false); err != nil || len(list) != 1 || done["action"] != "registered" {
		t.Fatalf("workspaces = %+v, %v, output %v", list, err, done)
	}
}

func TestAttachJSON(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: filepath.Join(t.TempDir(), "home"), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var run struct {
		AgentID string `json:"agentId"`
	}
	if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "hello")), &run); err != nil || run.AgentID == "" {
		t.Fatalf("run: %+v %v", run, err)
	}
	// attach follows until the connection ends.
	time.AfterFunc(2*time.Second, func() { d.Close() })
	out, _ := runCLI(t, "--host", d.Addr(), "--json", "attach", run.AgentID)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for _, line := range lines {
		if !json.Valid([]byte(line)) {
			t.Fatalf("attach --json printed %q", line)
		}
	}
}
