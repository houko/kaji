//go:build !js

package chat

import (
	"context"
	"os"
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

const mixedPrompt = "Check the release"

// mixedSteps is an agent whose turn runs a command that works, one that fails and one that is canceled, then one that ends, with the answer, once finish lets it.
type mixedSteps struct {
	*providers.MockProvider
	finish chan struct{}
}

func (p mixedSteps) ID() string { return "mixed-steps" }

func (p mixedSteps) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider, s.Label, s.Description = p.ID(), "Mixed steps", ""
	s.Models[0].Provider = p.ID()
	return s
}

func (p mixedSteps) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if r.Prompt != mixedPrompt {
		return p.MockProvider.RunTurn(ctx, r, sink)
	}
	zero, two := 0, 2
	for _, step := range []struct {
		command, output string
		status          protocol.ToolCallStatus
		exit            *int
	}{
		{"go build ./...", "", protocol.ToolCallCompleted, &zero},
		{"go vet ./...", "import.go:12: unreachable code", protocol.ToolCallFailed, &two},
		{"go test ./slow", "", protocol.ToolCallCanceled, nil},
		{"go test ./...", "ok", protocol.ToolCallRunning, nil},
	} {
		id := r.TurnID + step.command
		d := protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: step.command}
		sink.OnToolCallStart(id, "Bash", &d)
		if step.status == protocol.ToolCallRunning {
			select {
			case <-p.finish:
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			}
			step.status, step.exit = protocol.ToolCallCompleted, &zero
		}
		d.Output, d.ExitCode = step.output, step.exit
		sink.OnToolCallUpdate(id, step.status, &d)
	}
	const text = "One check needs your attention."
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

// ToolRowStatus covers what a step says of itself: nothing once it worked, a sign with the reason once it failed, a spinner while it runs and a word for the rest, in the app's language, and the folded turn says how many failed.
func ToolRowStatus(t *testing.T) {
	for _, tc := range []struct{ lang, completed, running, failed, canceled, summary string }{
		{"en", "Completed", "Running", "Failed, exit code 2", "Canceled", "Ran 4 commands · 1 failed"},
		{"ja", "完了", "実行中", "失敗、終了コード 2", "キャンセル", "4個のコマンドを実行 · 1件失敗"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			finish := make(chan struct{})
			d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{mixedSteps{providers.NewMockProvider(), finish}}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.Close() })
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return shell.Root{App: state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})}
			}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(map[string]string{"kaji.language": `{"version":0,"value":"` + tc.lang + `"}`}))
			app.WaitFor("id:welcome-start-demo", 3*time.Second)

			cl := fixture.DialTestDaemon(t, d)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			// A short neutral path keeps the machine's temp directory out of screenshots.
			dir, err := os.MkdirTemp("/tmp", "tool-status-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Release 1.4", InitialSession: &protocol.SessionConfig{Provider: "mixed-steps", Title: "Check 1.4"}, InitialPrompt: mixedPrompt})
			if err != nil || res.Session == nil {
				t.Fatalf("create workspace: %v", err)
			}
			fixture.RevealRow(app, res.Workspace.ID)
			app.Press("id:ws-row-" + res.Workspace.ID)

			const chat = "id:session-conversation"
			app.WaitFor(chat+" >> id:tool-status-running", 10*time.Second)
			app.WaitUntil(3*time.Second, func() bool {
				words := app.Query(chat + " >> id:tool-status-text")
				return len(words) == 1 && words[0].Text == tc.canceled
			})
			for id, want := range map[string]string{"tool-status-running": tc.running, "tool-status-failed": tc.failed, "tool-status-completed": tc.completed} {
				marks := app.Query(chat + " >> id:" + id)
				if len(marks) != 1 || marks[0].Props.Label != want {
					t.Errorf("%d of %s, want one that says %q", len(marks), id, want)
				}
			}
			for _, word := range []string{"completed", "failed", "running", "canceled", tc.completed} {
				if app.Exists(chat + " >> text:/^" + word + "$/") {
					t.Errorf("a step shows %q", word)
				}
			}
			app.Settle()
			app.Screenshot("tool-status/" + tc.lang + "-steps")

			app.Press(chat + " >> id:tool-inspect-bash >> nth=1")
			app.WaitFor("id:tool-details-dialog >> id:tool-status-failed", 3*time.Second)
			app.Key("escape")
			app.WaitForGone("id:tool-details-dialog", 3*time.Second)

			select {
			case finish <- struct{}{}:
			case <-time.After(10 * time.Second):
				t.Fatal("the turn does not wait to finish")
			}
			app.WaitFor(chat+" >> id:turn-summary >> text:"+tc.summary, 8*time.Second)
			app.Settle()
			app.Screenshot("tool-status/" + tc.lang + "-folded")
		})
	}
}
