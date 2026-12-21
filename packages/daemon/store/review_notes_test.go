//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReviewNotesCRUD(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(notes []protocol.ReviewNote) []string {
		var out []string
		for _, n := range notes {
			out = append(out, n.ID)
		}
		return out
	}
	list := func(ws string) []protocol.ReviewNote {
		t.Helper()
		notes, err := st.ListReviewNotes(ws)
		if err != nil {
			t.Fatal(err)
		}
		return notes
	}

	first, err := st.SaveReviewNote(protocol.ReviewNote{ID: "n1", WorkspaceID: "ws-1", File: "main.go", StartLine: 2, EndLine: 4, Body: "Split this", AnchorText: "a\nb\nc", Outdated: true})
	if err != nil {
		t.Fatal(err)
	}
	if first.CreatedAt.IsZero() || first.UpdatedAt.IsZero() || first.Outdated {
		t.Fatalf("saved note: %+v", first)
	}
	for _, n := range []protocol.ReviewNote{
		{ID: "n2", WorkspaceID: "ws-1", File: "util.go", Body: "Rename", Side: protocol.ReviewNoteSideOld},
		{ID: "n3", WorkspaceID: "ws-2", File: "main.go", Body: "Other workspace"},
	} {
		if _, err := st.SaveReviewNote(n); err != nil {
			t.Fatal(err)
		}
	}
	if got := ids(list("ws-1")); len(got) != 2 || got[0] != "n1" || got[1] != "n2" {
		t.Fatalf("ws-1 notes %v", got)
	}

	// Updating keeps the note's place and creation time.
	first.Resolved = true
	first.SentAt = time.Now().UTC()
	if _, err := st.SaveReviewNote(first); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetReviewNote("n1")
	if err != nil || !ok {
		t.Fatalf("get: %v %v", ok, err)
	}
	if !got.Resolved || got.SentAt.IsZero() || !got.CreatedAt.Equal(first.CreatedAt) || got.StartLine != 2 || got.EndLine != 4 || got.AnchorText != "a\nb\nc" {
		t.Fatalf("updated note: %+v", got)
	}
	if order := ids(list("ws-1")); order[0] != "n1" {
		t.Fatalf("order after update %v", order)
	}

	// Notes survive reopening the database.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got := ids(list("ws-1")); len(got) != 2 {
		t.Fatalf("after reopen %v", got)
	}

	if err := st.DeleteReviewNotes("ws-1", []string{"n2", "n3"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(list("ws-1")); len(got) != 1 || got[0] != "n1" {
		t.Fatalf("after delete %v", got)
	}
	if got := ids(list("ws-2")); len(got) != 1 {
		t.Fatalf("delete reached another workspace: %v", got)
	}
	if err := st.DeleteReviewNotes("ws-1", nil); err != nil {
		t.Fatal(err)
	}
	if got := list("ws-1"); len(got) != 0 {
		t.Fatalf("after clear %v", ids(got))
	}

	// Deleting a workspace drops its notes.
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-2", Title: "Two", Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteWorkspace("ws-2"); err != nil {
		t.Fatal(err)
	}
	if got := list("ws-2"); len(got) != 0 {
		t.Fatalf("notes of a deleted workspace %v", ids(got))
	}
	if _, ok, _ := st.GetReviewNote("n3"); ok {
		t.Fatal("deleted workspace's note still readable")
	}
}
