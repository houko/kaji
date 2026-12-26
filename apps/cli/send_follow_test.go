//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSendWithoutWaitingFollowsAChild has a session send work to others from its own shell.
func TestSendWithoutWaitingFollowsAChild(t *testing.T) {
	f := newConversationFixture(t)
	lead := f.run("--cwd", t.TempDir(), "hello")
	child := f.runFrom(lead, "--provider", "demo", "--cwd", t.TempDir(), "--wait-timeout", "30s", "hello")
	other := f.run("--cwd", t.TempDir(), "hello")

	t.Setenv("KAJI_HOST", f.d.WSURL())
	send := func(from string, args ...string) {
		t.Helper()
		t.Setenv("KAJI_SESSION_ID", from)
		cmdutil.FlagHost, cmdutil.FlagHome, cmdutil.FlagOn = "", "", ""
		if out, err := runCLI(t, append([]string{"-o", "json", "send"}, args...)...); err != nil {
			t.Fatalf("send %v from %s: %v %s", args, from, err, out)
		}
	}
	idle := func(id string) bool { return f.session(id).Status == protocol.SessionStatusIdle }
	told := func(id string) (n int) {
		t.Helper()
		tl, err := f.cl.FetchTimeline(f.ctx, protocol.FetchTimelineRequest{SessionID: id, Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range tl.Rows {
			if r.Item.ToolName == "session_finished" {
				n++
			}
		}
		return n
	}
	send(lead, other, "--no-wait", "to a stranger")
	send(lead, child, "--no-wait", "--notify=false", "nothing to hear about")
	send(child, lead, "--no-wait", "half done")
	f.until("everyone to be done", func() bool { return idle(lead) && idle(child) && idle(other) })
	send(lead, child, "--no-wait", "the next round")
	f.until("the parent to hear about its child", func() bool { return told(lead) > 0 && idle(lead) })
	if parent, sub := told(lead), told(child); parent != 1 || sub != 0 {
		t.Fatalf("the parent was told %d times and the child %d times, want 1 and 0", parent, sub)
	}
}
