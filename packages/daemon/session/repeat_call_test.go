//go:build !js

package session

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRepeatGuardCountsOnlyIdenticalCallsInARow(t *testing.T) {
	shell := func(cmd string) *protocol.ToolCallDetail {
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: cmd, RawInput: map[string]any{"command": cmd}}
	}
	mcp := func(input map[string]any) *protocol.ToolCallDetail {
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: input}
	}
	out := func(text string) *protocol.ToolCallDetail {
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Output: text}
	}
	type call struct {
		tool    string
		in, out *protocol.ToolCallDetail
	}
	same := func(c call) func(int) call { return func(int) call { return c } }
	exit0 := 0
	for _, c := range []struct {
		name string
		call func(i int) call
		stop bool
	}{
		{"same command", same(call{"Bash", shell("rm -rf build"), out("(no output)")}), true},
		{"no output but an exit code", same(call{"shell", shell("true"), &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, ExitCode: &exit0}}), true},
		{"same read", same(call{"Read", &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "a.go", RawInput: map[string]any{"file_path": "a.go"}}, out("package a")}), true},
		{"new output", func(i int) call { return call{"Bash", shell("go test"), out(fmt.Sprint(i))} }, false},
		{"new input", func(i int) call {
			return call{"TodoWrite", mcp(map[string]any{"todos": i}), out("Todos have been modified")}
		}, false},
		{"another call in between", func(i int) call { return call{"Bash", shell([]string{"go vet", "go test"}[i%2]), out("FAIL")} }, false},
		{"unknown input", same(call{"edit", &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "a.go"}, out("ok")}), false},
		{"unknown result", same(call{"search", mcp(map[string]any{"q": "x"}), out("")}), false},
		{"polling command", same(call{"Bash", shell("sleep 30; gh pr checks 12"), out("pending")}), false},
		{"asks a service", same(call{"Bash", shell("gh pr checks 12"), out("build pending")}), false},
		{"asks a service through a shell", same(call{"shell", shell(`bash -lc "cd app && gh run view 9 --json status | jq .status"`), out("in_progress")}), false},
		{"names a service's tool", same(call{"Bash", shell("grep gh pr.txt"), out("gh")}), true},
		{"background output", same(call{"BashOutput", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, RawInput: map[string]any{"bash_id": "1"}}, out("running")}), false},
		{"wait for a session", same(call{"mcp__kaji__wait_for_session", mcp(map[string]any{"id": "se-1"}), out("still running")}), false},
		{"read a session", same(call{"mcp__kaji__read_session", mcp(map[string]any{"id": "se-1"}), out("working")}), false},
		{"scroll a page", same(call{"mcp__kaji__browser_scroll", mcp(map[string]any{"dy": 400}), out("scrolled")}), false},
		{"title that names a file", same(call{"cat status.go", shell("cat status.go"), out("package x")}), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, now := repeatGuard{max: 4}, time.Now()
			stopped := 0
			for i := range 12 {
				call, id := c.call(i), fmt.Sprint(i)
				g.started(id, call.in, now)
				if g.finished(id, call.tool, protocol.ToolCallCompleted, call.out, now) && stopped == 0 {
					stopped = i + 1
				}
			}
			if want := map[bool]int{true: 4}[c.stop]; stopped != want {
				t.Errorf("stopped at call %d, want %d", stopped, want)
			}
			if len(g.inputs) != 0 {
				t.Errorf("kept the input of %d finished calls", len(g.inputs))
			}
		})
	}
	off, now := repeatGuard{}, time.Now()
	for i := range 50 {
		id := fmt.Sprint(i)
		off.started(id, shell("ls"), now)
		if off.finished(id, "Bash", protocol.ToolCallCompleted, out("a"), now) {
			t.Fatal("stopped while off")
		}
	}

	for _, c := range []struct {
		name       string
		runs, wait time.Duration
		stop       bool
	}{
		{"called again at once", time.Second, 5 * time.Second, true},
		{"slow call, called again at once", 5 * time.Minute, 5 * time.Second, true},
		{"looked again after a pause", time.Second, repeatPause + time.Second, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, now, stopped := repeatGuard{max: 4}, time.Now(), false
			for i := range 12 {
				id := fmt.Sprint(i)
				g.started(id, shell("tail -1 build.log"), now)
				now = now.Add(c.runs)
				stopped = g.finished(id, "Bash", protocol.ToolCallCompleted, out("compiling"), now) || stopped
				now = now.Add(c.wait)
			}
			if stopped != c.stop {
				t.Errorf("stopped = %v, want %v", stopped, c.stop)
			}
		})
	}
}

// repeatProvider runs one command until its turn is stopped, or a hundred times.
type repeatProvider struct{ turnLimitProvider }

func (p *repeatProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if !strings.Contains(req.Prompt, "loop") {
		return p.turnLimitProvider.RunTurn(ctx, req, sink)
	}
	for i := range 100 {
		id := fmt.Sprintf("call-%d", i)
		sink.OnToolCallStart(id, "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "make", RawInput: map[string]any{"command": "make"}})
		sink.OnToolCallUpdate(id, protocol.ToolCallFailed, &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Output: "no rule to make target"})
		select {
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	return providers.TurnResult{LastText: "done"}, nil
}

func TestTurnRepeatingOneCallIsStopped(t *testing.T) {
	run := func(calls int) (*Manager, protocol.SessionSnapshot) {
		mgr, _ := newRewindTestManager(t, &repeatProvider{})
		mgr.limits.grace = time.Second
		mgr.SetLimitConfig(func() protocol.DaemonConfig { return protocol.DaemonConfig{TurnRepeatCalls: calls} })
		ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "loop"})
		snap, _ := mgr.Get(ag.ID)
		return mgr, snap
	}
	errorRow := func(mgr *Manager, id string) *protocol.TimelineItem {
		for _, r := range activeRows(t, mgr, id) {
			if r.Item.Type == protocol.TimelineError {
				return &r.Item
			}
		}
		return nil
	}

	mgr, snap := run(5)
	if snap.Status != protocol.SessionStatusError {
		t.Fatalf("status = %s", snap.Status)
	}
	row := errorRow(mgr, snap.ID)
	if row == nil || row.ErrorCode != protocol.ErrorCodeTurnRepeated || row.Repeat == nil || *row.Repeat != (protocol.TurnRepeat{Tool: "Bash", Calls: 5}) {
		t.Fatalf("error row = %+v", row)
	}
	// Clients that do not know the code show the text, and none may take the stop for a limit.
	if row.Limit != nil || !strings.Contains(row.Text, "Bash ran 5 times in a row") {
		t.Errorf("row text = %q, limit %+v", row.Text, row.Limit)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: snap.ID, Text: "go on"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, snap.ID)
	if snap, _ = mgr.Get(snap.ID); snap.Status != protocol.SessionStatusIdle {
		t.Errorf("the next turn ended as %s", snap.Status)
	}

	mgr, snap = run(0)
	if row := errorRow(mgr, snap.ID); snap.Status != protocol.SessionStatusIdle || row != nil {
		t.Errorf("with the guard off: status %s, error %+v", snap.Status, row)
	}
}
