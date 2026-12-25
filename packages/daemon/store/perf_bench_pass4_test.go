//go:build !js

package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkFetchTimeline_Cold(b *testing.B) {
	st := openBenchStore(b)
	// Seed 200 turns * 10 rows = 2,000 rows in a single batch so setup is fast.
	if _, err := st.SaveWorkspace(protocol.Workspace{
		ID:     "ws-cold",
		Title:  "Cold Bench WS",
		Branch: "feat/cold",
		Cwd:    "/repo/worktree",
	}); err != nil {
		b.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{
		ID:          "ag-cold",
		WorkspaceID: "ws-cold",
		Cwd:         "/repo/worktree",
		Title:       "Cold Timeline Bench",
		Provider:    "claude",
	}); err != nil {
		b.Fatal(err)
	}
	toolOut := strings.Repeat("diagnostic output line from go test\n", 12)
	items := make([]protocol.TimelineItem, 0, 1000)
	for t := 1; t <= 100; t++ {
		turnID := fmt.Sprintf("turn-%04d", t)
		items = append(items, protocol.TimelineItem{
			Type:   protocol.TimelineUserMessage,
			ID:     fmt.Sprintf("u-%04d", t),
			TurnID: turnID,
			Text:   fmt.Sprintf("Please inspect module %04d and optimize query latency in packages/daemon/store", t),
		})
		for c := 0; c < 8; c++ {
			dt := protocol.ToolDetailRead
			tn := "Read"
			if c == 0 {
				dt = protocol.ToolDetailEdit
				tn = "Edit"
			}
			fp := fmt.Sprintf("/repo/worktree/src/pkg%02d/file%03d.go", c%10, (t*7+c)%200)
			items = append(items, protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ID:         fmt.Sprintf("tc-%04d-%02d", t, c),
				TurnID:     turnID,
				CallID:     fmt.Sprintf("call-%04d-%02d", t, c),
				ToolName:   tn,
				ToolStatus: protocol.ToolCallCompleted,
				Detail: &protocol.ToolCallDetail{
					Type:        dt,
					Description: fmt.Sprintf("Inspect and update %s", fp),
					FilePath:    fp,
					Output:      toolOut,
				},
			})
		}
		items = append(items, protocol.TimelineItem{
			Type:   protocol.TimelineAssistantMessage,
			ID:     fmt.Sprintf("a-%04d", t),
			TurnID: turnID,
			Text:   fmt.Sprintf("Completed pass %04d: optimized index coverage and reduced allocations.", t),
		})
	}
	if _, err := st.AppendTimelineRows("ag-cold", 1, items); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.cache.invalidateTimeline("ag-cold")
		rows, _, _, err := st.FetchTimeline("ag-cold", 400, 200, false)
		if err != nil || len(rows) != 200 {
			b.Fatalf("len=%d err=%v", len(rows), err)
		}
	}
}

func BenchmarkCloneTimeline_1000Rows(b *testing.B) {
	st := openBenchStore(b)
	if _, err := st.SaveWorkspace(protocol.Workspace{
		ID:     "ws-clone-bench",
		Title:  "Clone Bench WS",
		Branch: "feat/clone",
		Cwd:    "/repo",
	}); err != nil {
		b.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{
		ID:          "ag-src",
		WorkspaceID: "ws-clone-bench",
		Cwd:         "/repo",
		Title:       "Source Session",
		Provider:    "claude",
	}); err != nil {
		b.Fatal(err)
	}
	out := strings.Repeat("build output line\n", 8)
	items := make([]protocol.TimelineItem, 1000)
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
	if _, err := st.AppendTimelineRows("ag-src", 1, items); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		dstID := fmt.Sprintf("ag-dst-%d", i)
		if _, err := st.SaveSession(protocol.SessionSnapshot{
			ID:          dstID,
			WorkspaceID: "ws-clone-bench",
			Cwd:         "/repo",
			Title:       "Cloned Session",
			Provider:    "claude",
		}); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		n, err := st.CloneTimeline("ag-src", dstID, 0)
		if err != nil || n != 1000 {
			b.Fatalf("n=%d err=%v", n, err)
		}
	}
}

func BenchmarkListSessions_ByWorkspace_Cold(b *testing.B) {
	st := openBenchStore(b)
	for w := 0; w < 50; w++ {
		for a := 0; a < 10; a++ {
			if _, err := st.SaveSession(protocol.SessionSnapshot{
				ID:          fmt.Sprintf("ag-%02d-%02d", w, a),
				WorkspaceID: fmt.Sprintf("ws-%02d", w),
				Cwd:         "/repo",
				Title:       fmt.Sprintf("Session %d", a),
				Archived:    a >= 5,
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.cache.clearAll()
		list, err := st.ListSessions("ws-25", false)
		if err != nil || len(list) != 5 {
			b.Fatalf("len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkListWorkspaces_Active_Cold(b *testing.B) {
	st := openBenchStore(b)
	for i := 0; i < 400; i++ {
		if _, err := st.SaveWorkspace(protocol.Workspace{
			ID:        fmt.Sprintf("ws-%03d", i),
			ProjectID: "proj-1",
			Title:     fmt.Sprintf("Workspace %03d", i),
			Cwd:       fmt.Sprintf("/repo/ws-%03d", i),
			Archived:  i >= 40,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.cache.clearAll()
		list, err := st.ListWorkspaces(false)
		if err != nil || len(list) != 40 {
			b.Fatalf("len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkTimelineJSONCodec(b *testing.B) {
	exit0 := 0
	toolItem := protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ID:         "tc-0001",
		TurnID:     "turn-0042",
		CallID:     "call-0001",
		ToolName:   "Edit",
		ToolStatus: protocol.ToolCallCompleted,
		Detail: &protocol.ToolCallDetail{
			Type:        protocol.ToolDetailEdit,
			FilePath:    "/repo/worktree/packages/daemon/store/store.go",
			Description: "Update timeline row encoder",
			ExitCode:    &exit0,
			Output:      strings.Repeat("line of output with \"quotes\" and <tags>\n", 8),
		},
	}
	streamItem := protocol.TimelineItem{
		Type:      protocol.TimelineAssistantMessage,
		ID:        "msg-0042",
		TurnID:    "turn-0042",
		Text:      strings.Repeat("token chunk text ", 40),
		Streaming: true,
	}
	toolRaw, _ := json.Marshal(&toolItem)
	toolRawStr := string(toolRaw)

	b.Run("MarshalStreaming_Stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			buf, err := json.Marshal(streamItem)
			if err != nil || len(buf) == 0 {
				b.Fatal(err)
			}
		}
	})
	b.Run("MarshalStreaming_FastPooled", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			bp := getTimelineJSONBuf()
			buf, err := marshalTimelineItemBuf((*bp)[:0], &streamItem)
			if err != nil || len(buf) == 0 {
				b.Fatal(err)
			}
			*bp = buf
			putTimelineJSONBuf(bp)
		}
	})
	b.Run("MarshalToolCall_Stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			buf, err := json.Marshal(toolItem)
			if err != nil || len(buf) == 0 {
				b.Fatal(err)
			}
		}
	})
	b.Run("MarshalToolCall_FastPooled", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			bp := getTimelineJSONBuf()
			buf, err := marshalTimelineItemBuf((*bp)[:0], &toolItem)
			if err != nil || len(buf) == 0 {
				b.Fatal(err)
			}
			*bp = buf
			putTimelineJSONBuf(bp)
		}
	})
	b.Run("UnmarshalToolCall_Stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var it protocol.TimelineItem
			if err := json.Unmarshal(toolRaw, &it); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("UnmarshalToolCall_Fast", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var it protocol.TimelineItem
			if err := unmarshalTimelineItemFast(toolRawStr, &it, nil); err != nil {
				b.Fatal(err)
			}
		}
	})
}
