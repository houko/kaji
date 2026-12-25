//go:build !js

package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/sessioncmd"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLILockFailsUntilTheSessionHoldsIt(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_SESSION_ID", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	repo := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s", out)
	}
	run := func(args ...string) (string, error) {
		return runCLI(t, append([]string{"--host", d.WSURL(), "-o", "json"}, args...)...)
	}
	var ids []string
	for range 2 {
		out, err := run("run", "--provider", "demo", "--cwd", repo, "--wait-timeout", "30s", "hello")
		var ag sessioncmd.RunResult
		if err != nil || json.Unmarshal([]byte(out), &ag) != nil || ag.SessionID == "" {
			t.Fatalf("run: %v %s", err, out)
		}
		ids = append(ids, ag.SessionID)
	}
	if out, err := run("lock", "acquire", "--cwd", repo, "--session", ids[0], "--reason", "merge"); err != nil {
		t.Fatalf("acquire: %v %s", err, out)
	}
	if _, err := run("lock", "acquire", "--cwd", repo, "--session", ids[1]); err == nil || !strings.Contains(err.Error(), "number 1 in the queue") {
		t.Fatalf("a queued acquire must fail: %v", err)
	}
	for _, step := range []struct{ verb, want string }{{"acquire", "device\n"}, {"release", "device\n"}, {"release", ""}} {
		if out, err := run("lock", step.verb, "device", "--session", ids[0], "-o", "table", "-q"); err != nil || out != step.want {
			t.Fatalf("lock %s -q = %q %v, want %q", step.verb, out, err, step.want)
		}
	}
	out, err := run("lock", "ls")
	var list []protocol.SessionLock
	if err != nil || json.Unmarshal([]byte(out), &list) != nil || len(list) != 1 || list[0].Name != "app" || list[0].Holder.SessionID != ids[0] || len(list[0].Queue) != 1 {
		t.Fatalf("ls: %v %s", err, out)
	}
	if _, err := run("lock", "release", "--cwd", repo); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("a release needs a session or --force: %v", err)
	}
	out, err = run("lock", "release", "--cwd", repo, "--force")
	var res protocol.SessionLockReleaseResult
	if err != nil || json.Unmarshal([]byte(out), &res) != nil || !res.Released || res.Next == nil || res.Next.SessionID != ids[1] {
		t.Fatalf("release --force: %v %s", err, out)
	}
}
