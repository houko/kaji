//go:build !js

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/sessioncmd"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func TestSessionCommandsHaveNoAgentNames(t *testing.T) {
	root := newRootCmd()
	for _, sub := range []string{"ls", "run", "send", "archive", "limits", "goal", "move"} {
		if cmd, _, err := root.Find([]string{"session", sub}); err != nil || cmd.CommandPath() != "kaji session "+sub {
			t.Fatalf("kaji session %s = %v %v", sub, cmd.CommandPath(), err)
		}
	}
	found := 0
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		// An arena's --agent is a coding agent to enter (provider/model), not a session.
		agentFlag := cmd.Flags().Lookup("agent") != nil && cmd.CommandPath() != "kaji arena launch"
		if cmd.Name() == "agent" || cmd.HasAlias("agent") || agentFlag {
			t.Errorf("%s still has an agent name", cmd.CommandPath())
		}
		if cmd.Flags().Lookup("session") != nil && cmd.Name() != "_agent-worker" {
			found++
		}
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	walk(root)
	if found != 17 {
		t.Errorf("%d commands take a session flag, want 17", found)
	}
}

func TestCLISessionNamesAgainstADaemon(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_SESSION_ID", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	run := func(args ...string) string {
		t.Helper()
		out, err := runCLI(t, append([]string{"--host", d.WSURL()}, args...)...)
		if err != nil {
			t.Fatalf("kaji %s: %v %s", strings.Join(args, " "), err, out)
		}
		return out
	}
	var res sessioncmd.RunResult
	out := run("-o", "json", "session", "run", "--provider", "demo", "--cwd", t.TempDir(), "--wait-timeout", "30s", "hello")
	if err := json.Unmarshal([]byte(out), &res); err != nil || !strings.HasPrefix(res.SessionID, "se-") {
		t.Fatalf("no session ID: %v %s", err, out)
	}
	if out := run("-o", "table", "session", "ls"); !strings.Contains(out, "SESSION ID") || !strings.Contains(out, res.SessionID) {
		t.Fatalf("kaji session ls = %s", out)
	}
	run("-o", "json", "heartbeat", "create", "--session", res.SessionID, "--every", "1h", "check CI")
	if out := run("-o", "json", "heartbeat", "ls", "--session", res.SessionID); !strings.Contains(out, "check CI") {
		t.Fatalf("heartbeats = %s", out)
	}
	if out := run("-o", "json", "daemon", "awake", "session"); !strings.Contains(out, `"session"`) {
		t.Fatalf("awake session = %s", out)
	}
}
