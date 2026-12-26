//go:build !js

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/sessioncmd"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIQuestionFlow(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cli := func(args ...string) string {
		t.Helper()
		out, err := runCLI(t, append([]string{"--host", d.WSURL(), "-o", "json"}, args...)...)
		if err != nil {
			t.Fatalf("kaji %v: %v\n%s", args, err, out)
		}
		return out
	}
	for _, c := range []struct{ prompt, kind, reply, want string }{
		{"please ask a question", "question", "2", "PostgreSQL"},
		{"write a plan", "plan", "", "Plan approved"},
	} {
		// A question ends the wait of run instead of blocking it for good.
		var run sessioncmd.RunResult
		_ = json.Unmarshal([]byte(cli("run", "--provider", "demo", "--cwd", t.TempDir(), c.prompt)), &run)
		if run.Status != "question" {
			t.Fatalf("%s: run = %+v", c.prompt, run)
		}
		var res sessioncmd.WaitResult
		_ = json.Unmarshal([]byte(cli("wait", run.SessionID, "--timeout", "20s")), &res)
		if res.Status != "question" || !strings.Contains(res.Message, "kaji question") {
			t.Fatalf("%s: wait = %+v", c.prompt, res)
		}
		var pending []protocol.SessionQuestionRequest
		if err := json.Unmarshal([]byte(cli("question", "ls")), &pending); err != nil || len(pending) != 1 || pending[0].SessionID != run.SessionID || pending[0].Kind != c.kind {
			t.Fatalf("%s: question ls = %+v %v", c.prompt, pending, err)
		}
		if c.kind == "plan" {
			cli("question", "approve", run.SessionID)
		} else {
			cli("question", "answer", run.SessionID, c.reply)
		}
		_ = json.Unmarshal([]byte(cli("wait", run.SessionID, "--timeout", "20s")), &res)
		if res.Status != "done" || !strings.Contains(res.Message, c.want) {
			t.Fatalf("%s: result = %+v", c.prompt, res)
		}
	}
	if out := cli("question", "ls"); strings.TrimSpace(out) != "[]" {
		t.Fatalf("answered questions are still listed: %s", out)
	}
}

func TestMatchProject(t *testing.T) {
	dir := t.TempDir()
	projects := []protocol.Project{{ID: "p1", Name: "Shop", Path: dir}, {ID: "p2", Name: "api", Path: "/srv/a"}, {ID: "p3", Name: "API", Path: "/srv/b"}}
	for ref, want := range map[string]string{"p2": "p2", "shop": "p1", dir: "p1", dir + "/": "p1", "/srv/b": "p3"} {
		if got, err := matchProject(projects, ref); err != nil || got != want {
			t.Errorf("%q = %q %v, want %q", ref, got, err, want)
		}
	}
	for ref, want := range map[string]string{"api": "p2, p3", "nope": "not found"} {
		if _, err := matchProject(projects, ref); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", ref, err)
		}
	}
}

func TestCheckStudioAction(t *testing.T) {
	for _, c := range []struct {
		req   protocol.StudioControl
		fails string
	}{
		{protocol.StudioControl{Action: "handoff"}, ""},
		{protocol.StudioControl{Action: "hand-off"}, "unknown action"},
		{protocol.StudioControl{Action: "note"}, "--note"},
		{protocol.StudioControl{Action: "note", Assignment: "use the new API"}, ""},
		{protocol.StudioControl{Action: "run-action"}, "--action-id"},
	} {
		if err := checkStudioAction(c.req); (err == nil) != (c.fails == "") || err != nil && !strings.Contains(err.Error(), c.fails) {
			t.Errorf("%+v: %v", c.req, err)
		}
	}
}
