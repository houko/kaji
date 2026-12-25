//go:build !js

package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRecordJSONCodecParity_Workspace(t *testing.T) {
	if !workspaceCodecFast {
		t.Fatalf("workspaceCodecFast disabled (NumField=%d)", reflect.TypeOf(protocol.Workspace{}).NumField())
	}
	now := time.Date(2026, 12, 25, 14, 30, 45, 123456789, time.UTC)
	secOnly := time.Date(2026, 12, 25, 14, 30, 45, 0, time.UTC)
	nonUTC := time.Date(2026, 12, 25, 23, 30, 45, 500000000, time.FixedZone("JST", 9*3600))

	cases := []struct {
		name string
		w    protocol.Workspace
	}{
		{
			name: "minimal",
			w: protocol.Workspace{
				ID:        "ws-1",
				Title:     "Main",
				Cwd:       "/repo",
				Kind:      protocol.WorkspaceKindDirectory,
				CreatedAt: secOnly,
				UpdatedAt: now,
			},
		},
		{
			name: "rich_fast_path",
			w: protocol.Workspace{
				ID:                 "ws-rich",
				ProjectID:          "proj-1",
				Title:              `Fix "quotes" <tag> & café`,
				TitleSource:        protocol.TitleSourceUser,
				Cwd:                "/repo/wt-1",
				Kind:               protocol.WorkspaceKindWorktree,
				Branch:             "feat/pass5",
				BaseBranch:         "main",
				Pinned:             true,
				Archived:           true,
				LabelIDs:           []string{"lbl-1", "lbl-2"},
				BoardStatus:        protocol.BoardInProgress,
				Env:                map[string]string{"Z_KEY": "z\nline", "A_KEY": `val"1`},
				ArenaGroupID:       "arena-1",
				ArenaPrompt:        "Compare A & B",
				ActiveSessionIDs:   []string{"se-1"},
				Sequence:           42,
				CreatedAt:          secOnly,
				UpdatedAt:          now,
				ArchivedAt:         &now,
				OriginalWorkDir:    "/repo",
				ArenaStart:         "deadbeef",
				ArchivedSessionIDs: []string{"se-old"},
				WorktreePort:       4321,
				SetupBlocked:       true,
				AutoArchivedPRURL:  "https://github.com/org/repo/pull/1",
				SnoozedUntil:       &nonUTC,
				Comment:            "line1\nline2",
				CommentUpdatedAt:   &secOnly,
				ParentWorkspaceID:  "ws-parent",
				CreatedBy:          protocol.ProvenanceUser,
				CreatorSessionID:   "se-creator",
				BoardCardID:        "card-1",
				Muted:              true,
				MutedUntil:         &now,
				Color:              "indigo",
			},
		},
		{
			name: "fallback_with_checkout_status",
			w: protocol.Workspace{
				ID:        "ws-cs",
				Title:     "With checkout",
				Cwd:       "/repo/cs",
				Kind:      protocol.WorkspaceKindLocalCheckout,
				CreatedAt: now,
				UpdatedAt: now,
				CheckoutStatus: &protocol.CheckoutStatus{
					Cwd:       "/repo/cs",
					IsGitRepo: true,
					Branch:    "main",
					Dirty:     true,
					UpdatedAt: now,
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantBytes, err := json.Marshal(&tc.w)
			if err != nil {
				t.Fatal(err)
			}
			gotBytes, err := marshalWorkspaceBuf(nil, &tc.w)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotBytes) != string(wantBytes) {
				t.Fatalf("marshal mismatch:\n got: %s\nwant: %s", gotBytes, wantBytes)
			}

			var wantDec, gotDec protocol.Workspace
			if err := json.Unmarshal(wantBytes, &wantDec); err != nil {
				t.Fatal(err)
			}
			if err := unmarshalWorkspaceFast(string(wantBytes), &gotDec); err != nil {
				t.Fatal(err)
			}
			// Compare via canonical JSON round-trip and DeepEqual on timestamps.
			reGot, _ := json.Marshal(&gotDec)
			reWant, _ := json.Marshal(&wantDec)
			if string(reGot) != string(reWant) {
				t.Fatalf("unmarshal mismatch:\n got: %s\nwant: %s", reGot, reWant)
			}
		})
	}
}

func TestRecordJSONCodecParity_SessionSnapshot(t *testing.T) {
	if !sessionCodecFast {
		t.Fatalf("sessionCodecFast disabled (NumField=%d)", reflect.TypeOf(protocol.SessionSnapshot{}).NumField())
	}
	now := time.Date(2026, 12, 25, 14, 30, 45, 987654321, time.UTC)
	secOnly := time.Date(2026, 12, 25, 14, 30, 45, 0, time.UTC)

	cases := []struct {
		name string
		s    protocol.SessionSnapshot
	}{
		{
			name: "minimal",
			s: protocol.SessionSnapshot{
				ID:          "se-1",
				WorkspaceID: "ws-1",
				Cwd:         "/repo",
				Title:       "Session 1",
				Provider:    "claude",
				Status:      protocol.SessionStatusIdle,
				Epoch:       1,
				CreatedAt:   secOnly,
				UpdatedAt:   now,
			},
		},
		{
			name: "rich_fast_path",
			s: protocol.SessionSnapshot{
				ID:                 "se-rich",
				WorkspaceID:        "ws-1",
				ProjectID:          "proj-1",
				Cwd:                "/repo/wt",
				Title:              `Refactor "core" <fast> & clean`,
				TitleSource:        protocol.TitleSourceAuto,
				Provider:           "claude",
				Model:              "claude-opus-4-6",
				Mode:               "default",
				ThinkingOption:     "high",
				Status:             protocol.SessionStatusRunning,
				ActiveTurnID:       "turn-12",
				ParentSessionID:    "se-parent",
				Archived:           true,
				AttentionRequired:  true,
				AttentionReason:    protocol.AttentionPermission,
				AttentionTimestamp: &now,
				LastError:          "err\nline",
				Labels:             map[string]string{"k2": "v2", "k1": "v1"},
				Epoch:              3,
				LastSequence:       145,
				Sequence:           99,
				CreatedAt:          secOnly,
				UpdatedAt:          now,
				TurnStartedAt:      &secOnly,
				Activity:           protocol.ActivityWorking,
				LastUserText:       "hello \"world\"",
				LastAssistantText:  "done\nok",
				SideChatOf:         "se-main",
				CompactionCount:    2,
				Muted:              true,
				MutedUntil:         &now,
				ProfileID:          "prof-1",
				ProfileName:        "Default",
			},
		},
		{
			name: "fallback_with_usage_and_persistence",
			s: protocol.SessionSnapshot{
				ID:          "se-fb",
				WorkspaceID: "ws-1",
				Cwd:         "/repo",
				Title:       "With usage",
				Provider:    "codex",
				Status:      protocol.SessionStatusIdle,
				Usage:       &protocol.SessionUsage{InputTokens: 100, OutputTokens: 200},
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantBytes, err := json.Marshal(&tc.s)
			if err != nil {
				t.Fatal(err)
			}
			gotBytes, err := marshalSessionSnapshotBuf(nil, &tc.s)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotBytes) != string(wantBytes) {
				t.Fatalf("marshal mismatch:\n got: %s\nwant: %s", gotBytes, wantBytes)
			}

			var wantDec, gotDec protocol.SessionSnapshot
			if err := json.Unmarshal(wantBytes, &wantDec); err != nil {
				t.Fatal(err)
			}
			if err := unmarshalSessionSnapshotFast(string(wantBytes), &gotDec); err != nil {
				t.Fatal(err)
			}
			reGot, _ := json.Marshal(&gotDec)
			reWant, _ := json.Marshal(&wantDec)
			if string(reGot) != string(reWant) {
				t.Fatalf("unmarshal mismatch:\n got: %s\nwant: %s", reGot, reWant)
			}
		})
	}
}

func TestIsActiveWorkspaceDirAndBases(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	w1, err := st.SaveWorkspace(protocol.Workspace{
		ID:              "ws-1",
		Title:           "WS 1",
		Cwd:             "/repo/wt1",
		OriginalWorkDir: "/repo/main",
		BaseBranch:      "develop",
		Kind:            protocol.WorkspaceKindWorktree,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{
		ID:         "ws-arch",
		Title:      "Archived",
		Cwd:        "/repo/archived",
		BaseBranch: "main",
		Archived:   true,
	}); err != nil {
		t.Fatal(err)
	}

	// Cold call warms active workspace index; subsequent calls hit cache.
	for iter := 0; iter < 2; iter++ {
		ok, err := st.IsActiveWorkspaceDir("/repo/wt1")
		if err != nil || !ok {
			t.Fatalf("iter %d: /repo/wt1 ok=%v err=%v", iter, ok, err)
		}
		ok, err = st.IsActiveWorkspaceDir("/repo/main")
		if err != nil || !ok {
			t.Fatalf("iter %d: /repo/main ok=%v err=%v", iter, ok, err)
		}
		ok, err = st.IsActiveWorkspaceDir("/repo/archived")
		if err != nil || ok {
			t.Fatalf("iter %d: /repo/archived should not be active: ok=%v err=%v", iter, ok, err)
		}
		found := map[string]string{}
		if err := st.VisitActiveWorkspaceBases(func(cwd, base string) bool {
			found[cwd] = base
			return true
		}); err != nil {
			t.Fatal(err)
		}
		if len(found) != 1 || found["/repo/wt1"] != "develop" {
			t.Fatalf("iter %d: bases=%v", iter, found)
		}
	}

	// Archiving w1 must invalidate the active directory cache immediately.
	w1.Archived = true
	if _, err := st.SaveWorkspace(w1); err != nil {
		t.Fatal(err)
	}
	ok, err := st.IsActiveWorkspaceDir("/repo/wt1")
	if err != nil || ok {
		t.Fatalf("archived workspace still reported active: ok=%v err=%v", ok, err)
	}
}

func BenchmarkSearchText_FTS_Cold(b *testing.B) {
	st := openBenchStore(b)
	sessionIDs := make([]string, 0, 40)
	for a := 0; a < 40; a++ {
		agID := fmt.Sprintf("ag-%02d", a)
		sessionIDs = append(sessionIDs, agID)
		if _, err := st.SaveSession(protocol.SessionSnapshot{
			ID:       agID,
			Title:    fmt.Sprintf("Session work %02d", a),
			Provider: "claude",
		}); err != nil {
			b.Fatal(err)
		}
		items := make([]protocol.TimelineItem, 50)
		for m := range items {
			txt := fmt.Sprintf("Standard log message number %d for session %02d processing routine work.", m, a)
			if a == 17 && m == 25 {
				txt = "Found critical deadlock in websocket reconnection handshake handler."
			}
			items[m] = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt}
		}
		if _, err := st.AppendTimelineRows(agID, 1, items); err != nil {
			b.Fatal(err)
		}
	}
	q := SearchTextQuery{
		SessionIDs: sessionIDs,
		Terms:      []string{protocol.NormalizeSearchText("reconnection")},
		Limit:      20,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.cache.invalidateSearch()
		hits, _, err := st.SearchText(q)
		if err != nil || len(hits) != 1 {
			b.Fatalf("hits=%d err=%v", len(hits), err)
		}
	}
}

func BenchmarkIsActiveWorkspaceDir(b *testing.B) {
	st := openBenchStore(b)
	for i := 0; i < 40; i++ {
		if _, err := st.SaveWorkspace(protocol.Workspace{
			ID:        fmt.Sprintf("ws-%02d", i),
			ProjectID: "proj-1",
			Title:     fmt.Sprintf("WS %02d", i),
			Cwd:       fmt.Sprintf("/repo/ws-%02d", i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	// Warm cache.
	if _, err := st.IsActiveWorkspaceDir("/repo/ws-20"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ok, err := st.IsActiveWorkspaceDir("/repo/ws-20")
		if err != nil || !ok {
			b.Fatalf("ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkRecordJSONCodec(b *testing.B) {
	now := time.Now().UTC()
	ws := protocol.Workspace{
		ID:        "ws-bench",
		ProjectID: "proj-1",
		Title:     "Workspace benchmark",
		Cwd:       "/repo/worktree/ws-bench",
		Kind:      protocol.WorkspaceKindWorktree,
		Branch:    "feat/perf-pass5",
		BaseBranch: "main",
		LabelIDs:  []string{"lbl-1", "lbl-2"},
		CreatedAt: now,
		UpdatedAt: now,
	}
	wsRaw, _ := json.Marshal(&ws)
	wsRawStr := string(wsRaw)

	ag := protocol.SessionSnapshot{
		ID:                "se-bench",
		WorkspaceID:       "ws-bench",
		Cwd:               "/repo/worktree/ws-bench",
		Title:             "Optimize SQLite store codec",
		Provider:          "claude",
		Model:             "claude-opus-4-6",
		Status:            protocol.SessionStatusRunning,
		Epoch:             1,
		LastSequence:      240,
		CreatedAt:         now,
		UpdatedAt:         now,
		LastUserText:      "Profile and optimize cold timeline and workspace reads",
		LastAssistantText: strings.Repeat("Finished analyzing pprof output. ", 4),
	}
	agRaw, _ := json.Marshal(&ag)
	agRawStr := string(agRaw)

	b.Run("UnmarshalWorkspace_Stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var dst protocol.Workspace
			if err := json.Unmarshal(wsRaw, &dst); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("UnmarshalWorkspace_Fast", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var dst protocol.Workspace
			if err := unmarshalWorkspaceFast(wsRawStr, &dst); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("UnmarshalSession_Stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var dst protocol.SessionSnapshot
			if err := json.Unmarshal(agRaw, &dst); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("UnmarshalSession_Fast", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var dst protocol.SessionSnapshot
			if err := unmarshalSessionSnapshotFast(agRawStr, &dst); err != nil {
				b.Fatal(err)
			}
		}
	})
}
