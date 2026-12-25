//go:build !js

package gitops

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnDiffFileTree covers the per-turn diff: the chat's change chip under a finished turn, the Latest turn scope showing only that turn's files beside a file tree, file collapse remembered per scope, and Hide tests.
func TurnDiffFileTree(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 860)
	const scopeWorkingTree, scopeLatestTurn = "diff-scope-working_tree", "diff-scope-latest-turn"

	workDir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(workDir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixture.RunGitT(t, workDir, "init", "-b", "main")
	write("app.go", "package app\n")
	fixture.RunGitT(t, workDir, "add", "-A")
	fixture.RunGitT(t, workDir, "commit", "-m", "initial")
	// Uncommitted work from before the turn: it is a working tree change, not the turn's.
	write("notes.md", "# Notes\n")

	app.WaitFor("id:welcome-open-project", 3*time.Second)
	app.Press("id:welcome-open-project")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Type("id:new-ws-path", workDir)
	app.Type("id:new-ws-title", "TurnDiff")
	fixture.ChooseNewWorkspaceProvider(app, "Kaji Demo Agent")
	app.Type("id:new-ws-prompt", "Run shell verification with permission")
	app.Press("id:new-ws-submit")

	// The turn pauses on its permission prompt; the edits made now belong to it.
	app.WaitFor("id:perm-allow-once", 8*time.Second)
	// The dialog closes when the daemon answers, between steps, and its closing cover takes presses until its OnTransitionEnd runs. On a target the core times that end on the test clock, which a WaitFor that already matched does not move, so a press made now lands on the cover; waiting for the dialog to go takes the frames that end it.
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)
	write("app.go", "package app\n\nfunc App() {}\n")
	write("internal/feature/feature.go", "package feature\n\nfunc Feature() int { return 1 }\n")
	write("internal/feature/feature_test.go", "package feature\n\nimport \"testing\"\n\nfunc TestFeature(t *testing.T) {}\n")
	app.Press("id:perm-allow-once")
	app.WaitFor("text:Analysis for", 8*time.Second)

	// The daemon stored the turn's end checkpoint and stat on the prompt row, and the finished turn's reply carries its change chip.
	turnID := finishedTurnID(t, d, 3, 10, 0)
	chip := "id:turn-diff-chip-" + turnID
	app.WaitFor(chip, 8*time.Second)
	app.Settle()
	app.Screenshot("turn-diff-file-tree/chat-turn-chip")

	// The chip opens the diff pane on that turn: its three files, not the earlier notes.md.
	app.Press(chip)
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:diff-file-tree", 5*time.Second)
	app.WaitFor("id:diff-file-internal/feature/feature.go", 5*time.Second)
	app.WaitFor("id:diff-file-internal/feature/feature_test.go", 3*time.Second)
	app.WaitFor("id:diff-file-app.go", 3*time.Second)
	app.WaitForGone("id:diff-file-notes.md", 3*time.Second)
	app.WaitFor(`id:diff-file-tree >> label:"internal/feature"`, 3*time.Second)
	app.Settle()
	app.Screenshot("turn-diff-file-tree/diff-turn-tree")

	// The working tree scope includes notes.md again.
	app.Press("id:diff-mode-select")
	app.WaitFor("id:"+scopeLatestTurn, 3*time.Second)
	app.Settle()
	app.Screenshot("turn-diff-file-tree/diff-scope-picker")
	app.Key("escape")
	app.Press("id:diff-mode-select")
	app.Press("id:" + scopeWorkingTree)
	app.WaitFor("id:diff-file-notes.md", 5*time.Second)

	// Back on Latest turn, only the turn's files show.
	app.Press("id:diff-mode-select")
	app.Press("id:" + scopeLatestTurn)
	app.WaitForGone("id:diff-file-notes.md", 5*time.Second)
	app.WaitFor("id:diff-file-app.go", 5*time.Second)

	// Collapsing a file in the turn scope is remembered for that scope.
	app.WaitFor("id:diff-file-app.go >> id:diff-viewer", 5*time.Second)
	app.Press("id:diff-file-toggle-app.go")
	app.WaitForGone("id:diff-file-app.go >> id:diff-viewer", 3*time.Second)
	app.Press("id:diff-mode-select")
	app.Press("id:" + scopeWorkingTree)
	app.WaitFor("id:diff-file-notes.md", 5*time.Second)
	app.WaitFor("id:diff-file-app.go >> id:diff-viewer", 5*time.Second)
	app.Press("id:diff-mode-select")
	app.Press("id:" + scopeLatestTurn)
	app.WaitForGone("id:diff-file-notes.md", 5*time.Second)
	app.WaitFor("id:diff-file-app.go", 5*time.Second)
	app.WaitForGone("id:diff-file-app.go >> id:diff-viewer", 3*time.Second)

	// Hide tests leaves the test file out of the tree and the stack.
	app.Press("id:diff-hide-tests")
	app.WaitForGone("id:diff-file-internal/feature/feature_test.go", 3*time.Second)
	app.WaitForGone(`id:diff-file-tree >> label:"internal/feature/feature_test.go"`, 3*time.Second)
	app.WaitFor("id:diff-file-internal/feature/feature.go", 3*time.Second)

	// Marking a file viewed collapses it.
	app.Press("id:diff-file-viewed-internal/feature/feature.go")
	app.WaitForGone("id:diff-file-internal/feature/feature.go >> id:diff-viewer", 3*time.Second)
	app.Settle()
	app.Screenshot("turn-diff-file-tree/diff-hide-tests-collapsed")
}

// finishedTurnID waits for the only session's turn to get its end checkpoint and checks the turn's diff stat.
func finishedTurnID(t *testing.T, d *server.Daemon, files, additions, deletions int) string {
	t.Helper()
	cl := fixture.DialTestDaemon(t, d)
	deadline := time.Now().Add(10 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		sessions, err := cl.ListSessions(ctx, "", false)
		var turn *protocol.TimelineItem
		if err == nil && len(sessions) == 1 {
			resp, ferr := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessions[0].ID, Limit: 200})
			err = ferr
			for i := range resp.Rows {
				if it := resp.Rows[i].Item; it.CheckpointRef != "" && it.EndCheckpointRef != "" {
					turn = &it
				}
			}
		}
		cancel()
		if turn != nil {
			st := turn.TurnDiff
			if st == nil || st.Files != files || st.Additions != additions || st.Deletions != deletions || st.SharedWorktree {
				t.Fatalf("turn stat = %+v, want %d files +%d -%d", st, files, additions, deletions)
			}
			return turn.TurnID
		}
		if time.Now().After(deadline) {
			t.Fatalf("no finished turn with checkpoints (err %v)", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
