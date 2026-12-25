//go:build !js

package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedCloneTestSessions(t *testing.T, st *Store) (src, dst, ref protocol.SessionSnapshot) {
	t.Helper()
	ws, err := st.SaveWorkspace(protocol.Workspace{
		ID:     "ws-clone",
		Title:  "Clone Workspace",
		Branch: "feat/clone",
		Cwd:    "/repo",
	})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(id, title string, epoch int) protocol.SessionSnapshot {
		a, err := st.SaveSession(protocol.SessionSnapshot{
			ID:          id,
			WorkspaceID: ws.ID,
			Cwd:         ws.Cwd,
			Title:       title,
			Provider:    "claude",
			Epoch:       epoch,
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	return mk("se-src", "Source Session", 2), mk("se-dst", "Cloned Session", 1), mk("se-ref", "Reference Session", 1)
}

func TestCloneTimelineParityWithAppendTimelineRows(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	src, dst, ref := seedCloneTestSessions(t, st)
	items := []protocol.TimelineItem{
		{
			Type:             protocol.TimelineUserMessage,
			ID:               "u-1",
			TurnID:           "turn-1",
			Text:             "Refactor alpha authentication middleware",
			CheckpointRef:    "sha-start-1",
			EndCheckpointRef: "sha-end-1",
		},
		{
			Type:       protocol.TimelineToolCall,
			ID:         "tc-1",
			TurnID:     "turn-1",
			CallID:     "call-1",
			ToolName:   "Edit",
			ToolStatus: protocol.ToolCallCompleted,
			Detail: &protocol.ToolCallDetail{
				Type:        protocol.ToolDetailEdit,
				FilePath:    "/repo/pkg/auth/middleware.go",
				Description: "Update token verification",
			},
		},
		{
			Type:       protocol.TimelineToolCall,
			ID:         "tc-failed",
			TurnID:     "turn-1",
			CallID:     "call-2",
			ToolName:   "Write",
			ToolStatus: protocol.ToolCallFailed,
			Detail: &protocol.ToolCallDetail{
				Type:     protocol.ToolDetailWrite,
				FilePath: "/repo/pkg/auth/failed.go",
			},
		},
		{
			Type:   protocol.TimelineAssistantMessage,
			ID:     "a-1",
			TurnID: "turn-1",
			Text:   "Updated middleware token verification cleanly.",
		},
		{
			Type:   protocol.TimelineReasoning,
			ID:     "r-1",
			TurnID: "turn-2",
			Text:   "Internal reasoning not indexed for search.",
		},
		{
			Type:          protocol.TimelineUserMessage,
			ID:            "u-2",
			TurnID:        "turn-2",
			Text:          "Add beta caching layer",
			CheckpointRef: "sha-start-2",
		},
		{
			Type:       protocol.TimelineToolCall,
			ID:         "tc-3",
			TurnID:     "turn-2",
			CallID:     "call-3",
			ToolName:   "Write",
			ToolStatus: protocol.ToolCallCompleted,
			Detail: &protocol.ToolCallDetail{
				Type:     protocol.ToolDetailWrite,
				FilePath: "/repo/pkg/cache/store.go",
			},
		},
		{
			Type:   protocol.TimelineAssistantMessage,
			ID:     "a-2",
			TurnID: "turn-2",
			Text:   "Implemented beta caching layer.",
		},
	}
	if _, err := st.AppendTimelineRows(src.ID, src.Epoch, items); err != nil {
		t.Fatal(err)
	}
	// Record a diff-sourced file on src; CloneTimeline should match AppendTimelineRows (tool-sourced only).
	if err := st.RecordSessionFiles(src.ID, 1, time.Now().UTC(), []string{"pkg/auth/diff_only.go"}, protocol.SessionFileSourceDiff); err != nil {
		t.Fatal(err)
	}

	// Warm caches for dst before cloning to verify CloneTimeline invalidates them.
	if rows, _, _, err := st.FetchTimeline(dst.ID, 0, 100, false); err != nil || len(rows) != 0 {
		t.Fatalf("pre-clone dst rows = %d, %v", len(rows), err)
	}
	if hits, _, err := st.SearchText(SearchTextQuery{SessionIDs: []string{dst.ID}, Terms: []string{"middleware"}}); err != nil || len(hits) != 0 {
		t.Fatalf("pre-clone search = %d, %v", len(hits), err)
	}

	// Clone full timeline via CloneTimeline, and populate ref via AppendTimelineRows for exact parity check.
	clonedCount, err := st.CloneTimeline(src.ID, dst.ID, 0)
	if err != nil {
		t.Fatalf("CloneTimeline: %v", err)
	}
	if clonedCount != len(items) {
		t.Fatalf("clonedCount = %d, want %d", clonedCount, len(items))
	}
	if _, err := st.AppendTimelineRows(ref.ID, ref.Epoch, items); err != nil {
		t.Fatal(err)
	}

	dstRows, _, dstLast, err := st.FetchTimeline(dst.ID, 0, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	refRows, _, refLast, err := st.FetchTimeline(ref.ID, 0, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	if dstLast != refLast || len(dstRows) != len(refRows) {
		t.Fatalf("dst=(len=%d, last=%d) != ref=(len=%d, last=%d)", len(dstRows), dstLast, len(refRows), refLast)
	}
	for i := range dstRows {
		if dstRows[i].Epoch != refRows[i].Epoch || dstRows[i].Sequence != refRows[i].Sequence || dstRows[i].Retired != refRows[i].Retired {
			t.Fatalf("row %d meta mismatch: dst=%+v ref=%+v", i, dstRows[i], refRows[i])
		}
		if !reflect.DeepEqual(dstRows[i].Item, refRows[i].Item) {
			t.Fatalf("row %d item mismatch:\ndst=%+v\nref=%+v", i, dstRows[i].Item, refRows[i].Item)
		}
	}

	// Verify FTS5 SearchText parity on dst vs ref.
	for _, term := range []string{"middleware", "caching", "verification"} {
		dstHits, _, err := st.SearchText(SearchTextQuery{SessionIDs: []string{dst.ID}, Terms: []string{term}})
		if err != nil {
			t.Fatalf("SearchText dst %q: %v", term, err)
		}
		refHits, _, err := st.SearchText(SearchTextQuery{SessionIDs: []string{ref.ID}, Terms: []string{term}})
		if err != nil {
			t.Fatalf("SearchText ref %q: %v", term, err)
		}
		if len(dstHits) == 0 || len(dstHits) != len(refHits) {
			t.Fatalf("SearchText %q: dst=%d ref=%d", term, len(dstHits), len(refHits))
		}
		for i := range dstHits {
			if dstHits[i].Seq != refHits[i].Seq || dstHits[i].Kind != refHits[i].Kind || dstHits[i].ItemType != refHits[i].ItemType {
				t.Fatalf("SearchText %q hit %d mismatch: dst=%+v ref=%+v", term, i, dstHits[i], refHits[i])
			}
		}
	}

	// Verify session_files parity on dst vs ref.
	dstFiles, err := st.SessionFiles(SessionFilesQuery{SessionIDs: []string{dst.ID}, Patterns: []string{"**/*.go", "*.go"}})
	if err != nil {
		t.Fatal(err)
	}
	refFiles, err := st.SessionFiles(SessionFilesQuery{SessionIDs: []string{ref.ID}, Patterns: []string{"**/*.go", "*.go"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(dstFiles) != 2 || len(dstFiles) != len(refFiles) {
		t.Fatalf("session_files len: dst=%+v ref=%+v", dstFiles, refFiles)
	}
	for i := range dstFiles {
		if dstFiles[i].Path != refFiles[i].Path || dstFiles[i].TurnSeq != refFiles[i].TurnSeq || dstFiles[i].Source != refFiles[i].Source || dstFiles[i].WorkspaceID != refFiles[i].WorkspaceID {
			t.Fatalf("session_files[%d] mismatch: dst=%+v ref=%+v", i, dstFiles[i], refFiles[i])
		}
	}

	// Verify ListTimelineCheckpoints and HasHandoffableTimelineRow.
	cps, err := st.ListTimelineCheckpoints(dst.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantCPs := []TimelineCheckpoint{
		{TurnID: "turn-1", CheckpointRef: "sha-start-1", EndCheckpointRef: "sha-end-1"},
		{TurnID: "turn-2", CheckpointRef: "sha-start-2"},
	}
	if !reflect.DeepEqual(cps, wantCPs) {
		t.Fatalf("ListTimelineCheckpoints = %+v, want %+v", cps, wantCPs)
	}
	if ok, err := st.HasHandoffableTimelineRow(dst.ID); err != nil || !ok {
		t.Fatalf("HasHandoffableTimelineRow = %v, %v", ok, err)
	}
}

func TestCloneTimelineWithRetiredGapsAndMaxSeq(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	src, dst, _ := seedCloneTestSessions(t, st)
	initial := []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, ID: "u1", TurnID: "t1", Text: "first prompt zebra"},
		{Type: protocol.TimelineAssistantMessage, ID: "a1", TurnID: "t1", Text: "first reply"},
		{Type: protocol.TimelineUserMessage, ID: "u2", TurnID: "t2", Text: "retired prompt quantum"},
		{Type: protocol.TimelineToolCall, ID: "tc2", TurnID: "t2", ToolName: "Edit", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/repo/retired.go"}},
	}
	if _, err := st.AppendTimelineRows(src.ID, src.Epoch, initial); err != nil {
		t.Fatal(err)
	}
	// Retire rows 3 and 4, creating a sequence gap before new active rows 5 and 6.
	if err := st.RetireTimelineAfter(src.ID, 2); err != nil {
		t.Fatal(err)
	}
	afterRewind := []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, ID: "u3", TurnID: "t3", Text: "active prompt nebula"},
		{Type: protocol.TimelineToolCall, ID: "tc3", TurnID: "t3", ToolName: "Write", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "/repo/active.go"}},
		{Type: protocol.TimelineUserMessage, ID: "u4", TurnID: "t4", Text: "cutoff prompt excluded"},
	}
	if _, err := st.AppendTimelineRows(src.ID, src.Epoch+1, afterRewind); err != nil {
		t.Fatal(err)
	}

	// Verify HasActiveTimelineRow rejects retired row 3 and accepts active row 6.
	if ok, err := st.HasActiveTimelineRow(src.ID, 3); err != nil || ok {
		t.Fatalf("HasActiveTimelineRow(retired=3) = %v, %v", ok, err)
	}
	if ok, err := st.HasActiveTimelineRow(src.ID, 6); err != nil || !ok {
		t.Fatalf("HasActiveTimelineRow(active=6) = %v, %v", ok, err)
	}

	// Clone up to seq 6: active rows are src seqs [1, 2, 5, 6] -> dst seqs [1, 2, 3, 4].
	n, err := st.CloneTimeline(src.ID, dst.ID, 6)
	if err != nil {
		t.Fatalf("CloneTimeline: %v", err)
	}
	if n != 4 {
		t.Fatalf("clonedCount = %d, want 4", n)
	}
	rows, _, lastSeq, err := st.FetchTimeline(dst.ID, 0, 50, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 || lastSeq != 4 {
		t.Fatalf("len=%d lastSeq=%d, want 4, 4", len(rows), lastSeq)
	}
	wantIDs := []string{"u1", "a1", "u3", "tc3"}
	for i, wantID := range wantIDs {
		if rows[i].Sequence != int64(i+1) || rows[i].Item.ID != wantID {
			t.Fatalf("row %d = (seq=%d id=%s), want (seq=%d id=%s)", i, rows[i].Sequence, rows[i].Item.ID, i+1, wantID)
		}
	}

	// FTS search on dst should find "nebula" at remapped seq 3, and NOT find "quantum" or "excluded".
	hits, _, err := st.SearchText(SearchTextQuery{SessionIDs: []string{dst.ID}, Terms: []string{"nebula"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Seq != 3 {
		t.Fatalf("SearchText nebula = %+v, want single hit at seq 3", hits)
	}
	for _, absent := range []string{"quantum", "excluded"} {
		hits, _, err := st.SearchText(SearchTextQuery{SessionIDs: []string{dst.ID}, Terms: []string{absent}})
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) != 0 {
			t.Fatalf("SearchText %q = %+v, want 0 hits", absent, hits)
		}
	}

	// session_files on dst should have active.go at remapped turn_seq 4, and NOT retired.go.
	files, err := st.SessionFiles(SessionFilesQuery{SessionIDs: []string{dst.ID}, Patterns: []string{"**/*.go", "*.go"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != "active.go" || files[0].TurnSeq != 4 {
		t.Fatalf("SessionFiles = %+v, want active.go at turn_seq 4", files)
	}
}

func TestCloneTimelineEmptyAndNonHandoffable(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	src, dst, _ := seedCloneTestSessions(t, st)
	if n, err := st.CloneTimeline(src.ID, dst.ID, 0); err != nil || n != 0 {
		t.Fatalf("empty CloneTimeline = %d, %v", n, err)
	}
	if ok, err := st.HasHandoffableTimelineRow(dst.ID); err != nil || ok {
		t.Fatalf("empty HasHandoffableTimelineRow = %v, %v", ok, err)
	}
	// Reasoning-only row should not mark handoffable.
	if _, err := st.AppendTimelineRow(src.ID, src.Epoch, protocol.TimelineItem{Type: protocol.TimelineReasoning, ID: "r1", Text: "thinking"}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.CloneTimeline(src.ID, dst.ID, 0); err != nil || n != 1 {
		t.Fatalf("reasoning CloneTimeline = %d, %v", n, err)
	}
	if ok, err := st.HasHandoffableTimelineRow(dst.ID); err != nil || ok {
		t.Fatalf("reasoning-only HasHandoffableTimelineRow = %v, %v", ok, err)
	}
}
