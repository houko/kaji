//go:build !js

package chat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

const testsPrompt = "Run the tests"

// loudCommand is an agent whose command prints whatever print receives and ends once print is closed; its turn goes on until the test ends.
type loudCommand struct {
	*providers.MockProvider
	print chan string
}

func (p loudCommand) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if r.Prompt != testsPrompt {
		return p.MockProvider.RunTurn(ctx, r, sink)
	}
	sink.OnAssistantDelta("I run the whole suite.")
	id, status := r.TurnID+"-tests", protocol.ToolCallRunning
	d := protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "make test"}
	sink.OnToolCallStart(id, "Bash", &d)
	for status == protocol.ToolCallRunning {
		select {
		case text, more := <-p.print:
			d.Output += text
			if !more {
				one := 1
				d.ExitCode, status = &one, protocol.ToolCallFailed
			}
			update := d
			sink.OnToolCallUpdate(id, status, &update)
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		}
	}
	<-ctx.Done()
	return providers.TurnResult{}, ctx.Err()
}

func passedTests(from, to int) string {
	var b strings.Builder
	for i := from; i < to; i++ {
		fmt.Fprintf(&b, "ok    harbor/part%04d    0.%03ds\n", i, i%1000)
	}
	return b.String()
}

// CommandOutputEnd covers the output of a long command: opened while it runs it shows its last line, leaves a reader who scrolled up where they are, and follows again at the end; and what is too long to keep loses its middle, so the failure at the end is there.
func CommandOutputEnd(t *testing.T) {
	print := make(chan string)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{loudCommand{providers.NewMockProvider(), print}}})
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
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "output-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "harbor")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: testsPrompt, InitialSession: &protocol.SessionConfig{Provider: "demo", Title: testsPrompt}, InitialPrompt: testsPrompt})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)

	const output = "id:session-conversation >> id:tool-log"
	say := func(text string) {
		t.Helper()
		select {
		case print <- text:
		case <-time.After(10 * time.Second):
			t.Fatal("no command waits to print")
		}
	}
	shows := func(line string) {
		t.Helper()
		app.WaitFor(output+" >> text:/"+line+"/", 8*time.Second)
		app.Settle()
	}
	view := func() *nsgotest.View { return app.Find(output) }
	atEnd := func(when string) {
		t.Helper()
		if v := view(); v.Offset.Y <= 0 || v.Offset.Y+v.Frame.Size.Height < v.Content.Height-2 {
			t.Fatalf("%s the output is at %v of %v in %v, not at its last line", when, v.Offset.Y, v.Content.Height, v.Frame.Size.Height)
		}
	}

	// 1. Opened while the command runs, the output shows its last line and goes on with it.
	app.WaitFor("id:session-conversation >> id:tool-inspect-bash", 8*time.Second)
	say(passedTests(0, 60))
	app.WaitUntil(8*time.Second, func() bool {
		if !app.Exists(output) {
			app.Press("id:session-conversation >> label:/^Bash/ >> nth=0")
		}
		return app.Exists(output)
	})
	shows("part0059")
	atEnd("opened,")
	say(passedTests(60, 90))
	shows("part0089")
	atEnd("with more printed,")
	app.Screenshot("command-output/01-running")

	// 2. A reader who scrolled up stays there.
	end := view().Offset.Y
	app.Scroll(output, -300)
	// A real window gets the scroll as a wheel event, which can arrive after Scroll returns.
	app.WaitUntil(3*time.Second, func() bool { return view().Offset.Y < end })
	app.Settle()
	at := view().Offset.Y
	say(passedTests(90, 120))
	shows("part0119")
	if now := view().Offset.Y; now != at {
		t.Fatalf("the output moved from %v to %v under the reader", at, now)
	}

	// 3. Back at the end it follows again, through more than Kaji keeps.
	app.Scroll(output, 100000)
	say(passedTests(120, 6000))
	shows("part5999")
	atEnd("back at the end,")
	say("FAIL  harbor/upload    2.310s\n2 of 6001 tests failed\n")
	shows("2 of 6001 tests failed")
	close(print)
	fixture.WaitState(t, app, 8*time.Second, func() bool {
		return slices.ContainsFunc(st.TimelineSignal(res.Session.ID).GetUntracked(), func(r protocol.TimelineRow) bool {
			return r.Item.ToolStatus == protocol.ToolCallFailed
		})
	})
	app.Settle()
	atEnd("over,")
	if !app.Exists(output+" >> text:/truncated/") || !app.Exists(output+" >> text:/part0000/") {
		t.Fatal("the output does not say that its middle is left out, or lost its start")
	}
	app.Screenshot("command-output/02-end-kept")
}
