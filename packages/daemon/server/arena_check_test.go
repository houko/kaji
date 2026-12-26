//go:build unix && !js

package server_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func waitArenaCheck(t *testing.T, cl *client.Client, id string, ok func(*protocol.ArenaCheck) bool) *protocol.ArenaCheck {
	t.Helper()
	var last *protocol.ArenaCheck
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		list, err := cl.ListWorkspaces(t.Context(), true)
		if err != nil {
			t.Fatal(err)
		}
		for _, ws := range list {
			if ws.ID == id {
				last = ws.ArenaCheck
			}
		}
		if last != nil && ok(last) {
			return last
		}
	}
	t.Fatalf("check of %s stayed %+v", id, last)
	return nil
}

func settled(status string) func(*protocol.ArenaCheck) bool {
	return func(c *protocol.ArenaCheck) bool { return c.Status == status && c.FinishedAt != nil }
}

func TestArenaCheckJudgesEachEntry(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	cl, repo := arenaDaemon(t)
	req := arenaRequest(repo, "demo", "demo")
	req.Slots[0].Model, req.Slots[1].Model = "kaji-fast", "kaji-pro"
	// Each turn of an entry is counted, and the entry whose folder has the file passes.
	req.Check = `echo turn >> "$(git rev-parse --git-dir)/checks"; test -f done.txt || { echo "done.txt is missing"; exit 3; }`
	lanes := launchArena(t, cl, req)
	for _, ws := range lanes {
		c := waitArenaCheck(t, cl, ws.ID, settled(protocol.ArenaCheckFailed))
		if c.ExitCode != 3 || c.Output != "done.txt is missing" || c.Command != req.Check {
			t.Fatalf("check %+v", c)
		}
	}
	commitFile(t, lanes[1].Cwd, "done.txt")
	if err := cl.RunArenaCheck(t.Context(), lanes[1].ID); err != nil {
		t.Fatal(err)
	}
	if c := waitArenaCheck(t, cl, lanes[1].ID, settled(protocol.ArenaCheckPassed)); c.ExitCode != 0 || c.Output != "" {
		t.Fatalf("check again %+v", c)
	}

	// The same launch again keeps what was found.
	again := launchArena(t, cl, req)
	if again[1].ArenaCheck == nil || again[1].ArenaCheck.Status != protocol.ArenaCheckPassed {
		t.Fatalf("after a rerun %+v", again[1].ArenaCheck)
	}

	if list, err := cl.ArenaStandings(t.Context(), ""); err != nil || len(list) != 0 {
		t.Fatalf("standings before a decision: %+v %v", list, err)
	}
	if _, err := cl.AdoptArenaWinner(t.Context(), lanes[1].ID, true); err != nil {
		t.Fatal(err)
	}
	list, err := cl.ArenaStandings(t.Context(), lanes[1].ProjectID)
	if err != nil || len(list) != 2 {
		t.Fatalf("standings %+v %v", list, err)
	}
	if s := list[0]; s.Model != "kaji-pro" || s.Kept != 1 || s.Entered != 1 || s.Passed != 1 {
		t.Fatalf("winner %+v", s)
	}
	if s := list[1]; s.Model != "kaji-fast" || s.Kept != 0 || s.Checked != 1 || s.Passed != 0 {
		t.Fatalf("other %+v", s)
	}
	if list, err := cl.ArenaStandings(t.Context(), "no-such-project"); err != nil || len(list) != 0 {
		t.Fatalf("standings of another project %+v %v", list, err)
	}
}

func TestArenaCheckStartsOverWithEachTurn(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	cl, repo := arenaDaemon(t)
	req := arenaRequest(repo, "demo", "demo")
	marker := filepath.Join(t.TempDir(), "go")
	// The first run hangs until the marker is there.
	req.Check = `while [ ! -f "` + marker + `" ]; do sleep 0.05; done; echo finished`
	res, err := cl.LaunchArena(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	lane := res.Lanes[0]
	waitArenaCheck(t, cl, lane.Workspace.ID, func(c *protocol.ArenaCheck) bool { return c.Status == protocol.ArenaCheckRunning })
	if _, err := cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: lane.Session.ID, Text: "hello again"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if c := waitArenaCheck(t, cl, lane.Workspace.ID, settled(protocol.ArenaCheckPassed)); c.Output != "finished" {
		t.Fatalf("check %+v", c)
	}
	waitArenaCheck(t, cl, res.Lanes[1].Workspace.ID, settled(protocol.ArenaCheckPassed))

	plain, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: repo})
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.RunArenaCheck(t.Context(), plain.Workspace.ID); err == nil || !strings.Contains(err.Error(), "no arena check") {
		t.Fatalf("check of a workspace without one: %v", err)
	}
}
