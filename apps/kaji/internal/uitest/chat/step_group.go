//go:build !js

package chat

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pausingSteps is a session whose turn runs commands one after another without a word: a value of run is a command to start, the next one finishes it, an empty one in place of a command lets it answer, and askStep asks the user first.
type pausingSteps struct {
	*providers.MockProvider
	run chan string
}

const (
	pausingPrompt = "Prepare the release"
	askStep       = "?"
)

func (p pausingSteps) ID() string { return "pausing-steps" }

func (p pausingSteps) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider, s.Label, s.Description = p.ID(), "Pausing steps", ""
	s.Models[0].Provider = p.ID()
	return s
}

func (p pausingSteps) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if r.Prompt != pausingPrompt {
		return p.MockProvider.RunTurn(ctx, r, sink)
	}
	next := func() (string, error) {
		select {
		case cmd := <-p.run:
			return cmd, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	for i := 0; ; i++ {
		cmd, err := next()
		if err != nil {
			return providers.TurnResult{}, err
		}
		if cmd == "" {
			break
		}
		if cmd == askStep {
			req := protocol.SessionPermissionRequest{ID: fmt.Sprintf("perm-%s-%d", r.TurnID, i), SessionID: r.SessionID, ToolName: "Bash", Title: "Publish the release", Command: "git push origin v1.4", CreatedAt: time.Now().UTC()}
			if _, err := r.AskPermissionDetailed(ctx, req); err != nil {
				return providers.TurnResult{}, err
			}
			continue
		}
		id, zero := fmt.Sprintf("%s-%d", r.TurnID, i), 0
		d := protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: cmd}
		sink.OnToolCallStart(id, "Bash", &d)
		if _, err := next(); err != nil {
			return providers.TurnResult{}, err
		}
		done := d
		done.Output, done.ExitCode = "ok", &zero
		sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, &done)
	}
	const text = "The release is ready."
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

// StepGroupStaysOpen covers the steps of a running turn: their rows stay in view from one command to the next, also while none runs, the title of the group alone names the current one and spins until the session asks the user, a group the reader closed stays closed, and a turn that ends while the reader is above the end leaves the rows where they are until the reader is back.
func StepGroupStaysOpen(t *testing.T) {
	run := make(chan string)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{pausingSteps{providers.NewMockProvider(), run}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "step-group-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Release 1.4", InitialSession: &protocol.SessionConfig{Provider: "pausing-steps", Title: "Prepare 1.4"}, InitialPrompt: pausingPrompt})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	session := res.Session.ID
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)

	const chat = "id:session-conversation"
	const group = chat + " >> id:tool-group"
	app.WaitFor(chat, 5*time.Second)
	signal := func(cmd string) {
		t.Helper()
		select {
		case run <- cmd:
		case <-time.After(10 * time.Second):
			t.Fatal("the session does not wait for its next command")
		}
	}
	// reached waits until the app has n commands, the last with status.
	reached := func(n int, status protocol.ToolCallStatus) {
		t.Helper()
		fixture.WaitState(t, app, 8*time.Second, func() bool {
			calls := slices.DeleteFunc(slices.Clone(st.TimelineSignal(session).GetUntracked()), func(r protocol.TimelineRow) bool { return r.Item.Type != protocol.TimelineToolCall })
			return len(calls) == n && calls[n-1].Item.ToolStatus == status
		})
	}
	n := 0
	start := func() string {
		t.Helper()
		n++
		cmd := fmt.Sprintf("go test ./internal/part%02d", n)
		signal(cmd)
		reached(n, protocol.ToolCallRunning)
		return cmd
	}
	finish := func() {
		t.Helper()
		signal("")
		reached(n, protocol.ToolCallCompleted)
	}
	// rows checks over the next frames that the row of cmd is in the transcript, or not.
	rows := func(cmd string, want bool, when string) {
		t.Helper()
		for range 10 {
			if got := app.Exists(chat + " >> text:" + cmd); got != want {
				t.Fatalf("%s the group shows its rows: %v, want %v", when, got, want)
			}
			app.Advance(50 * time.Millisecond)
		}
	}

	// 1. The rows stay from the second command, which makes the group, to the third, and the title keeps the step.
	first := start()
	finish()
	second := start()
	app.WaitFor(group+" >> text:Bash · "+second, 3*time.Second)
	rows(first, true, "during the second command")
	finish()
	rows(first, true, "after the second command")
	app.WaitFor(group+" >> text:Bash · "+second, 3*time.Second)
	app.Settle()
	app.Screenshot("step-group/01-between-commands")
	third := start()
	app.WaitFor(group+" >> text:Bash · "+third, 3*time.Second)
	rows(first, true, "during the third command")
	if n := len(app.Query(chat + " >> text:Bash · " + third)); n != 1 {
		t.Fatalf("the current step is named %d times, want once", n)
	}
	app.Settle()
	app.Screenshot("step-group/03-current-step")
	finish()

	// 2. The turn ends while the reader is above the end: the rows stay until the reader is back.
	for n < 24 {
		start()
		finish()
	}
	app.Settle()
	app.Scroll(chat, -300)
	app.WaitFor(chat+" >> role:button Jump to latest", 3*time.Second)
	signal("")
	app.WaitFor(chat+" >> text:The release is ready.", 8*time.Second)
	fixture.WaitState(t, app, 8*time.Second, func() bool {
		return slices.ContainsFunc(st.Sessions.GetUntracked(), func(a protocol.SessionSnapshot) bool {
			return a.ID == session && a.Status == protocol.SessionStatusIdle
		})
	})
	rows(first, true, "after the turn, with the reader above the end,")
	app.Screenshot("step-group/02-turn-ended")
	app.Press(chat + " >> role:button Jump to latest")
	app.WaitFor(chat+" >> id:turn-summary", 3*time.Second)
	app.WaitForGone(chat+" >> text:"+first, 3*time.Second)

	// 3. Closed by the reader, the group of the next turn stays closed as commands come and go.
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: session, Text: pausingPrompt}); err != nil {
		t.Fatal(err)
	}
	again := start()
	finish()
	start()
	rows(again, true, "during the next turn")
	app.Press(group)
	app.WaitForGone(chat+" >> text:"+again, 3*time.Second)
	finish()
	start()
	rows(again, false, "closed by the reader")

	// 4. Nothing turns while the session waits for an answer.
	const spinner = group + " >> role:progressbar"
	app.WaitFor(spinner, 3*time.Second)
	finish()
	signal(askStep)
	app.WaitFor("id:perm-allow-once", 8*time.Second)
	app.WaitForGone(spinner, 3*time.Second)
	app.Settle()
	app.Screenshot("step-group/04-waits-for-an-answer")
	app.Press("id:perm-allow-once")
	app.WaitFor(spinner, 8*time.Second)
}
