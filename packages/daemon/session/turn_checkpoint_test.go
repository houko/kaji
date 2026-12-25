//go:build !js

package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTurnCheckpointsPinForkDeleteAndRewind covers the pinned turn checkpoints: a finished turn's row carries both checkpoints and its stat, a fork pins its own copy, deleting a session drops only its refs, and a rewind restores an untracked file without staging it.
func TestTurnCheckpointsPinForkDeleteAndRewind(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s (%v)", args, string(out), err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init")
	git("config", "user.email", "kaji@test.local")
	git("config", "user.name", "Kaji Test")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("app.txt", "v1\n")
	git("add", ".")
	git("commit", "-m", "init")
	write("notes.md", "draft\n")

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: repo, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "first turn"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}

	rows, _, _, err := st.FetchTimeline(ag.ID, 0, 100, false)
	if err != nil || len(rows) == 0 {
		t.Fatalf("FetchTimeline: %v len=%d", err, len(rows))
	}
	prompt := rows[0]
	if prompt.Item.CheckpointRef == "" || prompt.Item.EndCheckpointRef == "" || prompt.Item.TurnDiff == nil {
		t.Fatalf("prompt row = %+v, want start and end checkpoints with a stat", prompt.Item)
	}
	if got := git("show", prompt.Item.CheckpointRef+":notes.md"); got != "draft" {
		t.Fatalf("start checkpoint notes.md = %q", got)
	}
	startRef := checkpointRef(ag.ID, prompt.Item.TurnID, "start")
	if got := git("rev-parse", startRef); got != prompt.Item.CheckpointRef {
		t.Fatalf("%s = %s, want %s", startRef, got, prompt.Item.CheckpointRef)
	}

	forked, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	forkEnd := checkpointRef(forked.ID, prompt.Item.TurnID, "end")
	if got := git("rev-parse", forkEnd); got != prompt.Item.EndCheckpointRef {
		t.Fatalf("%s = %s, want %s", forkEnd, got, prompt.Item.EndCheckpointRef)
	}
	if err := mgr.Delete(ag.ID); err != nil {
		t.Fatal(err)
	}
	if out := git("for-each-ref", checkpointRefPrefix+ag.ID+"/"); out != "" {
		t.Fatalf("deleted session's refs left: %s", out)
	}
	if out := git("for-each-ref", "--format=%(refname)", checkpointRefPrefix+forked.ID+"/"); strings.Count(out, "\n")+1 != 2 {
		t.Fatalf("fork refs = %q, want start and end", out)
	}

	// A rewind brings the untracked file back as it was and leaves it untracked.
	write("notes.md", "changed\n")
	forkRows, _, _, err := st.FetchTimeline(forked.ID, 0, 100, false)
	if err != nil || len(forkRows) == 0 {
		t.Fatalf("FetchTimeline fork: %v len=%d", err, len(forkRows))
	}
	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: forked.ID, ToSequence: forkRows[0].Sequence, Mode: "both"}); err != nil {
		t.Fatalf("Rewind: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "notes.md")); string(got) != "draft\n" {
		t.Fatalf("notes.md after rewind = %q", got)
	}
	if got := git("status", "--porcelain", "--", "notes.md"); got != "?? notes.md" {
		t.Fatalf("notes.md status after rewind = %q, want untracked", got)
	}
}

// A stopping daemon stores the checkpoints it is taking before it closes its store, and takes no new ones.
func TestCloseCheckpointsWaitsAndRefusesNewOnes(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s (%v)", out, err)
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	done, ok := mgr.checkpoints.start()
	if !ok {
		t.Fatal("a running daemon must take checkpoints")
	}
	closed := make(chan struct{})
	go func() {
		mgr.CloseCheckpoints()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("closed while a checkpoint was being taken")
	case <-time.After(100 * time.Millisecond):
	}
	done()
	<-closed
	if ref := mgr.beginTurnCheckpoint(&liveSession{}, "se-late", repo, "turn-late"); ref != "" {
		t.Fatal("a checkpoint was taken after the daemon stopped: ", ref)
	}
	if out, _ := exec.Command("git", "-C", repo, "for-each-ref", checkpointRefPrefix).CombinedOutput(); len(out) > 0 {
		t.Fatalf("refs written after the daemon stopped: %s", out)
	}
}
