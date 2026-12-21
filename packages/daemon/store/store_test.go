//go:build !js

package store

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioRevisionRollback(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	prior, err := st.SaveBotItem(protocol.BotItem{ID: "original", BotID: "lead", Status: protocol.BotItemNeedsYou, Studio: &protocol.StudioMission{Phase: "review"}})
	if err != nil {
		t.Fatal(err)
	}
	next := protocol.BotItem{ID: "next", BotID: "lead", Status: protocol.BotItemInProgress, Studio: &protocol.StudioMission{Previous: prior.ID, Phase: "planning"}}
	if _, err := st.db.Exec("CREATE TRIGGER reject_revision BEFORE INSERT ON bot_items WHEN NEW.id='next' BEGIN SELECT RAISE(ABORT, 'write failed'); END"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SaveStudioRevision(prior, next); err == nil {
		t.Fatal("expected write failure")
	}
	got, ok, err := st.GetBotItem(prior.ID)
	if err != nil || !ok || got.Status != protocol.BotItemNeedsYou || got.Studio.Phase != "review" || !got.UpdatedAt.Equal(prior.UpdatedAt) {
		t.Fatal("original delivery changed despite rollback", got, err)
	}
	if _, err := st.db.Exec("DROP TRIGGER reject_revision"); err != nil {
		t.Fatal(err)
	}
	newer, err := st.SaveBotItem(got)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SaveStudioRevision(prior, next); err == nil {
		t.Fatal("stale review overwrote a later decision")
	}
	closed, created, err := st.SaveStudioRevision(newer, next)
	if err != nil || closed.Studio.Phase != "returned" || created.Number != prior.Number+1 {
		t.Fatal(closed, created, err)
	}
}

func TestStoreCRUDAndTimelineRewind(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	proj, err := st.SaveProject(protocol.Project{
		ID:        "proj-1",
		Name:      "kaji",
		Path:      "/tmp/kaji",
		IsGitRepo: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if proj.Sequence != 1 {
		t.Fatalf("expected project seq 1, got %d", proj.Sequence)
	}

	lbl, err := st.SaveLabel(protocol.WorkspaceLabel{
		ID:    "lbl-1",
		Name:  "urgent",
		Color: "red",
	})
	if err != nil {
		t.Fatal(err)
	}

	ws, err := st.SaveWorkspace(protocol.Workspace{
		ID:        "ws-1",
		ProjectID: proj.ID,
		Title:     "Main",
		Cwd:       "/tmp/kaji",
		Kind:      protocol.WorkspaceKindLocalCheckout,
		LabelIDs:  []string{lbl.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ws.Sequence != 1 {
		t.Fatalf("expected workspace seq 1, got %d", ws.Sequence)
	}

	// Deleting a label removes it from workspaces atomically.
	if err := st.DeleteLabel(lbl.ID); err != nil {
		t.Fatal(err)
	}
	gotWS, ok, err := st.GetWorkspace(ws.ID)
	if err != nil || !ok {
		t.Fatalf("get workspace failed: ok=%v err=%v", ok, err)
	}
	if len(gotWS.LabelIDs) != 0 {
		t.Fatalf("expected deleted label to be removed from workspace, got %v", gotWS.LabelIDs)
	}

	// Timeline append, paged fetch, and rewind retirement.
	r1, err := st.AppendTimelineRow("ag-1", 1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := st.AppendTimelineRow("ag-1", 1, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Hi there"})
	if err != nil {
		t.Fatal(err)
	}
	r3, err := st.AppendTimelineRow("ag-1", 1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Bad path"})
	if err != nil {
		t.Fatal(err)
	}
	if r1.Sequence != 1 || r2.Sequence != 2 || r3.Sequence != 3 {
		t.Fatalf("unexpected sequences: %d %d %d", r1.Sequence, r2.Sequence, r3.Sequence)
	}

	if err := st.RetireTimelineAfter("ag-1", 2); err != nil {
		t.Fatal(err)
	}
	rows, hasMore, lastSeq, err := st.FetchTimeline("ag-1", 0, 200, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || hasMore || lastSeq != 3 {
		t.Fatalf("unexpected fetch after rewind: len=%d hasMore=%v lastSeq=%d", len(rows), hasMore, lastSeq)
	}
}
