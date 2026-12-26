//go:build !js

package chat

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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

const folderPrompt = "Fix the ferry in a worktree of its own"

// worktreeWriter is a session that answers folderPrompt by writing a file in tree. Anything else it leaves to the demo agent.
type worktreeWriter struct {
	*providers.MockProvider
	tree string
}

func (p worktreeWriter) ID() string { return "worktree-writer" }

func (p worktreeWriter) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider, s.Label, s.Description = p.ID(), "Worktree writer", ""
	s.Models[0].Provider = p.ID()
	return s
}

func (p worktreeWriter) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if r.Prompt != folderPrompt {
		return p.MockProvider.RunTurn(ctx, r, sink)
	}
	file := filepath.Join(p.tree, "ferry.md")
	if err := os.WriteFile(file, []byte("The ferry leaves at nine.\n"), 0o644); err != nil {
		return providers.TurnResult{}, err
	}
	d := protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: file}
	id := r.TurnID + "-write"
	sink.OnToolCallStart(id, "Write", &d)
	sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, &d)
	const text = "The ferry leaves at nine now."
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

// SessionFolder covers a session that goes to work in another worktree of its repository: its conversation says where, opens that worktree as a workspace, leads there once it is one, and stops saying so when the notice is closed.
func SessionFolder(t *testing.T) {
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "harbor-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	repo, tree := filepath.Join(root, "harbor"), filepath.Join(root, "ferry-times")
	for _, args := range [][]string{{"init", "-q", "-b", "main", repo}, {"-C", repo, "-c", "user.name=Kaji", "-c", "user.email=kaji@example.com", "commit", "-q", "--allow-empty", "-m", "start"}, {"-C", repo, "worktree", "add", "-q", "-b", "ferry-times", tree}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{worktreeWriter{providers.NewMockProvider(), tree}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.Root{App: state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Harbor", InitialSession: &protocol.SessionConfig{Provider: "worktree-writer", Title: "Ferry times"}, InitialPrompt: folderPrompt})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)

	const open = "id:session-folder-open"
	app.WaitFor("id:session-folder-callout >> text:/ferry-times/", 15*time.Second)
	app.Settle()
	app.Screenshot("session-folder/notice")
	app.Press(open)
	var added string
	app.WaitUntil(15*time.Second, func() bool {
		all, err := cl.ListWorkspaces(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range all {
			if w.ID != res.Workspace.ID && filepath.Base(w.Cwd) == "ferry-times" {
				added = w.ID
			}
		}
		return added != ""
	})
	app.WaitForGone("id:session-folder-callout", 10*time.Second)

	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor(open+" >> text:Go to workspace", 10*time.Second)
	app.Press("id:session-folder-close")
	app.WaitForGone("id:session-folder-callout", 3*time.Second)
	all, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(all) != 2 {
		t.Fatalf("%d workspaces, want the two (%v)", len(all), err)
	}
}
