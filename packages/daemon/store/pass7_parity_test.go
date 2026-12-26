//go:build !js

package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass7UsageHistoryParity_LogVsUniformSQLVsStreamSQL(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.SaveProject(protocol.Project{ID: "p1", Name: "alpha", Path: "/repo/alpha"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveProject(protocol.Project{ID: "p2", Name: "beta", Path: "/repo/beta"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "w1", ProjectID: "p1", Title: "W1", Cwd: "/repo/alpha"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "w2", ProjectID: "p2", Title: "W2", Cwd: "/repo/beta"}); err != nil {
		t.Fatal(err)
	}

	day0 := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	day1 := day0.AddDate(0, 0, 1)
	day2 := day1.AddDate(0, 0, 1)

	// Insert out of order + >16 distinct buckets on day1 to exercise smallStack -> largeMap promotion.
	for i := 0; i < 20; i++ {
		if err := st.SaveUsageRecord(UsageRecord{
			TurnID:      fmt.Sprintf("d1-%02d", i),
			SessionID:   "s1",
			WorkspaceID: "w1",
			Provider:    fmt.Sprintf("prov-%d", i%4),
			Model:       fmt.Sprintf("model-%02d", i),
			EndedAt:     day1.Add(time.Duration(20-i) * time.Minute),
			Usage:       protocol.SessionUsage{InputTokens: 100 + i*10, CachedInputTokens: 50, OutputTokens: 25 + i},
			CostUSD:     0.125 * float64(i+1),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Earlier record inserted after later records (tests binary insertion into usageLog).
	if err := st.SaveUsageRecord(UsageRecord{
		TurnID:      "d0-early",
		SessionID:   "s0",
		WorkspaceID: "w2",
		Provider:    "claude",
		Model:       "opus",
		EndedAt:     day0.Add(2 * time.Hour),
		Usage:       protocol.SessionUsage{InputTokens: 500, CachedInputTokens: 100, OutputTokens: 80},
		CostUSD:     0.5,
	}); err != nil {
		t.Fatal(err)
	}
	// Duplicate turn_id must be ignored.
	if err := st.SaveUsageRecord(UsageRecord{
		TurnID:      "d0-early",
		SessionID:   "s0",
		WorkspaceID: "w1",
		Provider:    "codex",
		Model:       "gpt",
		EndedAt:     day0.Add(-time.Hour),
		Usage:       protocol.SessionUsage{InputTokens: 9999},
		CostUSD:     99.0,
	}); err != nil {
		t.Fatal(err)
	}
	// Additional record on day2.
	if err := st.SaveUsageRecord(UsageRecord{
		TurnID:      "d2-1",
		SessionID:   "s2",
		WorkspaceID: "w1",
		Provider:    "claude",
		Model:       "opus",
		EndedAt:     day2.Add(30 * time.Minute),
		Usage:       protocol.SessionUsage{InputTokens: 300, CachedInputTokens: 200, OutputTokens: 60},
		CostUSD:     0.25,
	}); err != nil {
		t.Fatal(err)
	}

	assertUsageEqual := func(t *testing.T, label string, got, want protocol.UsageHistory) {
		t.Helper()
		if (got.Since == nil) != (want.Since == nil) || (got.Since != nil && !got.Since.Equal(*want.Since)) {
			t.Fatalf("%s: Since mismatch: got=%v want=%v", label, got.Since, want.Since)
		}
		if len(got.Rows) != len(want.Rows) {
			t.Fatalf("%s: len(Rows) got=%d want=%d", label, len(got.Rows), len(want.Rows))
		}
		for i := range want.Rows {
			g, w := got.Rows[i], want.Rows[i]
			if !g.Start.Equal(w.Start) || g.Provider != w.Provider || g.Model != w.Model ||
				g.ProjectID != w.ProjectID || g.Project != w.Project || g.Turns != w.Turns ||
				g.InputTokens != w.InputTokens || g.CachedInputTokens != w.CachedInputTokens ||
				g.OutputTokens != w.OutputTokens || math.Abs(g.CostUSD-w.CostUSD) > 1e-12 {
				t.Fatalf("%s: row %d mismatch:\n got: %+v\nwant: %+v", label, i, g, w)
			}
		}
	}

	uniformStarts := []time.Time{day0, day1, day2}
	fromLog, err := st.UsageHistory(uniformStarts)
	if err != nil {
		t.Fatal(err)
	}
	fromSQLUniform, err := st.usageHistorySQL(uniformStarts)
	if err != nil {
		t.Fatal(err)
	}
	assertUsageEqual(t, "log vs SQL uniform", fromLog, fromSQLUniform)

	// Non-uniform starts covering the same records.
	nonUniformStarts := []time.Time{day0.Add(time.Hour), day1, day2}
	fromLogNU, err := st.UsageHistory(nonUniformStarts)
	if err != nil {
		t.Fatal(err)
	}
	fromSQLStream, err := st.usageHistorySQL(nonUniformStarts)
	if err != nil {
		t.Fatal(err)
	}
	assertUsageEqual(t, "log vs SQL stream", fromLogNU, fromSQLStream)

	// Single-start period.
	singleStart := []time.Time{day0}
	fromLog1, err := st.UsageHistory(singleStart)
	if err != nil {
		t.Fatal(err)
	}
	fromSQL1, err := st.usageHistorySQL(singleStart)
	if err != nil {
		t.Fatal(err)
	}
	assertUsageEqual(t, "single start", fromLog1, fromSQL1)

	// Incremental insert while usageLog is warm (including an earlier timestamp).
	if err := st.SaveUsageRecord(UsageRecord{
		TurnID:      "d0-earliest",
		SessionID:   "s0",
		WorkspaceID: "w2",
		Provider:    "claude",
		Model:       "opus",
		EndedAt:     day0.Add(5 * time.Minute),
		Usage:       protocol.SessionUsage{InputTokens: 10, OutputTokens: 5},
		CostUSD:     0.125,
	}); err != nil {
		t.Fatal(err)
	}
	fromLogAfter, err := st.UsageHistory(uniformStarts)
	if err != nil {
		t.Fatal(err)
	}
	fromSQLAfter, err := st.usageHistorySQL(uniformStarts)
	if err != nil {
		t.Fatal(err)
	}
	assertUsageEqual(t, "after incremental earlier insert", fromLogAfter, fromSQLAfter)
}

func TestPass7AppendJSONTimeParity(t *testing.T) {
	jst := time.FixedZone("JST", 9*3600)
	negHalf := time.FixedZone("NEG", -(5*3600 + 30*60))
	zeroZone := time.FixedZone("Z0", 0)
	times := []time.Time{
		time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 26, 10, 30, 45, 1, time.UTC),
		time.Date(2026, 12, 26, 10, 30, 45, 123456000, time.UTC),
		time.Date(2026, 12, 26, 10, 30, 45, 500000000, time.UTC),
		time.Date(2026, 12, 26, 10, 30, 45, 999999999, jst),
		time.Date(2026, 1, 2, 3, 4, 5, 70000, negHalf),
		time.Date(2026, 6, 15, 12, 0, 0, 0, zeroZone),
		time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC),
	}
	for _, ts := range times {
		want, err := json.Marshal(ts)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := appendJSONTime(nil, ts)
		if !ok {
			t.Fatalf("appendJSONTime(%v) returned ok=false", ts)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("time %v: got %s, want %s", ts, got, want)
		}
	}
	if _, ok := appendJSONTime(nil, time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Fatal("expected year 10000 to return ok=false")
	}
}

func TestPass7ParseCopyNameParity(t *testing.T) {
	cases := []struct {
		name       string
		wantOK     bool
		wantReason string
	}{
		{"kaji-20261226-150405.123-daily.db", true, "daily"},
		{"kaji-20261226-150405.000-manual.db", true, "manual"},
		{"kaji-20261226-150405.999-before-1.2.3.db", true, "before 1.2.3"},
		{"kaji-20261226-150405.001-before-restore.db", true, "before restore"},
		{"kaji-20240229-235959.999-daily.db", true, "daily"},
		{"kaji-20250229-120000.000-daily.db", false, ""}, // non-leap year
		{"kaji-20260431-120000.000-daily.db", false, ""}, // Apr 31 invalid
		{"kaji-20261301-120000.000-daily.db", false, ""}, // month 13 invalid
		{"kaji-20261226-240000.000-daily.db", false, ""}, // hour 24 invalid
		{"kaji-short.db", false, ""},
		{"other-20261226-150405.000-daily.db", false, ""},
	}
	for _, tc := range cases {
		at, reason, ok := parseCopyName(tc.name)
		if ok != tc.wantOK {
			t.Errorf("%q: ok=%v, want %v", tc.name, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if reason != tc.wantReason {
			t.Errorf("%q: reason=%q, want %q", tc.name, reason, tc.wantReason)
		}
		wantAt, err := time.Parse(copyTime, tc.name[len("kaji-"):len("kaji-")+len(copyTime)])
		if err != nil || !at.Equal(wantAt) {
			t.Errorf("%q: at=%v, want %v (err=%v)", tc.name, at, wantAt, err)
		}
	}
}

func TestPass7SecretsCacheIsolationAndInvalidation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	p, err := st.SaveProject(protocol.Project{ID: "p-sec", Name: "sec", Path: "/repo/sec"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "w-sec", ProjectID: p.ID, Title: "W", Cwd: "/repo/sec"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.UpsertSecret(SecretRow{Scope: "project", ScopeID: p.ID, Name: "API_KEY", Nonce: []byte{1, 2, 3}, Ciphertext: []byte{4, 5, 6}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSecret(SecretRow{Scope: "workspace", ScopeID: ws.ID, Name: "WS_KEY", Nonce: []byte{7, 8}, Ciphertext: []byte{9, 10}}); err != nil {
		t.Fatal(err)
	}

	// Warm cache and verify slice mutation isolation.
	list, err := st.ListSecrets("project", p.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListSecrets project: %+v err=%v", list, err)
	}
	list[0].Nonce[0] = 99
	list[0].Ciphertext[0] = 88
	got, ok, err := st.GetSecret("project", p.ID, "API_KEY")
	if err != nil || !ok || got.Nonce[0] != 1 || got.Ciphertext[0] != 4 {
		t.Fatalf("GetSecret cache aliased: %+v ok=%v err=%v", got, ok, err)
	}

	// DeleteWorkspace must invalidate workspace secrets cache.
	if wlist, err := st.ListSecrets("workspace", ws.ID); err != nil || len(wlist) != 1 {
		t.Fatalf("ListSecrets workspace: %+v err=%v", wlist, err)
	}
	if err := st.DeleteWorkspace(ws.ID); err != nil {
		t.Fatal(err)
	}
	if wlist, err := st.ListSecrets("workspace", ws.ID); err != nil || len(wlist) != 0 {
		t.Fatalf("ListSecrets workspace after delete: %+v err=%v", wlist, err)
	}

	// DeleteProject must invalidate project secrets cache.
	if err := st.DeleteProject(p.ID); err != nil {
		t.Fatal(err)
	}
	if plist, err := st.ListSecrets("project", p.ID); err != nil || len(plist) != 0 {
		t.Fatalf("ListSecrets project after delete: %+v err=%v", plist, err)
	}
}

func TestPass7ScanUnreadableWorkspacesAndSessions_NoDeadlock(t *testing.T) {
	for _, dir := range []string{":memory:", t.TempDir()} {
		t.Run(dir, func(t *testing.T) {
			st, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-good", ProjectID: "p1", Title: "Good", Cwd: "/good"}); err != nil {
				t.Fatal(err)
			}
			if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-good", WorkspaceID: "ws-good", Cwd: "/good", Title: "Good"}); err != nil {
				t.Fatal(err)
			}
			if _, err := st.db.Exec(`INSERT INTO workspaces(id, project_id, cwd, archived, data, seq, updated_at) VALUES ('ws-bad', 'p1', '/bad', 0, '{corrupt', 99, 1)`); err != nil {
				t.Fatal(err)
			}
			if _, err := st.db.Exec(`INSERT INTO sessions(id, workspace_id, cwd, archived, data, seq, updated_at) VALUES ('se-bad', 'ws-good', '/bad', 0, '{corrupt', 99, 1)`); err != nil {
				t.Fatal(err)
			}
			st.cache.clearAll()

			wss, badWS, err := st.ScanWorkspaces(false)
			if err != nil || len(wss) != 1 || len(badWS) != 1 {
				t.Fatalf("ScanWorkspaces: good=%d bad=%+v err=%v", len(wss), badWS, err)
			}
			wantWS := UnreadableRow{ID: "ws-bad", ParentID: "p1", Cwd: "/bad"}
			if !reflect.DeepEqual(badWS[0], wantWS) {
				t.Fatalf("badWS[0]=%+v want=%+v", badWS[0], wantWS)
			}

			sess, badSess, err := st.ScanSessions("ws-good", false)
			if err != nil || len(sess) != 1 || len(badSess) != 1 {
				t.Fatalf("ScanSessions: good=%d bad=%+v err=%v", len(sess), badSess, err)
			}
			wantSess := UnreadableRow{ID: "se-bad", ParentID: "ws-good", Cwd: "/bad"}
			if !reflect.DeepEqual(badSess[0], wantSess) {
				t.Fatalf("badSess[0]=%+v want=%+v", badSess[0], wantSess)
			}
		})
	}
}
