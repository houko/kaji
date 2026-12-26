//go:build !js

package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTimelineItemStructFieldCountGuard(t *testing.T) {
	// Guard against silent drift if fields are added to protocol.TimelineItem or protocol.ToolCallDetail.
	if got := reflect.TypeOf(protocol.TimelineItem{}).NumField(); got != 38 {
		t.Fatalf("protocol.TimelineItem has %d fields (expected 38); update timeline_json.go fast codec", got)
	}
	if got := reflect.TypeOf(protocol.ToolCallDetail{}).NumField(); got != 15 {
		t.Fatalf("protocol.ToolCallDetail has %d fields (expected 15); update timeline_json.go fast codec", got)
	}
}

func assertTimelineJSONParity(t *testing.T, name string, item protocol.TimelineItem, expectFast bool) {
	t.Helper()
	want, err := json.Marshal(&item)
	if err != nil {
		t.Fatalf("%s: json.Marshal: %v", name, err)
	}
	fastOut, usedFast := appendTimelineItemJSONFast(nil, &item)
	if usedFast != expectFast {
		t.Fatalf("%s: usedFast=%v, want %v", name, usedFast, expectFast)
	}
	got, err := marshalTimelineItemBuf(nil, &item)
	if err != nil {
		t.Fatalf("%s: marshalTimelineItemBuf: %v", name, err)
	}
	if usedFast && !bytes.Equal(fastOut, got) {
		t.Fatalf("%s: fastOut != got", name)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s: wire mismatch:\ngot:  %s\nwant: %s", name, got, want)
	}

	// Verify round-trip decoding parity against encoding/json.Unmarshal.
	var wantDecoded, gotDecoded protocol.TimelineItem
	if err := json.Unmarshal(want, &wantDecoded); err != nil {
		t.Fatalf("%s: json.Unmarshal: %v", name, err)
	}
	var slab detailSlab
	if err := unmarshalTimelineItemFast(string(got), &gotDecoded, &slab); err != nil {
		t.Fatalf("%s: unmarshalTimelineItemFast: %v", name, err)
	}
	if !reflect.DeepEqual(gotDecoded, wantDecoded) {
		t.Fatalf("%s: decoded mismatch:\ngot:  %#v\nwant: %#v", name, gotDecoded, wantDecoded)
	}
}

func TestTimelineJSONParityAllEscapesAndShapes(t *testing.T) {
	// Build a string containing every ASCII byte 0..127 plus UTF-8 edge cases.
	var allASCII bytes.Buffer
	for b := 0; b < 128; b++ {
		allASCII.WriteByte(byte(b))
	}
	trickyText := allASCII.String() + "日本語🚀café\u2028line\u2029para" + string([]byte{0xff, 0xfe, 0xc3, 0x28, 0xe2, 0x82})
	exitZero := 0
	exitNeg := -1
	exit137 := 137

	cases := []struct {
		name       string
		item       protocol.TimelineItem
		expectFast bool
	}{
		{
			name:       "minimal",
			item:       protocol.TimelineItem{Type: protocol.TimelineAssistantMessage},
			expectFast: true,
		},
		{
			name: "streaming_assistant_tricky_escapes",
			item: protocol.TimelineItem{
				Type:              protocol.TimelineAssistantMessage,
				ID:                "msg-1",
				TurnID:            "turn-1",
				ProviderMessageID: "prov-1",
				Text:              trickyText,
				Streaming:         true,
				TurnModel:         "claude-sonnet-4-6",
				TurnDurationMs:    4200,
			},
			expectFast: true,
		},
		{
			name: "all_scalar_fields_and_detail_without_rawinput",
			item: protocol.TimelineItem{
				Type:              protocol.TimelineToolCall,
				ID:                "tc-1",
				TurnID:            "t-1",
				ProviderMessageID: "pm-1",
				Text:              "running <cmd> & \"args\"\\path\nline2",
				CallID:            "call-1",
				ToolName:          "Bash",
				ToolStatus:        protocol.ToolCallCompleted,
				Detail: &protocol.ToolCallDetail{
					Type:        protocol.ToolDetailShell,
					Command:     "go test ./... && echo '<ok>'",
					Cwd:         "/repo/worktree",
					ExitCode:    &exitZero,
					Output:      "ok\tpkg\t0.123s\n\t\"quoted\"\r\n",
					FilePath:    "/repo/a.go",
					OldString:   "old\x00val",
					NewString:   "new\x1fval",
					Content:     "content\u2028\u2029",
					Query:       "foo & bar",
					URL:         "https://example.com/?a=1&b=2",
					SubAgentID:  "sub-1",
					Description: "desc",
					RawInput:    map[string]any{}, // empty map is omitted by omitempty
				},
				ErrorCode:        "E_TEST",
				Severity:         "warning",
				FromProvider:     "claude",
				ToProvider:       "codex",
				CheckpointRef:    "ref-a",
				EndCheckpointRef: "ref-b",
				TurnDurationMs:   -5,
				TurnModel:        "m1",
				Streaming:        false,
				PluginID:         "plug-1",
				Title:            "Card <Title>",
				VisualID:         "vis-1",
				VisualHeight:     320,
				Interrupted:      protocol.TurnInterruptedStopped,
			},
			expectFast: true,
		},
		{
			name: "detail_negative_and_positive_exit_code",
			item: protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ToolName:   "Bash",
				ToolStatus: protocol.ToolCallFailed,
				Detail:     &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, ExitCode: &exitNeg},
			},
			expectFast: true,
		},
		{
			name: "detail_empty_struct",
			item: protocol.TimelineItem{
				Type:   protocol.TimelineToolCall,
				Detail: &protocol.ToolCallDetail{ExitCode: &exit137},
			},
			expectFast: true,
		},
		{
			name: "fallback_attachments",
			item: protocol.TimelineItem{
				Type:        protocol.TimelineUserMessage,
				Text:        "see file",
				Attachments: []protocol.SessionAttachment{{Type: "file", Name: "a.go", Path: "a.go"}},
			},
			expectFast: false,
		},
		{
			name: "fallback_detail_raw_input",
			item: protocol.TimelineItem{
				Type:   protocol.TimelineToolCall,
				Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"k": "v"}},
			},
			expectFast: false,
		},
		{
			name: "fallback_detail_pictures",
			item: protocol.TimelineItem{
				Type:   protocol.TimelineToolCall,
				Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Output: "Took a screenshot.", Pictures: []protocol.ToolPicture{{ID: "ab.png", Width: 1280, Height: 800}}},
			},
			expectFast: false,
		},
		{
			name: "fallback_todos",
			item: protocol.TimelineItem{
				Type:  protocol.TimelineTodo,
				Todos: []protocol.TodoItem{{ID: "1", Content: "work", Status: "pending"}},
			},
			expectFast: false,
		},
		{
			name: "fast_turn_diff",
			item: protocol.TimelineItem{
				Type:     protocol.TimelineUserMessage,
				Text:     "hi",
				TurnDiff: &protocol.TurnDiffStat{Additions: 10, Deletions: 2, Files: 3, SharedWorktree: true},
			},
			expectFast: true,
		},
		{
			name: "fast_turn_usage",
			item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				Text:      "done",
				TurnUsage: &protocol.SessionUsage{InputTokens: 100, OutputTokens: 50},
			},
			expectFast: true,
		},
		{
			name: "fallback_plugin_data",
			item: protocol.TimelineItem{
				Type:       protocol.TimelinePlugin,
				PluginID:   "p1",
				PluginData: map[string]any{"count": 3},
			},
			expectFast: false,
		},
		{
			name: "fast_repeat",
			item: protocol.TimelineItem{
				Type:   protocol.TimelineError,
				Repeat: &protocol.TurnRepeat{Tool: "Bash", Calls: 10},
			},
			expectFast: true,
		},
		{
			name: "fast_retry",
			item: protocol.TimelineItem{
				Type:  protocol.TimelineNotification,
				Retry: &protocol.TurnRetry{Attempt: 1, Max: 5, WaitSeconds: 15, Error: "API Error: 529 Overloaded"},
			},
			expectFast: true,
		},
		{
			name: "fast_handover",
			item: protocol.TimelineItem{
				Type:     protocol.TimelineModelBackup,
				Handover: &protocol.ModelHandover{FromModel: "claude-opus-4-6", ToModel: "claude-sonnet-4-6", Error: "quota"},
			},
			expectFast: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertTimelineJSONParity(t, tc.name, tc.item, tc.expectFast)
		})
	}
}

func TestTimelineJSONParityRandomized(t *testing.T) {
	rng := rand.New(rand.NewSource(20261225))
	types := []protocol.TimelineItemType{
		protocol.TimelineUserMessage,
		protocol.TimelineAssistantMessage,
		protocol.TimelineReasoning,
		protocol.TimelineToolCall,
		protocol.TimelineError,
		protocol.TimelineNotification,
		protocol.TimelineVisual,
	}
	statuses := []protocol.ToolCallStatus{
		"", protocol.ToolCallRunning, protocol.ToolCallWaiting, protocol.ToolCallCompleted, protocol.ToolCallFailed, protocol.ToolCallCanceled,
	}
	detailTypes := []protocol.ToolCallDetailType{
		protocol.ToolDetailShell, protocol.ToolDetailRead, protocol.ToolDetailEdit, protocol.ToolDetailWrite, protocol.ToolDetailSearch, protocol.ToolDetailUnknown,
	}
	alphabet := []byte("abcXYZ0123 \t\n\r\"\\<>&/\x00\x08\x0c\x1f")
	randStr := func(maxLen int) string {
		n := rng.Intn(maxLen + 1)
		if n == 0 {
			return ""
		}
		buf := make([]byte, 0, n+8)
		for len(buf) < n {
			switch rng.Intn(10) {
			case 0:
				buf = append(buf, "中"...)
			case 1:
				buf = append(buf, "🚀"...)
			case 2:
				buf = append(buf, "\u2028"...)
			case 3:
				buf = append(buf, 0xff) // invalid UTF-8
			default:
				buf = append(buf, alphabet[rng.Intn(len(alphabet))])
			}
		}
		return string(buf)
	}

	for i := 0; i < 400; i++ {
		it := protocol.TimelineItem{
			Type:              types[rng.Intn(len(types))],
			ID:                randStr(12),
			TurnID:            randStr(12),
			ProviderMessageID: randStr(8),
			Text:              randStr(64),
			CallID:            randStr(10),
			ToolName:          randStr(10),
			ToolStatus:        statuses[rng.Intn(len(statuses))],
			ErrorCode:         randStr(8),
			Severity:          randStr(8),
			FromProvider:      randStr(6),
			ToProvider:        randStr(6),
			CheckpointRef:     randStr(10),
			EndCheckpointRef:  randStr(10),
			TurnDurationMs:    int64(rng.Intn(5000) - 500),
			TurnModel:         randStr(12),
			Streaming:         rng.Intn(2) == 1,
			PluginID:          randStr(8),
			Title:             randStr(16),
			VisualID:          randStr(8),
			VisualHeight:      rng.Intn(600),
			Interrupted:       randStr(8),
		}
		if rng.Intn(2) == 1 {
			d := &protocol.ToolCallDetail{
				Type:        detailTypes[rng.Intn(len(detailTypes))],
				Command:     randStr(24),
				Cwd:         randStr(16),
				Output:      randStr(48),
				FilePath:    randStr(24),
				OldString:   randStr(16),
				NewString:   randStr(16),
				Content:     randStr(24),
				Query:       randStr(16),
				URL:         randStr(20),
				SubAgentID:  randStr(10),
				Description: randStr(20),
			}
			if rng.Intn(2) == 1 {
				code := rng.Intn(256) - 2
				d.ExitCode = &code
			}
			it.Detail = d
		}
		assertTimelineJSONParity(t, fmt.Sprintf("rand-%d", i), it, true)
	}
}

func TestUnmarshalTimelineItemFastEdgeCases(t *testing.T) {
	inputs := []string{
		`{}`,
		`  { "type" : "user_message" , "text" : "hello\nworld\/slash\b\f\t\r\"\\" , "streaming" : null , "turnDurationMs" : null }  `,
		`{"type":"assistant_message","text":"emoji \uD83D\uDE00 lone \uD83D end \u003c\u003e\u0026"}`,
		`{"type":"tool_call","detail":{"type":"shell","exitCode":null,"rawInput":null,"command":"ls"}}`,
		`{"type":"tool_call","detail":null,"id":null,"text":null}`,
		`{"TYPE":"user_message","TEXT":"case-insensitive fallback"}`,
		`{"type":"user_message","unknownField":{"nested":[1,2,3]},"text":"ok"}`,
		`{"type":"user_message","text":"first","text":"second"}`,
		`{"type":"user_message","t\u0065xt":"escaped key fallback"}`,
	}
	for i, raw := range inputs {
		var want, got protocol.TimelineItem
		wantErr := json.Unmarshal([]byte(raw), &want)
		var slab detailSlab
		gotErr := unmarshalTimelineItemFast(raw, &got, &slab)
		if (wantErr == nil) != (gotErr == nil) {
			t.Fatalf("case %d: err mismatch got=%v want=%v raw=%s", i, gotErr, wantErr, raw)
		}
		if wantErr == nil && !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d: value mismatch:\ngot:  %#v\nwant: %#v\nraw:  %s", i, got, want, raw)
		}
	}

	// Malformed JSON must fail just like json.Unmarshal.
	badInputs := []string{
		``,
		`{`,
		`{"type":"user_message",}`,
		`{"type":"user_message"} trailing`,
		`{"type":"user_message","text":"unterminated`,
		`{"type":"user_message","text":"raw\x01ctrl"}`,
		`{"type":"user_message","turnDurationMs":1.5}`,
		`{"type":"user_message","streaming":123}`,
		`{"type":"tool_call","detail":{"type":"shell","exitCode":99999999999999999999999}}`,
	}
	for i, raw := range badInputs {
		var got protocol.TimelineItem
		if err := unmarshalTimelineItemFast(raw, &got, nil); err == nil {
			t.Fatalf("bad case %d (%q): expected error, got nil (%#v)", i, raw, got)
		}
	}
}

func TestPass4SessionCacheAndTimelineInvalidation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.SaveWorkspace(protocol.Workspace{
		ID:     "ws-1",
		Title:  "WS 1",
		Branch: "main",
		Cwd:    "/repo",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Flat session cached as parsed struct: verify mutation isolation and list cache invalidation.
	now := time.Now().UTC()
	flat := protocol.SessionSnapshot{
		ID:          "se-flat",
		WorkspaceID: "ws-1",
		Cwd:         "/repo",
		Title:       "Flat Session",
		Provider:    "claude",
		Labels:      map[string]string{"env": "dev"},
		Usage:       &protocol.SessionUsage{InputTokens: 10},
		TurnStartedAt: &now,
		Persistence: &protocol.SessionPersistenceHandle{
			Provider:          "claude",
			ProviderSessionID: "ps-1",
			Metadata:          map[string]any{"k": "v1"},
		},
	}
	if _, err := st.SaveSession(flat); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetSession("se-flat")
	if err != nil || !ok || got.Labels["env"] != "dev" || got.Usage.InputTokens != 10 {
		t.Fatalf("GetSession flat: %+v ok=%v err=%v", got, ok, err)
	}
	got.Labels["env"] = "mutated"
	got.Usage.InputTokens = 999
	got.Persistence.Metadata["k"] = "mutated"
	got2, _, _ := st.GetSession("se-flat")
	if got2.Labels["env"] != "dev" || got2.Usage.InputTokens != 10 || got2.Persistence.Metadata["k"] != "v1" {
		t.Fatalf("flat session cache mutated: %+v", got2)
	}

	// 2. Complex session (raw fallback) also isolates caller mutations in GetSession & ListSessions.
	complexSess := protocol.SessionSnapshot{
		ID:          "se-complex",
		WorkspaceID: "ws-1",
		Cwd:         "/repo",
		Title:       "Complex Session",
		Provider:    "claude",
		QueuedMessages: []protocol.QueuedMessage{
			{ID: "q1", Text: "follow-up", CreatedAt: now},
		},
	}
	if _, err := st.SaveSession(complexSess); err != nil {
		t.Fatal(err)
	}
	list1, err := st.ListSessions("ws-1", false)
	if err != nil || len(list1) != 2 {
		t.Fatalf("ListSessions: len=%d err=%v", len(list1), err)
	}
	for i := range list1 {
		if list1[i].ID == "se-flat" {
			list1[i].Labels["env"] = "list-mutated"
		}
		if list1[i].ID == "se-complex" {
			list1[i].QueuedMessages[0].Text = "list-mutated"
		}
	}
	list2, err := st.ListSessions("ws-1", false)
	if err != nil || len(list2) != 2 {
		t.Fatalf("ListSessions 2: len=%d err=%v", len(list2), err)
	}
	for _, s := range list2 {
		if s.ID == "se-flat" && s.Labels["env"] != "dev" {
			t.Fatalf("ListSessions flat cache mutated: %+v", s.Labels)
		}
		if s.ID == "se-complex" && s.QueuedMessages[0].Text != "follow-up" {
			t.Fatalf("ListSessions complex cache mutated: %+v", s.QueuedMessages)
		}
	}

	// 3. ListTimelinePrompts cache isolation & invalidation.
	r1, err := st.AppendTimelineRow("se-flat", 1, protocol.TimelineItem{
		Type:   protocol.TimelineUserMessage,
		ID:     "u1",
		TurnID: "t1",
		Text:   "initial prompt alpha",
	})
	if err != nil {
		t.Fatal(err)
	}
	p1, err := st.ListTimelinePrompts("se-flat")
	if err != nil || len(p1) != 1 || p1[0].Item.Text != "initial prompt alpha" {
		t.Fatalf("ListTimelinePrompts 1: %+v err=%v", p1, err)
	}
	p1[0].Item.Text = "mutated"
	p2, err := st.ListTimelinePrompts("se-flat")
	if err != nil || len(p2) != 1 || p2[0].Item.Text != "initial prompt alpha" {
		t.Fatalf("ListTimelinePrompts cache mutated: %+v", p2)
	}

	// 4. UpdateTimelineRow zero-tx fast path (Read tool) + Edit tool file add/remove + retired row guard.
	readRow, err := st.AppendTimelineRow("se-flat", 1, protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ID:         "tc-read",
		TurnID:     "t1",
		CallID:     "c-read",
		ToolName:   "Read",
		ToolStatus: protocol.ToolCallRunning,
		Detail:     &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "/repo/readme.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	readRow.Item.ToolStatus = protocol.ToolCallCompleted
	readRow.Item.Detail.Output = "hello readme"
	if err := st.UpdateTimelineRow(readRow); err != nil {
		t.Fatal(err)
	}
	foundRead, ok, err := st.FindTimelineRowByItemID("se-flat", "tc-read")
	if err != nil || !ok || foundRead.Item.ToolStatus != protocol.ToolCallCompleted || foundRead.Item.Detail.Output != "hello readme" {
		t.Fatalf("readRow after zero-tx update: %+v ok=%v err=%v", foundRead, ok, err)
	}

	editRow, err := st.AppendTimelineRow("se-flat", 1, protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ID:         "tc-edit",
		TurnID:     "t1",
		CallID:     "c-edit",
		ToolName:   "Edit",
		ToolStatus: protocol.ToolCallRunning,
		Detail:     &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/repo/pkg/a.go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Warm SessionFiles cache.
	sf1, err := st.SessionFiles(SessionFilesQuery{SessionIDs: []string{"se-flat"}, Patterns: []string{"pkg/**"}})
	if err != nil || len(sf1) != 1 || sf1[0].Path != "pkg/a.go" {
		t.Fatalf("SessionFiles initial: %+v err=%v", sf1, err)
	}
	// Mark Edit as failed: must remove session_files entry and invalidate SessionFiles cache.
	editRow.Item.ToolStatus = protocol.ToolCallFailed
	if err := st.UpdateTimelineRow(editRow); err != nil {
		t.Fatal(err)
	}
	sf2, err := st.SessionFiles(SessionFilesQuery{SessionIDs: []string{"se-flat"}, Patterns: []string{"pkg/**"}})
	if err != nil || len(sf2) != 0 {
		t.Fatalf("SessionFiles after failed edit: %+v err=%v", sf2, err)
	}

	// Retire r1 and then update it: retired row must NOT reappear in search index or prompts.
	if err := st.RetireTimelineRow("se-flat", r1.Sequence); err != nil {
		t.Fatal(err)
	}
	if prompts, err := st.ListTimelinePrompts("se-flat"); err != nil || len(prompts) != 0 {
		t.Fatalf("ListTimelinePrompts after retire: %+v err=%v", prompts, err)
	}
	r1.Item.Text = "retired phantom keyword"
	if err := st.UpdateTimelineRow(r1); err != nil {
		t.Fatal(err)
	}
	if hits, _, err := st.SearchText(SearchTextQuery{SessionIDs: []string{"se-flat"}, Terms: []string{"phantom"}}); err != nil || len(hits) != 0 {
		t.Fatalf("retired row indexed on update: %+v err=%v", hits, err)
	}

	// Missing row update is a no-op.
	missing := r1
	missing.Sequence = 999999
	if err := st.UpdateTimelineRow(missing); err != nil {
		t.Fatalf("missing row update returned error: %v", err)
	}
}

func TestPass4ConcurrentReadWriteRace(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-r", Title: "Race WS", Branch: "main", Cwd: "/repo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-r", WorkspaceID: "ws-r", Cwd: "/repo", Title: "Race Session", Provider: "claude"}); err != nil {
		t.Fatal(err)
	}
	streamRow, err := st.AppendTimelineRow("se-r", 1, protocol.TimelineItem{
		Type:      protocol.TimelineAssistantMessage,
		ID:        "stream-r",
		TurnID:    "t-r",
		Text:      "start",
		Streaming: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				if id == 0 {
					r := streamRow
					r.Item.Text = fmt.Sprintf("chunk %d", i)
					r.Item.Streaming = i%5 != 4
					_ = st.UpdateTimelineRow(r)
					_, _ = st.SaveSession(protocol.SessionSnapshot{
						ID:           "se-r",
						WorkspaceID:  "ws-r",
						Cwd:          "/repo",
						Title:        "Race Session",
						Provider:     "claude",
						LastSequence: int64(i),
					})
				} else {
					_, _, _ = st.GetSession("se-r")
					_, _ = st.ListSessions("ws-r", false)
					_, _ = st.ListTimelinePrompts("se-r")
					_, _, _, _ = st.FetchTimeline("se-r", 0, 50, false)
					_, _ = st.SessionFiles(SessionFilesQuery{SessionIDs: []string{"se-r"}, Patterns: []string{"**/*.go"}})
				}
			}
		}(g)
	}
	wg.Wait()
}
