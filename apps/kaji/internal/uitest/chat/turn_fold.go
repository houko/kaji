//go:build !js

package chat

import (
	"context"
	"fmt"
	"math"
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

// stepsPerTurn is long enough that a turn does not fit the chat.
const stepsPerTurn = 12

// longPrompts are what longTurns works on; anything else it is asked, such as a title, it leaves to the demo agent.
var longPrompts = []string{"Parsing", "Writing", "Indexing", "Cleanup"}

// longTurns is a session whose turns run stepsPerTurn commands, saying what each is for, and answer once finish lets them.
type longTurns struct {
	*providers.MockProvider
	finish chan struct{}
}

func (p longTurns) ID() string { return "long-turns" }

func (p longTurns) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider, s.Label, s.Description = p.ID(), "Long turns", ""
	s.Models[0].Provider = p.ID()
	return s
}

func (p longTurns) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if !slices.Contains(longPrompts, r.Prompt) {
		return p.MockProvider.RunTurn(ctx, r, sink)
	}
	for i := range stepsPerTurn {
		sink.OnAssistantDelta(fmt.Sprintf("%s, step %d of %d.", r.Prompt, i+1, stepsPerTurn))
		id, zero := fmt.Sprintf("%s-%d", r.TurnID, i), 0
		d := protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: fmt.Sprintf("go test ./internal/part%02d", i+1), Output: "ok", ExitCode: &zero}
		sink.OnToolCallStart(id, "Bash", &d)
		sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, &d)
	}
	select {
	case <-p.finish:
	case <-ctx.Done():
		return providers.TurnResult{}, ctx.Err()
	}
	text := r.Prompt + " is done."
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

// TurnFoldWaitsForReader covers a turn that ends while the reader is above the end of the transcript: its rows stay as they are and nothing moves, through a next turn too, and the turns fold once the reader is back at the end, by scrolling or with the jump button, which the transcript then stays at. Opening another session and coming back leaves nothing unfolded.
func TurnFoldWaitsForReader(t *testing.T) {
	finish := make(chan struct{})
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{longTurns{providers.NewMockProvider(), finish}}})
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
	dir, err := os.MkdirTemp("/tmp", "turn-fold-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Faster import", InitialSession: &protocol.SessionConfig{Provider: "long-turns", Title: "Speed up the import"}, InitialPrompt: "Parsing"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	session := res.Session.ID
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)

	const chat = "id:session-conversation"
	app.WaitFor(chat, 5*time.Second)
	folds := func() int { return len(app.Query(chat + " >> id:turn-summary")) }
	transcript := func() *nsgotest.View { return app.Find(chat).Children[0] }
	atEnd := func() bool {
		v := transcript()
		return v.Offset.Y+v.Frame.Size.Height >= v.Content.Height-2
	}
	running := func(prompt string) {
		t.Helper()
		app.WaitFor(fmt.Sprintf("%s >> text:/%s, step %d of/", chat, prompt, stepsPerTurn), 8*time.Second)
	}
	// end lets the running turn answer and waits until the app shows the session as idle.
	end := func(prompt string) {
		t.Helper()
		select {
		case finish <- struct{}{}:
		case <-time.After(10 * time.Second):
			t.Fatal("no turn waits to finish")
		}
		app.WaitFor(fmt.Sprintf("%s >> text:%s is done.", chat, prompt), 8*time.Second)
		fixture.WaitState(t, app, 8*time.Second, func() bool {
			return slices.ContainsFunc(st.Sessions.GetUntracked(), func(a protocol.SessionSnapshot) bool {
				return a.ID == session && a.Status == protocol.SessionStatusIdle
			})
		})
		app.Settle()
	}
	send := func(prompt string) {
		t.Helper()
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: session, Text: prompt}); err != nil {
			t.Fatal(err)
		}
		running(prompt)
	}
	// readUp leaves the end of the transcript, as the jump button showing says.
	readUp := func() {
		t.Helper()
		app.Settle()
		app.Scroll(chat, -300)
		app.WaitFor(chat+" >> role:button Jump to latest", 3*time.Second)
	}
	// foldedAtEnd waits for want folded turns and checks over the next frames that the transcript rests at its end.
	foldedAtEnd := func(want int) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return folds() == want })
		app.Settle()
		for range 10 {
			if !atEnd() || folds() != want || app.Exists(chat+" >> role:button Jump to latest") {
				v := transcript()
				t.Fatalf("back at the end: %d folded turns, want %d, at %v of %v in %v", folds(), want, v.Offset.Y, v.Content.Height, v.Frame.Size.Height)
			}
			app.Advance(50 * time.Millisecond)
		}
	}

	// 1. The turn ends while the reader is above it: every row stays, and where it was.
	running("Parsing")
	readUp()
	app.Screenshot("turn-fold/01-reading")
	at := transcript().Offset.Y
	end("Parsing")
	app.Screenshot("turn-fold/02-turn-ended")
	kept := func(prompt string) {
		t.Helper()
		if n := folds(); n != 0 {
			t.Fatalf("%d turns folded while the reader is above the end", n)
		}
		for i := range stepsPerTurn {
			if row := fmt.Sprintf("%s >> text:%s, step %d of %d.", chat, prompt, i+1, stepsPerTurn); !app.Exists(row) {
				t.Fatalf("%q is gone while the reader is above the end", row)
			}
		}
		if now := transcript().Offset.Y; math.Abs(float64(now-at)) > 1 {
			t.Fatalf("the transcript moved from %v to %v under the reader", at, now)
		}
	}
	kept("Parsing")

	// 2. The next turn starts and ends meanwhile: neither folds.
	send("Writing")
	end("Writing")
	kept("Parsing")
	kept("Writing")

	// 3. Back at the end both fold, and the shorter transcript stays there.
	// One scroll stops short of the end in a macOS window: https://github.com/nsgo-dev/nsgo/issues/5890
	for i := 0; i < 5 && !atEnd(); i++ {
		app.Scroll(chat, 100000)
	}
	foldedAtEnd(2)
	app.Screenshot("turn-fold/03-back-at-the-end")

	// 4. The jump button goes back as well.
	send("Indexing")
	readUp()
	end("Indexing")
	if n := folds(); n != 2 {
		t.Fatalf("%d folded turns while the reader is above the end, want 2", n)
	}
	app.Press(chat + " >> role:button Jump to latest")
	foldedAtEnd(3)

	// 5. Another session and back: the turn the reader left unfolded is folded.
	send("Cleanup")
	readUp()
	end("Cleanup")
	if n := folds(); n != 3 {
		t.Fatalf("%d folded turns while the reader is above the end, want 3", n)
	}
	other, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: res.Workspace.ID, Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Title: "Review the import"}})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:session-tab-"+other.ID, 5*time.Second)
	app.Press("id:session-tab-" + other.ID)
	app.WaitForGone(chat+" >> text:Cleanup is done.", 5*time.Second)
	app.Press("id:session-tab-" + session)
	app.WaitFor(chat+" >> text:Cleanup is done.", 5*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return folds() == 4 })
}
