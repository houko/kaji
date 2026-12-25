//go:build !js

package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAppendTimelineRowsBatchAndCaches(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ws, err := st.SaveWorkspace(protocol.Workspace{
		ID:       "ws-batch",
		Title:    "Batch WS",
		Branch:   "feat/batch",
		Cwd:      "/repo",
		LabelIDs: []string{"lbl-a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{
		ID:          "ag-batch",
		WorkspaceID: ws.ID,
		Cwd:         "/repo",
		Title:       "Batch Session",
		Provider:    "claude",
	}); err != nil {
		t.Fatal(err)
	}

	items := []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, ID: "u1", TurnID: "t1", Text: "Fix websocket reconnection"},
		{
			Type:       protocol.TimelineToolCall,
			ID:         "tc1",
			TurnID:     "t1",
			CallID:     "c1",
			ToolName:   "Edit",
			ToolStatus: protocol.ToolCallCompleted,
			Detail: &protocol.ToolCallDetail{
				Type:     protocol.ToolDetailEdit,
				FilePath: "/repo/pkg/net/ws.go",
			},
		},
		{
			Type:       protocol.TimelineToolCall,
			ID:         "tc2",
			TurnID:     "t1",
			CallID:     "c2",
			ToolName:   "Write",
			ToolStatus: protocol.ToolCallFailed,
			Detail: &protocol.ToolCallDetail{
				Type:     protocol.ToolDetailWrite,
				FilePath: "/repo/pkg/net/failed.go",
			},
		},
		{Type: protocol.TimelineAssistantMessage, ID: "a1", TurnID: "t1", Text: "Done fixing reconnection"},
	}

	rows, err := st.AppendTimelineRows("ag-batch", 2, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(items) {
		t.Fatalf("len=%d, want %d", len(rows), len(items))
	}
	for i, r := range rows {
		if r.Sequence != int64(i+1) || r.Epoch != 2 {
			t.Fatalf("row[%d] seq=%d epoch=%d", i, r.Sequence, r.Epoch)
		}
	}
	head, err := st.TimelineHeadSeq("ag-batch")
	if err != nil || head != 4 {
		t.Fatalf("head=%d err=%v", head, err)
	}

	// Verify FTS search index sees batch-inserted messages.
	hits, hasMore, err := st.SearchText(SearchTextQuery{
		SessionIDs: []string{"ag-batch"},
		Terms:      []string{"reconnection"},
		Limit:      10,
	})
	if err != nil || hasMore || len(hits) != 2 {
		t.Fatalf("hits=%+v hasMore=%v err=%v", hits, hasMore, err)
	}

	// Verify session_files recorded the completed Edit and skipped the failed Write.
	files, err := st.SessionFiles(SessionFilesQuery{
		SessionIDs: []string{"ag-batch"},
		Patterns:   []string{"pkg/net/**"},
	})
	if err != nil || len(files) != 1 || files[0].Path != "pkg/net/ws.go" {
		t.Fatalf("files=%+v err=%v", files, err)
	}

	// Verify ListWorkspaces cache isolation (caller mutation must not corrupt cached copy) and invalidation.
	list1, err := st.ListWorkspaces(false)
	if err != nil || len(list1) != 1 || list1[0].LabelIDs[0] != "lbl-a" {
		t.Fatalf("list1=%+v err=%v", list1, err)
	}
	list1[0].LabelIDs[0] = "mutated"
	list2, err := st.ListWorkspaces(false)
	if err != nil || len(list2) != 1 || list2[0].LabelIDs[0] != "lbl-a" {
		t.Fatalf("workspace list cache mutated via caller: %+v", list2)
	}
	ws.Archived = true
	if _, err := st.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	list3, err := st.ListWorkspaces(false)
	if err != nil || len(list3) != 0 {
		t.Fatalf("archived workspace still in active list: %+v err=%v", list3, err)
	}

	// Verify FetchTimeline cache isolation and invalidation.
	fetched1, _, _, err := st.FetchTimeline("ag-batch", 0, 50, false)
	if err != nil || len(fetched1) != 4 || fetched1[1].Item.Detail == nil || fetched1[1].Item.Detail.FilePath != "/repo/pkg/net/ws.go" {
		t.Fatalf("fetched1=%+v err=%v", fetched1, err)
	}
	fetched1[1].Item.Detail.FilePath = "/mutated"
	fetched2, _, _, err := st.FetchTimeline("ag-batch", 0, 50, false)
	if err != nil || fetched2[1].Item.Detail.FilePath != "/repo/pkg/net/ws.go" {
		t.Fatalf("timeline page cache mutated via caller: %+v", fetched2[1].Item.Detail)
	}
	if err := st.RetireTimelineRow("ag-batch", 4); err != nil {
		t.Fatal(err)
	}
	fetched3, _, _, err := st.FetchTimeline("ag-batch", 0, 50, false)
	if err != nil || len(fetched3) != 3 {
		t.Fatalf("retired row still returned from cache: len=%d err=%v", len(fetched3), err)
	}
}

func BenchmarkAppendTimelineRows_1000Rows(b *testing.B) {
	items := make([]protocol.TimelineItem, 1000)
	out := strings.Repeat("build output line\n", 8)
	for i := range items {
		turnID := fmt.Sprintf("turn-%04d", i/5)
		switch i % 5 {
		case 0:
			items[i] = protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: fmt.Sprintf("u-%d", i), TurnID: turnID, Text: fmt.Sprintf("Prompt %d", i)}
		case 1, 2, 3:
			items[i] = protocol.TimelineItem{
				Type: protocol.TimelineToolCall, ID: fmt.Sprintf("tc-%d", i), TurnID: turnID, CallID: fmt.Sprintf("c-%d", i),
				ToolName: "Edit", ToolStatus: protocol.ToolCallCompleted,
				Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: fmt.Sprintf("/repo/f%d.go", i%50), Output: out},
			}
		case 4:
			items[i] = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: fmt.Sprintf("a-%d", i), TurnID: turnID, Text: fmt.Sprintf("Reply %d", i)}
		}
	}

	b.Run("PerRow", func(b *testing.B) {
		st := openBenchStore(b)
		if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "ag-p", WorkspaceID: "ws-1", Cwd: "/repo"}); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			for _, it := range items {
				if _, err := st.AppendTimelineRow("ag-p", 1, it); err != nil {
					b.Fatal(err)
				}
			}
		}
	})

	b.Run("BatchSingleTx", func(b *testing.B) {
		st := openBenchStore(b)
		if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "ag-b", WorkspaceID: "ws-1", Cwd: "/repo"}); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := st.AppendTimelineRows("ag-b", 1, items); err != nil {
				b.Fatal(err)
			}
		}
	})
}
