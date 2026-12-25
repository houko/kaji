//go:build !js

package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReviewNotesLifecycle(t *testing.T) {
	home := t.TempDir()
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	events := make(chan protocol.ReviewNotesUpdate, 16)
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "review-notes"}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type != protocol.MsgReviewNotesEvent {
				return
			}
			var u protocol.ReviewNotesUpdate
			if json.Unmarshal(sm.Data, &u) == nil {
				events <- u
			}
		},
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	repo := t.TempDir()
	const src = "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(src)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	wsID := res.Workspace.ID
	next := func() protocol.ReviewNotesUpdate {
		t.Helper()
		select {
		case u := <-events:
			return u
		case <-ctx.Done():
			t.Fatal("timed out waiting for review_note.updated")
		}
		return protocol.ReviewNotesUpdate{}
	}

	saved, err := cl.UpsertReviewNotes(ctx, wsID, []protocol.ReviewNote{
		{File: "./main.go", StartLine: 2, EndLine: 3, Body: "  Log through the logger  ", AnchorText: protocol.ReviewNoteAnchor(src, 2, 3)},
		{File: "main.go", StartLine: 0, EndLine: 0, Side: protocol.ReviewNoteSideOld, Body: "Old side", AnchorText: "package old"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Notes) != 2 || saved.Notes[0].ID == "" || saved.Notes[0].File != "main.go" || saved.Notes[0].Body != "Log through the logger" || saved.Notes[0].Side != protocol.ReviewNoteSideNew {
		t.Fatalf("upsert: %+v", saved.Notes)
	}
	if ev := next(); ev.WorkspaceID != wsID || len(ev.Notes) != 2 {
		t.Fatalf("upsert event: %+v", ev)
	}
	noteID, oldID := saved.Notes[0].ID, saved.Notes[1].ID

	// Invalid notes are refused without touching the stored ones.
	if _, err := cl.UpsertReviewNotes(ctx, wsID, []protocol.ReviewNote{{File: "main.go", Body: " "}}); err == nil {
		t.Fatal("empty body accepted")
	}
	if _, err := cl.UpsertReviewNotes(ctx, "missing", []protocol.ReviewNote{{File: "main.go", Body: "x"}}); err == nil {
		t.Fatal("unknown workspace accepted")
	}

	// Lines added above move the note on fetch and the move is stored; old-side notes keep their lines.
	write("// Command demo.\n" + src)
	listed, err := cl.ListReviewNotes(ctx, wsID)
	if err != nil {
		t.Fatal(err)
	}
	if n := listed.Notes[0]; n.StartLine != 3 || n.EndLine != 4 || n.Outdated {
		t.Fatalf("re-anchored note: %+v", n)
	}
	if n := listed.Notes[1]; n.StartLine != 0 || n.Outdated {
		t.Fatalf("old-side note: %+v", n)
	}
	if stored, _, _ := d.store.GetReviewNote(noteID); stored.StartLine != 3 {
		t.Fatalf("stored move: %+v", stored)
	}

	// Resolve and mark sent keep each other's state; a rewrite keeps both.
	if _, err := cl.MarkReviewNotesSent(ctx, wsID, []string{noteID}); err != nil {
		t.Fatal(err)
	}
	next()
	resolved, err := cl.ResolveReviewNotes(ctx, wsID, []string{noteID}, true)
	if err != nil {
		t.Fatal(err)
	}
	next()
	if n := resolved.Notes[0]; !n.Resolved || n.SentAt.IsZero() {
		t.Fatalf("resolved note: %+v", n)
	}
	edit := resolved.Notes[0]
	edit.Body = "Use the logger"
	edit.Resolved = false
	rewritten, err := cl.UpsertReviewNotes(ctx, wsID, []protocol.ReviewNote{edit})
	if err != nil {
		t.Fatal(err)
	}
	next()
	if n := rewritten.Notes[0]; n.Body != "Use the logger" || !n.Resolved || n.SentAt.IsZero() || len(rewritten.Notes) != 2 {
		t.Fatalf("rewritten note: %+v", rewritten.Notes)
	}

	// Text that is gone marks the note outdated without moving it; a deleted file too.
	write("package main\n\nfunc main() {}\n")
	listed, err = cl.ListReviewNotes(ctx, wsID)
	if err != nil {
		t.Fatal(err)
	}
	if n := listed.Notes[0]; !n.Outdated || n.StartLine != 3 {
		t.Fatalf("outdated note: %+v", n)
	}
	if err := os.Remove(filepath.Join(repo, "main.go")); err != nil {
		t.Fatal(err)
	}
	if listed, err = cl.ListReviewNotes(ctx, wsID); err != nil || !listed.Notes[0].Outdated {
		t.Fatalf("deleted file: %+v %v", listed.Notes, err)
	}

	// Notes outlive the daemon.
	d.Close()
	d2 := startTestDaemon(t, home)
	cl2 := client.New(client.Options{URL: d2.WSURL(), ClientID: "review-notes-2"}, client.EventHandlers{})
	if err := cl2.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl2.Close() })
	after, err := cl2.ListReviewNotes(ctx, wsID)
	if err != nil || len(after.Notes) != 2 || after.Notes[0].Body != "Use the logger" {
		t.Fatalf("after restart: %+v %v", after.Notes, err)
	}
	if _, err := cl2.DeleteReviewNotes(ctx, wsID, []string{oldID}, false); err != nil {
		t.Fatal(err)
	}
	cleared, err := cl2.DeleteReviewNotes(ctx, wsID, nil, true)
	if err != nil || len(cleared.Notes) != 0 || cleared.Notes == nil {
		t.Fatalf("clear all: %+v %v", cleared, err)
	}
}
