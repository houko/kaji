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

func TestGitCheckpointRewindAndQuestionFlow(t *testing.T) {
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, string(out), err)
		}
	}
	runGit("init")
	runGit("config", "user.email", "kaji@test.local")
	runGit("config", "user.name", "Kaji Test")
	target := filepath.Join(repo, "app.txt")
	if err := os.WriteFile(target, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "init")

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}

	// Turn 1 captures checkpoint at v1
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    repo,
		Config: protocol.SessionConfig{Provider: "demo"},
		Prompt: "first turn",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}

	// Mutate file to v2, run Turn 2 (captures checkpoint at v2)
	if err := os.WriteFile(target, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "second turn"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}

	// Mutate file to v3, then rewind files+conversation back to turn 1!
	if err := os.WriteFile(target, []byte("v3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, _, _, err := st.FetchTimeline(ag.ID, 0, 100, false)
	if err != nil || len(rows) == 0 {
		t.Fatalf("FetchTimeline: %v len=%d", err, len(rows))
	}
	if rows[0].Item.CheckpointRef == "" {
		t.Fatal("expected user turn 1 to capture a real git checkpoint ref")
	}

	if _, err := mgr.Rewind(protocol.RewindSessionRequest{
		SessionID:  ag.ID,
		ToSequence: rows[0].Sequence,
		Mode:       "both",
	}); err != nil {
		t.Fatalf("Rewind both failed: %v", err)
	}
	restored, err := os.ReadFile(target)
	if err != nil || strings.TrimSpace(string(restored)) != "v1" {
		t.Fatalf("expected file restored to v1, got %q err=%v", string(restored), err)
	}

	// Test structured AskQuestion flow end-to-end
	qCh := make(chan protocol.SessionQuestionRequest, 1)
	unsub := mgr.Subscribe("test-q", Listener{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			if ev.Type == protocol.StreamQuestionRequested && ev.Question != nil {
				select {
				case qCh <- *ev.Question:
				default:
				}
			}
		},
	})
	defer unsub()

	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Please ask a question"}); err != nil {
		t.Fatal(err)
	}
	select {
	case q := <-qCh:
		if err := mgr.ResolveQuestion(protocol.QuestionAnswerRequest{
			SessionID:  ag.ID,
			QuestionID: q.ID,
			Approved:   true,
			Answers:    map[string]string{"Storage": "SQLite WAL"},
		}); err != nil {
			t.Fatalf("ResolveQuestion: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for StreamQuestionRequested")
	}
	res, err := mgr.WaitForFinish(ctx, ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.LastMessage, "SQLite WAL") {
		t.Fatalf("expected answer reflected in assistant message, got %q", res.LastMessage)
	}
}
