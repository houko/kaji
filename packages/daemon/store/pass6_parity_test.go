//go:build !js

package store

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func populateReflectValue(v reflect.Value, seed int) {
	if !v.CanSet() {
		return
	}
	if v.Type() == reflect.TypeOf(time.Time{}) {
		v.Set(reflect.ValueOf(time.Date(2026, 12, 26, 10, seed%60, (seed*7)%60, (seed%999)*1000000, time.UTC)))
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(seed + 1))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(seed + 1))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(seed+1) * 0.125)
	case reflect.String:
		v.SetString("val<\"&\n>_" + string(rune('a'+(seed%26))))
	case reflect.Pointer:
		elem := reflect.New(v.Type().Elem())
		populateReflectValue(elem.Elem(), seed+1)
		v.Set(elem)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			v.SetBytes([]byte("raw"))
			return
		}
		sl := reflect.MakeSlice(v.Type(), 1, 1)
		populateReflectValue(sl.Index(0), seed+1)
		v.Set(sl)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		populateReflectValue(k, seed+1)
		val := reflect.New(v.Type().Elem()).Elem()
		if val.Kind() == reflect.Interface {
			val.Set(reflect.ValueOf("anyval"))
		} else {
			populateReflectValue(val, seed+2)
		}
		m.SetMapIndex(k, val)
		v.Set(m)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				populateReflectValue(v.Field(i), seed+i+1)
			}
		}
	}
}

func TestPass6FieldByFieldCodecParity_Workspace(t *testing.T) {
	wt := reflect.TypeFor[protocol.Workspace]()
	if wt.NumField() != 40 {
		t.Fatalf("protocol.Workspace has %d fields (expected 40)", wt.NumField())
	}
	for i := 0; i < wt.NumField(); i++ {
		f := wt.Field(i)
		t.Run(f.Name, func(t *testing.T) {
			var w protocol.Workspace
			populateReflectValue(reflect.ValueOf(&w).Elem().Field(i), i+1)
			want, err := json.Marshal(&w)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			got, err := marshalWorkspaceBuf(nil, &w)
			if err != nil {
				t.Fatalf("marshalWorkspaceBuf: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("marshal mismatch:\n got: %s\nwant: %s", got, want)
			}
			var wantDec, gotDec protocol.Workspace
			if err := json.Unmarshal(want, &wantDec); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			if err := unmarshalWorkspaceFast(string(got), &gotDec); err != nil {
				t.Fatalf("unmarshalWorkspaceFast: %v", err)
			}
			if !reflect.DeepEqual(gotDec, wantDec) {
				t.Fatalf("decode mismatch:\n got: %#v\nwant: %#v", gotDec, wantDec)
			}
		})
	}
}

func TestPass6FieldByFieldCodecParity_SessionSnapshot(t *testing.T) {
	st := reflect.TypeFor[protocol.SessionSnapshot]()
	if st.NumField() != 55 {
		t.Fatalf("protocol.SessionSnapshot has %d fields (expected 55)", st.NumField())
	}
	for i := 0; i < st.NumField(); i++ {
		f := st.Field(i)
		t.Run(f.Name, func(t *testing.T) {
			var snap protocol.SessionSnapshot
			populateReflectValue(reflect.ValueOf(&snap).Elem().Field(i), i+1)
			want, err := json.Marshal(&snap)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			got, err := marshalSessionSnapshotBuf(nil, &snap)
			if err != nil {
				t.Fatalf("marshalSessionSnapshotBuf: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("marshal mismatch:\n got: %s\nwant: %s", got, want)
			}
			var wantDec, gotDec protocol.SessionSnapshot
			if err := json.Unmarshal(want, &wantDec); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			if err := unmarshalSessionSnapshotFast(string(got), &gotDec); err != nil {
				t.Fatalf("unmarshalSessionSnapshotFast: %v", err)
			}
			if !reflect.DeepEqual(gotDec, wantDec) {
				t.Fatalf("decode mismatch:\n got: %#v\nwant: %#v", gotDec, wantDec)
			}
		})
	}

	// Verify all fast-pathable newly added fields together hit the fast path (encode AND decode).
	now := time.Date(2026, 12, 26, 10, 30, 0, 123456000, time.UTC)
	snap := protocol.SessionSnapshot{
		ID:              "se-all-fast",
		WorkspaceID:     "ws-1",
		ProjectID:       "proj-1",
		Cwd:             "/repo/wt",
		Title:           `Title "quoted" <tag> & café`,
		TitleSource:     protocol.TitleSourceUser,
		Provider:        "claude",
		Model:           "claude-opus-4-6",
		Status:          protocol.SessionStatusIdle,
		Epoch:           2,
		LastSequence:    55,
		Sequence:        11,
		CreatedAt:       now,
		UpdatedAt:       now,
		Persistence:     &protocol.SessionPersistenceHandle{Provider: "claude", ProviderSessionID: "ps-1", NativeHandle: "nh-1"},
		Usage:           &protocol.SessionUsage{InputTokens: 100, CachedInputTokens: 200, OutputTokens: 50, TotalCostUSD: 0.00000042, ContextWindowMaxTokens: 200000, ContextWindowUsed: 350},
		WaitingOn:       &protocol.SessionWaitingOn{SessionIDs: []string{"se-child"}, Subagents: 2, Lock: "build"},
		Recap:           &protocol.SessionRecap{Text: "Line1\nLine2 <ok>", Ask: "A \"quoted\" <ask>", Epoch: 2, Sequence: 55, CreatedAt: now},
		RuleProposals:   []protocol.RuleProposal{{ID: "rp-1", Text: "Rule 1", Reason: "Reason 1", CreatedAt: now}},
		AutoCompact:     &protocol.AutoCompactSetting{Enabled: true, ThresholdPercent: 85},
		PermissionRules: []protocol.PermissionRule{{ID: "pr-1", Tool: "Bash", Command: "go test", Exact: true}, {}},
		LaterMessages:   []protocol.LaterMessage{{ID: "lm-1", Text: "Send later", SendAt: now.Add(time.Hour), CreatedAt: now, Error: "offline"}},
		WorkFolder:      "/repo/other-wt",
	}
	fastBytes, usedFast := appendSessionSnapshotJSONFast(nil, &snap)
	if !usedFast {
		t.Fatal("expected appendSessionSnapshotJSONFast to take fast path")
	}
	wantBytes, err := json.Marshal(&snap)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fastBytes, wantBytes) {
		t.Fatalf("fast session marshal mismatch:\n got: %s\nwant: %s", fastBytes, wantBytes)
	}
	var gotDec, wantDec protocol.SessionSnapshot
	if !parseSessionSnapshotFast(string(fastBytes), &gotDec) {
		t.Fatal("expected parseSessionSnapshotFast to take fast path")
	}
	if err := json.Unmarshal(wantBytes, &wantDec); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDec, wantDec) {
		t.Fatalf("fast session decode mismatch:\n got: %#v\nwant: %#v", gotDec, wantDec)
	}
}

func TestPass6FieldByFieldCodecParity_TimelineItem(t *testing.T) {
	tt := reflect.TypeFor[protocol.TimelineItem]()
	if tt.NumField() != 38 {
		t.Fatalf("protocol.TimelineItem has %d fields (expected 38)", tt.NumField())
	}
	for i := 0; i < tt.NumField(); i++ {
		f := tt.Field(i)
		t.Run(f.Name, func(t *testing.T) {
			var it protocol.TimelineItem
			it.Type = protocol.TimelineAssistantMessage
			populateReflectValue(reflect.ValueOf(&it).Elem().Field(i), i+1)
			want, err := json.Marshal(&it)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			got, err := marshalTimelineItemBuf(nil, &it)
			if err != nil {
				t.Fatalf("marshalTimelineItemBuf: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("marshal mismatch:\n got: %s\nwant: %s", got, want)
			}
			var wantDec, gotDec protocol.TimelineItem
			if err := json.Unmarshal(want, &wantDec); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			var slab detailSlab
			if err := unmarshalTimelineItemFast(string(got), &gotDec, &slab); err != nil {
				t.Fatalf("unmarshalTimelineItemFast: %v", err)
			}
			if !reflect.DeepEqual(gotDec, wantDec) {
				t.Fatalf("decode mismatch:\n got: %#v\nwant: %#v", gotDec, wantDec)
			}
		})
	}
}

func TestPass6AppendJSONFloat64Parity(t *testing.T) {
	vals := []float64{
		0, math.Copysign(0, -1), 1, -1, 0.5, 0.123456789,
		1e-6, 9.999999e-7, 1e-7, 1e-9, 1e-10, 1e-100,
		1e20, 1e21, 1.2345e21, -1e-9, -1e22, math.MaxFloat64, math.SmallestNonzeroFloat64,
	}
	for _, f := range vals {
		want, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := appendJSONFloat64(nil, f)
		if !ok {
			t.Fatalf("appendJSONFloat64(%v) returned ok=false", f)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("float %v: got %q, want %q", f, got, want)
		}
		parsed, isNull, next, pok := parseJSONFloat64Value(string(got), 0)
		if !pok || isNull || next != len(got) || parsed != f {
			t.Fatalf("parseJSONFloat64Value(%q): parsed=%v isNull=%v next=%d pok=%v", got, parsed, isNull, next, pok)
		}
	}
}

func TestPass6CloneSessionAndWorkspaceSharesNothing(t *testing.T) {
	t.Run("SessionSnapshot", func(t *testing.T) {
		st := reflect.TypeFor[protocol.SessionSnapshot]()
		for i := 0; i < st.NumField(); i++ {
			f := st.Field(i)
			var snap protocol.SessionSnapshot
			fv := reflect.ValueOf(&snap).Elem().Field(i)
			switch fv.Kind() {
			case reflect.Pointer, reflect.Slice, reflect.Map:
				populateReflectValue(fv, i+1)
			default:
				continue
			}
			if !sessionCacheable(&snap) {
				continue
			}
			cloned := cloneSessionSnapshot(snap)
			if !reflect.DeepEqual(cloned, snap) {
				t.Errorf("%s: clone differs", f.Name)
			}
			if reflect.ValueOf(&cloned).Elem().Field(i).Pointer() == fv.Pointer() {
				t.Errorf("%s: clone shares pointer with original", f.Name)
			}
		}
	})

	t.Run("Workspace", func(t *testing.T) {
		wt := reflect.TypeFor[protocol.Workspace]()
		for i := 0; i < wt.NumField(); i++ {
			f := wt.Field(i)
			var ws protocol.Workspace
			fv := reflect.ValueOf(&ws).Elem().Field(i)
			switch fv.Kind() {
			case reflect.Pointer, reflect.Slice, reflect.Map:
				populateReflectValue(fv, i+1)
			default:
				continue
			}
			cloned := cloneWorkspace(ws)
			if !reflect.DeepEqual(cloned, ws) {
				t.Errorf("%s: clone differs", f.Name)
			}
			if reflect.ValueOf(&cloned).Elem().Field(i).Pointer() == fv.Pointer() {
				t.Errorf("%s: clone shares pointer with original", f.Name)
			}
		}
	})
}

func TestPass6StoreCacheInvalidationsAndUsageParity(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. DeleteProject invalidates project-scoped MCP servers and settled rules.
	p, err := st.SaveProject(protocol.Project{ID: "p-del", Name: "del", Path: "/repo/del"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveMcpServer(protocol.SharedMcpServer{
		Scope:   protocol.SecretScopeProject,
		ScopeID: p.ID,
		Name:    "docs",
		Config:  protocol.McpServerConfig{Type: "stdio", Command: "mcp-docs", Args: []string{"--serve"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SettleRule(p.ID, "always lint"); err != nil {
		t.Fatal(err)
	}
	// Warm caches.
	list, err := st.ListMcpServers(protocol.SecretScopeProject, p.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListMcpServers: %+v err=%v", list, err)
	}
	list[0].Config.Args[0] = "mutated"
	list2, err := st.ListMcpServers(protocol.SecretScopeProject, p.ID)
	if err != nil || list2[0].Config.Args[0] != "--serve" {
		t.Fatalf("ListMcpServers cache aliased: %+v", list2)
	}
	if ok, err := st.RuleSettled(p.ID, "always lint"); err != nil || !ok {
		t.Fatalf("RuleSettled before delete: ok=%v err=%v", ok, err)
	}
	if err := st.DeleteProject(p.ID); err != nil {
		t.Fatal(err)
	}
	if list3, err := st.ListMcpServers(protocol.SecretScopeProject, p.ID); err != nil || len(list3) != 0 {
		t.Fatalf("ListMcpServers after DeleteProject: %+v err=%v", list3, err)
	}
	if ok, err := st.RuleSettled(p.ID, "always lint"); err != nil || ok {
		t.Fatalf("RuleSettled after DeleteProject: ok=%v err=%v", ok, err)
	}

	// 2. RetiredTimelineSeqs cache updates on RetireTimelineRow and isolates caller mutation.
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-ret-test", Title: "Ret", Provider: "claude", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	r1, err := st.AppendTimelineRow("se-ret-test", 1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := st.AppendTimelineRow("se-ret-test", 1, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "yo"})
	if err != nil {
		t.Fatal(err)
	}
	if seqs, err := st.RetiredTimelineSeqs("se-ret-test", 1); err != nil || len(seqs) != 0 {
		t.Fatalf("initial retired: %v err=%v", seqs, err)
	}
	if err := st.RetireTimelineRow("se-ret-test", r1.Sequence); err != nil {
		t.Fatal(err)
	}
	seqs, err := st.RetiredTimelineSeqs("se-ret-test", 1)
	if err != nil || !reflect.DeepEqual(seqs, []int64{r1.Sequence}) {
		t.Fatalf("after first retire: %v err=%v", seqs, err)
	}
	seqs[0] = 9999
	if err := st.RetireTimelineRow("se-ret-test", r2.Sequence); err != nil {
		t.Fatal(err)
	}
	seqs2, err := st.RetiredTimelineSeqs("se-ret-test", 1)
	if err != nil || !reflect.DeepEqual(seqs2, []int64{r1.Sequence, r2.Sequence}) {
		t.Fatalf("after second retire: %v err=%v", seqs2, err)
	}

	// 3. UsageHistory cache & multi-period MAX(project) + duplicate turn_id safety.
	day1 := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	day3 := day2.AddDate(0, 0, 1)
	// Empty table caches nil Since; inserting a record must invalidate it.
	if h0, err := st.UsageHistory([]time.Time{day1, day2, day3}); err != nil || h0.Since != nil || len(h0.Rows) != 0 {
		t.Fatalf("empty usage history: %+v err=%v", h0, err)
	}
	if err := st.SaveUsageRecord(UsageRecord{TurnID: "t1", SessionID: "s1", Provider: "claude", Model: "m1", EndedAt: day2.Add(time.Hour), Usage: protocol.SessionUsage{InputTokens: 100, OutputTokens: 50}, CostUSD: 0.2}); err != nil {
		t.Fatal(err)
	}
	// Duplicate turn_id with earlier EndedAt must NOT alter Since or totals!
	if err := st.SaveUsageRecord(UsageRecord{TurnID: "t1", SessionID: "s1", Provider: "claude", Model: "m1", EndedAt: day1.Add(time.Minute), Usage: protocol.SessionUsage{InputTokens: 999}, CostUSD: 99}); err != nil {
		t.Fatal(err)
	}
	h1, err := st.UsageHistory([]time.Time{day1, day2, day3})
	if err != nil || h1.Since == nil || !h1.Since.Equal(day2.Add(time.Hour)) || len(h1.Rows) != 1 || h1.Rows[0].InputTokens != 100 {
		t.Fatalf("usage history after duplicate: %+v err=%v", h1, err)
	}
	// Mutate returned slice and verify cache isolation.
	h1.Rows[0].InputTokens = 777777
	h2, err := st.UsageHistory([]time.Time{day1, day2, day3})
	if err != nil || len(h2.Rows) != 1 || h2.Rows[0].InputTokens != 100 {
		t.Fatalf("usage history cache aliased: %+v err=%v", h2, err)
	}

	// 4. Verify uniform-step SQL GROUP BY path and non-uniform (DST-like) streaming path match identically.
	if err := st.SaveUsageRecord(UsageRecord{TurnID: "t2", SessionID: "s1", Provider: "codex", Model: "gpt-5.4", EndedAt: day2.Add(3 * time.Hour), Usage: protocol.SessionUsage{InputTokens: 300, OutputTokens: 150}, CostUSD: 0.4}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveUsageRecord(UsageRecord{TurnID: "t3", SessionID: "s2", Provider: "claude", Model: "m1", EndedAt: day3.Add(2 * time.Hour), Usage: protocol.SessionUsage{InputTokens: 200, OutputTokens: 100}, CostUSD: 0.3}); err != nil {
		t.Fatal(err)
	}
	hUniform, err := st.UsageHistory([]time.Time{day1, day2, day3})
	if err != nil {
		t.Fatal(err)
	}
	// Non-uniform spacing (day1 is shifted by 1 hour, simulating a 23h DST day) while keeping all records in the exact same periods.
	hNonUniform, err := st.UsageHistory([]time.Time{day1.Add(time.Hour), day2, day3})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(hUniform, hNonUniform) {
		t.Fatalf("uniform vs non-uniform UsageHistory mismatch:\nuniform:    %+v\nnonUniform: %+v", hUniform, hNonUniform)
	}
}
