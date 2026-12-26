//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// holder is a committer whose turns wait until its gate opens, so that a test sees workers at work.
type holder struct {
	committer
	gate chan struct{}
}

func (h holder) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if strings.HasPrefix(r.Prompt, "write ") {
		select {
		case <-h.gate:
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		}
	}
	return h.committer.RunTurn(ctx, r, sink)
}

// pointersOf returns the names at the pointers on a lead's canvas by session.
func pointersOf(t *testing.T, d *Daemon, lead string) map[string]string {
	t.Helper()
	board, err := d.canvases.Get(lead)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, w := range board.Whole().Workers {
		if !w.Gone {
			out[w.SessionID] = w.Name
		}
	}
	return out
}

// TestSwarmWorkersGetWorktreeAndPointer starts a swarm that changes code, with a worker here and one on another host, and asks for nothing but the tasks.
func TestSwarmWorkersGetWorktreeAndPointer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	f := newMoveFixture(t, ctx, true)
	gate := make(chan struct{})
	f.src.providers.Register(holder{gate: gate})
	f.dst.providers.Register(holder{gate: gate})
	liftLoadCap(t, f.src)
	gitT(t, f.srcRepo, "push", "--quiet", "origin", "feature/retry-invoices")
	lead, err := f.srcCli.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: f.session.WorkspaceID, Cwd: f.srcRepo, Config: protocol.SessionConfig{Provider: "committer", Mode: "full-access", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	res, msg := callSwarm(t, f.src, lead.ID,
		map[string]any{"title": "Near", "prompt": "write near.txt", "host": "local"},
		map[string]any{"title": "Far", "prompt": "write far.txt", "host": "Build Server"})
	if msg != "" || len(res.Workers) != 2 {
		t.Fatalf("%+v %s", res, msg)
	}

	// Both are there when the call returns.
	near, far := res.Workers[0], res.Workers[1]
	farRef := protocol.SessionRef(far.ServerID, far.SessionID)
	if got := pointersOf(t, f.src, lead.ID); len(got) != 2 || got[near.SessionID] != "Near" || got[farRef] != "Far" {
		t.Fatalf("pointers %v, want those of %s and %s", got, near.SessionID, farRef)
	}
	seen := map[string]bool{f.srcRepo: true}
	for i, d := range []*Daemon{f.src, f.dst} {
		w := res.Workers[i]
		ws, ok, err := d.store.GetWorkspace(w.WorkspaceID)
		if err != nil || !ok || ws.Kind != protocol.WorkspaceKindWorktree || ws.Branch != w.Branch || w.Branch == "" || seen[ws.Cwd] {
			t.Errorf("worker %d works in %+v, %v", i, ws, err)
		}
		seen[ws.Cwd] = true
	}

	// A viewer learns where a pointer is that has not drawn anything.
	board, _ := f.src.canvases.Get(lead.ID)
	if whole := board.Whole(); len(whole.Cursors) != 2 || whole.Cursors[0][1] == whole.Cursors[1][1] {
		t.Errorf("the pointers are at %v", whole.Cursors)
	}

	// A daemon that starts finds the worker on the other host at work and puts its pointer up again.
	f.src.canvases.Drop(farRef)
	f.src.mcp.ResumeSwarms()
	if got := pointersOf(t, f.src, lead.ID); got[farRef] != "Far" {
		t.Errorf("pointers after a restart: %v", got)
	}

	close(gate)
	waitFor(t, 60*time.Second, "the results", func() bool { return len(leadHeard(t, f.src, lead.ID)) > 0 })
	for _, w := range res.Workers {
		if heard := leadHeard(t, f.src, lead.ID)[0]; !strings.Contains(heard, w.Branch) {
			t.Errorf("the message lacks branch %s: %s", w.Branch, heard)
		}
	}
	waitFor(t, 10*time.Second, "the pointers to leave", func() bool { return len(pointersOf(t, f.src, lead.ID)) == 0 })

	// More work for a worker brings its pointer back, the same one.
	ids := len(board.Whole().Workers)
	was := board.Whole().T
	if _, err := f.srcCli.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: near.SessionID, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the pointer to come back and leave", func() bool { return board.Whole().T > was && len(pointersOf(t, f.src, lead.ID)) == 0 })
	if n := len(board.Whole().Workers); n != ids {
		t.Errorf("%d pointers were on the canvas, want %d", n, ids)
	}
}

// TestPaintersGetWorktrees paints in a repository, with commits and without.
func TestPaintersGetWorktrees(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	d := startTestDaemon(t, t.TempDir())
	liftLoadCap(t, d)
	gate := make(chan struct{})
	close(gate)
	d.providers.Register(holder{gate: gate})
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	for _, commits := range []bool{true, false} {
		name := map[bool]string{true: "full", false: "empty"}[commits]
		repo := filepath.Join(home, name)
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		gitT(t, home, "init", "--quiet", "-b", "main", repo)
		if commits {
			gitT(t, repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "--quiet", "--allow-empty", "-m", "base")
		}
		proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
		if err != nil {
			t.Fatal(err)
		}
		ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: repo})
		if err != nil {
			t.Fatal(err)
		}
		lead, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Cwd: repo, Config: protocol.SessionConfig{Provider: "committer", Mode: "full-access", Title: "Lead"}})
		if err != nil {
			t.Fatal(err)
		}
		res, msg := callSwarmWith(t, d, lead.ID, map[string]any{"canvas": map[string]any{}, "tasks": []map[string]any{{"title": "Sky", "prompt": "blue"}, {"title": "Sea", "prompt": "green"}}})
		if msg != "" || len(res.Workers) != 2 {
			t.Fatalf("%s: %+v %s", name, res, msg)
		}
		cwds := map[string]bool{}
		for _, w := range res.Workers {
			snap, ok := d.sessions.Get(w.SessionID)
			if !ok || w.Error != "" || (w.WorkspaceID != ws.Workspace.ID) != commits || (w.Branch != "") != commits {
				t.Errorf("%s: %+v in %s", name, w, snap.Cwd)
			}
			if snap.Labels[protocol.LabelCanvas] != lead.ID || snap.Labels[protocol.LabelPainter] == "" {
				t.Errorf("%s: labels %v", name, snap.Labels)
			}
			cwds[snap.Cwd] = true
		}
		if want := map[bool]int{true: 2, false: 1}[commits]; len(cwds) != want {
			t.Errorf("%s: the painters work in %v", name, cwds)
		}
		waitFor(t, 60*time.Second, "the results", func() bool { return len(leadHeard(t, d, lead.ID)) > 0 })
		if heard := leadHeard(t, d, lead.ID)[0]; strings.Contains(heard, "is on branch") {
			t.Errorf("%s: the lead is sent to a branch for a picture: %s", name, heard)
		}
		if _, ok, err := d.store.GetWorkspace(ws.Workspace.ID); !ok || err != nil {
			t.Errorf("%s: the lead's workspace is gone: %v", name, err)
		}
	}
}
